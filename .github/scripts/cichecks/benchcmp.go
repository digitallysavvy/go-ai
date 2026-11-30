package main

import (
	"bufio"
	"fmt"
	"os"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// benchcmp compares the medians of `go test -bench` runs of two commits,
// without benchstat (nothing is installed on the runner): the nightly job runs
// the benchmarks with -count=10 on the base and on the head and fails when a
// benchmark of the head is slower than MaxRatio times the base's median.
//
//	benchcmp <base.txt> <head.txt> [required...]
//
// A benchmark is keyed "<package>.<name>" (the "pkg:" line above it, name
// without the -GOMAXPROCS suffix). Each required argument is a key prefix
// that must appear in the head file, so a benchmark that was renamed or
// stopped running cannot pass unnoticed. A benchmark absent from the base
// (new) is reported and not compared.

// MaxRatio is the slowdown that fails the comparison (the plan's >2x).
const MaxRatio = 2.0

var benchLine = regexp.MustCompile(`^(Benchmark\S+?)(?:-\d+)?\s+\d+\s+([0-9.]+) ns/op`)

// ParseBench returns the ns/op samples of each benchmark in output.
func ParseBench(output string) map[string][]float64 {
	out := map[string][]float64{}
	pkg := ""
	sc := bufio.NewScanner(strings.NewReader(output))
	sc.Buffer(make([]byte, 1<<20), 1<<20)
	for sc.Scan() {
		line := sc.Text()
		if strings.HasPrefix(line, "pkg: ") {
			pkg = strings.TrimSpace(strings.TrimPrefix(line, "pkg: "))
			continue
		}
		if m := benchLine.FindStringSubmatch(line); m != nil {
			if v, err := strconv.ParseFloat(m[2], 64); err == nil {
				key := pkg + "." + m[1]
				out[key] = append(out[key], v)
			}
		}
	}
	return out
}

// Median of a non-empty sample.
func Median(v []float64) float64 {
	s := append([]float64(nil), v...)
	sort.Float64s(s)
	n := len(s)
	if n%2 == 1 {
		return s[n/2]
	}
	return (s[n/2-1] + s[n/2]) / 2
}

// BenchRow is one line of the comparison.
type BenchRow struct {
	Key          string
	Base, Head   float64
	BaseN, HeadN int
	Ratio        float64
	Status       string // ok, REGRESSION, new, MISSING
	Failed       bool
}

// CompareBench compares head to base. required are key prefixes that must
// appear in head.
func CompareBench(base, head map[string][]float64, required []string, maxRatio float64) []BenchRow {
	var rows []BenchRow
	keys := make([]string, 0, len(head))
	for k := range head {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		r := BenchRow{Key: k, Head: Median(head[k]), HeadN: len(head[k])}
		if b, ok := base[k]; ok {
			r.Base, r.BaseN = Median(b), len(b)
			if r.Base > 0 {
				r.Ratio = r.Head / r.Base
			}
			r.Status = "ok"
			if r.Ratio > maxRatio {
				r.Status, r.Failed = "REGRESSION", true
			}
		} else {
			r.Status = "new"
		}
		rows = append(rows, r)
	}
	for _, req := range required {
		found := false
		for k := range head {
			if strings.HasPrefix(k, req) {
				found = true
				break
			}
		}
		if !found {
			rows = append(rows, BenchRow{Key: req, Status: "MISSING", Failed: true})
		}
	}
	return rows
}

// BenchReport renders the rows as a Markdown table.
func BenchReport(rows []BenchRow, maxRatio float64) string {
	var b strings.Builder
	fmt.Fprintf(&b, "| Benchmark | base median ns/op | head median ns/op | head / base | samples (base, head) | |\n|---|---|---|---|---|---|\n")
	for _, r := range rows {
		ratio := ""
		if r.Ratio > 0 {
			ratio = fmt.Sprintf("%.2fx", r.Ratio)
		}
		fmt.Fprintf(&b, "| %s | %.0f | %.0f | %s | %d, %d | %s |\n", r.Key, r.Base, r.Head, ratio, r.BaseN, r.HeadN, r.Status)
	}
	fmt.Fprintf(&b, "\nFails above %.1fx the base median.\n", maxRatio)
	return b.String()
}

func runBenchCmp(args []string) (int, error) {
	if len(args) < 2 {
		return 2, fmt.Errorf("usage: benchcmp <base.txt> <head.txt> [required-key-prefix...]")
	}
	read := func(p string) (map[string][]float64, error) {
		data, err := os.ReadFile(p)
		if err != nil {
			return nil, err
		}
		return ParseBench(string(data)), nil
	}
	base, err := read(args[0])
	if err != nil {
		return 2, err
	}
	head, err := read(args[1])
	if err != nil {
		return 2, err
	}
	if len(head) == 0 {
		return 2, fmt.Errorf("no benchmark results in %s", args[1])
	}
	rows := CompareBench(base, head, args[2:], MaxRatio)
	rep := BenchReport(rows, MaxRatio)
	fmt.Print(rep)
	summary("## Benchmarks, head against base\n\n" + rep)
	for _, r := range rows {
		if r.Failed {
			return 1, nil
		}
	}
	return 0, nil
}
