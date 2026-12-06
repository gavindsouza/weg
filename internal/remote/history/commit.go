/*
Copyright © 2025 Gavin <me@gavv.in>

Commit generation from entity version history.
*/

package history

import (
	"encoding/json"
	"fmt"
	"reflect"
	"strings"

	"github.com/gavindsouza/weg/internal/remote/site"
)

// versionChange represents a single field change with old and new values
type versionChange struct {
	field    string
	oldValue any
	newValue any
}

// removeRowFromTable removes the row of a child table that is
// rowToRemove: the row of the same name, or, in a table read from a file
// that holds no row names, the first row with the same fields (sameRow). A
// row to remove without a name removes nothing.
func removeRowFromTable(table []any, rowToRemove map[string]any) []any {
	if getString(rowToRemove, "name") == "" {
		return table
	}
	newTable := make([]any, 0, len(table))
	matched := false
	for _, row := range table {
		if rowMap, ok := row.(map[string]any); ok && sameRow(rowMap, rowToRemove) && !matched {
			// A row of the same name is unique; a nameless one stands for
			// one row only.
			matched = getString(rowMap, "name") == ""
			continue
		}
		newTable = append(newTable, row)
	}
	return newTable
}

// rowMatchSkip are the fields sameRow leaves out when it matches a row by
// its fields: what Frappe sets on every row, and the idx a save renumbers.
var rowMatchSkip = map[string]bool{
	"name": true, "parent": true, "parenttype": true, "parentfield": true, "owner": true, "creation": true,
	"modified": true, "modified_by": true, "docstatus": true, "doctype": true, "idx": true,
}

// sameRow reports whether row, a row of a table, is the row want a Version
// records: by name, or, when row has none (an export with DropRowMeta keeps
// no row names), by every other field but rowMatchSkip.
func sameRow(row, want map[string]any) bool {
	if name := getString(row, "name"); name != "" {
		return name == getString(want, "name")
	}
	for _, r := range []map[string]any{row, want} {
		for field := range r {
			if !rowMatchSkip[field] && !reflect.DeepEqual(row[field], want[field]) {
				return false
			}
		}
	}
	return true
}

// deepCopyMap creates a deep copy of a map
func deepCopyMap(m map[string]any) map[string]any {
	// Use JSON marshal/unmarshal for deep copy
	data, err := json.Marshal(m)
	if err != nil {
		return m
	}
	var result map[string]any
	if err := json.Unmarshal(data, &result); err != nil {
		return m
	}
	return result
}

// parseVersionData extracts meaningful change info from version data JSON
func parseVersionData(data string) (action string, changes []versionChange, addedRows, removedRows int) {
	if data == "" {
		return "create", nil, 0, 0
	}

	var versionData map[string]any
	if err := json.Unmarshal([]byte(data), &versionData); err != nil {
		return "update", nil, 0, 0
	}

	changes = fieldChanges(versionData["changed"])
	addedRows = listLen(versionData["added"])     // child table row additions
	removedRows = listLen(versionData["removed"]) // child table row removals

	// A diff that only adds rows is still an update of the document: an
	// insert has no diff at all (ADR 0012, decision 3), and the replay
	// marks it with the entry's action.
	return "update", changes, addedRows, removedRows
}

// fieldChanges extracts the changed fields with their values from a
// Version's "changed" list ([[field, old, new], ...]).
func fieldChanges(changed any) []versionChange {
	list, _ := changed.([]any)
	var changes []versionChange
	for _, c := range list {
		if vc, ok := fieldChange(c); ok {
			changes = append(changes, vc)
		}
	}
	return changes
}

// fieldChange unpacks one [field, old, new] entry; old and new may be
// missing.
func fieldChange(c any) (versionChange, bool) {
	arr, ok := c.([]any)
	if !ok || len(arr) < 1 {
		return versionChange{}, false
	}
	fieldName, ok := arr[0].(string)
	if !ok {
		return versionChange{}, false
	}
	vc := versionChange{field: fieldName}
	if len(arr) >= 2 {
		vc.oldValue = arr[1]
	}
	if len(arr) >= 3 {
		vc.newValue = arr[2]
	}
	return vc, true
}

// listLen is the length of a JSON list value, 0 for anything else.
func listLen(v any) int {
	list, _ := v.([]any)
	return len(list)
}

