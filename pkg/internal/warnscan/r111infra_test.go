package warnscan

import (
	"os"
	"path/filepath"
	"testing"
)

// Vacuity (R111): a scan with no package behind it is an error, never an empty
// clean result.
func TestScanDirOfNothingIsAnError(t *testing.T) {
	empty := t.TempDir()
	if _, err := ScanDir(empty, Config{Sanitizer: "sanitize"}); err == nil {
		t.Fatal("an empty directory scanned clean")
	}
	onlyTests := t.TempDir()
	if err := os.WriteFile(filepath.Join(onlyTests, "a_test.go"), []byte("package p\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := ScanDir(onlyTests, Config{Sanitizer: "sanitize"}); err == nil {
		t.Fatal("a directory with only test files scanned clean")
	}
	ignored := t.TempDir()
	if err := os.WriteFile(filepath.Join(ignored, "gen.go"), []byte("//go:build ignore\n\npackage main\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := ScanDir(ignored, Config{Sanitizer: "sanitize"}); err == nil {
		t.Fatal("a directory with only ignored files scanned clean")
	}
	broken := t.TempDir()
	if err := os.WriteFile(filepath.Join(broken, "a.go"), []byte("package p\nfunc ("), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := ScanDir(broken, Config{Sanitizer: "sanitize"}); err == nil {
		t.Fatal("an unparsable package scanned clean")
	}
}
