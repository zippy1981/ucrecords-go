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
