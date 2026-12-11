package sitetest

import (
	"encoding/json"
	"io"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strings"
)

// handle logs a request and routes it to its endpoint.
func (s *Site) handle(w http.ResponseWriter, r *http.Request) {
	req := Request{Method: r.Method, Path: r.URL.Path, Query: query(r.URL.RawQuery)}
	if data, err := io.ReadAll(r.Body); err == nil && len(data) > 0 {
		_ = json.Unmarshal(data, &req.Body)
	}
	s.mu.Lock()
	s.log = append(s.log, req)
	s.mu.Unlock()

	if method, ok := strings.CutPrefix(req.Path, "/api/method/"); ok {
		s.handleMethod(w, req, method)
		return
	}
	if rest, ok := strings.CutPrefix(req.Path, "/api/resource/"); ok {
		doctype, name, isDoc := strings.Cut(rest, "/")
		if isDoc {
			s.handleDoc(w, req, doctype, name)
		} else {
			s.handleList(w, req, doctype)
		}
		return
	}
	s.unknown(w, req)
}

// unknown answers a request no handler knows, and fails the test.
func (s *Site) unknown(w http.ResponseWriter, req Request) {
	s.tb.Errorf("sitetest: unexpected request %s %s?%s", req.Method, req.Path, req.Query)
	errorReply(w, http.StatusNotFound, "DoesNotExistError", "no such endpoint "+req.Path)
}

// reply writes a JSON reply.
func reply(w http.ResponseWriter, status int, v map[string]any) {
	data, err := json.Marshal(v)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_, _ = w.Write(data)
}

// errorReply answers as a Frappe exception does: the type, the exception
// line and the messages the desk would show, a JSON list of JSON strings.
func errorReply(w http.ResponseWriter, status int, excType, message string) {
	inner := marshal(map[string]string{"message": message, "indicator": "red"})
	messages := marshal([]string{inner})
	reply(w, status, map[string]any{
		"exc_type":         excType,
		"exception":        "frappe.exceptions." + excType + ": " + message,
		"_server_messages": messages,
	})
}

// marshal encodes v as JSON text; a value that does not encode is a bug in
// the fake, reported as its error text.
func marshal(v any) string {
	data, err := json.Marshal(v)
	if err != nil {
		return err.Error()
	}
	return string(data)
}

// failure answers a request a FailOn matches, and reports whether it did.
func (s *Site) failure(w http.ResponseWriter, method, doctype, name string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, f := range s.fails {
		if f.method == method && f.doctype == doctype && (f.name == "" || f.name == name) {
			errorReply(w, f.status, f.excType, f.message)
			return true
		}
	}
	return false
}

func (s *Site) handleMethod(w http.ResponseWriter, req Request, method string) {
	s.mu.Lock()
	version := s.version
	s.mu.Unlock()
	switch method {
	case "frappe.ping":
		reply(w, http.StatusOK, map[string]any{"message": "pong"})
	case "frappe.utils.change_log.get_versions":
		reply(w, http.StatusOK, map[string]any{"message": map[string]any{
			"frappe": map[string]any{"title": "Frappe Framework", "version": version},
		}})
	case "frappe.client.get_single_value":
		reply(w, http.StatusOK, map[string]any{"message": timeZone})
	case "frappe.client.get_time_zone":
		reply(w, http.StatusOK, map[string]any{"message": map[string]any{"time_zone": timeZone}})
	case "frappe.client.get_list":
		s.handleGetList(w, req)
	case "frappe.desk.form.load.getdoctype":
		s.handleMeta(w, req)
	default:
		s.unknown(w, req)
	}
}

// handleGetList answers frappe.client.get_list, whose arguments come in the
// body of a POST or the query of a GET.
func (s *Site) handleGetList(w http.ResponseWriter, req Request) {
	q := url.Values{}
	if parsed, err := url.ParseQuery(req.Query); err == nil {
		q = parsed
	}
	for arg, value := range req.Body {
		if str, ok := value.(string); ok {
			q.Set(arg, str)
			continue
		}
		q.Set(arg, marshal(value))
	}
	doctype := q.Get("doctype")
	if doctype == "" {
		errorReply(w, http.StatusBadRequest, "ValidationError", "get_list without a doctype")
		return
	}
	rows, err := s.list(doctype, q)
	if err != nil {
		errorReply(w, http.StatusBadRequest, "ValidationError", err.Error())
		return
	}
	reply(w, http.StatusOK, map[string]any{"message": rows})
}

