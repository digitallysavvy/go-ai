package providers_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// R111 vacuity self-tests of the conformance harness.

func TestConformanceRanNothingGuard(t *testing.T) {
	for _, tc := range []struct {
		cells, ctors int
		fail         bool
	}{{0, 0, true}, {0, 30, true}, {29, 30, true}, {30, 30, false}, {9000, 30, false}} {
		if got := confRanNothing(tc.cells, tc.ctors) != ""; got != tc.fail {
			t.Errorf("confRanNothing(%d cells, %d ctors) fails = %v, want %v", tc.cells, tc.ctors, got, tc.fail)
		}
	}
}

// fatalTB turns Fatalf into a recorded message and a panic, so a lint-style
// helper that takes a testing.TB can be driven to its failure.
type fatalTB struct {
	testing.TB
	msg string
}

func (f *fatalTB) Helper() {}
func (f *fatalTB) Fatalf(format string, args ...any) {
	f.msg = strings.TrimSpace(format)
	panic(f)
}

func confFatalOf(fn func(tb testing.TB)) (msg string) {
	rec := &fatalTB{}
	defer func() {
		if r := recover(); r != nil {
			msg = rec.msg
		}
	}()
	fn(rec)
	return ""
}

// A skip table that is missing or has a line without a reason fails; a table
// of comments only is a valid (empty) table, and the registry test then
// requires every cell to run.
func TestConformanceSkipTableMissingOrMalformedFails(t *testing.T) {
	t.Chdir(t.TempDir())
	if msg := confFatalOf(func(tb testing.TB) { confLoadSkips(tb) }); !strings.Contains(msg, "read conformance_skip.tsv") {
		t.Fatalf("missing table: %q", msg)
	}
	if err := os.WriteFile("conformance_skip.tsv", []byte("anthropic/*\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if msg := confFatalOf(func(tb testing.TB) { confLoadSkips(tb) }); !strings.Contains(msg, "non-empty reason") {
		t.Fatalf("line without a reason: %q", msg)
	}
	if err := os.WriteFile("conformance_skip.tsv", []byte("# nothing\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if msg := confFatalOf(func(tb testing.TB) {
		if n := len(confLoadSkips(tb)); n != 0 {
			t.Errorf("%d skips from a table of comments", n)
		}
	}); msg != "" {
		t.Fatalf("a comments-only table failed: %q", msg)
	}
}

// A missing or empty golden lock reads as no cells; TestConformanceGolden then
// fails with "no golden.lock" instead of comparing nothing.
func TestGoldenLockMissingOrEmptyReadsAsNothing(t *testing.T) {
	t.Chdir(t.TempDir())
	if n := len(goldenLockRead()); n != 0 {
		t.Fatalf("missing lock read %d cells", n)
	}
	if err := os.MkdirAll(goldenDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(goldenDir, "golden.lock"), []byte("# header only\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if n := len(goldenLockRead()); n != 0 {
		t.Fatalf("header-only lock read %d cells", n)
	}
}

// The redaction field table: no row, a row with the wrong column count or an
// unknown class all fail.
func TestRedactionFieldTableEmptyOrBrokenFails(t *testing.T) {
	for name, src := range map[string]string{
		"empty":         "",
		"comments only": "# header\ndir\tfield\tclass\tnote\n",
		"three columns": "azure\tAPIKey\tcredential\n",
		"unknown class": "azure\tAPIKey\tmaybe\tx\n",
	} {
		if msg := confFatalOf(func(tb testing.TB) { parseFieldRows(tb, src) }); msg == "" {
			t.Errorf("%s: the table passed", name)
		}
	}
	if msg := confFatalOf(func(tb testing.TB) {
		if n := len(parseFieldRows(tb, "azure\tAPIKey\tcredential\tx\n")); n != 1 {
			t.Errorf("%d rows", n)
		}
	}); msg != "" {
		t.Errorf("a valid table failed: %q", msg)
	}
}
