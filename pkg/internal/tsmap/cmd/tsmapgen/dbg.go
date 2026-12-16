package main

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"github.com/digitallysavvy/go-ai/pkg/internal/tsmap"
)

// show prints the extractor's cases of one TS test file at the pinned commit.
func show(p string) error {
	g, err := source()
	if err != nil {
		return err
	}
	s, err := g.Read(p)
	if err != nil {
		return err
	}
	for _, c := range tsmap.ExtractFile(p, s) {
		fmt.Println(c.Line, c.Flags, c.Each, c.ChainTitle())
	}
	return nil
}

// oldstats reports how many rows of the old coverage report find a snapshot
// row (by path and normalised title), to show where reuse is lost.
func oldstats(oldPath string) error {
	b, err := os.ReadFile(oldPath)
	if err != nil {
		return err
	}
	old := tsmap.ReadOldMap(b)
	sb, err := os.ReadFile(filepath.Join(dir, tsmap.SnapshotFile))
	if err != nil {
		return err
	}
	snap, err := tsmap.DecodeSnapshot(sb)
	if err != nil {
		return err
	}
	paths := map[string]bool{}
	titles := map[string]int{}
	for _, r := range snap.Rows {
		paths[r.Path] = true
		titles[r.Path+"\x00"+tsmap.Norm(tsmap.StripOcc(r.ChainTitle))]++
	}
	var total, noPath, noTitle, found int
	var samples []string
	for _, o := range old {
		if !strings.HasPrefix(strings.ToLower(o.Status), "ported") {
			continue
		}
		total++
		switch {
		case !paths[o.Path]:
			noPath++
			if len(samples) < 5 {
				samples = append(samples, "nopath "+o.Path)
			}
		case !hasTitle(snap.Rows, o):
			noTitle++
			if len(samples) < 12 {
				samples = append(samples, "notitle "+o.Path+" :: "+o.Title)
			}
		default:
			found++
		}
	}
	fmt.Println("ported rows", total, "path-not-found", noPath, "title-not-found", noTitle, "found", found)
	fmt.Println(strings.Join(samples, "\n"))
	return nil
}

func hasTitle(rows []tsmap.Row, o tsmap.OldRow) bool {
	n := tsmap.Norm(o.Title)
	for _, r := range rows {
		if r.Path != o.Path {
			continue
		}
		f := tsmap.Norm(tsmap.StripOcc(r.ChainTitle))
		if f == n || strings.HasSuffix(f, " "+n) {
			return true
		}
	}
	return false
}

// why lists the Go tests of a TS package that carry the given title as a
// name, with the flags that decide whether the matcher may use them.
func why(pkg, title string) error {
	ix, err := tsmap.LoadGoIndex(".", tsmap.Scope[pkg])
	if err != nil {
		return err
	}
	want := tsmap.NormLoose(title)
	for _, f := range ix.SortedFiles() {
		for _, t := range f.Tests {
			for i, n := range t.Names {
				if i > 0 && tsmap.NormLoose(n) == want {
					fmt.Printf("%s:%s name=%q usable=%v unguardedSkip=%v canFail=%v buildOK=%v\n", t.File, t.Name, n, t.Usable, t.SkipUnguarded, t.CanFail, f.BuildOK)
				}
			}
		}
	}
	return nil
}

// replaystats counts, per reason, the recorded TS-wire tests that the Go
// replay does not fully run, and the case-file entries it drops.
func replaystats() error {
	recs, err := tsmap.ReadRecordings("pkg/providers/testdata/tswire")
	if err != nil {
		return err
	}
	wire, err := tsmap.WireSuites(".")
	if err != nil {
		return err
	}
	by := map[string]int{}
	total := 0
	for _, e := range recs {
		w, ok := wire[e.Pkg]
		if !ok {
			by["no replay suite for the package"]++
			continue
		}
		total++
		r := w.NotReplayed(e)
		if r == "" {
			r = "replayed"
		} else if strings.HasPrefix(r, "unsupported call") {
			r = "unsupported call"
		}
		by[r]++
	}
	fmt.Println("recorded tests:", len(recs), "of packages with a suite:", total)
	for k, v := range by {
		fmt.Printf("  %5d %s\n", v, k)
	}
	return nil
}

