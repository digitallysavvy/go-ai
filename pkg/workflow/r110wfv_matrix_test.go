package workflow

import (
	"bufio"
	"fmt"
	"os"
	"sort"
	"strings"
	"testing"
	"time"
)

// r110wfvResult is the outcome of one validator call.
type r110wfvResult struct {
	class string // valid, invalid, error, panic, hang, skipped
	text  string
}

const r110wfvCaseBound = time.Second

// r110wfvGuard runs f with a watchdog: a hang or a panic becomes a result.
// A hung goroutine is leaked; the case fails by name and the run goes on.
func r110wfvGuard(f func() r110wfvResult) (res r110wfvResult, elapsed time.Duration) {
	done := make(chan r110wfvResult, 1)
	start := time.Now()
	go func() {
		defer func() {
			if p := recover(); p != nil {
				done <- r110wfvResult{class: "panic", text: fmt.Sprint(p)}
			}
		}()
		done <- f()
	}()
	select {
	case res = <-done:
		return res, time.Since(start)
	case <-time.After(r110wfvCaseBound):
		return r110wfvResult{class: "hang", text: "over 1s"}, time.Since(start)
	}
}

func r110wfvCurrent(schema map[string]interface{}, input interface{}) r110wfvResult {
	def := SerializableToolDef{Name: "t", Parameters: schema}
	_, err := ValidateSerializableToolInput(def, input)
	switch {
	case err == nil:
		return r110wfvResult{class: "valid"}
	case strings.HasPrefix(err.Error(), "workflow: invalid schema"):
		return r110wfvResult{class: "error", text: err.Error()}
	}
	return r110wfvResult{class: "invalid", text: err.Error()}
}

func r110wfvOracle(schema map[string]interface{}, input interface{}) r110wfvResult {
	def := SerializableToolDef{Name: "t", Parameters: schema}
	_, err := v052ValidateSerializableToolInput(def, input)
	switch {
	case err == nil:
		return r110wfvResult{class: "valid"}
	case strings.Contains(err.Error(), "circular"):
		return r110wfvResult{class: "error", text: err.Error()}
	}
	return r110wfvResult{class: "invalid", text: err.Error()}
}

// r110wfvRow is one line of testdata/v052_differences.tsv. kind and shape may
// hold one "*" (glob).
type r110wfvRow struct {
	kind, shape, v052, current, class, note string
	used                                    int
}

func r110wfvGlob(pat, s string) bool {
	if pat == "*" {
		return true
	}
	i := strings.Index(pat, "*")
	if i < 0 {
		return pat == s
	}
	return strings.HasPrefix(s, pat[:i]) && strings.HasSuffix(s[len(pat[:i]):], pat[i+1:])
}

func r110wfvLoadRows(t *testing.T) []*r110wfvRow {
	f, err := os.Open("testdata/v052_differences.tsv")
	if err != nil {
		t.Fatalf("r110wfv: %v", err)
	}
	defer func() { _ = f.Close() }()
	var rows []*r110wfvRow
	sc := bufio.NewScanner(f)
	for n := 1; sc.Scan(); n++ {
		line := sc.Text()
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		c := strings.Split(line, "\t")
		if len(c) != 6 {
			t.Fatalf("r110wfv: v052_differences.tsv line %d: want 6 tab-separated columns (kind, shape, v052, current, class, note), got %d", n, len(c))
		}
		if c[4] != "intended" && c[4] != "ts-parity" {
			t.Fatalf("r110wfv: v052_differences.tsv line %d: class %q: want intended or ts-parity; a defect is fixed, not listed", n, c[4])
		}
		rows = append(rows, &r110wfvRow{kind: c[0], shape: c[1], v052: c[2], current: c[3], class: c[4], note: c[5]})
	}
	return rows
}

func r110wfvMatchRow(rows []*r110wfvRow, kind, shape, v052, cur string) *r110wfvRow {
	for _, r := range rows {
		if r.v052 == v052 && r.current == cur && r110wfvGlob(r.kind, kind) && r110wfvGlob(r.shape, shape) {
			return r
		}
	}
	return nil
}

// r110wfvCycleText reports whether text says the input is cyclic or too deep.
func r110wfvCycleText(s string) bool {
	return strings.Contains(s, "reference cycle") || strings.Contains(s, "nested more than")
}

type r110wfvCase struct {
	kind  r110wfvKind
	shape r110wfvShape
	idx   int
}

func (c r110wfvCase) name() string {
	return fmt.Sprintf("kind=%s shape=%s seed=%d", c.kind.name, c.shape.name, c.idx)
}

// r110wfvCases is the cross product kinds x shapes (heavy kinds only against
// the shapes marked light).
func r110wfvCases() []r110wfvCase {
	kinds, shapes := r110wfvKinds(), r110wfvShapes()
	var out []r110wfvCase
	for _, s := range shapes {
		for _, k := range kinds {
			if k.heavy && !s.light {
				continue
			}
			if !s.full && !r110wfvCore[k.name] {
				continue
			}
			if len(s.only) > 0 && !r110wfvIn(s.only, k.name) {
				continue
			}
			out = append(out, r110wfvCase{kind: k, shape: s, idx: len(out)})
		}
	}
	return out
}

