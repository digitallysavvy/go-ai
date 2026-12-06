// Command sitecheck runs the site analyzers of pkg/internal/analyzers over the
// module and prints one line per finding:
//
//	file:line: analyzer: message
//
// It exits 1 when there is a finding and 2 when the module cannot be loaded.
//
//	go run ./pkg/internal/analyzers/cmd/sitecheck [-area=pkg/ai] [-v] [./...]
package main

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"runtime/pprof"
	"strings"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/internal/analyzers"
)

func main() {
	area := flag.String("area", "", "only report findings in files under this module-relative prefix")
	overlay := flag.String("overlay", "", "a go list -overlay file (planted sources)")
	tables := flag.String("tables", "", "table directory (default <module>/pkg/internal/analyzers/tables)")
	only := flag.String("only", "", "comma-separated analyzer names (default all)")
	verbose := flag.Bool("v", false, "print the notes (verdict counts, dormancy) and timings")
	verdicts := flag.String("verdicts", "", "write every start's verdict (callerreach) to this file")
	facts := flag.String("facts", "", "print every fact (caller code reached) of the starts whose key contains this text")
	hostOnly := flag.Bool("host", false, "type-check the host variant only (faster; misses other build tags)")
	cpuprof := flag.String("cpuprofile", "", "write a CPU profile")
	maxTime := flag.Duration("maxtime", 0, "stop (exit 2) after this long, writing the profile")
	flag.Parse()
	if *maxTime > 0 {
		time.AfterFunc(*maxTime, func() {
			pprof.StopCPUProfile()
			fmt.Fprintln(os.Stderr, "sitecheck: -maxtime reached")
			os.Exit(2)
		})
	}
	if *cpuprof != "" {
		f, err := os.Create(*cpuprof)
		if err == nil {
			_ = pprof.StartCPUProfile(f)
			defer pprof.StopCPUProfile()
		}
	}
	t0 := time.Now()
	cfg := analyzers.LoadConfig{Patterns: flag.Args(), Overlay: *overlay}
	if *hostOnly {
		cfg.Variants = []analyzers.Variant{}
		cfg.NoCensus = true
	}
	prog, err := analyzers.Load(cfg)
	if err != nil {
		fmt.Fprintln(os.Stderr, "sitecheck:", err)
		os.Exit(2)
	}
	tLoad := time.Since(t0)
	dir := *tables
	if dir == "" {
		dir = filepath.Join(prog.Root, "pkg", "internal", "analyzers", "tables")
	}
	as := analyzers.All()
	if *only != "" {
		want := map[string]bool{}
		for _, n := range strings.Split(*only, ",") {
			want[n] = true
		}
		var sel []*analyzers.Analyzer
		for _, a := range as {
			if want[a.Name] {
				sel = append(sel, a)
			}
		}
		as = sel
	}
	res := analyzers.Run(prog, dir, as)
	fs := analyzers.FilterArea(res.Findings, *area)
	for _, f := range fs {
		fmt.Println(f.String())
	}
	if *verdicts != "" {
		if err := os.WriteFile(*verdicts, []byte(analyzers.VerdictReport(prog, res)), 0o644); err != nil {
			fmt.Fprintln(os.Stderr, "sitecheck:", err)
			os.Exit(2)
		}
	}
	if *facts != "" {
		for _, l := range analyzers.FactReport(prog, res, *facts) {
			fmt.Println(l)
		}
	}
	if *verbose {
		for _, a := range as {
			for _, n := range res.Notes[a.Name] {
				fmt.Fprintf(os.Stderr, "note: %s: %s\n", a.Name, n)
			}
		}
		fmt.Fprintf(os.Stderr, "note: variants %v; load %s; total %s; %d findings\n", prog.Variants, tLoad.Round(time.Millisecond), time.Since(t0).Round(time.Millisecond), len(fs))
	}
	if len(fs) > 0 {
		pprof.StopCPUProfile()
		os.Exit(1)
	}
}
