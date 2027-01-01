package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

// ci.yml quick and full mode (see its header). The "Resolve the CI mode" job
// picks the mode; the race matrices take their runner list from it, and the
// jobs that only full mode runs carry ciModeFullOnlyIf.

const (
	ciModeRaceOSExpr = "${{ fromJSON(needs.mode.outputs.race_os) }}"
	ciModeFullOnlyIf = "needs.mode.outputs.mode == 'full'"
)

// The jobs quick mode skips whole, and the race jobs whose macOS legs it skips.
var (
	ciModeQuickSkipsJobs = []string{"coverage", "test-coverage-linux", "test-macos-plain"}
	ciModeQuickMacOSLegs = []string{"test", "test-split", "test-providers"}
	ciModeFullLegCounts  = map[string]int{"append-only-tables": 1, "base": 1, "build": 1, "build-examples": 1, "ci-scripts": 1, "coverage": 1, "fuzz": 1, "fuzz-plan": 1, "gate": 1, "lint": 1, "mutation-changed": 1, "revert-and-run": 1, "shards-prove": 1, "test": 15, "test-coverage-linux": 12, "test-macos-plain": 7, "test-norace": 2, "test-providers": 18, "test-split": 72, "tests-move-with-code": 1, "vet-32bit": 2}
	// Hash of the sorted full-mode leg list without the mode job, taken from
	// ci.yml before quick mode was added (142 legs, 42 of them on macOS).
	ciModeFullLegsSHA256 = "7e2dedaa40d36f3230ea31e8c2c519bc4a98637dfb66e341c0e0eedccf7f3699"
	ciModeFullMacOSLegs  = 42
	ciModeQuickLegs      = 88 // with the mode job
)

type ciModeJob struct {
	Name     string      `yaml:"name"`
	Needs    interface{} `yaml:"needs"`
	If       string      `yaml:"if"`
	RunsOn   string      `yaml:"runs-on"`
	Strategy struct {
		Matrix map[string]interface{} `yaml:"matrix"`
	} `yaml:"strategy"`
	Steps []struct {
		ID  string            `yaml:"id"`
		Env map[string]string `yaml:"env"`
		Run string            `yaml:"run"`
	} `yaml:"steps"`
}

func ciModeWorkflow(t *testing.T, b []byte) map[string]ciModeJob {
	t.Helper()
	var wf struct {
		Jobs map[string]ciModeJob `yaml:"jobs"`
	}
	if err := yaml.Unmarshal(b, &wf); err != nil {
		t.Fatal(err)
	}
	return wf.Jobs
}

func ciModeReadCI(t *testing.T) map[string]ciModeJob {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("..", "..", "workflows", "ci.yml"))
	if err != nil {
		t.Fatal(err)
	}
	return ciModeWorkflow(t, b)
}

// ciModeLeg is one job run: a job, or one leg of its matrix.
type ciModeLeg struct {
	Job, Matrix, RunsOn string
}

func (l ciModeLeg) String() string { return l.Job + " [" + l.Matrix + "] on " + l.RunsOn }

