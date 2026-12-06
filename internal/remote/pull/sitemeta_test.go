/*
Copyright © 2025 Gavin <me@gavv.in>

The field meta the fake site serves through Frappe's form loader, so a
replay can tell how each Version value was formatted.
*/
package pull

import (
	"net/http"
	"strings"
)

// siteMeta is the meta the fake site serves when a scenario sets none: the
// fields of the doctypes the scenarios replay, typed as Frappe v16.62.2
// declares them, as "<fieldname>:<fieldtype>[:<options>]". The doctypes
// with no fields are Link targets, which show no title in a link.
var siteMeta = map[string][]string{
	"Server Script": {
		"script_type:Select", "script:Code", "reference_doctype:Link:DocType", "doctype_event:Select",
		"api_method:Data", "allow_guest:Check", "disabled:Check", "event_frequency:Select",
		"module:Link:Module Def", "enable_rate_limit:Check", "rate_limit_count:Int", "rate_limit_seconds:Int",
		"cron_format:Data",
	},
	"Client Script": {"dt:Link:DocType", "script:Code", "enabled:Check", "view:Select", "module:Link:Module Def"},
	"Custom Field": {
		"dt:Link:DocType", "label:Data", "fieldname:Data", "insert_after:Select", "fieldtype:Select",
		"options:Small Text", "default:Text", "depends_on:Code", "description:Text", "permlevel:Int",
		"reqd:Check", "hidden:Check", "module:Link:Module Def", "link_filters:JSON",
	},
	"Property Setter": {
		"doctype_or_field:Select", "value:Small Text", "doc_type:Link:DocType", "field_name:Data", "property:Data",
		"property_type:Data", "default_value:Data", "row_name:Data", "module:Link:Module Def",
		"is_system_generated:Check",
	},
	"Workflow": {
		"workflow_name:Data", "document_type:Link:DocType", "is_active:Check", "override_status:Check",
		"send_email_alert:Check", "enable_action_confirmation:Check", "states:Table:Workflow Document State",
		"transitions:Table:Workflow Transition", "workflow_state_field:Data", "workflow_data:JSON",
	},
	"Workflow Document State": {
		"state:Link:Workflow State", "doc_status:Select", "update_field:Select", "update_value:Data",
		"allow_edit:Link:Role", "message:Text", "next_action_email_template:Link:Email Template",
		"is_optional_state:Check", "workflow_builder_id:Data", "avoid_status_override:Check", "send_email:Check",
		"evaluate_as_expression:Check",
	},
	"Workflow Transition": {
		"state:Link:Workflow State", "action:Link:Workflow Action Master",
		"next_state:Link:Workflow State", "allowed:Link:Role", "condition:Code",
	},
	"Report": {
		"report_name:Data", "ref_doctype:Link:DocType", "reference_report:Data", "is_standard:Select",
		"module:Link:Module Def", "add_total_row:Check", "report_type:Select", "disabled:Check",
		"letter_head:Link:Letter Head", "query:Code", "javascript:Code", "json:Code", "roles:Table:Has Role",
		"prepared_report:Check", "report_script:Code", "filters:Table:Report Filter",
		"columns:Table:Report Column", "timeout:Int",
	},
	"Report Column": {"fieldname:Data", "label:Data", "fieldtype:Select", "options:Data", "width:Int"},
	"Report Filter": {"label:Data", "fieldname:Data", "fieldtype:Select", "mandatory:Check", "options:Small Text"},
	"Has Role":      {"role:Link:Role"},
	"Print Format": {
		"doc_type:Link:DocType", "module:Link:Module Def", "disabled:Check", "standard:Select",
		"custom_format:Check", "print_format_type:Select", "html:Code", "css:Code", "format_data:Code",
	},
	"Letter Head": {
		"letter_head_name:Data", "source:Select", "disabled:Check", "is_default:Check", "content:HTML Editor",
		"footer:HTML Editor", "header_script:Code", "footer_script:Code",
	},
	"DocType": nil, "Module Def": nil, "Role": nil, "Workflow State": nil, "Workflow Action Master": nil,
	"Email Template": nil,
}

// fieldsOf returns the fields the site's meta of doctype declares.
func (s *fakeHistorySite) fieldsOf(doctype string) ([]string, bool) {
	if fields, ok := s.meta[doctype]; ok {
		return fields, true
	}
	fields, ok := siteMeta[doctype]
	return fields, ok
}

// metaDoc is one doctype's meta as getdoctype's docs list carries it.
func metaDoc(doctype string, fields []string) map[string]any {
	list := make([]any, 0, len(fields))
	for _, f := range fields {
		parts := strings.SplitN(f, ":", 3)
		df := map[string]any{"fieldname": parts[0], "fieldtype": parts[1]}
		if len(parts) == 3 {
			df["options"] = parts[2]
		}
		list = append(list, df)
	}
	return map[string]any{"doctype": "DocType", "name": doctype, "fields": list, "show_title_field_in_link": 0}
}

// serveMeta answers frappe.desk.form.load.getdoctype as Frappe does: the
// doctype's meta and its child tables' in docs, or a 404 for a doctype the
// site does not have. metaStatus, when set for the doctype, answers instead.
// The site's own meta, when set, is read before siteMeta.
func (s *fakeHistorySite) serveMeta(w http.ResponseWriter, doctype string) {
	s.metaCalls.Add(1)
	if s.failWith(w, s.metaStatus[doctype]) {
		return
	}
	fields, ok := s.fieldsOf(doctype)
	if !ok {
		w.WriteHeader(http.StatusNotFound)
		s.reply(w, map[string]any{"exc_type": "DoesNotExistError"})
		return
	}
	docs := []any{metaDoc(doctype, fields)}
	for _, f := range fields {
		if parts := strings.SplitN(f, ":", 3); len(parts) == 3 && (parts[1] == "Table" || parts[1] == "Table MultiSelect") {
			child, _ := s.fieldsOf(parts[2])
			docs = append(docs, metaDoc(parts[2], child))
		}
	}
	s.reply(w, map[string]any{"docs": docs, "user_settings": "{}"})
}
