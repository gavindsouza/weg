/*
Copyright © 2025 Gavin <me@gavv.in>

What a push did, or would do, to each document: the result the command
prints as text or as JSON.
*/

package push

import (
	"encoding/json"
	"fmt"
	"io"
	"strings"
)

// Item is one document, or one row of a rows type, in a push's result.
type Item struct {
	Type    string `json:"type"`
	Doctype string `json:"doctype"`
	Name    string `json:"name"`
	Path    string `json:"path"`
	Action  string `json:"action"`
	Error   string `json:"error,omitempty"`
	Code    string `json:"code,omitempty"`
}

// Rewrite is a field the site saved with another value than the push sent.
type Rewrite struct {
	Doctype string `json:"doctype"`
	Name    string `json:"name"`
	Field   string `json:"field"`
	Sent    string `json:"sent"`
	Got     string `json:"got"`
}

// Result is what a push did: Written reached the site, Skipped needed no
// write, Failed were refused by the site, Unsent were not tried after a
// failure and Declined were held back because the person declined their
// deletion. A dry run fills only Planned. SiteTip is the site branch's
// tip after the push, which records what the site now holds of the
// documents the push finished; for a dry run, its tip now.
type Result struct {
	Site       string    `json:"site"`
	SiteBranch string    `json:"site_branch"`
	SiteTip    string    `json:"site_tip"`
	DryRun     bool      `json:"dry_run"`
	Planned    []Item    `json:"planned"`
	Written    []Item    `json:"written"`
	Skipped    []Item    `json:"skipped"`
	Failed     []Item    `json:"failed"`
	Unsent     []Item    `json:"unsent"`
	Declined   []Item    `json:"declined"`
	Excluded   []string  `json:"excluded"`
	Rewritten  []Rewrite `json:"rewritten"`
}

// MarshalJSON encodes r with every list present, as [] when empty.
func (r Result) MarshalJSON() ([]byte, error) {
	type plain Result
	out := plain(r)
	out.Planned, out.Written, out.Skipped = nonNil(out.Planned), nonNil(out.Written), nonNil(out.Skipped)
	out.Failed, out.Unsent, out.Declined = nonNil(out.Failed), nonNil(out.Unsent), nonNil(out.Declined)
	out.Excluded, out.Rewritten = nonNil(out.Excluded), nonNil(out.Rewritten)
	data, err := json.Marshal(out)
	if err != nil {
		return nil, fmt.Errorf("encode the push result: %w", err)
	}
	return data, nil
}

func nonNil[T any](s []T) []T {
	if s == nil {
		return []T{}
	}
	return s
}

// pastTense labels a written item by its action.
var pastTense = map[string]string{string(Create): "created", string(Update): "updated", string(Delete): "deleted"}

// RenderText writes one line per item, its label padded to the longest:
// "would <action>" for a dry run, else what happened to it, and the site's
// error for a failed one. An empty result writes nothing.
func (r Result) RenderText(w io.Writer, _ bool) error {
	type line struct {
		label string
		item  Item
	}
	var lines []line
	add := func(items []Item, label func(Item) string) {
		for _, it := range items {
			lines = append(lines, line{label(it), it})
		}
	}
	if r.DryRun {
		add(r.Planned, func(it Item) string { return "would " + it.Action })
	} else {
		add(r.Written, func(it Item) string { return pastTense[it.Action] })
		for _, group := range []struct {
			items []Item
			label string
		}{{r.Skipped, "skipped"}, {r.Failed, "failed"}, {r.Unsent, "not sent"}, {r.Declined, "declined"}} {
			add(group.items, func(Item) string { return group.label })
		}
	}
	width := 0
	for _, l := range lines {
		width = max(width, len(l.label))
	}
	var out strings.Builder
	for _, l := range lines {
		fmt.Fprintf(&out, "%-*s %s %s", width, l.label, l.item.Doctype, displayName(l.item))
		if l.item.Error != "" {
			out.WriteString(": " + l.item.Error)
		}
		out.WriteString("\n")
	}
	if _, err := io.WriteString(w, out.String()); err != nil {
		return fmt.Errorf("write the push result: %w", err)
	}
	return nil
}

// displayName is an item's name, or where a row to create without one is.
func displayName(it Item) string {
	if it.Name != "" {
		return it.Name
	}
	return "(new row in " + it.Path + ")"
}

// itemOf is the result item of c.
func itemOf(c Change) Item {
	return Item{Type: string(c.Type), Doctype: c.Doctype, Name: c.Name, Path: c.Path, Action: string(c.Action)}
}

// DryRunResult is what the prepared push would do: every change it would
// send in Planned, and the ones held back in Declined.
func DryRunResult(p *Prepared) *Result {
	r := &Result{
		Site: p.Plan.Config.Site.URL, SiteBranch: p.Plan.Branch.Branch, SiteTip: p.Plan.Branch.Start,
		DryRun: true, Excluded: p.Plan.Excluded,
	}
	for _, c := range p.Changes {
		if c.Declined {
			r.Declined = append(r.Declined, itemOf(c.Change))
			continue
		}
		r.Planned = append(r.Planned, itemOf(c.Change))
	}
	return r
}
