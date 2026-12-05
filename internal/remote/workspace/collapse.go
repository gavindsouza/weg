/*
Copyright © 2025 Gavin <me@gavv.in>

Collapse workspace files back into JSON.
*/
package workspace

import (
	"regexp"
	"strings"
)

// stripHeader removes the auto-generated header from file content
func stripHeader(content string) string {
	// Pattern for line-comment headers (Python, JS, SQL)
	lineCommentPattern := regexp.MustCompile(`(?s)^[#/-]+ -+\n.*?[#/-]+ -+\n\n?`)

	// Pattern for block-comment headers (HTML, CSS)
	blockCommentPattern := regexp.MustCompile(`(?s)^<!--.*?-->\n\n?|^/\*.*?\*/\n\n?`)

	// Try line comment first
	if match := lineCommentPattern.FindString(content); match != "" {
		return strings.TrimPrefix(content, match)
	}

	// Try block comment
	if match := blockCommentPattern.FindString(content); match != "" {
		return strings.TrimPrefix(content, match)
	}

	return content
}
