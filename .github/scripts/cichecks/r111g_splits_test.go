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

// The Linux coverage run (no -race) must not hold pkg/harness/harnessutil in
// one go test process: TestR116guardmodelMatrix alone took 1203 s and the
// package hit the 30 minute timeout. It runs in the package's groups of
// test-splits.txt, which test-splits.sh --check proves a partition of the
// package's top-level tests. This test pins the workflow to that file: the
// harnessutil groups in the test-coverage-linux matrix are exactly those of
// test-splits.sh, split-packages leaves the package out, every group runs
// through test-splits.sh run with the coverage flags, and COVER_PROFILES is
// the number of profiles the two coverage jobs upload.
func TestCoverageLinuxSplitsHarnessutil(t *testing.T) {
	const pkg = "./pkg/harness/harnessutil"
	out, err := exec.Command("bash", filepath.Join("..", "test-splits.sh"), "groups").Output()
	if err != nil {
		t.Fatalf("test-splits.sh groups: %v", err)
	}
	var want []string
	for _, g := range strings.Fields(string(out)) {
		p, err := exec.Command("bash", filepath.Join("..", "test-splits.sh"), "package", g).Output()
		if err != nil {
			t.Fatalf("test-splits.sh package %s: %v", g, err)
		}
		if strings.TrimSpace(string(p)) == pkg {
			want = append(want, g)
		}
	}
	if len(want) < 2 {
		t.Fatalf("test-splits.sh lists %v for %s", want, pkg)
	}
	b, err := os.ReadFile(filepath.Join("..", "..", "workflows", "ci.yml"))
	if err != nil {
		t.Fatal(err)
	}
	var wf struct {
		Env  map[string]string `yaml:"env"`
		Jobs map[string]struct {
			Strategy struct {
				Matrix map[string]interface{} `yaml:"matrix"`
			} `yaml:"strategy"`
		} `yaml:"jobs"`
	}
	if err := yaml.Unmarshal(b, &wf); err != nil {
		t.Fatal(err)
	}
	var got, linux []string
	for _, e := range wf.Jobs["test-coverage-linux"].Strategy.Matrix["group"].([]interface{}) {
		g := fmt.Sprint(e)
		linux = append(linux, g)
		if strings.HasPrefix(g, "harnessutil-") {
			got = append(got, g)
		}
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("test-coverage-linux harnessutil groups = %v, want %v (test-splits.sh groups)", got, want)
	}
	if !contains(linux, "split-packages") {
		t.Errorf("test-coverage-linux has no split-packages group: %v", linux)
	}
	mac := wf.Jobs["test-macos-plain"].Strategy.Matrix["group"].([]interface{})
	if n := mustAtoi(t, wf.Env["COVER_PROFILES"]); n != len(linux)+len(mac) {
		t.Errorf("COVER_PROFILES = %d, the coverage jobs upload %d + %d profiles", n, len(linux), len(mac))
	}
	text := string(b)
	i := strings.Index(text, "  test-coverage-linux:")
	j := strings.Index(text[i:], "\n  coverage:")
	lane := text[i : i+j]
	for _, w := range []string{
		`grep -v -x "$module/pkg/harness/harnessutil"`,
		`.github/scripts/test-splits.sh run "$group" -v -count=1 -timeout "$timeout" -covermode=set -coverpkg=./pkg/... -coverprofile=coverage.out`,
		`harnessutil-*) timeout="$SLOW_TEST_TIMEOUT"`,
	} {
		if !strings.Contains(lane, w) {
			t.Errorf("test-coverage-linux lacks %s", w)
		}
	}
	for _, l := range strings.Split(lane, "\n") {
		if strings.Contains(l, "go test") || strings.Contains(l, "test-splits.sh run") {
			if strings.Contains(l, "-race") || strings.Contains(l, "-timeout 30m") {
				t.Errorf("test-coverage-linux must run without -race and take the timeout from a variable: %s", strings.TrimSpace(l))
			}
		}
	}
}
