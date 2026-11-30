package main

import (
	"strings"
	"testing"
)

const benchSample = `goos: linux
pkg: github.com/x/go-ai/pkg/middleware
BenchmarkDeepMerge/new-4   	  100000	      1000 ns/op	    4344 B/op	      26 allocs/op
BenchmarkDeepMerge/new-4   	  100000	      3000 ns/op	    4344 B/op	      26 allocs/op
BenchmarkDeepMerge/new-4   	  100000	      1200 ns/op	    4344 B/op	      26 allocs/op
pkg: github.com/x/go-ai/pkg/internal/cycleguard
BenchmarkHasCycle10k-4     	       8	  13853844 ns/op
PASS
`

func TestParseBenchKeysByPackageAndStripsProcs(t *testing.T) {
	got := ParseBench(benchSample)
	if n := len(got["github.com/x/go-ai/pkg/middleware.BenchmarkDeepMerge/new"]); n != 3 {
		t.Errorf("samples = %d, want 3 (%v)", n, got)
	}
	if v := got["github.com/x/go-ai/pkg/internal/cycleguard.BenchmarkHasCycle10k"]; len(v) != 1 || v[0] != 13853844 {
		t.Errorf("cycleguard = %v", v)
	}
}

func TestMedianIgnoresOneOutlier(t *testing.T) {
	if m := Median([]float64{1000, 3000, 1200}); m != 1200 {
		t.Errorf("median = %v, want 1200 (one noisy sample must not decide)", m)
	}
	if m := Median([]float64{1, 2, 3, 4}); m != 2.5 {
		t.Errorf("even median = %v", m)
	}
}

func TestCompareBench(t *testing.T) {
	base := map[string][]float64{"p.BenchmarkA": {100, 100, 100}, "p.BenchmarkB": {100, 100, 100}, "p.BenchmarkC": {100}}
	head := map[string][]float64{
		"p.BenchmarkA": {150, 150, 9000}, // median 150: 1.5x, one outlier ignored
		"p.BenchmarkB": {250, 250, 250},  // 2.5x: regression
		"p.BenchmarkD": {10},             // no base: new
		"p.BenchmarkC": {200},            // exactly 2x: not above the limit
	}
	rows := CompareBench(base, head, []string{"p.BenchmarkA", "p.BenchmarkGone"}, MaxRatio)
	status := map[string]string{}
	for _, r := range rows {
		status[r.Key] = r.Status
	}
	want := map[string]string{"p.BenchmarkA": "ok", "p.BenchmarkB": "REGRESSION", "p.BenchmarkC": "ok", "p.BenchmarkD": "new", "p.BenchmarkGone": "MISSING"}
	for k, w := range want {
		if status[k] != w {
			t.Errorf("%s: %q, want %q", k, status[k], w)
		}
	}
	failed := 0
	for _, r := range rows {
		if r.Failed {
			failed++
		}
	}
	if failed != 2 {
		t.Errorf("failed rows = %d, want 2 (regression and missing)", failed)
	}
	if rep := BenchReport(rows, MaxRatio); !strings.Contains(rep, "REGRESSION") || !strings.Contains(rep, "2.50x") {
		t.Errorf("report:\n%s", rep)
	}
}
