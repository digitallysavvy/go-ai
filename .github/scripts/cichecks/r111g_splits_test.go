package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"sort"
	"strconv"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

// The race-test jobs of ci.yml and the nightly full gate must run every
// package: the shards leave out pkg/providers and the packages of
// test-splits.txt, so the split jobs' matrices must list exactly the groups
// test-splits.sh prints, the shard matrices exactly 0..SHARDS-1, and both
// workflows must agree on SHARDS, WIRE_GROUPS and PROVIDERS_HEAVY. A group
// missing from a matrix would silently drop half a package's tests.
func TestTestSplitsMatchWorkflows(t *testing.T) {
	out, err := exec.Command("bash", filepath.Join("..", "test-splits.sh"), "groups").Output()
	if err != nil {
		t.Fatalf("test-splits.sh groups: %v", err)
	}
	groups := strings.Fields(string(out))
	if len(groups) == 0 {
		t.Fatal("test-splits.sh groups printed nothing")
	}

	type job struct {
		Needs    interface{} `yaml:"needs"`
		Strategy struct {
			Matrix map[string]interface{} `yaml:"matrix"`
		} `yaml:"strategy"`
	}
	type workflow struct {
		Env  map[string]string `yaml:"env"`
		Jobs map[string]job    `yaml:"jobs"`
	}
	read := func(name string) workflow {
		b, err := os.ReadFile(filepath.Join("..", "..", "workflows", name))
		if err != nil {
			t.Fatal(err)
		}
		var wf workflow
		if err := yaml.Unmarshal(b, &wf); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		return wf
	}
	strs := func(v interface{}) []string {
		var r []string
		if l, ok := v.([]interface{}); ok {
			for _, e := range l {
				r = append(r, fmt.Sprint(e))
			}
		}
		return r
	}
	ci, nightly := read("ci.yml"), read("nightly.yml")

	for _, k := range []string{"SHARDS", "WIRE_GROUPS", "PROVIDERS_HEAVY"} {
		if ci.Env[k] == "" || ci.Env[k] != nightly.Env[k] {
			t.Errorf("env %s: ci.yml %q, nightly.yml %q (must be set and equal)", k, ci.Env[k], nightly.Env[k])
		}
	}
	shards, err := strconv.Atoi(ci.Env["SHARDS"])
	if err != nil || shards < 1 {
		t.Fatalf("SHARDS = %q", ci.Env["SHARDS"])
	}
	var wantShards []string
	for i := 0; i < shards; i++ {
		wantShards = append(wantShards, strconv.Itoa(i))
	}
	if got := strs(ci.Jobs["test"].Strategy.Matrix["shard"]); !reflect.DeepEqual(got, wantShards) {
		t.Errorf("ci.yml test matrix shard = %v, want %v", got, wantShards)
	}
	if got := strs(ci.Jobs["test-split"].Strategy.Matrix["group"]); !reflect.DeepEqual(got, groups) {
		t.Errorf("ci.yml test-split matrix group = %v, want %v (test-splits.sh groups)", got, groups)
	}
	wantProv := []string{"heavy", "rest"}
	for i := 0; i < mustAtoi(t, ci.Env["WIRE_GROUPS"]); i++ {
		wantProv = append(wantProv, fmt.Sprintf("wire-%d", i))
	}
	if got := strs(ci.Jobs["test-providers"].Strategy.Matrix["group"]); !reflect.DeepEqual(got, wantProv) {
		t.Errorf("ci.yml test-providers matrix group = %v, want %v", got, wantProv)
	}
	if !contains(strs(ci.Jobs["gate"].Needs), "test-split") {
		t.Errorf("ci.yml job gate does not need test-split")
	}
	// The coverage job merges the profiles of the non-race coverage runs
	// (Linux, and macOS in test-macos-plain), not those of the race jobs.
	for _, j := range []string{"test-coverage-linux", "test-macos-plain"} {
		if !contains(strs(ci.Jobs["coverage"].Needs), j) || !contains(strs(ci.Jobs["gate"].Needs), j) {
			t.Errorf("ci.yml jobs coverage and gate must need %s", j)
		}
	}
	if !contains(strs(ci.Jobs["gate"].Needs), "test") || !contains(strs(ci.Jobs["gate"].Needs), "test-providers") {
		t.Errorf("ci.yml gate needs %v", ci.Jobs["gate"].Needs)
	}

	// The coverage runs skip TestAdversarialKinds and a step runs it without
	// coverage (kinds-matrix.sh), in the shards and in the split groups.
	b, err := os.ReadFile(filepath.Join("..", "..", "workflows", "ci.yml"))
	if err != nil {
		t.Fatal(err)
	}
	text := string(b)
	for _, want := range []string{
		`-timeout "$TEST_TIMEOUT" -skip '^TestAdversarialKinds$' < "$RUNNER_TEMP/packages.txt"`,
		`.github/scripts/kinds-matrix.sh -v -race -timeout "$TEST_TIMEOUT" < "$RUNNER_TEMP/packages.txt"`,
		`SPLIT_SKIP_ALSO: TestAdversarialKinds`,
		`.github/scripts/test-splits.sh package "${{ matrix.group }}" | .github/scripts/kinds-matrix.sh -v -race`,
	} {
		if !strings.Contains(text, want) {
			t.Errorf("ci.yml lacks %s", want)
		}
	}

	// Nightly full gate: one include row per shard, split group, providers
	// group and wire group, with the kind its run step expects.
	var got []string
	for _, row := range nightly.Jobs["full-gate"].Strategy.Matrix["include"].([]interface{}) {
		m := row.(map[string]interface{})
		got = append(got, fmt.Sprintf("%v:%v:%v", m["kind"], m["name"], m["index"]))
	}
	var want []string
	for i := 0; i < shards; i++ {
		want = append(want, fmt.Sprintf("shard:shard-%d:%d", i, i))
	}
	for _, g := range groups {
		want = append(want, fmt.Sprintf("split:%s:0", g))
	}
	want = append(want, "heavy:providers-heavy:0", "rest:providers-rest:0")
	for i := 0; i < mustAtoi(t, ci.Env["WIRE_GROUPS"]); i++ {
		want = append(want, fmt.Sprintf("wire:wire-%d:%d", i, i))
	}
	sort.Strings(got)
	sort.Strings(want)
	if !reflect.DeepEqual(got, want) {
		t.Errorf("nightly.yml full-gate matrix = %v, want %v", got, want)
	}
}

func mustAtoi(t *testing.T, s string) int {
	t.Helper()
	n, err := strconv.Atoi(s)
	if err != nil {
		t.Fatalf("not a number: %q", s)
	}
	return n
}

func contains(l []string, s string) bool {
	for _, e := range l {
		if e == s {
			return true
		}
	}
	return false
}
