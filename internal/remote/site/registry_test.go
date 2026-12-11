package site

import (
	"slices"
	"testing"
)

// Every row is complete and reachable by its key and its doctype, and its
// list filter holds only values the exportability check understands.
func TestRegistryRows(t *testing.T) {
	types, doctypes := make(map[EntityType]bool), make(map[string]bool)
	for _, def := range Entities() {
		if types[def.Type] || doctypes[def.Doctype] {
			t.Errorf("%s (%s) is declared twice", def.Type, def.Doctype)
		}
		types[def.Type], doctypes[def.Doctype] = true, true
		checkRow(t, def)
	}
	if _, ok := Lookup("unknown"); ok {
		t.Error("Lookup of an undeclared type must fail")
	}
	if _, ok := ByDoctype("ToDo"); ok {
		t.Error("ByDoctype of an undeclared doctype must fail")
	}
}

func checkRow(t *testing.T, def EntityDef) {
	t.Helper()
	if def.Doctype == "" || def.Label == "" || def.Setting == nil {
		t.Errorf("%s lacks a doctype, label or setting", def.Type)
	}
	if def.Shipped && def.Place == nil {
		t.Errorf("%s is shipped with no placement", def.Type)
	}
	if (def.RowsKey == "") != (def.RowTarget == "") {
		t.Errorf("%s: RowsKey %q and RowTarget %q must be set together", def.Type, def.RowsKey, def.RowTarget)
	}
	for field, v := range def.ListFilters {
		switch v.(type) {
		case int, string:
		default:
			t.Errorf("%s filters %s on %T; only int and string values are matched", def.Type, field, v)
		}
	}
	if got, ok := Lookup(def.Type); !ok || got.Doctype != def.Doctype {
		t.Errorf("Lookup(%s) = %q, %v", def.Type, got.Doctype, ok)
	}
	if got, ok := ByDoctype(def.Doctype); !ok || got.Type != def.Type {
		t.Errorf("ByDoctype(%q) = %s, %v", def.Doctype, got.Type, ok)
	}
}

// The shipped types, in the order the fetch runs them.
func TestRegistryShippedOrder(t *testing.T) {
	want := []EntityType{
		EntityDocType, EntityCustomField, EntityPropertySetter, EntityClientScript, EntityServerScript,
		EntityReport, EntityPrintFormat, EntityWorkflow, EntityNotification, EntityLetterHead,
		EntityFlowAgent, EntityFlowTool, EntityFlowTrigger, EntityFlowSkill,
	}
	var got []EntityType
	for _, def := range Entities() {
		if def.Shipped {
			got = append(got, def.Type)
		}
	}
	if len(got) != len(want) || len(Entities()) != 19 {
		t.Fatalf("shipped = %v of %d declared, want %v of 19", got, len(Entities()), want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("shipped = %v, want %v", got, want)
		}
	}
}

// Place files a record under its own module when it has one, else under
// the module of the DocType it belongs to. Workflows have no module field,
// Custom Fields and Property Setters take their target DocType's, and
// Letter Heads are always Custom.
func TestRegistryPlace(t *testing.T) {
	doc := map[string]any{
		"module": "Own", "dt": "Dt", "doc_type": "Doc Type", "ref_doctype": "Ref",
		"document_type": "Document Type", "reference_doctype": "Reference",
	}
	// noModule is doc without a module of its own.
	noModule := map[string]any{}
	for k, v := range doc {
		if k != "module" {
			noModule[k] = v
		}
	}
	cases := []struct {
		et          EntityType
		doc         map[string]any
		module, ref string
	}{
		{EntityDocType, doc, "Own", ""},
		{EntityCustomField, doc, "", "Dt"},
		{EntityPropertySetter, doc, "", "Doc Type"},
		{EntityClientScript, doc, "Own", ""},
		{EntityClientScript, noModule, "", "Dt"},
		{EntityServerScript, doc, "Own", ""},
		{EntityServerScript, map[string]any{"script_type": "DocType Event", "reference_doctype": "Ref"}, "", "Ref"},
		{EntityServerScript, map[string]any{
			"script_type": "DocType Event", "reference_doctype": "Ref", "module": "Own",
		}, "Own", ""},
		{EntityServerScript, map[string]any{"script_type": "API"}, "", ""},
		{EntityReport, doc, "Own", ""},
		{EntityReport, noModule, "", "Ref"},
		{EntityPrintFormat, doc, "Own", ""},
		{EntityPrintFormat, noModule, "", "Doc Type"},
		{EntityWorkflow, doc, "", "Document Type"},
		{EntityNotification, doc, "Own", ""},
		{EntityNotification, noModule, "", "Document Type"},
		{EntityLetterHead, doc, "Custom", ""},
		{EntityFlowAgent, doc, "Flow", ""},
		{EntityFlowTool, doc, "Flow", ""},
		{EntityFlowTrigger, doc, "Flow", ""},
		{EntityFlowSkill, doc, "Flow", ""},
	}
	for _, c := range cases {
		def, _ := Lookup(c.et)
		if module, ref := def.Place(c.doc); module != c.module || ref != c.ref {
			t.Errorf("%s Place(%v) = %q, %q, want %q, %q", c.et, c.doc, module, ref, c.module, c.ref)
		}
		// The fetch lists only PlaceFields: Place must not need more.
		listed := map[string]any{}
		for _, field := range def.PlaceFields {
			if v, ok := c.doc[field]; ok {
				listed[field] = v
			}
		}
		if module, ref := def.Place(listed); module != c.module || ref != c.ref {
			t.Errorf("%s Place reads a field outside PlaceFields %v", c.et, def.PlaceFields)
		}
	}
}

// A push writes Flow Tools and Skills before the Agents that use them and
// Agents before their Triggers (ADR 0013), and DocTypes before every other
// shipped type. Only the Flow types have their links checked.
func TestRegistryPushOrder(t *testing.T) {
	stage := func(et EntityType) int {
		def, ok := Lookup(et)
		if !ok {
			t.Fatalf("%s is not declared", et)
		}
		return def.PushStage
	}
	cases := []struct {
		name        string
		first, then EntityType
		equal       bool
	}{
		{"Tool and Skill share a stage", EntityFlowTool, EntityFlowSkill, true},
		{"Skill before Agent", EntityFlowSkill, EntityFlowAgent, false},
		{"Tool before Agent", EntityFlowTool, EntityFlowAgent, false},
		{"Agent before Trigger", EntityFlowAgent, EntityFlowTrigger, false},
	}
	for _, c := range cases {
		lo, hi := stage(c.first), stage(c.then)
		if c.equal && lo != hi || !c.equal && lo >= hi {
			t.Errorf("%s: %s stage %d, %s stage %d", c.name, c.first, lo, c.then, hi)
		}
	}

	flow := []EntityType{EntityFlowAgent, EntityFlowTool, EntityFlowTrigger, EntityFlowSkill}
	docType := stage(EntityDocType)
	for _, def := range Entities() {
		if def.Shipped && def.Type != EntityDocType && def.PushStage <= docType {
			t.Errorf("%s stage %d is not above DocType's %d", def.Type, def.PushStage, docType)
		}
		if want := slices.Contains(flow, def.Type); def.CheckLinks != want {
			t.Errorf("%s CheckLinks = %v, want %v", def.Type, def.CheckLinks, want)
		}
	}
}
