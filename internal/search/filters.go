package search

import (
	"sort"
	"strings"
)

// DocumentKinds are the values of document_kind in the published database (schema/lookups.sql).
var DocumentKinds = []string{"agenda", "minutes", "attachment", "resolution", "ordinance", "video", "other"}

// IsDocumentKind reports whether name is one of DocumentKinds.
func IsDocumentKind(name string) bool {
	for _, k := range DocumentKinds {
		if k == name {
			return true
		}
	}
	return false
}

// Filters narrow a search to one government, some document kinds, or a meeting date range. They
// apply to the candidates before ranking, in keyword and vector search alike. Dates are YYYY-MM-DD
// and inclusive.
type Filters struct {
	Governments []string
	Kinds       []string
	Since       string
	Until       string
}

// Active reports whether any filter is set.
func (f Filters) Active() bool {
	return len(f.Governments) > 0 || len(f.Kinds) > 0 || f.Since != "" || f.Until != ""
}

// clause is the SQL condition on the document_info view, aliased d, and its parameters.
func (f Filters) clause() (string, []any) {
	var parts []string
	var params []any
	if len(f.Governments) > 0 {
		marks := make([]string, len(f.Governments))
		for i, g := range f.Governments {
			marks[i] = "?"
			params = append(params, g)
		}
		parts = append(parts, "d.government_id IN ("+strings.Join(marks, ",")+")")
	}
	if len(f.Kinds) > 0 {
		kinds := append([]string(nil), f.Kinds...)
		sort.Strings(kinds)
		marks := make([]string, len(kinds))
		for i, k := range kinds {
			marks[i] = "?"
			params = append(params, k)
		}
		parts = append(parts, "d.kind IN ("+strings.Join(marks, ",")+")")
	}
	if f.Since != "" {
		parts = append(parts, "d.meeting_date >= ?")
		params = append(params, f.Since)
	}
	if f.Until != "" {
		parts = append(parts, "d.meeting_date <= ?")
		params = append(params, f.Until)
	}
	if len(parts) == 0 {
		return "1 = 1", params
	}
	return strings.Join(parts, " AND "), params
}