// describeChanges generates a human-readable description of changes
func describeChanges(changes []versionChange, addedRows, removedRows int, entityType site.EntityType) string {
	var descriptions []string

	// Process field changes with smart descriptions
	for _, c := range changes {
		desc := describeFieldChange(c, entityType)
		if desc != "" {
			descriptions = append(descriptions, desc)
		}
	}

	// Describe row changes based on entity type
	if addedRows > 0 {
		rowType := describeRowType(entityType, addedRows)
		descriptions = append(descriptions, fmt.Sprintf("add %d %s", addedRows, rowType))
	}
	if removedRows > 0 {
		rowType := describeRowType(entityType, removedRows)
		descriptions = append(descriptions, fmt.Sprintf("remove %d %s", removedRows, rowType))
	}

	// Deduplicate and limit
	seen := make(map[string]bool)
	var unique []string
	for _, d := range descriptions {
		if !seen[d] {
			seen[d] = true
			unique = append(unique, d)
		}
	}

	if len(unique) > 3 {
		return fmt.Sprintf("%s and %d more changes", strings.Join(unique[:2], ", "), len(unique)-2)
	}
	return strings.Join(unique, ", ")
}

// describeFieldChange generates a description for a single field change
func describeFieldChange(c versionChange, entityType site.EntityType) string {
	field := c.field

	// Handle enabled/disabled toggles
	if field == "enabled" || field == "disabled" {
		if isTruthy(c.newValue) {
			return "enable"
		}
		return "disable"
	}

	// Handle script-related fields
	switch field {
	case "script":
		return "update script"
	case "report_script":
		return "update query"
	case "javascript":
		if entityType == site.EntityReport {
			return "update client script"
		}
		return "update javascript"
	case "query":
		return "update query"
	case "html":
		return "update template"
	case "css":
		return "update styles"
	case "json":
		return "update config"
	}

	// Handle common metadata fields (skip or simplify)
	switch field {
	case "modified", "modified_by", "idx", "docstatus":
		return "" // Skip these noise fields
	case "owner", "creation":
		return "" // Skip
	}

	// Clean up field name for display
	cleanField := strings.ReplaceAll(field, "_", " ")
	return fmt.Sprintf("update %s", cleanField)
}

// describeRowType returns a human-readable name for child table rows: the
// registry's row noun for the entity type, or "row".
func describeRowType(entityType site.EntityType, count int) string {
	noun := "row"
	if def, _ := site.Lookup(entityType); def.RowNoun != "" {
		noun = def.RowNoun
	}
	return pluralize(noun, count)
}

// isTruthy checks if a value represents a truthy state
func isTruthy(v any) bool {
	if v == nil {
		return false
	}
	switch val := v.(type) {
	case bool:
		return val
	case float64:
		return val != 0
	case int:
		return val != 0
	case string:
		return val == "1" || val == "true" || val == "True"
	}
	return false
}

// generateCommitMessage creates a conventional commit message for a history
// entry, with the trailers its Version's context keys give.
func generateCommitMessage(entry HistoryEntry) string {
	return commitSubject(entry) + versionTrailers(entry.VersionData)
}

// commitSubject is the conventional commit subject of a history entry.
func commitSubject(entry HistoryEntry) string {
	action, changes, addedRows, removedRows := parseVersionData(entry.VersionData)

	// Override action if entry has one
	if entry.Action != "" {
		action = entry.Action
	}

	// Get smart scope and description based on entity type and metadata
	scope, description, prefix := buildSmartCommitParts(entry, changes, addedRows, removedRows)

	// Build conventional commit message
	switch action {
	case "create":
		return fmt.Sprintf("feat(%s): add %s", scope, entry.DocName)
	case "delete":
		return fmt.Sprintf("chore(%s): remove %s", scope, entry.DocName)
	default:
		if description != "" {
			return fmt.Sprintf("%s(%s): %s", prefix, scope, description)
		}
		return fmt.Sprintf("%s(%s): update %s", prefix, scope, entry.DocName)
	}
}

