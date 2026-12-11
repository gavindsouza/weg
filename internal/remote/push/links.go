/*
Copyright © 2025 Gavin <me@gavv.in>

Link preconditions (ADR 0013): before a push writes a document of a type
whose links it checks, every document that document links to must be on
the site or be written by the push first.
*/

package push

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/gavindsouza/weg/internal/errs"
	"github.com/gavindsouza/weg/internal/remote/site"
)

// link is one Link value of a pushed document.
type link struct {
	field  string // the Link field
	table  string // the child table holding it; "" for the document's own field
	row    int    // the row's 1-based place in table
	target DocKey
}

// where says where in its document a link is: its field, or its table and
// row.
func (l link) where() string {
	if l.table == "" {
		return l.field
	}
	return fmt.Sprintf("%s row %d", l.table, l.row)
}

// targets answers whether a link target exists, asking the site once per
// target.
type targets struct {
	pf     *preflight
	pushed map[DocKey]Action
	known  map[DocKey]bool
}

// checkLinks refuses a push whose created or updated documents, of a type
// whose links a push checks, link a document the site lacks and the push
// does not create, or one the push deletes; and a push whose created
// documents link each other in a cycle, since none can be created first.
// It records which pushed documents each one links to in Links.
func (pf *preflight) checkLinks(ctx context.Context) error {
	t := &targets{pf: pf, pushed: map[DocKey]Action{}, known: map[DocKey]bool{}}
	for _, c := range pf.p.Changes {
		if c.Name != "" {
			t.pushed[DocKey{c.Doctype, c.Name}] = c.Action
		}
	}
	pf.p.Links = map[DocKey][]DocKey{}
	var missing []string
	for _, c := range pf.p.Changes {
		if def, _ := site.Lookup(c.Type); def.CheckLinks && c.Action != Delete {
			found, err := t.check(ctx, c.Change)
			if err != nil {
				return err
			}
			missing = append(missing, found...)
		}
	}
	if len(missing) > 0 {
		msg := missing[0] + "; the push changed nothing"
		if len(missing) > 1 {
			msg = fmt.Sprintf("%s name documents the site will not have, so the push changed nothing: %s",
				count(len(missing), "link"), listed(missing, "; "))
		}
		return errs.Refused(errs.CodeMissingLinkTarget, msg).
			WithHint("create the linked documents on the site or add them to the export, then push again")
	}
	return pf.refuseCycle()
}

// check checks the links of the created or updated document c and returns
// one line per link whose target will be missing. It adds c's links to
// pushed documents to Links.
func (t *targets) check(ctx context.Context, c Change) ([]string, error) {
	pf := t.pf
	links, ok := pf.linksOf(ctx, c.Doctype, c.Local)
	if !ok {
		pf.r.warn("could not read the site's meta of %s, so the links of %s %s are not checked before writing",
			c.Doctype, c.Doctype, c.Name)
		return nil, nil
	}
	from := DocKey{c.Doctype, c.Name}
	var missing []string
	for _, l := range links {
		why, err := t.missing(ctx, from, l.target)
		switch {
		case err != nil:
			return nil, err
		case why != "":
			missing = append(missing, fmt.Sprintf("%s %s links %s %s (%s), %s",
				c.Doctype, c.Name, l.target.Doctype, l.target.Name, l.where(), why))
		case t.isPushed(l.target) && (l.target != from || c.Action == Create) &&
			!slices.Contains(pf.p.Links[from], l.target):
			// An updated document that links itself needs nothing written
			// first; a created one is a cycle, which refuseCycle names.
			pf.p.Links[from] = append(pf.p.Links[from], l.target)
		}
	}
	return missing, nil
}

// isPushed reports whether this push writes or deletes k.
func (t *targets) isPushed(k DocKey) bool {
	_, ok := t.pushed[k]
	return ok
}

