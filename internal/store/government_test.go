package store

import (
	"database/sql"
	"strings"
	"testing"

	"github.com/zippy1981/ucrecords-go/internal/storetest"
)

func TestFoldIgnoresCaseAndAccents(t *testing.T) {
	for in, want := range map[string]string{
		"Crànford":       "cranford",
		"CRANFORD":       "cranford",
		"Élan Vital":     "elan vital",
		"Zürich":         "zurich",
		"cranford":       "cranford",
		"Union Township": "union township",
	} {
		if got := Fold(in); got != want {
			t.Errorf("Fold(%q) = %q, want %q", in, got, want)
		}
	}
}

func openFixture(t *testing.T, extra ...string) *sql.DB {
	t.Helper()
	db, err := sql.Open("sqlite", storetest.New(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	for _, stmt := range extra {
		if _, err := db.Exec(stmt); err != nil {
			t.Fatal(err)
		}
	}
	return db
}

func TestResolveGovernmentByIdOrNameAnyCaseOrAccent(t *testing.T) {
	db := openFixture(t,
		`INSERT INTO governments (id, slug, name, government_type_id, platform_id, status)
		 VALUES (3, 'tiny-borough', 'Bórough of Tèst', 1, 1, 'working')`)
	cases := map[string]string{
		"example-town":        "example-town",
		"EXAMPLE-TOWN":        "example-town",
		"Township of Example": "example-town",
		"township of EXAMPLE": "example-town",
		"BOROUGH OF TEST":     "tiny-borough",
		"Borough of Test":     "tiny-borough",
		"":                    "",
	}
	for in, want := range cases {
		got, err := ResolveGovernment(db, in)
		if err != nil || got != want {
			t.Errorf("ResolveGovernment(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
}

func TestResolveGovernmentUnknownListsTheKnownIds(t *testing.T) {
	db := openFixture(t)
	_, err := ResolveGovernment(db, "roselle-park")
	if err == nil || !strings.Contains(err.Error(), "no government matches") ||
		!strings.Contains(err.Error(), "example-city") {
		t.Errorf("error = %v; want no match, listing the known ids", err)
	}
}

func TestResolveGovernmentAmbiguousIsAnError(t *testing.T) {
	// The slug is unique case-sensitively, so a second row can differ only by case.
	db := openFixture(t,
		`INSERT INTO governments (id, slug, name, government_type_id, platform_id, status)
		 VALUES (3, 'EXAMPLE-TOWN', 'Another', 5, 1, 'working')`)
	_, err := ResolveGovernment(db, "example-town")
	if err == nil || !strings.Contains(err.Error(), "more than one") {
		t.Errorf("error = %v; want an ambiguity error", err)
	}
}