// ciModeLegs expands the jobs into their legs for a mode. raceOS is the
// runner list the mode job gives that mode. A job whose if is
// ciModeFullOnlyIf (alone or in a conjunction) runs in full mode only; other
// conditions (events, the fuzz plan) are the same in both modes and are not
// evaluated. A matrix value given by another expression (the fuzz plan) is one
// leg.
func ciModeLegs(t *testing.T, jobs map[string]ciModeJob, mode string, raceOS []string) []ciModeLeg {
	t.Helper()
	var out []ciModeLeg
	for id, j := range jobs {
		if strings.Contains(j.If, ciModeFullOnlyIf) && mode != "full" {
			continue
		}
		m := j.Strategy.Matrix
		var keys []string
		for k := range m {
			if k == "exclude" || k == "include" {
				if k == "include" {
					t.Fatalf("%s: matrix include is not expanded by this test", id)
				}
				continue
			}
			keys = append(keys, k)
		}
		sort.Strings(keys)
		combos := []map[string]string{{}}
		for _, k := range keys {
			var vals []string
			switch v := m[k].(type) {
			case []interface{}:
				for _, e := range v {
					vals = append(vals, fmt.Sprint(e))
				}
			case string:
				if v == ciModeRaceOSExpr {
					vals = raceOS
				} else if strings.HasPrefix(v, "${{") {
					vals = []string{"<dynamic>"}
				} else {
					t.Fatalf("%s: matrix %s = %q", id, k, v)
				}
			default:
				t.Fatalf("%s: matrix %s has type %T", id, k, v)
			}
			var next []map[string]string
			for _, c := range combos {
				for _, val := range vals {
					n := map[string]string{k: val}
					for a, b := range c {
						n[a] = b
					}
					next = append(next, n)
				}
			}
			combos = next
		}
		var excludes []map[string]string
		if ex, ok := m["exclude"].([]interface{}); ok {
			for _, e := range ex {
				em := map[string]string{}
				for k, v := range e.(map[string]interface{}) {
					em[k] = fmt.Sprint(v)
				}
				excludes = append(excludes, em)
			}
		}
	legs:
		for _, c := range combos {
			for _, e := range excludes {
				hit := true
				for k, v := range e {
					if c[k] != v {
						hit = false
					}
				}
				if hit {
					continue legs
				}
			}
			var parts []string
			for _, k := range keys {
				parts = append(parts, k+"="+c[k])
			}
			runsOn := j.RunsOn
			if runsOn == "${{ matrix.os }}" {
				runsOn = c["os"]
			}
			out = append(out, ciModeLeg{Job: id, Matrix: strings.Join(parts, ","), RunsOn: runsOn})
		}
	}
	sort.Slice(out, func(a, b int) bool { return out[a].String() < out[b].String() })
	return out
}

func ciModeLegsSHA(legs []ciModeLeg) string {
	h := sha256.New()
	for _, l := range legs {
		_, _ = fmt.Fprintln(h, l.String())
	}
	return hex.EncodeToString(h.Sum(nil))
}

// ciModeResolve runs the mode job's script for an event and a ref and returns
// its outputs.
func ciModeResolve(t *testing.T, jobs map[string]ciModeJob, event, ref string) map[string]string {
	t.Helper()
	j, ok := jobs["mode"]
	if !ok || len(j.Steps) != 1 || j.Steps[0].ID != "mode" {
		t.Fatalf("ci.yml has no mode job with the single step id mode")
	}
	dir := t.TempDir()
	outPath := filepath.Join(dir, "out")
	cmd := exec.Command("bash", "-c", j.Steps[0].Run)
	cmd.Env = append(os.Environ(), "EVENT="+event, "REF="+ref, "GITHUB_OUTPUT="+outPath, "GITHUB_STEP_SUMMARY="+filepath.Join(dir, "summary"))
	if b, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("mode script (%s %s): %v\n%s", event, ref, err, b)
	}
	b, err := os.ReadFile(outPath)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, line := range strings.Split(strings.TrimSpace(string(b)), "\n") {
		k, v, _ := strings.Cut(line, "=")
		got[k] = v
	}
	return got
}

func ciModeRaceOS(t *testing.T, out map[string]string) []string {
	t.Helper()
	var l []string
	if err := json.Unmarshal([]byte(out["race_os"]), &l); err != nil {
		t.Fatalf("race_os %q: %v", out["race_os"], err)
	}
	return l
}

// Pull requests, main, manual runs and ci/full-** pushes run full mode; every
// other ci/** push runs quick mode.
func TestCIModeResolves(t *testing.T) {
	jobs := ciModeReadCI(t)
	for _, tc := range []struct{ event, ref, mode string }{
		{"pull_request", "refs/pull/86/merge", "full"},
		{"push", "refs/heads/main", "full"},
		{"workflow_dispatch", "refs/heads/ci/x", "full"},
		{"workflow_dispatch", "refs/heads/v0.6.0-integration", "full"},
		{"push", "refs/heads/ci/full-v0.6.0-integration-abc", "full"},
		{"push", "refs/heads/ci/full-a/b", "full"},
		{"push", "refs/heads/ci/v0.6.0-integration-abc", "quick"},
		{"push", "refs/heads/ci/fullx", "quick"},
		{"push", "refs/heads/ci/a/full-b", "quick"},
	} {
		out := ciModeResolve(t, jobs, tc.event, tc.ref)
		if out["mode"] != tc.mode {
			t.Errorf("%s %s: mode %q, want %q", tc.event, tc.ref, out["mode"], tc.mode)
		}
		want := []string{"ubuntu-latest", "macos-latest"}
		if tc.mode == "quick" {
			want = []string{"ubuntu-latest"}
		}
		if got := ciModeRaceOS(t, out); !reflect.DeepEqual(got, want) {
			t.Errorf("%s %s: race_os %v, want %v", tc.event, tc.ref, got, want)
		}
	}
}

