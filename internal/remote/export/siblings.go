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
// empty or absent, so a field emptied on the site loses its file.
func EntityFiles(et site.EntityType, jsonPath string, data map[string]any) ([]gitx.FileWrite, []string, error) {
	def, _ := site.Lookup(et)
	doc := data
	var siblings []gitx.FileWrite
	var removed []string
	if len(def.CodeFields) > 0 && data != nil {
		doc = maps.Clone(data)
	}
	for _, cf := range def.CodeFields {
		p := siblingPath(jsonPath, cf.Suffix)
		v, present := data[cf.Field]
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
