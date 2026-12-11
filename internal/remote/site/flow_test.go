package site

import (
	"encoding/json"
	"os"
	"slices"
	"testing"

	"github.com/gavindsouza/weg/internal/frappe/compat"
)

// flowFixture is testdata/flow_fields.json: the fields of the four Flow
// doctypes and their child tables at the Frappe tag it names, as Frappe's
// own doctype JSON declares them.
type flowFixture struct {
	Frappe   string `json:"frappe"`
	Doctypes map[string][]struct {
		Fieldname string `json:"fieldname"`
		Fieldtype string `json:"fieldtype"`
	} `json:"doctypes"`
}

func readFlowFixture(t *testing.T) flowFixture {
	t.Helper()
	data, err := os.ReadFile("testdata/flow_fields.json")
	if err != nil {
		t.Fatal(err)
	}
	var fx flowFixture
	if err := json.Unmarshal(data, &fx); err != nil {
		t.Fatal(err)
	}
	if fx.Frappe == "" {
		t.Fatal("testdata/flow_fields.json names no Frappe tag")
	}
	return fx
}

// The Flow rows are the four exported Flow doctypes (ADR 0013): filed
// under the fixed flow/ folder, only the site's own records, child-row
// metadata dropped, present only where the site lists the DocType, from
// the minimum compat records.
func TestRegistryFlowRows(t *testing.T) {
	minimum, err := compat.FeatureMinimum("flow")
	if err != nil {
		t.Fatal(err)
	}
	for _, et := range []EntityType{EntityFlowAgent, EntityFlowTool, EntityFlowTrigger, EntityFlowSkill} {
		def, ok := Lookup(et)
		switch {
		case !ok || !def.Shipped:
			t.Errorf("%s is not a shipped type", et)
		case def.Presence != PresenceDocTypeListed || def.MinFrappe != minimum:
			t.Errorf("%s: presence %v from %q, want the DocType list from %q", et, def.Presence, def.MinFrappe, minimum)
		case !def.DropRowMeta || def.ListFilters["is_system_generated"] != 0:
			t.Errorf("%s exports child-row metadata or app-shipped records", et)
		case docsPath(def) != "`flow/"+string(et)+"/<name>.json`":
			t.Errorf("%s is filed at %s", et, docsPath(def))
		}
	}
}

// Every code and dropped field a Flow row names is a field of its doctype
// in the fixture, a code field typed as text Frappe stores raw or as Long
// Text. A field Frappe renames or retypes fails here; one it adds fails the
// real-Frappe run, which compares live meta with the fixture.
func TestFlowFieldFixture(t *testing.T) {
	fx := readFlowFixture(t)
	for _, def := range Entities() {
		if def.Presence != PresenceDocTypeListed {
			continue
		}
		fields, ok := fx.Doctypes[def.Doctype]
		if !ok {
			t.Errorf("the fixture (Frappe %s) has no %s", fx.Frappe, def.Doctype)
			continue
		}
		types := make(map[string]string, len(fields))
		for _, f := range fields {
			types[f.Fieldname] = f.Fieldtype
		}
		for _, cf := range def.CodeFields {
			if got := types[cf.Field]; got != "Code" && got != "Long Text" {
				t.Errorf("%s code field %s is %q in Frappe %s, want Code or Long Text", def.Doctype, cf.Field, got, fx.Frappe)
			}
		}
		for _, f := range def.DropFields {
			if got := types[f]; !slices.Contains([]string{"Check", "Data", "Datetime"}, got) {
				t.Errorf("%s dropped field %s is %q in Frappe %s", def.Doctype, f, got, fx.Frappe)
			}
		}
	}
}
