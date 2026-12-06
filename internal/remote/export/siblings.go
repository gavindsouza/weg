/*
Copyright © 2025 Gavin <me@gavv.in>

Sibling files: the script and template fields the registry declares as code
are written next to the document's JSON, one file each, and the JSON keeps
no copy of them.
*/

package export

import (
	"encoding/json"
	"fmt"
	"maps"
	"path"
	"strings"

	"github.com/gavindsouza/weg/internal/remote/gitx"
	"github.com/gavindsouza/weg/internal/remote/site"
)

// EntityFiles returns the files a document of type et, exported at
// jsonPath, is written as: the JSON without its code fields, then a sibling
// file for each code field holding a non-empty string. The paths it also
// returns are the siblings to remove: those of the code fields that are
// empty or absent, so a field emptied on the site loses its file. Neither
// holds what the type never exports: its DropFields, the row metadata of a
// type with DropRowMeta, and the Password fields in secrets.
func EntityFiles(
	et site.EntityType, jsonPath string, data map[string]any, secrets site.Secrets,
) ([]gitx.FileWrite, []string, error) {
	def, _ := site.Lookup(et)
	doc := exported(def, data, secrets)
	var siblings []gitx.FileWrite
	var removed []string
	for _, cf := range def.CodeFields {
		p := siblingPath(jsonPath, cf.Suffix)
		v, present := doc[cf.Field]
		s, isString := v.(string)
		switch {
		case isString && s != "":
			siblings = append(siblings, gitx.FileWrite{Path: p, Mode: gitx.ModeFile, Data: []byte(s)})
			delete(doc, cf.Field)
		case !present || v == nil || isString:
			delete(doc, cf.Field)
			removed = append(removed, p)
		default:
			// A value that is not text stays in the JSON, where it is kept
			// as it is.
			removed = append(removed, p)
		}
	}
	js, err := EncodeEntity(doc)
	if err != nil {
		return nil, nil, err
	}
	return append([]gitx.FileWrite{{Path: jsonPath, Mode: gitx.ModeFile, Data: js}}, siblings...), removed, nil
}

// exported returns a copy of data without what def never exports: its
// DropFields, its secrets, and the row metadata of every child table row
// when def drops it. data itself is not changed, so a replay's state keeps
// its row names.
func exported(def site.EntityDef, data map[string]any, secrets site.Secrets) map[string]any {
	if data == nil {
		return nil
	}
	doc := maps.Clone(data)
	for _, f := range def.DropFields {
		delete(doc, f)
	}
	for field, v := range doc {
		if secrets[field] {
			delete(doc, field)
			continue
		}
		if rows, ok := v.([]any); ok {
			doc[field] = exportedRows(def, field, rows, secrets)
		}
	}
	return doc
}

// exportedRows returns copies of the rows of the child table field without
// their row metadata, when def drops it, and their secrets.
func exportedRows(def site.EntityDef, field string, rows []any, secrets site.Secrets) []any {
	out := make([]any, len(rows))
	for i, r := range rows {
		row, ok := r.(map[string]any)
		if !ok {
			out[i] = r
			continue
		}
		row = maps.Clone(row)
		if def.DropRowMeta {
			for _, f := range site.RowMeta {
				delete(row, f)
			}
		}
		for f := range row {
			if secrets[field+"."+f] {
				delete(row, f)
			}
		}
		out[i] = row
	}
	return out
}

// SiblingPaths returns the sibling file paths of a document of type et
// exported at jsonPath, one per code field the registry declares.
func SiblingPaths(et site.EntityType, jsonPath string) []string {
	def, _ := site.Lookup(et)
	paths := make([]string, 0, len(def.CodeFields))
	for _, cf := range def.CodeFields {
		paths = append(paths, siblingPath(jsonPath, cf.Suffix))
	}
	return paths
}

// Assemble reads the document of type et exported at jsonPath back into
// one map: its JSON with each code field set from its sibling file. read
// returns a file's content and whether it exists. A missing sibling leaves
// its field absent; one the JSON itself holds, as an export written before
// sibling files did, is kept.
func Assemble(et site.EntityType, jsonPath string, read func(string) ([]byte, bool)) (map[string]any, error) {
	data, ok := read(jsonPath)
	if !ok {
		return nil, fmt.Errorf("%s does not exist", jsonPath)
	}
	var doc map[string]any
	if err := json.Unmarshal(data, &doc); err != nil {
		return nil, fmt.Errorf("read %s: %w", jsonPath, err)
	}
	if doc == nil {
		return nil, fmt.Errorf("read %s: it holds no JSON object", jsonPath)
	}
	def, _ := site.Lookup(et)
	for _, cf := range def.CodeFields {
		if content, ok := read(siblingPath(jsonPath, cf.Suffix)); ok {
			doc[cf.Field] = string(content)
		}
	}
	return doc, nil
}

// FilesReader is a read function for Assemble over files (path ->
// content), such as the committed export.
func FilesReader(files map[string][]byte) func(string) ([]byte, bool) {
	return func(p string) ([]byte, bool) {
		data, ok := files[p]
		return data, ok
	}
}

// EntityOfSibling returns the JSON path of the document whose sibling file
// is at the slash path p, by the layout and the registry's suffixes, and
// whether p is a sibling file at all.
func EntityOfSibling(p string) (string, bool) {
	parts := strings.Split(p, "/")
	if len(parts) < 3 || strings.HasPrefix(parts[0], ".") {
		return "", false
	}
	def, ok := site.Lookup(site.EntityType(parts[1]))
	if !ok || !def.Shipped {
		return "", false
	}
	file := parts[len(parts)-1]
	stem, longest := "", 0
	for _, cf := range def.CodeFields {
		// The longest suffix wins, so a ".condition.py" sibling is not read
		// as a ".py" one.
		if s, found := strings.CutSuffix(file, cf.Suffix); found && s != "" && len(cf.Suffix) > longest {
			stem, longest = s, len(cf.Suffix)
		}
	}
	if stem == "" {
		return "", false
	}
	inLayout := len(parts) == 3
	if def.FolderPerDoc {
		inLayout = len(parts) == 4 && parts[2] == stem
	}
	if !inLayout {
		return "", false
	}
	return path.Join(path.Dir(p), stem+".json"), true
}

// siblingPath is the sibling file of the JSON at jsonPath with suffix.
func siblingPath(jsonPath, suffix string) string {
	return strings.TrimSuffix(jsonPath, ".json") + suffix
}