func (s *Site) handleList(w http.ResponseWriter, req Request, doctype string) {
	switch req.Method {
	case http.MethodGet:
		rows, err := s.list(doctype, mustQuery(req.Query))
		if err != nil {
			s.tb.Errorf("sitetest: %s?%s: %v", req.Path, req.Query, err)
			errorReply(w, http.StatusBadRequest, "ValidationError", err.Error())
			return
		}
		reply(w, http.StatusOK, map[string]any{"data": rows})
	case http.MethodPost:
		s.runWrite(w, req, doctype, "", s.insert)
	default:
		s.unknown(w, req)
	}
}

func (s *Site) handleDoc(w http.ResponseWriter, req Request, doctype, name string) {
	switch req.Method {
	case http.MethodGet:
		if s.failure(w, req.Method, doctype, name) {
			return
		}
		doc, ok := s.Get(doctype, name)
		if !ok {
			errorReply(w, http.StatusNotFound, "DoesNotExistError", doctype+" "+name+" not found")
			return
		}
		reply(w, http.StatusOK, map[string]any{"data": doc})
	case http.MethodPut:
		s.runWrite(w, req, doctype, name, s.update)
	case http.MethodDelete:
		s.runWrite(w, req, doctype, name, s.remove)
	default:
		s.unknown(w, req)
	}
}

// mustQuery parses a decoded query; one that does not parse reads empty.
func mustQuery(raw string) url.Values {
	q, _ := url.ParseQuery(raw)
	return q
}

// handleMeta answers frappe.desk.form.load.getdoctype: the doctype's meta
// and those of its child tables, or a 404 for a doctype the site has no
// meta or documents of.
func (s *Site) handleMeta(w http.ResponseWriter, req Request) {
	doctype := mustQuery(req.Query).Get("doctype")
	fields, ok := s.metaOf(doctype)
	if !ok {
		errorReply(w, http.StatusNotFound, "DoesNotExistError", "DocType "+doctype+" not found")
		return
	}
	docs := []any{metaDoc(doctype, fields)}
	for _, name := range slices.Sorted(maps.Keys(fields)) {
		if f := fields[name]; isTableType(f.Type) {
			child, _ := s.metaOf(f.Options)
			docs = append(docs, metaDoc(f.Options, child))
		}
	}
	reply(w, http.StatusOK, map[string]any{"docs": docs, "user_settings": "{}"})
}

// metaDoc is one doctype's meta as getdoctype's docs list carries it.
func metaDoc(doctype string, fields map[string]Field) map[string]any {
	list := make([]any, 0, len(fields))
	for _, name := range slices.Sorted(maps.Keys(fields)) {
		df := map[string]any{"fieldname": name, "fieldtype": fields[name].Type}
		if fields[name].Options != "" {
			df["options"] = fields[name].Options
		}
		list = append(list, df)
	}
	return map[string]any{"doctype": "DocType", "name": doctype, "fields": list, "show_title_field_in_link": 0}
}

func isTableType(t string) bool { return t == "Table" || t == "Table MultiSelect" }

// metaOf returns the fields the site declares for doctype: those SetMeta
// set, else those inferred from the documents it holds, typed Int for a
// number and Data otherwise.
func (s *Site) metaOf(doctype string) (map[string]Field, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if fields, ok := s.metas[doctype]; ok {
		return fields, true
	}
	fields := map[string]Field{}
	for key, doc := range s.docs {
		if strings.HasPrefix(key, doctype+"/") {
			for field, value := range doc {
				fields[field] = Field{Type: inferType(value)}
			}
		}
	}
	return fields, len(fields) > 0
}

func inferType(value any) string {
	switch value.(type) {
	case float64:
		return "Int"
	default:
		return "Data"
	}
}

// isTable reports whether field of doctype holds child rows. The caller
// holds mu.
func (s *Site) isTable(doctype, field string, value any) bool {
	if fields, ok := s.metas[doctype]; ok {
		return isTableType(fields[field].Type)
	}
	_, isList := value.([]any)
	return isList
}
