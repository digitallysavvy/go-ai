package registrylint

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

func TestR118callersweepDump(t *testing.T) {
	out := os.Getenv("R118_CALLERSWEEP_OUT")
	if out == "" {
		t.Skip("set R118_CALLERSWEEP_OUT")
	}
	hits := r118csHitsOnce(t)
	var b strings.Builder
	b.WriteString("key\tline\tkind\tdetail\tentry\tpanic\tguarded\tpath\n")
	for _, h := range hits {
		fmt.Fprintf(&b, "%s\t%d\t%s\t%s\t%s\t%v\t%v\t%s\n", h.Key, h.Line, h.Kind, h.Detail, h.Entry, h.Panic, h.Guarded, h.Path)
	}
	if err := os.WriteFile(out, []byte(b.String()), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Logf("%d hits", len(hits))
}

// r118csLoadAllow reads r118callersweep.tsv.
func r118csLoadAllow(t *testing.T, root string) map[string][]string {
	raw, err := os.ReadFile(filepath.Join(root, "pkg/internal/registrylint/r118callersweep.tsv"))
	if err != nil {
		t.Fatal(err)
	}
	allow := map[string][]string{}
	for _, line := range strings.Split(string(raw), "\n") {
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		f := strings.Split(line, "\t")
		if len(f) != 5 || strings.TrimSpace(f[2]) == "" || (f[1] != "safe" && f[1] != "routed") {
			t.Errorf("row needs key, verdict (safe|routed), reason, panic test, goexit test: %q", line)
			continue
		}
		allow[f[0]] = f
	}
	return allow
}

// Class: caller-supplied code on a goroutine the SDK starts, with a fault
// (panic, runtime.Goexit) not routed. A hit reachable from a go statement /
// AfterFunc / group.Go entry of the sweep area is clean when every path to it
// runs under guard.Go / guard.CallIsolated / a Worker / Session.Go (panic and
// Goexit both routed); otherwise it needs a row with a reason, and a row that
// names a test must name a test that exists.
func TestR118callersweepUnguardedSites(t *testing.T) {
	root := rlRepo(t).root
	hits := r118csHitsOnce(t)
	allow := r118csLoadAllow(t, root)
	need := map[string]r118csHit{}
	for _, h := range hits {
		if h.Guarded && h.Panic {
			continue
		}
		need[h.Key] = h
	}
	for k, h := range need {
		if _, ok := allow[k]; !ok {
			t.Errorf("caller code on an SDK goroutine, not under guard.Go / guard.Call (rooted) / guard.CallIsolated / a Worker / Session.Go: %s (line %d, %s: %s, origin %s): guard it (pkg/internal/guard), or add a row to r118callersweep.tsv with the reason", k, h.Line, h.Kind, h.Detail, h.Entry)
		}
	}
	tests := r118csAllTestNames(t, root)
	for k, row := range allow {
		if _, ok := need[k]; !ok {
			t.Errorf("stale row (no such unguarded hit): %s", k)
		}
		for _, name := range row[3:] {
			if name == "-" {
				continue
			}
			if !tests[name] {
				t.Errorf("row %s names test %s, which does not exist", k, name)
			}
		}
	}
	t.Logf("%d hits, %d unguarded sites, %d rows", len(hits), len(need), len(allow))
}

func r118csAllTestNames(t *testing.T, root string) map[string]bool {
	names := map[string]bool{}
	re := regexp.MustCompile(`(?m)^func (Test\w+)\(`)
	_ = filepath.WalkDir(filepath.Join(root, "pkg"), func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(p, "_test.go") {
			return nil
		}
		b, rerr := os.ReadFile(p)
		if rerr == nil {
			for _, m := range re.FindAllSubmatch(b, -1) {
				names[string(m[1])] = true
			}
		}
		return nil
	})
	return names
}