// missing says why the target of a link from the document from will not
// exist when from is written, or "" when it will.
func (t *targets) missing(ctx context.Context, from, target DocKey) (string, error) {
	if action, ok := t.pushed[target]; ok {
		if action == Delete {
			return "which this push deletes", nil
		}
		return "", nil
	}
	exists, seen := t.known[target]
	if !seen {
		_, err := t.pf.p.Client.GetDoc(ctx, target.Doctype, target.Name)
		switch {
		case err == nil:
			exists = true
		case site.IsNotFound(err):
			exists = false
		case site.IsForbidden(err):
			t.pf.r.warn("the API user cannot read %s %s, which %s %s links, so the site checks that link when it is written",
				target.Doctype, target.Name, from.Doctype, from.Name)
			exists = true
		default:
			return "", site.Classify(fmt.Sprintf("read %s %s", target.Doctype, target.Name), err)
		}
		t.known[target] = exists
	}
	if exists {
		return "", nil
	}
	return "which the site does not have and this push does not create", nil
}

// linksOf returns every non-empty Link value of doc, a document of
// doctype, in its own fields and in the rows of its child tables, in field
// order; false when a meta it needs cannot be read. A Dynamic Link names
// its target's doctype in another field and is not checked.
func (pf *preflight) linksOf(ctx context.Context, doctype string, doc map[string]any) ([]link, bool) {
	meta, ok := pf.p.Fetcher.Meta(ctx, doctype)
	if !ok {
		return nil, false
	}
	var out []link
	for _, field := range slices.Sorted(maps.Keys(meta.Fields)) {
		df := meta.Fields[field]
		switch df.Type {
		case "Link":
			if value, _ := doc[field].(string); value != "" && df.Options != "" {
				out = append(out, link{field: field, target: DocKey{df.Options, value}})
			}
		case "Table", "Table MultiSelect":
			rows, _ := rowMaps(doc[field])
			if len(rows) == 0 {
				continue
			}
			child, ok := pf.p.Fetcher.Meta(ctx, df.Options)
			if !ok {
				return nil, false
			}
			out = append(out, rowLinks(field, child, rows)...)
		}
	}
	return out, true
}

// rowLinks returns the Link values of the rows of the child table field,
// whose doctype's meta is child.
func rowLinks(field string, child site.Meta, rows []map[string]any) []link {
	var out []link
	for i, row := range rows {
		for _, rowField := range slices.Sorted(maps.Keys(child.Fields)) {
			df := child.Fields[rowField]
			if value, _ := row[rowField].(string); df.Type == "Link" && value != "" && df.Options != "" {
				out = append(out, link{field: rowField, table: field, row: i + 1, target: DocKey{df.Options, value}})
			}
		}
	}
	return out
}

// refuseCycle refuses a push whose created documents link each other in a
// cycle, a document linking itself included: Frappe checks a link when the
// document is inserted, so none of them can be created first.
func (pf *preflight) refuseCycle() error {
	g := &cycles{links: pf.p.Links, created: map[DocKey]bool{}, state: map[DocKey]int{}}
	var order []DocKey
	for _, c := range pf.p.Changes {
		if k := (DocKey{c.Doctype, c.Name}); c.Action == Create && c.Name != "" && !g.created[k] {
			g.created[k] = true
			order = append(order, k)
		}
	}
	for _, k := range order {
		cycle := g.from(k)
		if cycle == nil {
			continue
		}
		names := make([]string, len(cycle))
		for i, c := range cycle {
			names[i] = c.Doctype + " " + c.Name
		}
		return errs.Refused(errs.CodeMissingLinkTarget, fmt.Sprintf(
			"the documents this push creates link in a cycle, %s, so none can be created first; "+
				"the push changed nothing", strings.Join(names, " -> "))).
			WithHint("push one of them without the link first, then add the link in a second push")
	}
	return nil
}

// The states of a document in a cycle search.
const (
	unseen = iota
	onPath
	cleared
)

// cycles finds a cycle of links among created documents, by depth-first
// search.
type cycles struct {
	links   map[DocKey][]DocKey
	created map[DocKey]bool
	state   map[DocKey]int
	path    []DocKey
}

// from returns a cycle reachable from k, starting and ending at the same
// document, or nil.
func (g *cycles) from(k DocKey) []DocKey {
	if g.state[k] != unseen {
		return nil
	}
	g.state[k] = onPath
	g.path = append(g.path, k)
	for _, next := range g.links[k] {
		switch {
		case !g.created[next]:
		case g.state[next] == onPath:
			return append(slices.Clone(g.path[slices.Index(g.path, next):]), next)
		default:
			if cycle := g.from(next); cycle != nil {
				return cycle
			}
		}
	}
	g.path = g.path[:len(g.path)-1]
	g.state[k] = cleared
	return nil
}