// Full mode runs the same jobs and legs as ci.yml did before quick mode
// (pinned: leg count per job and a hash of the sorted leg list, the mode job
// aside). Quick mode runs exactly the full set minus the coverage jobs, the
// macOS non-race jobs and the macOS legs of the race matrices, and nothing on
// macOS.
func TestCIModeJobSets(t *testing.T) {
	jobs := ciModeReadCI(t)
	full := ciModeLegs(t, jobs, "full", ciModeRaceOS(t, ciModeResolve(t, jobs, "pull_request", "refs/pull/1/merge")))
	quick := ciModeLegs(t, jobs, "quick", ciModeRaceOS(t, ciModeResolve(t, jobs, "push", "refs/heads/ci/x")))

	var fullBefore []ciModeLeg
	counts := map[string]int{}
	for _, l := range full {
		if l.Job == "mode" {
			continue
		}
		fullBefore = append(fullBefore, l)
		counts[l.Job]++
	}
	if !reflect.DeepEqual(counts, ciModeFullLegCounts) {
		t.Errorf("full mode legs per job = %v, want %v", counts, ciModeFullLegCounts)
	}
	if got := ciModeLegsSHA(fullBefore); got != ciModeFullLegsSHA256 {
		t.Errorf("full mode leg list hash = %s, want %s (the job set before quick mode)", got, ciModeFullLegsSHA256)
	}
	macFull := 0
	for _, l := range full {
		if strings.Contains(l.RunsOn, "macos") {
			macFull++
		}
	}
	if macFull != ciModeFullMacOSLegs {
		t.Errorf("full mode has %d macOS legs, want %d", macFull, ciModeFullMacOSLegs)
	}

	var want []ciModeLeg
	for _, l := range full {
		if contains(ciModeQuickSkipsJobs, l.Job) {
			continue
		}
		if contains(ciModeQuickMacOSLegs, l.Job) && l.RunsOn == "macos-latest" {
			continue
		}
		want = append(want, l)
	}
	if !reflect.DeepEqual(quick, want) {
		t.Errorf("quick mode legs differ from full mode minus the quick-mode skips:\n got %d legs\nwant %d legs", len(quick), len(want))
	}
	if len(quick) != ciModeQuickLegs {
		t.Errorf("quick mode has %d legs, want %d", len(quick), ciModeQuickLegs)
	}
	for _, l := range quick {
		if strings.Contains(l.RunsOn, "macos") || strings.Contains(l.Matrix, "macos") {
			t.Errorf("quick mode runs %s on macOS", l)
		}
	}
	for _, id := range ciModeQuickSkipsJobs {
		if !strings.Contains(jobs[id].If, ciModeFullOnlyIf) || !contains(cigateStrs(jobs[id].Needs), "mode") && fmt.Sprint(jobs[id].Needs) != "mode" {
			t.Errorf("%s: needs %v, if %q: it must need mode and run in full mode only", id, jobs[id].Needs, jobs[id].If)
		}
	}
	for _, id := range ciModeQuickMacOSLegs {
		if jobs[id].Strategy.Matrix["os"] != ciModeRaceOSExpr || fmt.Sprint(jobs[id].Needs) != "mode" {
			t.Errorf("%s: matrix os %v, needs %v: want %s from the mode job", id, jobs[id].Strategy.Matrix["os"], jobs[id].Needs, ciModeRaceOSExpr)
		}
	}
	t.Logf("full mode: %d legs (%d with the mode job), %d on macOS; quick mode: %d legs", len(fullBefore), len(full), macFull, len(quick))
}

