package main

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

func TestReleaseWorkflowRequiresBothGoVersions(t *testing.T) {
	type step struct {
		Uses            string
		Run             string
		If              string
		ContinueOnError string `yaml:"continue-on-error"`
		With            map[string]string
	}
	type job struct {
		Needs           string
		If              string
		ContinueOnError string `yaml:"continue-on-error"`
		Permissions     map[string]string
		Env             map[string]string
		Steps           []step
		Strategy        struct {
			FailFast *bool `yaml:"fail-fast"`
			Matrix   map[string][]string
		}
	}
	var workflow struct {
		On          map[string]map[string][]string
		Permissions map[string]string
		Jobs        map[string]job
	}
	data, err := os.ReadFile(filepath.Join(repoRoot(t), ".github", "workflows", "release.yml"))
	if err != nil {
		t.Fatal(err)
	}
	if err := yaml.Unmarshal(data, &workflow); err != nil {
		t.Fatal(err)
	}
	if want := (map[string]map[string][]string{"push": {"tags": {"v*.*.*"}}}); !reflect.DeepEqual(workflow.On, want) {
		t.Errorf("release trigger = %v, want %v", workflow.On, want)
	}
	if want := (map[string]string{"contents": "read"}); !reflect.DeepEqual(workflow.Permissions, want) {
		t.Errorf("workflow permissions = %v, want %v", workflow.Permissions, want)
	}
	if len(workflow.Jobs) != 2 {
		t.Fatalf("release workflow has %d jobs, want verification and publication", len(workflow.Jobs))
	}
	verify, ok := workflow.Jobs["verify"]
	if !ok {
		t.Fatal("missing verify job")
	}
	if want := (map[string][]string{"go": {"1.26", "1.27"}}); !reflect.DeepEqual(verify.Strategy.Matrix, want) {
		t.Errorf("verification matrix = %v, want %v", verify.Strategy.Matrix, want)
	}
	if verify.Strategy.FailFast == nil || *verify.Strategy.FailFast {
		t.Error("verification must run both versions even if one fails")
	}
	if verify.If != "" || verify.ContinueOnError != "" || len(verify.Permissions) != 0 || verify.Env["GOTOOLCHAIN"] != "local" {
		t.Error("verification must be required, inherit read-only permissions, and use the selected toolchain")
	}
	var runs []string
	setupSteps := 0
	for _, step := range verify.Steps {
		if step.If != "" || step.ContinueOnError != "" {
			t.Errorf("verification step can skip or ignore failures: %q %q", step.Uses, step.Run)
		}
		if strings.HasPrefix(step.Uses, "actions/setup-go@") {
			setupSteps++
			if step.With["go-version"] != "${{ matrix.go }}" || step.With["check-latest"] != "true" || step.With["go-version-file"] != "" {
				t.Errorf("setup-go inputs = %v, want the latest patch of the selected Go version", step.With)
			}
		}
		if strings.HasPrefix(step.Uses, "softprops/action-gh-release@") {
			t.Error("verification must not publish a release")
		}
		if step.Run != "" {
			runs = append(runs, step.Run)
		}
	}
	if setupSteps != 1 {
		t.Errorf("verification has %d setup-go steps, want 1", setupSteps)
	}
	if want := []string{"go test -v -timeout 40m ./...", "go build -v ./..."}; !reflect.DeepEqual(runs, want) {
		t.Errorf("verification commands = %q, want %q", runs, want)
	}

	release, ok := workflow.Jobs["release"]
	if !ok {
		t.Fatal("missing release job")
	}
	if release.Needs != "verify" || release.If != "${{ needs.verify.result == 'success' }}" || len(release.Strategy.Matrix) != 0 {
		t.Error("the single release job must require successful verification across the matrix")
	}
	if want := (map[string]string{"contents": "write"}); !reflect.DeepEqual(release.Permissions, want) {
		t.Errorf("release permissions = %v, want %v", release.Permissions, want)
	}
	publishSteps := 0
	var releaseBody string
	for _, step := range release.Steps {
		if strings.Contains(step.Run, `> "$RUNNER_TEMP/release-body.md"`) {
			releaseBody = step.Run
		}
		if strings.HasPrefix(step.Uses, "softprops/action-gh-release@") {
			publishSteps++
			if step.If != "" || step.ContinueOnError != "" || step.With["body_path"] != "${{ runner.temp }}/release-body.md" || step.With["draft"] != "false" || step.With["prerelease"] != "false" {
				t.Errorf("unexpected publication step: %+v", step)
			}
		}
	}
	if publishSteps != 1 {
		t.Errorf("release job has %d publication steps, want 1", publishSteps)
	}
	for _, want := range []string{
		`version=${GITHUB_REF_NAME#v}`,
		`release_notes/RELEASE_NOTES_V${version}.md`,
		`-f "$notes"`,
		`[Release notes](%s/blob/%s/%s)`,
		`[Changelog](%s/blob/%s/CHANGELOG.md)`,
		`[Full Changelog](%s/compare/%s...%s)`,
	} {
		if !strings.Contains(releaseBody, want) {
			t.Errorf("release body generation lacks %q", want)
		}
	}
	if strings.Contains(releaseBody, "git log") || strings.Contains(releaseBody, "${{ github.ref_name }}") {
		t.Error("release body must omit commit subjects and use the tag from the environment")
	}
}
