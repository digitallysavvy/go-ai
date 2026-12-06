package tsmap

import "testing"

func TestSlug(t *testing.T) {
	cases := map[string]string{
		"DNS protection on by default":                           "dns-protection-on-by-default",
		"Features that are TypeScript-only (not ported)":         "features-that-are-typescript-only-not-ported",
		"Telemetry redaction scope {#telemetry-redaction-scope}": "telemetry-redaction-scope",
	}
	for h, want := range cases {
		if got := Slug(h); got != want {
			t.Errorf("Slug(%q) = %q, want %q", h, got, want)
		}
	}
}

// TestCommittedNaTablesAreWellFormed checks the real tables: codes, sources,
// reason lengths.
func TestCommittedNaTablesAreWellFormed(t *testing.T) {
	tables, err := LoadNaTables(".")
	if err != nil {
		t.Fatal(err)
	}
	if p := ValidateTables("../../..", tables); len(p) != 0 {
		t.Fatalf("%v", p)
	}
}