// versionTrailers returns the trailers, after a blank line, that a
// Version's context keys give its commit: "Agent: <name> via <via>" from
// data.agent and "Impersonated-By: <user>" from data.impersonated_by, or ""
// when it has neither.
//
// Both are provisional (ADR 0012, decision 5): only Frappe develop records
// these keys, and their shape may change before a v17 release ships them.
func versionTrailers(data string) string {
	var v map[string]any
	if data == "" || json.Unmarshal([]byte(data), &v) != nil {
		return ""
	}
	var lines []string
	if agent, ok := v["agent"].(map[string]any); ok {
		if name := trailerValue(agent["name"]); name != "" {
			line := "Agent: " + name
			if via := trailerValue(agent["via"]); via != "" {
				line += " via " + via
			}
			lines = append(lines, line)
		}
	}
	if user := trailerValue(v["impersonated_by"]); user != "" {
		lines = append(lines, "Impersonated-By: "+user)
	}
	if len(lines) == 0 {
		return ""
	}
	return "\n\n" + strings.Join(lines, "\n")
}

// trailerValue is a string value on one line, its whitespace runs
// collapsed, or "" for anything else.
func trailerValue(v any) string {
	s, _ := v.(string)
	return strings.Join(strings.Fields(s), " ")
}

// buildSmartCommitParts extracts scope, description, and prefix from entity metadata
func buildSmartCommitParts(
	entry HistoryEntry, changes []versionChange, addedRows, removedRows int,
) (scope, description, prefix string) {
	data := entry.EntityData

	def, _ := site.Lookup(entry.EntityType)
	switch def.Style {
	case site.StyleServerScript:
		return buildServerScriptCommit(entry, data, changes, addedRows, removedRows)
	case site.StyleClientScript:
		return buildClientScriptCommit(entry, data, changes)
	case site.StyleReport:
		return buildReportCommit(entry, changes, addedRows, removedRows)
	case site.StyleDocType:
		return buildDocTypeCommit(entry, changes, addedRows, removedRows)
	case site.StyleWorkflow:
		return buildWorkflowCommit(entry, data, changes, addedRows, removedRows)
	case site.StyleCustomField:
		return buildCustomFieldCommit(entry, data, changes, addedRows, removedRows)
	case site.StylePropertySetter:
		return buildPropertySetterCommit(entry, data)
	case site.StyleNotification:
		return buildNotificationCommit(entry, data)
	case site.StyleGeneric:
		return buildGenericCommit(entry, changes, addedRows, removedRows)
	}
	return buildGenericCommit(entry, changes, addedRows, removedRows)
}

// buildWorkflowCommit creates commit parts for workflows: the scope is the
// target doctype.
func buildWorkflowCommit(
	entry HistoryEntry, data map[string]any, changes []versionChange, addedRows, removedRows int,
) (scope, description, prefix string) {
	scope = getString(data, "document_type")
	if scope == "" {
		scope = entry.DocName
	}
	description = describeChanges(changes, addedRows, removedRows, entry.EntityType)
	if description == "" {
		description = "update workflow"
	}
	return scope, description, "chore"
}

// buildCustomFieldCommit creates commit parts for custom fields: the scope
// is the target doctype.
func buildCustomFieldCommit(
	entry HistoryEntry, data map[string]any, changes []versionChange, addedRows, removedRows int,
) (scope, description, prefix string) {
	if dt := getString(data, "dt"); dt != "" {
		return dt, fmt.Sprintf("update custom field %s", entry.DocName), "chore"
	}
	description = describeChanges(changes, addedRows, removedRows, entry.EntityType)
	if description == "" {
		description = fmt.Sprintf("update %s", entry.DocName)
	}
	return "custom-field", description, "chore"
}

// buildPropertySetterCommit creates commit parts for property setters: the
// scope is the target doctype.
func buildPropertySetterCommit(entry HistoryEntry, data map[string]any) (scope, description, prefix string) {
	docType := getString(data, "doc_type")
	if docType == "" {
		return "property-setter", fmt.Sprintf("update %s", entry.DocName), "chore"
	}
	fieldName := getString(data, "field_name")
	property := getString(data, "property")
	if fieldName != "" && property != "" {
		return docType, fmt.Sprintf("set %s.%s property", fieldName, property), "chore"
	}
	return docType, "update property setter", "chore"
}

// buildNotificationCommit creates commit parts for notifications: the scope
// is the target doctype.
func buildNotificationCommit(entry HistoryEntry, data map[string]any) (scope, description, prefix string) {
	if docType := getString(data, "document_type"); docType != "" {
		return docType, fmt.Sprintf("update %s notification", entry.DocName), "chore"
	}
	return "notification", fmt.Sprintf("update %s", entry.DocName), "chore"
}