// The gate accepts a skipped job as before, except that the jobs only quick
// mode skips must succeed in full mode, and it fails when the mode job failed
// or named no mode. It prints the mode.
func TestCIModeGate(t *testing.T) {
	if _, err := exec.LookPath("jq"); err != nil {
		if os.Getenv("GITHUB_ACTIONS") == "true" {
			t.Fatal("jq is not installed on the runner")
		}
		t.Skip("jq is not installed")
	}
	jobs := ciModeReadCI(t)
	gate := jobs["gate"]
	if len(gate.Steps) != 1 {
		t.Fatalf("gate has %d steps, want 1", len(gate.Steps))
	}
	step := gate.Steps[0]
	needs := cigateStrs(gate.Needs)
	for id := range jobs {
		if id != "gate" && id != "mutation-changed" && id != "revert-and-run" && !contains(needs, id) {
			t.Errorf("gate does not need %s", id)
		}
	}
	run := func(mode string, results map[string]string) (int, string) {
		t.Helper()
		n := map[string]map[string]interface{}{}
		for _, id := range needs {
			r := "success"
			if v, ok := results[id]; ok {
				r = v
			}
			n[id] = map[string]interface{}{"result": r, "outputs": map[string]string{}}
		}
		b, _ := json.Marshal(n)
		cmd := exec.Command("bash", "-e", "-o", "pipefail", "-c", step.Run)
		cmd.Env = append(os.Environ(), "NEEDS="+string(b), "MODE="+mode, "QUICK_SKIPS="+step.Env["QUICK_SKIPS"])
		out, err := cmd.CombinedOutput()
		if err != nil {
			if ee, ok := err.(*exec.ExitError); ok {
				return ee.ExitCode(), string(out)
			}
			t.Fatal(err)
		}
		return 0, string(out)
	}
	var q []string
	if err := json.Unmarshal([]byte(step.Env["QUICK_SKIPS"]), &q); err != nil {
		t.Fatalf("QUICK_SKIPS %q: %v", step.Env["QUICK_SKIPS"], err)
	}
	sort.Strings(q)
	if !reflect.DeepEqual(q, ciModeQuickSkipsJobs) {
		t.Errorf("QUICK_SKIPS = %v, want %v", q, ciModeQuickSkipsJobs)
	}
	skipQuick := map[string]string{"coverage": "skipped", "test-coverage-linux": "skipped", "test-macos-plain": "skipped"}
	for _, tc := range []struct {
		name    string
		mode    string
		results map[string]string
		fail    bool
	}{
		{"full, all succeeded", "full", nil, false},
		{"quick, all succeeded", "quick", nil, false},
		{"quick, quick-mode skips", "quick", skipQuick, false},
		{"full, coverage skipped", "full", map[string]string{"coverage": "skipped"}, true},
		{"full, Linux coverage runs skipped", "full", map[string]string{"test-coverage-linux": "skipped"}, true},
		{"full, macOS non-race skipped", "full", map[string]string{"test-macos-plain": "skipped"}, true},
		{"full, fuzz skipped (no targets, as before)", "full", map[string]string{"fuzz": "skipped"}, false},
		{"full, lint failed", "full", map[string]string{"lint": "failure"}, true},
		{"quick, race job failed", "quick", map[string]string{"test": "failure"}, true},
		{"quick, macOS non-race failed", "quick", map[string]string{"test-macos-plain": "failure"}, true},
		{"quick, a job cancelled", "quick", map[string]string{"build": "cancelled"}, true},
		{"mode job failed", "full", map[string]string{"mode": "failure"}, true},
		{"mode job skipped", "quick", map[string]string{"mode": "skipped"}, true},
		{"no mode", "", nil, true},
		{"unknown mode", "fast", nil, true},
	} {
		code, out := run(tc.mode, tc.results)
		if (code != 0) != tc.fail {
			t.Errorf("%s: exit %d, want failure %v\n%s", tc.name, code, tc.fail, out)
		}
		if !strings.Contains(out, "CI mode: ") {
			t.Errorf("%s: the gate does not print the mode\n%s", tc.name, out)
		}
	}
}
