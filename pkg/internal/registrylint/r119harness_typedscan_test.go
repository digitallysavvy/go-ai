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

func TestR119harnesstypedDump(t *testing.T) {
	out := os.Getenv("R119_TYPEDSCAN_OUT")
	if out == "" {
		t.Skip("set R119_TYPEDSCAN_OUT")
	}
	hits := r119hsHitsOnce(t)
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

// r119hsLoadAllow reads r119harnesstyped.tsv.
func r119hsLoadAllow(t *testing.T, root string) map[string][]string {
	raw, err := os.ReadFile(filepath.Join(root, "pkg/internal/registrylint/r119harnesstyped.tsv"))
	if err != nil {
		t.Fatal(err)
	}
	allow := map[string][]string{}
	for _, line := range strings.Split(string(raw), "\n") {
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		f := strings.Split(line, "\t")
		if len(f) != 5 || strings.TrimSpace(f[2]) == "" || (f[1] != "safe" && f[1] != "routed" && f[1] != "open") {
			t.Errorf("row needs key, verdict (safe|routed|open), reason, panic test, goexit test: %q", line)
			continue
		}
		// open: a KNOWN unguarded site (a defect with an owner, not a verdict
		// that it is safe); the reason starts with "OPEN" and names the
		// defect, and the row goes away with the fix (it is then stale)
		if f[1] == "open" && !strings.HasPrefix(f[2], "OPEN") {
			t.Errorf("an open row's reason starts with OPEN and names the defect: %q", line)
			continue
		}
		allow[f[0]] = f
	}
	return allow
}

// Class: caller-supplied code on a goroutine the SDK starts, with a fault
// (panic, runtime.Goexit) not routed. A hit reachable from a go statement /
// AfterFunc / group.Go entry of the sweep area is clean when every path to it
// runs under pkg/internal/guard (round 120: guard.Go, guard.CallIsolated, a
// guard.Worker; guard.Call only inside such a goroutine: panic and Goexit both
// routed); otherwise it needs a row with an individual reason, and a row that
// names a test must name a test that exists.
func TestR119harnesstypedUnguardedSites(t *testing.T) {
	root := rlRepo(t).root
	hits := r119hsHitsOnce(t)
	allow := r119hsLoadAllow(t, root)
	need := map[string]r119hsHit{}
	for _, h := range hits {
		if h.Guarded && h.Panic {
			continue
		}
		need[h.Key] = h
	}
	for k, h := range need {
		if _, ok := allow[k]; !ok {
			t.Errorf("caller code on an SDK goroutine, not rooted in pkg/internal/guard: %s (line %d, %s: %s, origin %s): root it (guard.Go / guard.CallIsolated / a guard.Worker), or add a row to r119harnesstyped.tsv with the reason read from the code", k, h.Line, h.Kind, h.Detail, h.Entry)
		}
	}
	tests := r119hsAllTestNames(t, root)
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
	for k, row := range allow {
		if row[1] == "open" {
			t.Logf("OPEN unguarded site (known defect, not safe): %s: %s", k, row[2])
		}
	}
	t.Logf("%d hits, %d unguarded sites, %d rows", len(hits), len(need), len(allow))
}

func r119hsAllTestNames(t *testing.T, root string) map[string]bool {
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