// buildGenericCommit creates commit parts for the entity types without
// their own message: the scope is the entity type.
func buildGenericCommit(
	entry HistoryEntry, changes []versionChange, addedRows, removedRows int,
) (scope, description, prefix string) {
	scope = strings.ReplaceAll(strings.ToLower(string(entry.EntityType)), "_", "-")
	description = describeChanges(changes, addedRows, removedRows, entry.EntityType)
	if description == "" {
		description = fmt.Sprintf("update %s", entry.DocName)
	}
	return scope, description, "chore"
}

// buildServerScriptCommit creates commit parts for server scripts. Script
// changes are typically fixes or improvements.
func buildServerScriptCommit(
	entry HistoryEntry, data map[string]any, changes []versionChange, addedRows, removedRows int,
) (scope, description, prefix string) {
	if data == nil {
		return "server-script", fmt.Sprintf("update %s", entry.DocName), "fix"
	}
	scriptChanged := hasFieldChange(changes, "script")

	switch getString(data, "script_type") {
	case "DocType Event":
		return buildDocTypeEventCommit(entry, data, changes, addedRows, removedRows, scriptChanged)
	case "Scheduler Event":
		return buildSchedulerEventCommit(entry, data, scriptChanged)
	case "Permission Query":
		scope = getString(data, "reference_doctype")
		if scope == "" {
			scope = "permission"
		}
		return scope, "update permission query", "fix"
	case "API":
		if apiMethod := getString(data, "api_method"); apiMethod != "" {
			return "api", fmt.Sprintf("update %s endpoint", apiMethod), "fix"
		}
		return "api", fmt.Sprintf("update %s", entry.DocName), "fix"
	default:
		return "server-script", fmt.Sprintf("update %s", entry.DocName), "fix"
	}
}

// buildDocTypeEventCommit creates commit parts for a DocType Event server
// script: the scope is its doctype, the description names the hook.
func buildDocTypeEventCommit(
	entry HistoryEntry, data map[string]any, changes []versionChange, addedRows, removedRows int,
	scriptChanged bool,
) (scope, description, prefix string) {
	scope = getString(data, "reference_doctype")
	if scope == "" {
		scope = entry.DocName
	}
	eventName := formatEventName(getString(data, "doctype_event"))
	if !scriptChanged {
		if desc := describeChanges(changes, addedRows, removedRows, entry.EntityType); desc != "" {
			return scope, fmt.Sprintf("update %s hook (%s)", eventName, desc), "fix"
		}
	}
	return scope, fmt.Sprintf("update %s hook", eventName), "fix"
}

// buildSchedulerEventCommit creates commit parts for a Scheduler Event
// server script: a change of anything but the script is a config chore.
func buildSchedulerEventCommit(
	entry HistoryEntry, data map[string]any, scriptChanged bool,
) (scope, description, prefix string) {
	freq := formatFrequency(getString(data, "event_frequency"))
	if scriptChanged {
		return "scheduler", fmt.Sprintf("update %s job: %s", freq, entry.DocName), "fix"
	}
	return "scheduler", fmt.Sprintf("update %s job config: %s", freq, entry.DocName), "chore"
}

// hasFieldChange reports whether changes include field.
func hasFieldChange(changes []versionChange, field string) bool {
	for _, c := range changes {
		if c.field == field {
			return true
		}
	}
	return false
}

// buildClientScriptCommit creates commit parts for client scripts
func buildClientScriptCommit(
	entry HistoryEntry, data map[string]any, changes []versionChange,
) (scope, description, prefix string) {
	prefix = "fix" // script changes are typically fixes/improvements

	if data == nil {
		return "client-script", fmt.Sprintf("update %s", entry.DocName), prefix
	}

	// Get target doctype
	dt := getString(data, "dt")
	if dt != "" {
		scope = dt
	} else {
		scope = entry.DocName
	}

	// Check what changed
	scriptChanged := false
	enabledChanged := false
	var enabledValue any

	for _, c := range changes {
		switch c.field {
		case "script":
			scriptChanged = true
		case "enabled":
			enabledChanged = true
			enabledValue = c.newValue
		}
	}

	switch {
	case scriptChanged:
		description = "update client script"
	case enabledChanged:
		prefix = "chore"
		description = "disable client script"
		if isTruthy(enabledValue) {
			description = "enable client script"
		}
	default:
		description = "update client script config"
		prefix = "chore"
	}

	return scope, description, prefix
}

