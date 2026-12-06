package store

import (
	"database/sql"
	"fmt"
	"strings"
	"unicode"

	"golang.org/x/text/runes"
	"golang.org/x/text/transform"
	"golang.org/x/text/unicode/norm"
)

// Fold returns s in the form used for comparing names: lower case, without accents. "Crànford",
// "CRANFORD" and "cranford" all fold to "cranford".
func Fold(s string) string {
	t := transform.Chain(norm.NFD, runes.Remove(runes.In(unicode.Mn)), norm.NFC)
	out, _, err := transform.String(t, strings.ToLower(s))
	if err != nil {
		return strings.ToLower(s)
	}
	return out
}

// ResolveGovernment returns the slug of the government that input names. Input matches a slug or a
// name, case- and accent-insensitively. An empty input means no filter and returns "".
func ResolveGovernment(db *sql.DB, input string) (string, error) {
	if input == "" {
		return "", nil
	}
	rows, err := db.Query(`SELECT slug, name FROM governments ORDER BY slug`)
	if err != nil {
		return "", err
	}
	defer rows.Close()

	want := Fold(input)
	var known, matches []string
	for rows.Next() {
		var slug, name string
		if err := rows.Scan(&slug, &name); err != nil {
			return "", err
		}
		known = append(known, slug)
		if Fold(slug) == want || Fold(name) == want {
			matches = append(matches, slug)
		}
	}
	if err := rows.Err(); err != nil {
		return "", err
	}
	switch len(matches) {
	case 0:
		return "", fmt.Errorf("no government matches %q (known: %s)", input, strings.Join(known, ", "))
	case 1:
		return matches[0], nil
	default:
		return "", fmt.Errorf("%q matches more than one government: %s", input, strings.Join(matches, ", "))
	}
}

// ResolveGovernments resolves a comma-separated list of governments, each named as
// ResolveGovernment names one. Blank items are errors. The result has no duplicates, in the order
// given. An empty input means no filter and returns nil.
func ResolveGovernments(db *sql.DB, input string) ([]string, error) {
	if strings.TrimSpace(input) == "" {
		return nil, nil
	}
	var out []string
	seen := map[string]bool{}
	for _, item := range strings.Split(input, ",") {
		if strings.TrimSpace(item) == "" {
			return nil, fmt.Errorf("%q has an empty government in its list", input)
		}
		slug, err := ResolveGovernment(db, strings.TrimSpace(item))
		if err != nil {
			return nil, err
		}
		if !seen[slug] {
			seen[slug] = true
			out = append(out, slug)
		}
	}
	return out, nil
}
