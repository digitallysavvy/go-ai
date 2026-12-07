package harnessutil

import (
	"os/exec"
	"strings"
	"testing"
)

// The guarded write runs the bash found on PATH (the local test sandbox uses
// the host's). Record its version in the test log so a CI run shows which
// bash the guard rows ran on (bash 3.2 and bash 5 differ in noclobber and in
// how pwd caches the working directory).
func TestR115integGuardBashVersion(t *testing.T) {
	path, err := exec.LookPath("bash")
	if err != nil {
		t.Skipf("no bash on PATH: the guard rows skip here too (%v)", err)
	}
	out, err := exec.Command(path, "--version").Output()
	if err != nil {
		t.Fatalf("%s --version: %v", path, err)
	}
	first, _, _ := strings.Cut(string(out), "\n")
	if !strings.Contains(first, "bash") {
		t.Fatalf("%s --version printed %q", path, first)
	}
	t.Logf("guard bash: %s: %s", path, strings.TrimSpace(first))
}