// replayCensus RUNS the replays (TestTSWire with TSWIRE_SUMMARY, and the
// tscases loaders with -v) and writes tsmap_replay_census.tsv: the cases a default
// run skips. Rows of kind not-compared are kept from the existing file (they
// are added by hand, with the evidence).
func replayCensus() error {
	b, err := os.ReadFile(filepath.Join(dir, tsmap.SnapshotFile))
	if err != nil {
		return err
	}
	snap, err := tsmap.DecodeSnapshot(b)
	if err != nil {
		return err
	}
	var rows []tsmap.Row
	for _, r := range snap.Rows {
		if tsmap.InScope(tsmap.TSPackage(r.Path)) {
			rows = append(rows, r)
		}
	}
	// TSMAP_CENSUS_CACHE=<dir> makes the run resumable: each step's result is
	// kept in the directory and a rerun on the same tree reuses it, so a run
	// cut short by a time limit continues where it stopped. Use it only while
	// the tree does not change; delete the directory to start over.
	cache := os.Getenv("TSMAP_CENSUS_CACHE")
	tmp := cache
	if cache != "" {
		if err := os.MkdirAll(cache, 0o755); err != nil {
			return err
		}
	} else {
		var err error
		tmp, err = os.MkdirTemp(os.Getenv("GOTMPDIR"), "census")
		if err != nil {
			return err
		}
	}
	summary := filepath.Join(tmp, "wire.jsonl")
	wire, err := tsmap.WireSuites(".")
	if err != nil {
		return err
	}
	dirs := map[string]bool{"./pkg/providers": true}
	for _, w := range wire {
		for _, d := range append([]string{w.Driver}, mapValues(w.Drivers)...) {
			if f, _, _, ok := tsmap.ParseRef(d); ok {
				dirs["./"+path.Dir(f)] = true
			}
		}
	}
	args := []string{"test", "-count=1", "-p", "1", "-run", "^TestTSWire$"}
	for d := range dirs {
		args = append(args, d)
	}
	sort.Strings(args[6:])
	fmt.Println("go", strings.Join(args, " "))
	wireDone := filepath.Join(tmp, "wire.done")
	if _, err := os.Stat(wireDone); cache != "" && err == nil {
		fmt.Println("reusing", summary)
	} else {
		_ = os.Remove(summary)
		cmd := exec.Command("go", args...)
		cmd.Env = append(os.Environ(), "TSWIRE_SUMMARY="+summary)
		if out, err := cmd.CombinedOutput(); err != nil {
			fmt.Printf("TestTSWire run failed (a failing replay is not part of the census): %v\n%s\n", err, tail(string(out)))
		}
		if cache != "" {
			if err := os.WriteFile(wireDone, nil, 0o644); err != nil {
				return err
			}
		}
	}
	sb, err := os.ReadFile(summary)
	if err != nil {
		return err
	}
	runs, err := tsmap.ParseWireSummary(sb)
	if err != nil {
		return err
	}
	recs, err := tsmap.ReadRecordings("pkg/providers/testdata/tswire")
	if err != nil {
		return err
	}
	staticOK := map[string]bool{}
	for _, e := range recs {
		if w, ok := wire[e.Pkg]; ok && w.Replays(e) {
			staticOK[e.TSPath+"\x00"+e.Test] = true
		}
	}
	census := tsmap.CensusFromRuns(rows, runs, func(p, test string) bool { return staticOK[p+"\x00"+test] })

	// tscases loaders, grouped by Go directory
	byDir := map[string]map[string]bool{}
	// package + data file -> loader: TS packages can share a Go directory,
	// and each resolves the loader of a case file from its own index (one
	// map per file made the result depend on the order of tsmap.Scope)
	loaderOf := map[string]*tsmap.GoTest{}
	for _, pkg := range scopePkgs() {
		ix, err := tsmap.LoadGoIndex(".", tsmap.Scope[pkg])
		if err != nil {
			return err
		}
		for _, d := range tsmap.Scope[pkg] {
			ents, err := tsmap.ReadCaseFiles(".", d)
			if err != nil {
				return err
			}
			for _, e := range ents {
				if l := tsmap.CaseLoader(ix, e.File); l != nil {
					loaderOf[pkg+"\x00"+e.File] = l
					if byDir[path.Dir(l.File)] == nil {
						byDir[path.Dir(l.File)] = map[string]bool{}
					}
					byDir[path.Dir(l.File)][l.Name] = true
				}
			}
		}
	}
	skipped := map[string]map[string]map[string]bool{} // dir -> test -> sub names
	var dnames []string
	for d := range byDir {
		dnames = append(dnames, d)
	}
	sort.Strings(dnames)
	for _, d := range dnames {
		var names []string
		for n := range byDir[d] {
			names = append(names, n)
		}
		sort.Strings(names)
		fmt.Println("go test -v", d, strings.Join(names, ","))
		var out []byte
		saved := filepath.Join(tmp, "tscases-"+strings.ReplaceAll(d, "/", "_")+".out")
		if b, err := os.ReadFile(saved); cache != "" && err == nil {
			out = b
		} else {
			cmd := exec.Command("go", "test", "-count=1", "-v", "-run", "^("+strings.Join(names, "|")+")$", "./"+d)
			out, _ = cmd.CombinedOutput()
			if cache != "" {
				if err := os.WriteFile(saved, out, 0o644); err != nil {
					return err
				}
			}
		}
		skipped[d] = tsmap.SkippedSubTests(tsmap.ParseVerbose(string(out)))
	}
	census = append(census, tscasesRunSkips(rows, scopePkgs(), func(pkg string) []tsmap.CaseEntry {
		var all []tsmap.CaseEntry
		for _, d := range tsmap.Scope[pkg] {
			ents, _ := tsmap.ReadCaseFiles(".", d)
			all = append(all, ents...)
		}
		return all
	}, func(pkg, file string) *tsmap.GoTest { return loaderOf[pkg+"\x00"+file] }, skipped)...)
	// keep the hand-written not-compared rows
	if old, err := os.ReadFile(tsmap.CensusPath); err == nil {
		for _, ln := range strings.Split(string(old), "\n") {
			if f := strings.Split(ln, "\t"); len(f) == 3 && (f[1] == tsmap.CensusNotCompared || f[1] == tsmap.CensusUnobservable) {
				census = append(census, [3]string{f[0], f[1], f[2]})
			}
		}
	}
	dedup := map[string][3]string{}
	for _, c := range census {
		dedup[c[0]] = c
	}
	var final [][3]string
	for _, c := range dedup {
		final = append(final, c)
	}
	fmt.Println("census rows:", len(final))
	counts := map[string]int{}
	pkgOf := map[string]string{}
	for _, r := range rows {
		pkgOf[r.Key] = tsmap.TSPackage(r.Path)
	}
	for _, c := range final {
		if c[1] == tsmap.CensusRunSkipped {
			counts[pkgOf[c[0]]]++
		}
	}
	return tsmap.WriteCensus(tsmap.CensusPath, final, counts)
}

