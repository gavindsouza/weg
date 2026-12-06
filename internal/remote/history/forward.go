/*
Copyright © 2025 Gavin <me@gavv.in>

Forward reconstruction of entity state from Frappe Version diffs.

The streaming history builder applies versions chronologically (oldest first),
maintaining live state per entity. Unlike backward-from-current reconstruction,
it needs no current state — so it can rebuild deleted entities whose current
doc no longer exists.

A Version's data is the diff Frappe's get_diff produced:

	{"changed":     [[field, old, new], ...],
	 "added":       [[table, {row}], ...],
	 "removed":     [[table, {row}], ...],
	 "row_changed": [[table, idx, row_name, [[field, old, new], ...]], ...]}

An insert Version (only written for data imports and similar) carries no diff
keys at all, just creation metadata.

Besides the diff, data may carry context keys about the save itself (who
saved it through which agent, an import it came from); they are never
document fields.
*/

package history

import "strconv"

// applyVersionForward applies a Version's diff to state, returning the state
// AFTER this version (the inverse direction to backward-from-current
// reconstruction). state is mutated in place and also returned for chaining.
// A nil state starts a fresh entity (creation).
func applyVersionForward(state map[string]any, versionData map[string]any) map[string]any {
	if state == nil {
		state = map[string]any{}
	}

	// Field changes: set field to its new value (arr = [field, old, new]).
	setFields(state, versionData["changed"], 2)

	// Child table additions: add the row.
	addRows(state, versionData["added"])

	// Child table removals: drop the row by name.
	dropRows(state, versionData["removed"])

	// Child row edits: set each changed field on the named row.
	applyRowChanges(state, versionData["row_changed"], 2)

	renumberRows(state, versionData["added"], versionData["removed"])
	return state
}

// revertVersion undoes a Version's diff on state, returning the state BEFORE
// this version. It is the inverse of applyVersionForward and lets the history
// builder derive a document's state at the start of a pull window from its
// current state when no committed copy exists. state is mutated in place.
func revertVersion(state map[string]any, versionData map[string]any) map[string]any {
	if state == nil {
		state = map[string]any{}
	}

	applyRowChanges(state, versionData["row_changed"], 1)

	// A row this version added did not exist before it.
	dropRows(state, versionData["added"])

	// A row this version removed existed before it.
	addRows(state, versionData["removed"])

	setFields(state, versionData["changed"], 1)
	renumberRows(state, versionData["added"], versionData["removed"])
	return state
}

// addRows adds each row of an added/removed list ([[table, {row}], ...]) to
// its child table in state.
func addRows(state map[string]any, entries any) {
	list, _ := entries.([]any)
	for _, item := range list {
		table, row, ok := childRow(item)
		if !ok {
			continue
		}
		state[table] = appendRow(state[table], row)
	}
}

// dropRows removes each row of an added/removed list ([[table, {row}], ...])
// by name from its child table in state, when state holds that table.
func dropRows(state map[string]any, entries any) {
	list, _ := entries.([]any)
	for _, item := range list {
		table, row, ok := childRow(item)
		if !ok {
			continue
		}
		if existing, ok := state[table].([]any); ok {
			state[table] = removeRowFromTable(existing, row)
		}
	}
}

// renumberRows numbers the rows of every child table an added/removed list
// touched 1, 2, 3... in their order, as Frappe numbers them on save: a
// Version records the rows it adds or removes, never the idx it shifts in
// the rows around them. Rows without an idx stay without one.
func renumberRows(state map[string]any, lists ...any) {
	for _, entries := range lists {
		list, _ := entries.([]any)
		for _, item := range list {
			if table, _, ok := childRow(item); ok {
				renumberTable(state[table])
			}
		}
	}
}

// renumberTable sets the idx of each row of a child table that has one to
// its position, from 1.
func renumberTable(table any) {
	rows, _ := table.([]any)
	for i, r := range rows {
		row, _ := r.(map[string]any)
		if _, has := row["idx"]; has {
			row["idx"] = float64(i + 1)
		}
	}
}

