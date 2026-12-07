package perfgate

import (
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

var sink []byte

func TestMeasureCountsAllocations(t *testing.T) {
	s := Measure(func() { sink = make([]byte, 4000) })
	if s.Allocs != 1 || s.Bytes < 4000 || s.Bytes > 4200 {
		t.Fatalf("Measure of one 4000-byte allocation = %+v, want 1 alloc and about 4000 bytes", s)
	}
}

// grow allocates one object per step: cost linear (steps = n) or quadratic
// (steps = n*n/100) in n.
func grow(steps int) func() {
	return func() {
		for i := 0; i < steps; i++ {
			sink = make([]byte, 64)
		}
	}
}

// The scaling check tells a linear path (ratio about 8) from a quadratic one
// (about 64) and a constant one (about 1), and is not fooled by a constant.
func TestScalingRatiosSeparateLinearQuadraticConstant(t *testing.T) {
	cases := []struct {
		name     string
		build    func(n int) func()
		min, max float64
	}{
		{"linear", func(n int) func() { return grow(n) }, 6, DefaultMaxRatio},
		{"quadratic", func(n int) func() { return grow(n * n / 100) }, DefaultMaxRatio + 1, 1e9},
		{"constant", func(n int) func() { return grow(50) }, 0, 2},
	}
	for _, c := range cases {
		rs := scalingRatios(Scale{ID: "perfgate/" + c.name, N: 125, Factor: 8, Build: c.build})
		if len(rs) == 0 {
			t.Fatalf("%s: no ratio", c.name)
		}
		if r := rs[0].v; r < c.min || r > c.max {
			t.Errorf("%s: allocs ratio %.1f, want within [%.1f, %.1f]", c.name, r, c.min, c.max)
		}
	}
}

func TestTimeScalingSeparatesConstantFromLinear(t *testing.T) {
	work := func(n int) func() {
		buf := make([]byte, n)
		return func() {
			var x byte
			for i := range buf {
				x += buf[i] + byte(i)
			}
			sink = append(sink[:0], x)
		}
	}
	rs := scalingRatios(Scale{ID: "perfgate/time-linear", N: 1 << 14, Factor: 8, Time: true, Build: work})
	if r := rs[0].v; r < 3 {
		t.Errorf("a linear loop at 8x the size measured %.1fx the time; the time ratio cannot tell it from a constant path (bound 3)", r)
	}
	rs = scalingRatios(Scale{ID: "perfgate/time-constant", N: 1 << 14, Factor: 8, Time: true, Build: func(n int) func() { return work(1 << 10) }})
	if r := rs[0].v; r > 3 {
		t.Errorf("a constant loop measured %.1fx the time at 8x; the time ratio is too noisy for bound 3", r)
	}
}

func repoPkgDir(t *testing.T) string {
	t.Helper()
	dir, err := filepath.Abs(filepath.Join(filepath.Dir(BaselinePath()), "..", "..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	return dir // .../pkg
}

// Every package the plan lists (W7) has a perf_gate_test.go. A package that
// should be gated and is not fails here with the line to add.
func TestGatedPackagesHaveAGate(t *testing.T) {
	required := []string{"schema", "internal/cycleguard", "middleware", "provider", "providerutils/tool", "ai", "workflow", "providers/openai"}
	pkg := repoPkgDir(t)
	for _, p := range required {
		if _, err := os.Stat(filepath.Join(pkg, p, "perf_gate_test.go")); err != nil {
			t.Errorf("pkg/%s has no perf_gate_test.go: add one with TestPerfGate and TestScaling (see pkg/internal/perfgate/gate.go) and cases in testdata/perf_baseline.json", p)
		}
	}
}

func TestBaselineEntriesAreExplained(t *testing.T) {
	base, err := LoadBaseline()
	if err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(ChangesPath())
	if err != nil {
		t.Fatal(err)
	}
	log := string(b)
	for id := range base {
		if !strings.Contains("\n"+log, "\n"+id+": ") {
			t.Errorf("baseline entry %s has no line in pkg/internal/perfgate/PERF_CHANGES.md: add the line %q", id, id+": <why the baseline is what it is>")
		}
	}
}

// An entry in the baseline whose case no longer exists in its package's gate
// would pass forever and gate nothing; a case in both modes needs both numbers.
func TestBaselineEntriesAreUsedAndComplete(t *testing.T) {
	base, err := LoadBaseline()
	if err != nil {
		t.Fatal(err)
	}
	pkg := repoPkgDir(t)
	ids := make([]string, 0, len(base))
	for id := range base {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, id := range ids {
		i := strings.LastIndex(id, "/")
		if i < 0 {
			t.Errorf("baseline id %q is not <package path>/<case>", id)
			continue
		}
		src, err := os.ReadFile(filepath.Join(pkg, id[:i], "perf_gate_test.go"))
		if err != nil {
			t.Errorf("baseline entry %s: pkg/%s/perf_gate_test.go cannot be read (%v): delete the entry and its PERF_CHANGES.md line, or restore the gate", id, id[:i], err)
			continue
		}
		name := id[i+1:]
		text := string(src)
		prefix := name
		if j := strings.Index(name, "_"); j > 0 {
			prefix = name[:j+1]
		}
		if !strings.Contains(text, `"`+name+`"`) && !strings.Contains(text, `"`+id+`"`) && !strings.Contains(text, `"`+prefix) {
			t.Errorf("baseline entry %s is not used by pkg/%s/perf_gate_test.go (no case named %q): delete the entry and its PERF_CHANGES.md line", id, id[:i], name)
		}
		e := base[id]
		if e.Allocs == 0 || e.RaceAllocs == 0 {
			t.Errorf("baseline entry %s lacks numbers for one mode (plain %v allocs, -race %v allocs): run the package's TestPerfGate with -perfgate.update once without and once with -race", id, e.Allocs, e.RaceAllocs)
		}
	}
}

// The baseline is found whether or not the build records absolute source
// paths (-trimpath records the import path): a missing file would read as
// an empty baseline and every case would fail with "no baseline entry".
func TestBaselineFileIsFound(t *testing.T) {
	if _, err := os.Stat(BaselinePath()); err != nil {
		t.Fatalf("baseline not found at %s: %v", BaselinePath(), err)
	}
	if _, err := os.Stat(ChangesPath()); err != nil {
		t.Fatalf("PERF_CHANGES.md not found at %s: %v", ChangesPath(), err)
	}
}