// buildReportCommit creates commit parts for reports
func buildReportCommit(
	entry HistoryEntry, changes []versionChange, addedRows, removedRows int,
) (scope, description, prefix string) {
	scope = "report"
	prefix = "fix"

	// Check what changed
	queryChanged := false
	jsChanged := false

	for _, c := range changes {
		switch c.field {
		case "report_script", "query":
			queryChanged = true
		case "javascript":
			jsChanged = true
		}
	}

	var parts []string
	if queryChanged {
		parts = append(parts, "update query")
	}
	if jsChanged {
		parts = append(parts, "update UI")
	}
	if addedRows > 0 {
		parts = append(parts, fmt.Sprintf("add %d %s", addedRows, pluralize("column", addedRows)))
	}
	if removedRows > 0 {
		parts = append(parts, fmt.Sprintf("remove %d %s", removedRows, pluralize("column", removedRows)))
	}

	if len(parts) > 0 {
		description = fmt.Sprintf("%s in %s", strings.Join(parts, ", "), entry.DocName)
	} else {
		description = fmt.Sprintf("update %s", entry.DocName)
		prefix = "chore"
	}

	return scope, description, prefix
}

// buildDocTypeCommit creates commit parts for doctypes
func buildDocTypeCommit(
	entry HistoryEntry, changes []versionChange, addedRows, removedRows int,
) (scope, description, prefix string) {
	scope = entry.DocName
	prefix = "chore"

	var parts []string

	for _, c := range changes {
		switch c.field {
		case "is_submittable", "is_tree", "track_changes", "track_views":
			parts = append(parts, fmt.Sprintf("set %s", strings.ReplaceAll(c.field, "_", " ")))
		case "title_field", "naming_rule", "autoname", "quick_entry":
			parts = append(parts, fmt.Sprintf("update %s", strings.ReplaceAll(c.field, "_", " ")))
		}
	}

	if addedRows > 0 {
		parts = append(parts, fmt.Sprintf("add %d %s", addedRows, pluralize("field", addedRows)))
	}
	if removedRows > 0 {
		parts = append(parts, fmt.Sprintf("remove %d %s", removedRows, pluralize("field", removedRows)))
	}

	if len(parts) > 0 {
		description = strings.Join(parts, ", ")
	} else if len(changes) > 0 {
		// Generic change description
		description = "update config"
	} else {
		description = "update schema"
	}

	return scope, description, prefix
}

// formatEventName converts doctype_event to readable format
func formatEventName(event string) string {
	switch event {
	case "before_insert":
		return "before_insert"
	case "after_insert":
		return "after_insert"
	case "before_save":
		return "before_save"
	case "after_save":
		return "after_save"
	case "before_submit":
		return "before_submit"
	case "after_submit":
		return "on_submit"
	case "before_cancel":
		return "before_cancel"
	case "after_cancel":
		return "on_cancel"
	case "on_update":
		return "on_update"
	case "on_trash":
		return "on_trash"
	case "before_validate":
		return "validate"
	default:
		if event == "" {
			return "document"
		}
		return event
	}
}

// formatFrequency converts event_frequency to readable format
func formatFrequency(freq string) string {
	switch freq {
	case "All":
		return "minutely"
	case "Hourly":
		return "hourly"
	case "Daily":
		return "daily"
	case "Weekly":
		return "weekly"
	case "Monthly":
		return "monthly"
	case "Yearly":
		return "yearly"
	case "Cron":
		return "cron"
	default:
		if freq == "" {
			return "scheduled"
		}
		return strings.ToLower(freq)
	}
}

// pluralize returns singular or plural form based on count
func pluralize(word string, count int) string {
	if count == 1 {
		return word
	}
	return word + "s"
}

// formatAuthor formats an author email with full name for git commits
func formatAuthor(email string, users map[string]site.UserInfo) string {
	if email == "" {
		return "Weg <noreply@weg.io>"
	}

	// Look up user info
	if user, exists := users[email]; exists && user.FullName != "" {
		return fmt.Sprintf("%s <%s>", user.FullName, email)
	}

	// Fallback: derive name from email
	name := site.DeriveNameFromEmail(email)
	return fmt.Sprintf("%s <%s>", name, email)
}