// contextKeys are the keys a Version's data carries about the save rather
// than the document: the agent and impersonation Frappe develop records,
// the audit user, and the data import a document came from. They are
// never applied as fields, whatever list names them.
var contextKeys = map[string]bool{
	"agent": true, "impersonated_by": true, "audit_user": true, "data_import": true, "updater_reference": true,
}

// isInsertVersion reports whether a Version records a document's creation
// rather than a change: Frappe's insert Versions carry no diff at all.
func isInsertVersion(versionData map[string]any) bool {
	for _, key := range []string{"changed", "added", "removed", "row_changed"} {
		if list, ok := versionData[key].([]any); ok && len(list) > 0 {
			return false
		}
	}
	return true
}

// setFields applies [[field, old, new], ...] entries to state, taking the
// value at position pick (1 = old, 2 = new).
func setFields(state map[string]any, changes any, pick int) {
	list, ok := changes.([]any)
	if !ok {
		return
	}
	for _, c := range list {
		arr, ok := c.([]any)
		if !ok || len(arr) < 3 {
			continue
		}
		field, ok := arr[0].(string)
		if !ok || contextKeys[field] {
			continue
		}
		state[field] = matchKind(state[field], arr[pick])
	}
}

// applyRowChanges applies row_changed entries ([table, idx, row_name,
// [[field, old, new], ...]]) to the named rows of state, taking the value at
// position pick. Rows not present in state are left alone.
func applyRowChanges(state map[string]any, rowChanges any, pick int) {
	list, _ := rowChanges.([]any)
	for _, item := range list {
		table, rowName, fields, ok := rowChange(item)
		if !ok {
			continue
		}
		rows, _ := state[table].([]any)
		for _, r := range rows {
			if row, ok := r.(map[string]any); ok && getString(row, "name") == rowName {
				setFields(row, fields, pick)
			}
		}
	}
}

// rowChange unpacks a row_changed entry of the form [table, idx, row_name,
// fields].
func rowChange(item any) (table, rowName string, fields any, ok bool) {
	arr, ok := item.([]any)
	if !ok || len(arr) < 4 {
		return "", "", nil, false
	}
	table, ok1 := arr[0].(string)
	rowName, ok2 := arr[2].(string)
	if !ok1 || !ok2 {
		return "", "", nil, false
	}
	return table, rowName, arr[3], true
}

// appendRow adds row to a child table value at its idx position (1-based,
// as Frappe numbers rows), or at the end when it has none. Any row of the
// same name is replaced, so a replayed add is idempotent.
func appendRow(table any, row map[string]any) any {
	existing, _ := table.([]any)
	if name := getString(row, "name"); name != "" {
		existing = removeRowFromTable(existing, row)
	}
	at := len(existing)
	if idx, ok := row["idx"].(float64); ok && idx >= 1 && int(idx)-1 < at {
		at = int(idx) - 1
	}
	out := make([]any, 0, len(existing)+1)
	out = append(out, existing[:at]...)
	out = append(out, row)
	return append(out, existing[at:]...)
}

// matchKind keeps a field's JSON kind stable across a replayed change. Frappe
// records some values in their display form (an Int as "3"), while the
// exported document holds the raw number; when the field currently holds a
// number and the recorded value is a numeric string, keep it a number so an
// untouched field does not flip between 3 and "3" from commit to commit.
func matchKind(current, value any) any {
	if _, isNum := current.(float64); !isNum {
		return value
	}
	s, ok := value.(string)
	if !ok {
		return value
	}
	if n, err := strconv.ParseFloat(s, 64); err == nil {
		return n
	}
	return value
}

// childRow unpacks an added/removed entry of the form [tableName, rowData].
func childRow(item any) (table string, row map[string]any, ok bool) {
	arr, ok := item.([]any)
	if !ok || len(arr) < 2 {
		return "", nil, false
	}
	table, ok = arr[0].(string)
	if !ok {
		return "", nil, false
	}
	row, ok = arr[1].(map[string]any)
	if !ok {
		return "", nil, false
	}
	return table, row, true
}
