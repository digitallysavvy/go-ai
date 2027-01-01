package main

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"gopkg.in/yaml.v3"
)

type cigateJob struct {
	Needs    interface{} `yaml:"needs"`
	If       string      `yaml:"if"`
	RunsOn   string      `yaml:"runs-on"`
	Strategy struct {
		Matrix map[string]interface{} `yaml:"matrix"`
	} `yaml:"strategy"`
	Steps []struct {
		If  string            `yaml:"if"`
		Env map[string]string `yaml:"env"`
		Run string            `yaml:"run"`
	} `yaml:"steps"`
}

func readCIWorkflow(t *testing.T) (map[string]string, map[string]cigateJob) {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("..", "..", "workflows", "ci.yml"))
	if err != nil {
		t.Fatal(err)
	}
	var wf struct {
		Env  map[string]string    `yaml:"env"`
		Jobs map[string]cigateJob `yaml:"jobs"`
	}
	if err := yaml.Unmarshal(b, &wf); err != nil {
		t.Fatal(err)
	}
	return wf.Env, wf.Jobs
}

func cigateStrs(v interface{}) []string {
	var r []string
	if l, ok := v.([]interface{}); ok {
		for _, e := range l {
			r = append(r, fmt.Sprint(e))
		}
	}
	return r
}

// The race jobs run on Linux with Go 1.26 (mod) and 1.27 and on macOS with
// Go 1.26 only; the os list comes from the mode job (Linux and macOS in full
// mode, Linux only in quick mode: TestCIModeResolves, TestCIModeJobSets). The
// macOS non-race job covers the whole module in the shards, the split packages
// and pkg/providers.
func TestR120cigateMacOSJobSet(t *testing.T) {
	env, jobs := readCIWorkflow(t)
	for _, name := range []string{"test", "test-split", "test-providers"} {
		m := jobs[name].Strategy.Matrix
		if got := m["os"]; got != ciModeRaceOSExpr {
			t.Errorf("%s: os = %v, want %s", name, got, ciModeRaceOSExpr)
		}
		if got := cigateStrs(m["go"]); !reflect.DeepEqual(got, []string{"mod", "1.27"}) {
			t.Errorf("%s: go = %v (ci/** runs both Go versions)", name, got)
		}
		ex := cigateStrs(m["exclude"])
		if len(ex) != 1 || !strings.Contains(ex[0], "macos-latest") || !strings.Contains(ex[0], "1.27") {
			t.Errorf("%s: exclude = %v, want only macOS with Go 1.27", name, ex)
		}
		if jobs[name].RunsOn != "${{ matrix.os }}" {
			t.Errorf("%s: runs-on = %q", name, jobs[name].RunsOn)
		}
	}
	shards := mustAtoi(t, env["SHARDS"])
	var want []string
	for i := 0; i < shards; i++ {
		want = append(want, fmt.Sprintf("shard-%d", i))
	}
	want = append(want, "split-packages", "providers")
	plain := jobs["test-macos-plain"]
	if got := cigateStrs(plain.Strategy.Matrix["group"]); !reflect.DeepEqual(got, want) {
		t.Errorf("test-macos-plain group = %v, want %v", got, want)
	}
	if plain.RunsOn != "macos-latest" {
		t.Errorf("test-macos-plain runs-on = %q", plain.RunsOn)
	}
	script := ""
	for _, s := range plain.Steps {
		script += s.Run + "\n"
	}
	if strings.Contains(script, "-race") {
		t.Error("test-macos-plain must run go test without -race")
	}
	for _, j := range []string{"test-macos-plain", "base"} {
		if !contains(cigateStrs(jobs["gate"].Needs), j) {
			t.Errorf("gate does not need %s", j)
		}
	}
}

// The jobs that compare against a base run on pull requests and on ci/**
// pushes, take base and head from the "Resolve the base" job, and the base job
// resolves the pushed commit through scripts/gate.sh.
func TestR120cigateBaseJobsRunOnCIPushes(t *testing.T) {
	_, jobs := readCIWorkflow(t)
	for _, name := range []string{"tests-move-with-code", "append-only-tables", "revert-and-run", "fuzz-plan"} {
		j := jobs[name]
		if !strings.Contains(j.If, "refs/heads/ci/") || strings.Contains(j.If, "== 'pull_request'") {
			t.Errorf("%s: if = %q, want it to run on pull requests, dispatches and ci/** pushes", name, j.If)
		}
	}
	for _, name := range []string{"tests-move-with-code", "append-only-tables", "revert-and-run"} {
		j := jobs[name]
		if !contains(cigateStrs(j.Needs), "base") && fmt.Sprint(j.Needs) != "base" {
			t.Errorf("%s does not need base", name)
		}
		for _, s := range j.Steps {
			for k, v := range s.Env {
				if strings.Contains(v, "github.event.pull_request.") && (k == "BASE_SHA" || k == "HEAD_SHA") {
					t.Errorf("%s: %s = %s (a push has no pull request)", name, k, v)
				}
			}
		}
	}
	b, err := os.ReadFile(filepath.Join("..", "..", "workflows", "ci.yml"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), `scripts/gate.sh base "$head"`) {
		t.Error("the base job does not call scripts/gate.sh base")
	}
}

// Every go test run of ci.yml has a per-package -timeout: TEST_TIMEOUT is at
// most 20 minutes and SLOW_TEST_TIMEOUT at most 30, so a hang ends in go
// test's goroutine dump and not at the job's limit.
func TestR120cigateEveryGoTestHasATimeout(t *testing.T) {
	env, jobs := readCIWorkflow(t)
	for k, max := range map[string]time.Duration{"TEST_TIMEOUT": 20 * time.Minute, "SLOW_TEST_TIMEOUT": 30 * time.Minute} {
		d, err := time.ParseDuration(env[k])
		if err != nil || d <= 0 || d > max {
			t.Errorf("%s = %q, want a duration of at most %v", k, env[k], max)
		}
	}
	runners := []string{"go test", "kinds-matrix.sh -", "test-splits.sh run", "norace.sh run"}
	checked := 0
	for name, j := range jobs {
		for _, s := range j.Steps {
			for _, line := range strings.Split(s.Run, "\n") {
				code := strings.TrimSpace(line)
				if strings.HasPrefix(code, "#") || strings.HasPrefix(code, "echo ") {
					continue
				}
				for _, r := range runners {
					if strings.Contains(code, r) {
						checked++
						if !strings.Contains(code, "-timeout") {
							t.Errorf("%s: no -timeout in %q", name, code)
						}
						break
					}
				}
			}
		}
	}
	if checked < 12 {
		t.Errorf("only %d go test lines found: the scan is vacuous", checked)
	}
}
