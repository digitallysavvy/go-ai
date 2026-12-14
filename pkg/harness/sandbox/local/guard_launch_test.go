//go:build !windows

package local

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/harness"
	"github.com/digitallysavvy/go-ai/pkg/internal/guardlaunch"
	"github.com/digitallysavvy/go-ai/pkg/providerutils"
)

func TestLocalGuardLaunchStartsClean(t *testing.T) {
	if _, err := os.Stat("/bin/bash"); os.IsNotExist(err) {
		t.Skip("system bash unavailable")
	}
	root := t.TempDir()
	startup := filepath.Join(root, "startup")
	if err := os.WriteFile(startup, []byte("printf startup >&2\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("BASH_ENV", startup)
	t.Setenv("BASH_FUNC_foreign%%", "() { printf foreign; }")
	t.Setenv("SHELLOPTS", "xtrace")
	t.Setenv("PS4", "+ startup trace marker ")
	t.Setenv("LC_MESSAGES", "POSIX")
	p := NewProvider(Options{RootDir: root, Shell: "/bin/bash", Env: map[string]string{
		"PATH": root, "LC_ALL": "POSIX", "ENV": startup, "GUARD_TEST_AMBIENT": "ambient",
	}})
	s, err := p.CreateSession(t.Context(), harness.CreateSandboxSessionOptions{})
	if err != nil {
		t.Fatal(err)
	}
	ordinary, err := s.Run(t.Context(), providerutils.SandboxProcessOptions{Command: "printf ordinary"})
	if err != nil || ordinary.Stdout != "ordinary" || !strings.Contains(ordinary.Stderr, "startup") {
		t.Fatalf("ordinary launch result = %+v, %v", ordinary, err)
	}
	const command = `declare -F foreign >&2; printf "%s|%s|%s|%s|%s|%s\n" "$PATH" "$LC_ALL" "${LC_MESSAGES-unset}" "${BASH_ENV-unset}" "${ENV-unset}" "${GUARD_TEST_AMBIENT-unset}"; pwd -P; exit 7`
	physicalDir, err := filepath.EvalSymlinks(s.DefaultWorkingDirectory())
	if err != nil {
		t.Fatal(err)
	}
	want := "/usr/bin:/bin|C|unset|unset|unset|unset\n" + physicalDir + "\n"
	for name, session := range map[string]providerutils.SandboxSession{"network": s, "restricted": s.Restricted()} {
		t.Run(name, func(t *testing.T) {
			result, err := guardlaunch.Run(t.Context(), session, command)
			if err != nil || result.Stdout != want || result.Stderr != "" || result.ExitCode != 7 {
				t.Fatalf("guard result = %+v, %v; want stdout %q, no stderr, and exit 7", result, err, want)
			}
		})
	}
}

func TestLocalGuardLaunchRespectsCustomShell(t *testing.T) {
	root := t.TempDir()
	shell := filepath.Join(root, "policy-shell")
	if err := os.WriteFile(shell, []byte("#!/bin/sh\nprintf denied >&2\nexit 42\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	s, err := NewProvider(Options{RootDir: root, Shell: shell}).CreateSession(t.Context(), harness.CreateSandboxSessionOptions{})
	if err != nil {
		t.Fatal(err)
	}
	ordinary, err := s.Run(t.Context(), providerutils.SandboxProcessOptions{Command: "printf ordinary"})
	if err != nil || ordinary.ExitCode != 42 || ordinary.Stderr != "denied" {
		t.Fatalf("ordinary result = %+v, %v", ordinary, err)
	}
	for _, session := range []providerutils.SandboxSession{s, s.Restricted()} {
		if _, err := guardlaunch.Run(t.Context(), session, "printf forbidden"); !errors.Is(err, guardlaunch.ErrUnsupported) {
			t.Errorf("%T: guard launch error = %v", session, err)
		}
	}
}