// r110wfvEvaluate runs one case through the current code and the oracle and
// returns both results (the oracle result is class "skipped" when v0.5.2 is
// known to overflow or hang on the input).
func r110wfvEvaluate(c r110wfvCase) (cur, old r110wfvResult, fails []string) {
	cur, d := r110wfvGuard(func() r110wfvResult { return r110wfvCurrent(c.shape.schema(), c.shape.place(c.kind.build())) })
	if cur.class == "panic" || cur.class == "hang" {
		fails = append(fails, fmt.Sprintf("%s: current %s: %s", c.name(), cur.class, cur.text))
	} else if d > r110wfvCaseBound {
		fails = append(fails, fmt.Sprintf("%s: current took %v", c.name(), d))
	}
	unsafe := c.kind.cyclic || c.shape.cyclic || c.shape.explosive
	if unsafe {
		old = r110wfvResult{class: "skipped"}
		if cur.class == "valid" && !c.shape.explosive && !strings.Contains(c.kind.name, "hides-cycle") {
			fails = append(fails, fmt.Sprintf("%s: a cyclic input or schema was accepted (must be a clean error)", c.name()))
		}
		return cur, old, fails
	}
	if r110wfvCycleText(cur.text) && !strings.Contains(c.kind.name, "20k") {
		fails = append(fails, fmt.Sprintf("%s: acyclic input reported as a cycle: %s", c.name(), cur.text))
	}
	old, _ = r110wfvGuard(func() r110wfvResult { return r110wfvOracle(c.shape.schema(), c.shape.place(c.kind.build())) })
	return cur, old, fails
}

func TestR110wfvMatrixAgainstV052(t *testing.T) {
	rows := r110wfvLoadRows(t)
	cases := r110wfvCases()
	if len(cases) < 3000 {
		t.Fatalf("r110wfv: matrix has %d cases, want thousands", len(cases))
	}
	type tally struct {
		n     int
		first string
	}
	diffs := map[string]*tally{}
	dump := os.Getenv("R110WFV_DUMP")
	var dumpLines []string
	start := time.Now()
	for _, c := range cases {
		t0 := time.Now()
		if os.Getenv("R110WFV_TRACE") == "all" {
			fmt.Fprintln(os.Stderr, "case", c.name())
		}
		cur, old, fails := r110wfvEvaluate(c)
		if os.Getenv("R110WFV_TRACE") != "" && time.Since(t0) > 100*time.Millisecond {
			fmt.Fprintf(os.Stderr, "slow %v %s\n", time.Since(t0), c.name())
		}
		for _, f := range fails {
			t.Error(f)
		}
		switch {
		case old.class == "skipped":
			if r110wfvMatchRow(rows, c.kind.name, c.shape.name, "skipped", cur.class) == nil {
				t.Errorf("%s: v0.5.2 skipped (cyclic input or schema), current %s: add row `%s\t%s\tskipped\t%s\tintended\t#self-referencing-values-error`", c.name(), cur.class, c.kind.name, c.shape.name, cur.class)
			}
		case old.class != cur.class || (cur.class == "invalid" && old.text != cur.text):
			key := old.class + " -> " + cur.class
			if r := r110wfvMatchRow(rows, c.kind.name, c.shape.name, old.class, cur.class); r != nil {
				r.used++
				if dump != "" {
					dumpLines = append(dumpLines, fmt.Sprintf("COVERED\t%s\t%s\t%s\t%s\t%q\t%q", c.kind.name, c.shape.name, old.class, cur.class, old.text, cur.text))
				}
				continue
			}
			if diffs[key] == nil {
				diffs[key] = &tally{first: c.name()}
			}
			diffs[key].n++
			if dump != "" {
				dumpLines = append(dumpLines, fmt.Sprintf("DIFF\t%s\t%s\t%s\t%s\t%q\t%q", c.kind.name, c.shape.name, old.class, cur.class, old.text, cur.text))
			}
		}
	}
	if dump != "" {
		sort.Strings(dumpLines)
		_ = os.WriteFile(dump, []byte(strings.Join(dumpLines, "\n")+"\n"), 0o644)
	}
	keys := make([]string, 0, len(diffs))
	for k := range diffs {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		t.Errorf("r110wfv: %d differences from v0.5.2 not in testdata/v052_differences.tsv (%s), first: %s; add a row (if a migration entry covers it) or fix the bug", diffs[k].n, k, diffs[k].first)
	}
	for _, r := range rows {
		if r.used == 0 && r.v052 != "skipped" {
			t.Errorf("r110wfv: testdata/v052_differences.tsv row %s/%s %s->%s matched no case: remove it", r.kind, r.shape, r.v052, r.current)
		}
	}
	t.Logf("r110wfv: %d cases in %v", len(cases), time.Since(start))
}

func r110wfvIn(list []string, s string) bool {
	for _, e := range list {
		if e == s {
			return true
		}
	}
	return false
}
