package sitetest

import (
	"encoding/json"
	"fmt"
	"maps"
	"net/url"
	"slices"
	"sort"
	"strconv"
	"strings"
)

type filter struct {
	field string
	op    string
	value any
}

type filters []filter

// list answers a list request: filters (a dict of equalities or a list of
// [doctype, field, op, value]), order_by, paging and fields. A doctype the
// site holds nothing of lists empty.
func (s *Site) list(doctype string, q url.Values) ([]map[string]any, error) {
	fs, err := parseFilters(q.Get("filters"))
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	rows := []map[string]any{}
	for key, doc := range s.docs {
		if strings.HasPrefix(key, doctype+"/") && fs.match(doc) {
			rows = append(rows, maps.Clone(doc))
		}
	}
	s.mu.Unlock()
	sortRows(rows, q.Get("order_by"))
	start, _ := strconv.Atoi(q.Get("limit_start"))
	start = min(max(start, 0), len(rows))
	end := len(rows)
	if size, err := strconv.Atoi(q.Get("limit_page_length")); err == nil && size > 0 {
		end = min(start+size, len(rows))
	}
	return project(rows[start:end], q.Get("fields"))
}

func parseFilters(raw string) (filters, error) {
	if raw == "" {
		return nil, nil
	}
	var dict map[string]any
	if json.Unmarshal([]byte(raw), &dict) == nil {
		var out filters
		for field, value := range dict {
			if pair, ok := value.([]any); ok && len(pair) == 2 {
				op, _ := pair[0].(string)
				out = append(out, filter{field, op, pair[1]})
				continue
			}
			out = append(out, filter{field, "=", value})
		}
		return out, nil
	}
	var list [][]any
	if err := json.Unmarshal([]byte(raw), &list); err != nil {
		return nil, fmt.Errorf("filters are neither a dict nor a list: %w", err)
	}
	out := make(filters, 0, len(list))
	for _, f := range list {
		if len(f) == 3 {
			f = append([]any{nil}, f...)
		}
		if len(f) != 4 {
			return nil, fmt.Errorf("filter %v has %d parts", f, len(f))
		}
		field, _ := f[1].(string)
		op, _ := f[2].(string)
		out = append(out, filter{field, op, f[3]})
	}
	return out, nil
}

func (fs filters) match(doc map[string]any) bool {
	for _, f := range fs {
		if !f.match(doc[f.field]) {
			return false
		}
	}
	return true
}

func (f filter) match(got any) bool {
	g, v := fmt.Sprint(got), fmt.Sprint(f.value)
	switch op := strings.ToLower(f.op); op {
	case "=", "":
		return g == v
	case "!=":
		return g != v
	case ">":
		return g > v
	case ">=":
		return g >= v
	case "<":
		return g < v
	case "<=":
		return g <= v
	case "in", "not in":
		in := false
		if values, ok := f.value.([]any); ok {
			for _, value := range values {
				in = in || fmt.Sprint(value) == g
			}
		}
		return in == (op == "in")
	case "like":
		return strings.Contains(g, strings.Trim(v, "%"))
	default:
		return false
	}
}

// sortRows orders rows by an order_by such as "creation asc, name asc", with
// name as the last tie-break, so lists are stable.
func sortRows(rows []map[string]any, orderBy string) {
	type key struct {
		field string
		desc  bool
	}
	var keys []key
	for part := range strings.SplitSeq(orderBy, ",") {
		fields := strings.Fields(part)
		if len(fields) == 0 {
			continue
		}
		keys = append(keys, key{strings.Trim(fields[0], "`"), len(fields) > 1 && strings.EqualFold(fields[1], "desc")})
	}
	keys = append(keys, key{field: "name"})
	sort.SliceStable(rows, func(i, j int) bool {
		for _, k := range keys {
			a, b := fmt.Sprint(rows[i][k.field]), fmt.Sprint(rows[j][k.field])
			if a != b {
				return (a < b) != k.desc
			}
		}
		return false
	})
}

// project keeps only the requested fields; none or "*" keeps all.
func project(rows []map[string]any, raw string) ([]map[string]any, error) {
	if raw == "" {
		return rows, nil
	}
	var fields []string
	if err := json.Unmarshal([]byte(raw), &fields); err != nil {
		return nil, fmt.Errorf("fields are not a list of names: %w", err)
	}
	if slices.Contains(fields, "*") {
		return rows, nil
	}
	out := make([]map[string]any, 0, len(rows))
	for _, row := range rows {
		picked := map[string]any{}
		for _, field := range fields {
			if v, ok := row[field]; ok {
				picked[field] = v
			}
		}
		out = append(out, picked)
	}
	return out, nil
}
