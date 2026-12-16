package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// tsv writes one header line and one line per row; a tab or newline inside a
// cell becomes a space, so every row keeps the header's column count.
func TestTSVKeepsOneRowPerLineAndTheColumnCount(t *testing.T) {
	path := filepath.Join(t.TempDir(), "out.tsv")
	rows := [][]string{
		{"k1", "a\tb", "line1\nline2"},
		{"k2", "", "plain"},
	}
	if err := tsv(path, "key\tx\ty", rows); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	want := "key\tx\ty\nk1\ta b\tline1 line2\nk2\t\tplain\n"
	if string(b) != want {
		t.Fatalf("tsv wrote %q, want %q", b, want)
	}
	for i, l := range strings.Split(strings.TrimSuffix(string(b), "\n"), "\n") {
		if n := strings.Count(l, "\t"); n != 2 {
			t.Errorf("line %d has %d tabs, want 2: %q", i, n, l)
		}
	}
}

// onlyMocks is true only for a non-empty list of the two vi reasons a finer
// recorder could resolve.
func TestOnlyMocks(t *testing.T) {
	for _, c := range []struct {
		in   []string
		want bool
	}{
		{nil, false},
		{[]string{"module-mock"}, true},
		{[]string{"module-mock", "mock-function"}, true},
		{[]string{"module-mock", "timers"}, false},
		{[]string{"spy"}, false},
	} {
		if got := onlyMocks(c.in); got != c.want {
			t.Errorf("onlyMocks(%v) = %v, want %v", c.in, got, c.want)
		}
	}
}

// topReasons lists at most four reasons, by count (highest first), ties by
// name, as reason=count joined by ';'.
func TestTopReasonsOrderAndCap(t *testing.T) {
	got := topReasons(map[string]int{"e": 1, "b": 5, "a": 5, "c": 3, "d": 2})
	if want := "a=5;b=5;c=3;d=2"; got != want {
		t.Fatalf("topReasons = %q, want %q", got, want)
	}
	if got := topReasons(nil); got != "" {
		t.Fatalf("topReasons(nil) = %q, want empty", got)
	}
}

// emit refuses to run without a target directory and a file list, before it
// reads anything.
func TestEmitNeedsTargetAndFiles(t *testing.T) {
	for _, c := range []struct{ to, files string }{{"", "a.test.ts"}, {t.TempDir(), ""}} {
		err := emit(nil, c.to, c.files, "", "", "", "")
		if err == nil || !strings.Contains(err.Error(), "emit needs -to and -files") {
			t.Errorf("emit(to=%q, files=%q) = %v, want the usage error", c.to, c.files, err)
		}
	}
}
