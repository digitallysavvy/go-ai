//go:build !windows

package harnessutil

import (
	"context"
	"fmt"
	"github.com/digitallysavvy/go-ai/pkg/providerutils"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

func r125env(t *testing.T, ts r115guardTools, hooks map[string]r115hook, extra ...string) (*r115guardEnv, string) {
	e := ts.env(t, hooks)
	var tmp string
	for _, kv := range e.sb.env {
		if strings.HasPrefix(kv, "TMPDIR=") {
			tmp = strings.TrimPrefix(kv, "TMPDIR=")
		}
	}
	e.sb.env = append(e.sb.env, extra...)
	return e, tmp
}

// An inherited variable named probe_tmp steers the trap's rm when the probe
// exits before probe_tmp is assigned.
func TestR125ProbeTrapIgnoresAnInheritedVariable(t *testing.T) {
	for _, ts := range r115guardToolsets() {
		t.Run(ts.name, func(t *testing.T) {
			// make the probe fail after the pin and before probe_tmp is assigned
			hooks := map[string]r115hook{"mv": {before: `if [ -d ./d ] && [ -L ./lf ]; then exit 1; fi`}}
			e, tmp := r125env(t, ts, hooks, "probe_tmp=../victim")
			victim := filepath.Join(tmp, "victim")
			if err := os.WriteFile(victim, []byte("PROTECTED"), 0o600); err != nil {
				t.Fatal(err)
			}
			ok, err := GuardedWriteSupported(t.Context(), e.sb)
			t.Logf("supported=%v err=%v", ok, err)
			if _, err := os.Stat(victim); err != nil {
				t.Fatalf("the probe's EXIT trap deleted a file outside the probe directory through an inherited probe_tmp: %v", err)
			}
		})
	}
}

func r125guardScripts(t *testing.T) map[string]string {
	out := map[string]string{}
	capture := func(name string) *r115guardFake {
		return &r115guardFake{run: func(_ context.Context, c string) (providerutils.SandboxRunResult, error) {
			if _, ok := out[name]; !ok {
				out[name] = strings.ReplaceAll(strings.TrimSuffix(strings.TrimPrefix(c, "bash -c '"), "'"), `'\''`, "'")
			}
			if name == "decision" {
				return providerutils.SandboxRunResult{}, fmt.Errorf("stop")
			}
			return providerutils.SandboxRunResult{Stdout: guardedWriteDoneOutput}, nil
		}}
	}
	root := t.TempDir()
	_ = guardedWriteTextFile(t.Context(), GuardedWriteOptions{Sandbox: capture("write"), WorkDir: root, Path: root + "/a/x", Content: "x", WriteProtectedPaths: r113symlinkEntries}, true)
	_, _ = GuardedWriteSupported(t.Context(), capture("probe"))
	_, _ = GuardedWriteFileSize(t.Context(), capture("size"), "/a/b")
	_, _ = GuardedWriteReplaceable(t.Context(), capture("replaceable"), "/a/b")
	_, _ = IsSandboxWriteProtectedPath(t.Context(), IsSandboxWriteProtectedPathOptions{Sandbox: capture("decision"), WorkDir: root, Paths: []string{root + "/a/x"}, WriteProtectedPaths: r113symlinkEntries, RejectSymlinkComponents: true})
	return out
}

var r125expand = regexp.MustCompile(`\$\{?[#!]?([a-z_][a-z0-9_]*)`)

// r125unassigned lists the variables a script body expands that it never
// assigns, and the ones the scrub statement at its top does not unset.
func r125unassigned(body string) (never, notScrubbed []string) {
	var scrub string
	var rest []string
	for _, l := range strings.Split(body, "\n") {
		if strings.HasPrefix(l, "unset -v ") {
			scrub = l
			continue
		}
		if !strings.HasPrefix(strings.TrimSpace(l), "#") {
			rest = append(rest, l)
		}
	}
	text := strings.Join(rest, "\n")
	assigned := map[string]bool{}
	for _, n := range guardedWriteAssigned(text) {
		assigned[n] = true
	}
	seen := map[string]bool{}
	for _, m := range r125expand.FindAllStringSubmatch(text, -1) {
		n := m[1]
		if seen[n] {
			continue
		}
		seen[n] = true
		if !assigned[n] {
			never = append(never, n)
		} else if !strings.Contains(" "+scrub+" ", " "+n+" ") {
			notScrubbed = append(notScrubbed, n)
		}
	}
	return never, notScrubbed
}

// Inherited-environment class: bash imports the environment as shell variables,
// so a variable a guard script expands before (or without) assigning it takes the
// caller's value into rm, mv, a redirection or cd. Every guard script (probe,
// write, size, replaceable, decision) must (a) assign every variable it expands
// and (b) start by unsetting every variable it assigns.
func TestR125GuardScriptsStartFromAnEmptyEnvironment(t *testing.T) {
	scripts := r125guardScripts(t)
	if len(scripts) != 5 {
		t.Fatalf("captured %d scripts, want 5", len(scripts))
	}
	for name, body := range scripts {
		if !strings.HasPrefix(body, "set +u\nunset -v ") {
			t.Errorf("%s: the script does not start with the scrub statement", name)
		}
		never, notScrubbed := r125unassigned(body)
		if len(never) != 0 || len(notScrubbed) != 0 {
			t.Errorf("%s: expands variables it never assigns %v; assigns but does not unset %v", name, never, notScrubbed)
		}
	}
	// the check itself sees both defects
	never, notScrubbed := r125unassigned("unset -v a\na=1\nrm -f \"$a\" \"$b\" \"$c\"\nc=2\n")
	if len(never) != 1 || never[0] != "b" || len(notScrubbed) != 1 || notScrubbed[0] != "c" {
		t.Errorf("the check misses a planted defect: never=%v notScrubbed=%v", never, notScrubbed)
	}
}
