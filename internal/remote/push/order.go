/*
Copyright © 2025 Gavin <me@gavv.in>

The order a push writes in: a document after the ones it links to, and a
deletion before the documents the deleted one may link to (ADR 0013).
*/

package push

import (
	"cmp"
	"slices"

	"github.com/gavindsouza/weg/internal/remote/site"
)

// ordered returns the changes a push writes, the declined ones left out:
// the creates and updates first, by push stage, each after the pushed
// documents it links to, then by path; then the deletions, by push stage
// descending, then by path. So Flow Tools and Skills are written before the
// Agents that use them and Agents before their Triggers, and deleted in
// the reverse order.
func ordered(p *Prepared) []*Checked {
	var writes, deletes []*Checked
	for i := range p.Changes {
		c := &p.Changes[i]
		switch {
		case c.Declined:
		case c.Action == Delete:
			deletes = append(deletes, c)
		default:
			writes = append(writes, c)
		}
	}
	slices.SortStableFunc(writes, func(x, y *Checked) int {
		return cmp.Or(cmp.Compare(stage(x), stage(y)), byPath(x, y))
	})
	slices.SortStableFunc(deletes, func(x, y *Checked) int {
		return cmp.Or(cmp.Compare(stage(y), stage(x)), byPath(x, y))
	})
	return append(afterLinks(writes, p.Links), deletes...)
}

// stage is the push stage of c's type.
func stage(c *Checked) int {
	def, _ := site.Lookup(c.Type)
	return def.PushStage
}

// byPath orders two changes by path, then name.
func byPath(x, y *Checked) int {
	return cmp.Or(cmp.Compare(x.Path, y.Path), cmp.Compare(x.Name, y.Name))
}

// afterLinks reorders sorted so each change comes after the changes in it
// that it links to, keeping sorted's order otherwise: it takes, each time,
// the first change whose linked changes are all taken. Links among updates
// may form a cycle, since updated documents already exist; the first of a
// cycle is then taken as it is.
func afterLinks(sorted []*Checked, links map[DocKey][]DocKey) []*Checked {
	in := map[DocKey]bool{}
	for _, c := range sorted {
		if c.Name != "" {
			in[DocKey{c.Doctype, c.Name}] = true
		}
	}
	taken := map[DocKey]bool{}
	ready := func(c *Checked) bool {
		for _, target := range links[DocKey{c.Doctype, c.Name}] {
			if in[target] && !taken[target] && target != (DocKey{c.Doctype, c.Name}) {
				return false
			}
		}
		return true
	}
	out := make([]*Checked, 0, len(sorted))
	rest := slices.Clone(sorted)
	for len(rest) > 0 {
		next := max(slices.IndexFunc(rest, ready), 0)
		c := rest[next]
		rest = slices.Delete(rest, next, next+1)
		taken[DocKey{c.Doctype, c.Name}] = true
		out = append(out, c)
	}
	return out
}
