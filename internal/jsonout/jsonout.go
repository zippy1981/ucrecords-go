// Package jsonout writes indented JSON the way Python's json.dumps(indent=2, ensure_ascii=False)
// does: no HTML escaping, UTF-8 kept as it is, and no trailing newline.
package jsonout

import (
	"bytes"
	"encoding/json"
	"strings"
)

// Indent returns v as JSON indented with two spaces.
func Indent(v any) (string, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(v); err != nil {
		return "", err
	}
	return strings.TrimRight(buf.String(), "\n"), nil
}
