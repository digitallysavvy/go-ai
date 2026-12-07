package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

// CI and the nightly full gate run every test with -race. A test that a -race
// binary skips or reduces (a file with a `race` / `!race` build tag) would run
// nowhere, so the nightly workflow must run the packages that have such a file
// in a job without -race, and must derive the list from the build tags.
func TestR112infraRaceDeferredTestsRunWithoutRaceNightly(t *testing.T) {
	b, err := os.ReadFile(filepath.Join("..", "..", "workflows", "nightly.yml"))
	if err != nil {
		t.Fatal(err)
	}
	var wf struct {
		Jobs map[string]struct {
			Steps []struct {
				Run string `yaml:"run"`
			} `yaml:"steps"`
		} `yaml:"jobs"`
	}
	if err := yaml.Unmarshal(b, &wf); err != nil {
		t.Fatal(err)
	}
	job, ok := wf.Jobs["test-norace"]
	if !ok {
		t.Fatal("nightly.yml has no test-norace job: tests that a -race binary skips run nowhere")
	}
	var script string
	for _, s := range job.Steps {
		script += s.Run + "\n"
	}
	if !strings.Contains(script, `go:build !?race`) {
		t.Error("test-norace does not derive its packages from the race / !race build tags")
	}
	if !strings.Contains(script, "go test") || strings.Contains(script, "-race") {
		t.Error("test-norace must run go test without -race")
	}
}
