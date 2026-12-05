package registrylint

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// R111 vacuity self-tests: a lint whose scan or table is empty or broken must
// FAIL, never pass for "nothing is missing".

func rlFatalOf(f func(t rlT)) (msg string) {
	rec := &rlRecorder{}
	defer func() {
		_ = recover() // rlRecorder.Fatalf panics to stop the lint, like t.Fatalf
		msg = rec.joined()
	}()
	f(rec)
	return ""
}

func TestVacuityRequireAtLeastFailsOnZero(t *testing.T) {
	if msg := rlFatalOf(func(r rlT) { rlRequireAtLeast(r, "streams", "type", 0, 1) }); !strings.Contains(msg, "found 0 type(s)") || !strings.Contains(msg, "compared nothing") {
		t.Fatalf("zero found did not fail with the explanation: %q", msg)
	}
	if msg := rlFatalOf(func(r rlT) { rlRequireAtLeast(r, "providers", "provider directory", 9, 10) }); msg == "" {
		t.Fatal("9 provider directories passed a minimum of 10")
	}
	if msg := rlFatalOf(func(r rlT) { rlRequireAtLeast(r, "streams", "type", 1, 1) }); msg != "" {
		t.Fatalf("one found failed: %q", msg)
	}
}

// An empty table (comments only) makes rlCheck fail even when the scan found
// things; a missing table and a malformed row fail too.
func TestVacuityEmptyOrBrokenTableFails(t *testing.T) {
	dir := t.TempDir()
	write := func(name, body string) string {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
		return p
	}
	reg := func(p string) rlRegistry {
		return rlRegistry{name: "x", tsv: p, item: "W0", what: "w", found: map[string]string{"k": "-"}, where: map[string]string{"k": "f.go:1"}}
	}
	if msg := rlFatalOf(func(r rlT) { rlCheck(r, &rlModule{}, reg(write("empty.tsv", "# only a comment\n\n"))) }); !strings.Contains(msg, "found 0 row(s)") {
		t.Fatalf("empty table: %q", msg)
	}
	if msg := rlFatalOf(func(r rlT) { rlCheck(r, &rlModule{}, reg(filepath.Join(dir, "absent.tsv"))) }); !strings.Contains(msg, "cannot read") {
		t.Fatalf("missing table: %q", msg)
	}
	rec := &rlRecorder{}
	func() {
		defer func() { _ = recover() }()
		rlReadTSV(rec, write("bad.tsv", "only-one-column\n"))
	}()
	if !strings.Contains(rec.joined(), "1 column(s)") {
		t.Fatalf("malformed row not reported: %q", rec.joined())
	}
}

// Discovery that returns nothing or an error: a module with no pkg directory
// is an error, a pkg directory with no Go files scans to zero types and zero
// funcs (which rlRequireAtLeast then fails), and an unparsable file is an error.
func TestVacuityScanOfNothingIsAnErrorOrZero(t *testing.T) {
	mk := func(files map[string]string) string {
		root := t.TempDir()
		rlWriteFiles(t, root, files)
		return root
	}
	if _, err := rlScan(mk(map[string]string{"go.mod": "module example.com/m\n\ngo 1.21\n"})); err == nil {
		t.Fatal("rlScan of a module without pkg/ returned no error")
	}
	empty, err := rlScan(mk(map[string]string{"go.mod": "module example.com/m\n\ngo 1.21\n", "pkg/doc.txt": "x"}))
	if err != nil {
		t.Fatal(err)
	}
	if len(empty.types) != 0 || len(empty.funcs) != 0 {
		t.Fatalf("empty module scanned to %d types, %d funcs", len(empty.types), len(empty.funcs))
	}
	if msg := rlFatalOf(func(r rlT) { rlRequireAtLeast(r, "streams", "type with Next and Close", len(empty.types), 1) }); msg == "" {
		t.Fatal("a scan of zero types passed the lint guard")
	}
	if _, err := rlScan(mk(map[string]string{"go.mod": "module example.com/m\n\ngo 1.21\n", "pkg/a/a.go": "package a\nfunc ("})); err == nil {
		t.Fatal("rlScan accepted an unparsable file")
	}
	if loops, err := ptrloopsScan(mk(map[string]string{"pkg/a/a.go": "package a\n"})); err != nil || len(loops) != 0 {
		t.Fatalf("ptrloopsScan of a file with no loop: %v, %v", loops, err)
	}
	if _, err := ptrloopsScan(t.TempDir()); err == nil {
		t.Fatal("ptrloopsScan of a root without pkg/ returned no error")
	}
	// The walker scan of a root with no packages is empty without an error:
	// the lint guard (rlRequireAtLeast on the walker count) is what fails.
	ws, err := walkersScanModule(t.TempDir())
	if err == nil && len(ws.walkers) != 0 {
		t.Fatalf("walker scan of an empty root found %d walkers", len(ws.walkers))
	}
	if err == nil {
		if msg := rlFatalOf(func(r rlT) { rlRequireAtLeast(r, "walkers", "recursive walker", len(ws.walkers), 1) }); msg == "" {
			t.Fatal("a scan of zero walkers passed the lint guard")
		}
	}
}
