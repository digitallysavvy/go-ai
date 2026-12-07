package tsmap

import (
	"strings"
	"testing"
)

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

// A reason that claims coverage is refused, in both tables, with the row key.
func TestCoverageClaimReasonIsRefused(t *testing.T) {
	root := t.TempDir()
	writeFile(t, root, "pkg/harness/bridges/bridges.go", "package bridges\n")
	for _, reason := range []string{
		"Covered by the realtime transport unit tests.",
		"this is tested in the Go transport package",
		"Asserted at the wire level by another test",
		"already Exercised by the conformance suite",
		"verified in a hand sample, see the report",
	} {
		paths := "packages/x/**\tno-go-counterpart\tpkg/harness/bridges/bridges.go\t\t" + reason + "\n"
		cases := "aaaaaaaaaaaa\tno-go-counterpart\t" + reason + "\n"
		tables, err := ReadNaTables([]byte(paths), []byte(cases))
		if err != nil {
			t.Fatal(err)
		}
		probs := strings.Join(ValidateTables(root, tables), "\n")
		for _, key := range []string{"packages/x/**: the reason is a coverage claim", "aaaaaaaaaaaa: the reason is a coverage claim"} {
			if !strings.Contains(probs, key) {
				t.Errorf("reason %q: missing %q in:\n%s", reason, key, probs)
			}
		}
	}
	// a plain reason is fine
	tables, _ := ReadNaTables([]byte("packages/x/**\tno-go-counterpart\tpkg/harness/bridges/bridges.go\t\tthe host never re-implements this code in Go\n"),
		[]byte("aaaaaaaaaaaa\tjs-runtime\tuses the covered wagon prototype of the JavaScript runtime\n"))
	if p := ValidateTables(root, tables); len(p) != 0 {
		t.Errorf("a plain reason was refused: %v", p)
	}
}
