package site

import (
	"fmt"
	"os"
	"strings"
	"testing"
)

// docsPage is the user-facing page whose table lists the registry.
const docsPage = "../../../docs/remote.md"

// TestRegistryMatchesDocs checks that the table in docs/remote.md has one
// row per registry entry, in registry order, saying what the entry says.
func TestRegistryMatchesDocs(t *testing.T) {
	rows := docsTable(t)
	documented := make(map[string]bool, len(rows))
	for _, row := range rows {
		documented[row[0]] = true
	}
	declared := make(map[string]bool)
	for i, def := range Entities() {
		want := docsRow(def)
		declared[want[0]] = true
		switch {
		case !documented[want[0]]:
			t.Errorf("%s is declared but %s has no row for it; add:\n| %s |", def.Type, docsPage, strings.Join(want, " | "))
		case i >= len(rows) || rows[i][0] != want[0]:
			t.Errorf("%s has %s out of registry order (row %d)", docsPage, want[0], i+1)
		case strings.Join(rows[i], "|") != strings.Join(want, "|"):
			t.Errorf("%s row for %s:\n| %s |\nwant:\n| %s |",
				docsPage, def.Type, strings.Join(rows[i], " | "), strings.Join(want, " | "))
		}
	}
	for _, row := range rows {
		if !declared[row[0]] {
			t.Errorf("%s lists %s, which the registry does not declare", docsPage, row[0])
		}
	}
}

// docsTable returns the cells of each body row of the table between the
// registry markers.
func docsTable(t *testing.T) [][]string {
	t.Helper()
	data, err := os.ReadFile(docsPage)
	if err != nil {
		t.Fatal(err)
	}
	_, rest, ok := strings.Cut(string(data), "<!-- registry:begin -->")
	table, _, closed := strings.Cut(rest, "<!-- registry:end -->")
	if !ok || !closed {
		t.Fatalf("%s has no registry:begin / registry:end markers", docsPage)
	}
	var rows [][]string
	for i, line := range strings.Split(strings.TrimSpace(table), "\n") {
		if i < 2 { // header and separator
			continue
		}
		cells := strings.Split(strings.Trim(strings.TrimSpace(line), "|"), "|")
		for j := range cells {
			cells[j] = strings.TrimSpace(cells[j])
		}
		if len(cells) != 6 {
			t.Fatalf("%s: row %q has %d cells, want 6", docsPage, line, len(cells))
		}
		rows = append(rows, cells)
	}
	return rows
}

// docsRow renders def as its docs table row: Type, Doctype, Path, Sibling
// files, Minimum Frappe, Exported.
func docsRow(def EntityDef) []string {
	path, siblings, minFrappe, exported := "-", "-", "-", "no"
	if def.Place != nil {
		path = docsPath(def)
	}
	if len(def.CodeFields) > 0 {
		files := make([]string, len(def.CodeFields))
		for i, cf := range def.CodeFields {
			files[i] = fmt.Sprintf("`<name>%s` (%s)", cf.Suffix, cf.Field)
		}
		siblings = strings.Join(files, ", ")
	}
	if def.MinFrappe != "" {
		minFrappe = def.MinFrappe
	}
	if def.Shipped {
		exported = "yes"
	}
	return []string{"`" + string(def.Type) + "`", def.Doctype, path, siblings, minFrappe, exported}
}

// docsPath is the path rule of def: a fixed module when its placement
// gives one without reading the document, else <module>.
func docsPath(def EntityDef) string {
	module := "<module>"
	if m, ref := def.Place(map[string]any{}); m != "" && ref == "" {
		module = strings.ToLower(strings.ReplaceAll(m, " ", "_"))
	}
	switch {
	case def.RowsKey != "":
		return fmt.Sprintf("`%s/%s/<doctype>.json`", module, def.Type)
	case def.FolderPerDoc:
		return fmt.Sprintf("`%s/%s/<name>/<name>.json`", module, def.Type)
	}
	return fmt.Sprintf("`%s/%s/<name>.json`", module, def.Type)
}
