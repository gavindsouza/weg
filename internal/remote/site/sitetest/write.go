package sitetest

import (
	"fmt"
	"net/http"
	"slices"
	"strings"
)

// writeFunc applies one write while the site is locked and answers it.
type writeFunc func(w http.ResponseWriter, req Request, doctype, name string)

// runWrite runs the FailOn rules and the BeforeWrite hook, then fn.
func (s *Site) runWrite(w http.ResponseWriter, req Request, doctype, name string, fn writeFunc) {
	if name == "" {
		name, _ = req.Body["name"].(string)
	}
	if s.failure(w, req.Method, doctype, name) {
		return
	}
	s.mu.Lock()
	hook := s.before
	s.mu.Unlock()
	if hook != nil {
		hook(req)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	fn(w, req, doctype, name)
}

// update is PUT: the body is merged into a stored document, refused when its
// modified is not the stored one.
func (s *Site) update(w http.ResponseWriter, req Request, doctype, name string) {
	doc, ok := s.docs[doctype+"/"+name]
	if !ok {
		errorReply(w, http.StatusNotFound, "DoesNotExistError", doctype+" "+name+" not found")
		return
	}
	if sent, has := req.Body["modified"]; !has {
		s.tb.Errorf("%s %s/%s without modified", req.Method, doctype, name)
	} else if sent != doc["modified"] {
		errorReply(w, http.StatusExpectationFailed, "TimestampMismatchError",
			fmt.Sprintf("Document has been modified after you have opened it (%v, %v). "+
				"Please refresh to get the latest document.", doc["modified"], sent))
		return
	}
	if msg := s.brokenLink(doctype, req.Body); msg != "" {
		errorReply(w, http.StatusExpectationFailed, "LinkValidationError", msg)
		return
	}
	s.merge(doc, doctype, req.Body)
	reply(w, http.StatusOK, map[string]any{"data": s.normalize(doc)})
}

// insert is POST: a new document named by the body.
func (s *Site) insert(w http.ResponseWriter, req Request, doctype, name string) {
	if name == "" {
		name = s.nextName(strings.ReplaceAll(doctype, " ", "-") + "-")
	}
	if _, exists := s.docs[doctype+"/"+name]; exists {
		errorReply(w, http.StatusConflict, "DuplicateEntryError", doctype+" "+name+" already exists")
		return
	}
	if msg := s.brokenLink(doctype, req.Body); msg != "" {
		errorReply(w, http.StatusExpectationFailed, "LinkValidationError", msg)
		return
	}
	now := s.tick()
	doc := map[string]any{
		"doctype": doctype, "name": name, "owner": "Administrator", "modified_by": "Administrator",
		"creation": now, "modified": now, "docstatus": float64(0),
	}
	s.docs[doctype+"/"+name] = doc
	s.merge(doc, doctype, req.Body)
	doc["name"] = name
	reply(w, http.StatusOK, map[string]any{"data": s.normalize(doc)})
}

// merge copies the body into doc: a table field replaces the whole row
// list, rows without a name get one, and modified moves on.
func (s *Site) merge(doc map[string]any, doctype string, body map[string]any) {
	for field, value := range s.normalize(body) {
		switch field {
		case "modified", "name", "doctype":
			continue
		}
		if rows, ok := value.([]any); ok && s.isTable(doctype, field, value) {
			value = s.nameRows(doc, field, rows)
		}
		doc[field] = value
	}
	doc["modified"] = s.tick()
}

// nameRows gives each row of a table its name, parent and position.
func (s *Site) nameRows(doc map[string]any, field string, rows []any) []any {
	for i, r := range rows {
		row, ok := r.(map[string]any)
		if !ok {
			continue
		}
		if name, _ := row["name"].(string); name == "" {
			row["name"] = s.nextName("")
		}
		row["parent"], row["parenttype"], row["parentfield"] = doc["name"], doc["doctype"], field
		row["idx"] = float64(i + 1)
	}
	return rows
}

// brokenLink returns the message of the first Link or LinkRow in body that
// names a document the site does not hold, or "" when all resolve.
func (s *Site) brokenLink(doctype string, body map[string]any) string {
	for _, rule := range s.links {
		if rule.doctype != doctype {
			continue
		}
		for _, value := range linkValues(rule, body) {
			if _, ok := s.docs[rule.target+"/"+value]; !ok {
				return fmt.Sprintf("Could not find %s: %s", rule.target, value)
			}
		}
	}
	return ""
}

// linkValues are the non-empty values rule's field holds in doc: its own, or
// that of each row of the rule's table.
func linkValues(rule linkRule, doc map[string]any) []string {
	var out []string
	add := func(v any) {
		if str, ok := v.(string); ok && str != "" {
			out = append(out, str)
		}
	}
	if rule.table == "" {
		add(doc[rule.field])
		return out
	}
	rows, _ := doc[rule.table].([]any)
	for _, r := range rows {
		if row, ok := r.(map[string]any); ok {
			add(row[rule.field])
		}
	}
	return out
}

// remove is DELETE: the document goes to Deleted Document, unless another
// document links it.
func (s *Site) remove(w http.ResponseWriter, _ Request, doctype, name string) {
	doc, ok := s.docs[doctype+"/"+name]
	if !ok {
		errorReply(w, http.StatusNotFound, "DoesNotExistError", doctype+" "+name+" not found")
		return
	}
	if by, linked := s.linkedBy(doctype, name); linked {
		errorReply(w, http.StatusExpectationFailed, "LinkExistsError", fmt.Sprintf(
			"Cannot delete or cancel because %s %s is linked with %s", doctype, name, by))
		return
	}
	now := s.tick()
	trash := s.nextName("")
	s.docs["Deleted Document/"+trash] = map[string]any{
		"doctype": "Deleted Document", "name": trash, "deleted_doctype": doctype,
		"deleted_name": name, "data": marshal(doc), "creation": now, "modified": now, "owner": "Administrator",
	}
	delete(s.docs, doctype+"/"+name)
	reply(w, http.StatusAccepted, map[string]any{"message": "ok"})
}

// linkedBy names a stored document that links doctype name, if any.
func (s *Site) linkedBy(doctype, name string) (string, bool) {
	for _, rule := range s.links {
		if rule.target != doctype {
			continue
		}
		for key, doc := range s.docs {
			if strings.HasPrefix(key, rule.doctype+"/") && key != doctype+"/"+name &&
				slices.Contains(linkValues(rule, doc), name) {
				return strings.Replace(key, "/", " ", 1), true
			}
		}
	}
	return "", false
}