// tscasesRunSkips lists the TS cases whose tscases sub-test skipped: for each
// TS package (in the given order) and each of its case entries, the loader
// the package's own index resolves for the entry's file (as Build credits
// it) must have skipped the entry's sub-test (skipped: Go dir -> test ->
// normalised sub-test names), and the entry must name exactly one case of
// the package. A case is listed once.
func tscasesRunSkips(rows []tsmap.Row, pkgs []string, entries func(pkg string) []tsmap.CaseEntry,
	loader func(pkg, file string) *tsmap.GoTest, skipped map[string]map[string]map[string]bool) [][3]string {
	var out [][3]string
	seen := map[string]bool{}
	for _, pkg := range pkgs {
		for _, e := range entries(pkg) {
			l := loader(pkg, e.File)
			if l == nil || !skipped[path.Dir(l.File)][l.Name][tsmap.Norm(e.Test)] {
				continue
			}
			if ks := tsmap.CaseKeys(rows, pkg, e); len(ks) == 1 && !seen[ks[0]] {
				seen[ks[0]] = true
				out = append(out, [3]string{ks[0], tsmap.CensusRunSkipped, "tscases sub-test skipped: " + l.Name})
			}
		}
	}
	return out
}

// scopePkgs returns the TS packages of tsmap.Scope in sorted order.
func scopePkgs() []string {
	var out []string
	for p := range tsmap.Scope {
		out = append(out, p)
	}
	sort.Strings(out)
	return out
}

