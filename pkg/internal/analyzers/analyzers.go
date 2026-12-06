package analyzers

import (
	"fmt"
	"sort"
	"strings"
	"time"
)

// Analyzer is one site check. Run returns its findings over the whole loaded
// program; the driver sorts and prints them.
type Analyzer struct {
	Name string
	Doc  string
	Run  func(*Pass) []Finding
}

// Finding is one reported site. File is module-relative with forward
// slashes; Key is the symbol key of the site (see keys.go), never a line.
type Finding struct {
	Analyzer string
	File     string
	Line     int
	Key      string
	Message  string
}

func (f Finding) String() string {
	return fmt.Sprintf("%s:%d: %s: %s", f.File, f.Line, f.Analyzer, f.Message)
}

// Pass is what an analyzer sees: the program, its table and the shared reach
// engine (built once per program and reused by every analyzer).
type Pass struct {
	Prog  *Program
	Table *Table
	Reach *Engine
	// Notes are informational lines (verdict counts, dormancy) the driver
	// prints with -v; they never fail a run.
	Notes []string
}

// Notef records an informational line.
func (p *Pass) Notef(format string, args ...any) {
	p.Notes = append(p.Notes, fmt.Sprintf(format, args...))
}

// All is every analyzer, in the order they run.
func All() []*Analyzer {
	return []*Analyzer{CallerReach, TerminalDefer, RecoverCensus, ProcStart, RootedCall, GoDone, Isolated}
}

// Result of a run of several analyzers.
type Result struct {
	Findings []Finding
	Notes    map[string][]string
	Passes   map[string]*Pass
}

// Run runs the analyzers over prog with the tables found in tableDir (one
// <name>.tsv per analyzer; a missing file is an empty table). A malformed
// table is itself a finding.
func Run(prog *Program, tableDir string, as []*Analyzer) *Result {
	res := &Result{Notes: map[string][]string{}, Passes: map[string]*Pass{}}
	eng := NewEngine(prog)
	prog.tableDir = tableDir
	for _, a := range as {
		tab, errs := LoadTable(tableDir, a.Name)
		for _, e := range errs {
			res.Findings = append(res.Findings, Finding{Analyzer: a.Name, File: tab.File, Line: e.Line, Message: e.Msg})
		}
		p := &Pass{Prog: prog, Table: tab, Reach: eng}
		t0 := time.Now()
		fs := a.Run(p)
		p.Notef("time %s", time.Since(t0).Round(time.Millisecond))
		for i := range fs {
			fs[i].Analyzer = a.Name
		}
		res.Findings = append(res.Findings, fs...)
		res.Findings = append(res.Findings, tab.Stale(a.Name)...)
		res.Notes[a.Name] = p.Notes
		res.Passes[a.Name] = p
	}
	sortFindings(res.Findings)
	res.Findings = dedupFindings(res.Findings)
	return res
}

func sortFindings(fs []Finding) {
	sort.SliceStable(fs, func(i, j int) bool {
		a, b := fs[i], fs[j]
		if a.File != b.File {
			return a.File < b.File
		}
		if a.Line != b.Line {
			return a.Line < b.Line
		}
		if a.Analyzer != b.Analyzer {
			return a.Analyzer < b.Analyzer
		}
		return a.Message < b.Message
	})
}

func dedupFindings(fs []Finding) []Finding {
	out := fs[:0]
	seen := map[string]bool{}
	for _, f := range fs {
		k := f.String()
		if seen[k] {
			continue
		}
		seen[k] = true
		out = append(out, f)
	}
	return out
}

// FilterArea keeps the findings whose file starts with prefix (module-relative).
func FilterArea(fs []Finding, prefix string) []Finding {
	if prefix == "" {
		return fs
	}
	prefix = strings.TrimPrefix(strings.TrimPrefix(prefix, "./"), "/")
	var out []Finding
	for _, f := range fs {
		if strings.HasPrefix(f.File, prefix) {
			out = append(out, f)
		}
	}
	return out
}