func mapValues(m map[string]string) []string {
	var out []string
	for _, v := range m {
		out = append(out, v)
	}
	return out
}

func tail(s string) string {
	if len(s) > 1500 {
		return s[len(s)-1500:]
	}
	return s
}

// prose lists the Go tests whose comments name a TS test file in prose (no
// "// TS:" directive), per Go directory, for the owners to convert. It writes
// the full list to the path given (tab separated: dir, file, test, TS file).
func prose(out string) error {
	tsFile := regexp.MustCompile(`[A-Za-z0-9_.-]+\.test\.tsx?`)
	type row struct{ dir, file, test, ts string }
	var rows []row
	pat := "*_test.go"
	for depth := 0; depth < 8; depth++ {
		files, err := filepath.Glob(filepath.Join("pkg", pat))
		if err != nil {
			return err
		}
		pat = "*/" + pat
		for _, p := range files {
			if strings.Contains(p, "/testdata/") {
				continue
			}
			src, err := os.ReadFile(p)
			if err != nil || !tsFile.Match(src) {
				continue
			}
			fset := token.NewFileSet()
			f, err := parser.ParseFile(fset, p, src, parser.ParseComments)
			if err != nil {
				continue
			}
			for _, d := range f.Decls {
				fd, ok := d.(*ast.FuncDecl)
				if !ok || fd.Recv != nil || !strings.HasPrefix(fd.Name.Name, "Test") {
					continue
				}
				from, to := fd.Pos(), fd.End()
				if fd.Doc != nil {
					from = fd.Doc.Pos()
				}
				text := ""
				directive := false
				for _, cg := range f.Comments {
					if cg.Pos() >= from && cg.End() <= to {
						text += cg.Text() + "\n"
						if strings.Contains(cg.Text(), "TS: ") && strings.Contains(cg.Text(), " :: ") {
							directive = true
						}
					}
				}
				if m := tsFile.FindString(text); m != "" && !directive {
					rows = append(rows, row{filepath.ToSlash(filepath.Dir(p)), filepath.Base(p), fd.Name.Name, m})
				}
			}
		}
	}
	sort.Slice(rows, func(i, j int) bool {
		if rows[i].dir != rows[j].dir {
			return rows[i].dir < rows[j].dir
		}
		if rows[i].file != rows[j].file {
			return rows[i].file < rows[j].file
		}
		return rows[i].test < rows[j].test
	})
	var b strings.Builder
	by := map[string]int{}
	for _, r := range rows {
		fmt.Fprintf(&b, "%s\t%s\t%s\t%s\n", r.dir, r.file, r.test, r.ts)
		by[r.dir]++
	}
	var dirs []string
	for d := range by {
		dirs = append(dirs, d)
	}
	sort.Strings(dirs)
	for _, d := range dirs {
		fmt.Printf("%5d %s\n", by[d], d)
	}
	fmt.Println(len(rows), "Go tests carry a prose citation of a TS test file and no // TS: directive")
	return os.WriteFile(out, []byte(b.String()), 0o644)
}

// directives prints how many "// TS:" comments attach, how many resolve to a
// case, and every directive problem (file:line), for the porters.
func directives() error {
	b, err := os.ReadFile(filepath.Join(dir, tsmap.SnapshotFile))
	if err != nil {
		return err
	}
	snap, err := tsmap.DecodeSnapshot(b)
	if err != nil {
		return err
	}
	scan, err := tsmap.ScanDirectives(".")
	if err != nil {
		return err
	}
	probs := tsmap.DirectiveProblems(scan, snap.Rows)
	usable := 0
	for _, v := range scan.ByKey {
		usable += len(v)
	}
	fmt.Printf("attached directives: %d, of which on usable tests: %d; unattached: %d; problems: %d\n", len(scan.All), usable, len(scan.Unattached), len(probs))
	kinds := map[string]int{}
	for _, d := range scan.All {
		kinds[d.Kind]++
	}
	fmt.Printf("attached by kind: func %d, literal run %d, non-literal run %d, table row %d\n", kinds[tsmap.KindFunc], kinds[tsmap.KindLitRun], kinds[tsmap.KindNonLitRun], kinds[tsmap.KindRow])
	for _, p := range probs {
		fmt.Println(p)
	}
	return nil
}
