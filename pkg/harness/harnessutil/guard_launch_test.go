//go:build !windows

package harnessutil

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/guardlaunch"
	"github.com/digitallysavvy/go-ai/pkg/providerutils"
)

type ordinaryOnlySandbox struct {
	providerutils.SandboxSession
	calls int
}

func (s *ordinaryOnlySandbox) Run(context.Context, providerutils.SandboxProcessOptions) (providerutils.SandboxRunResult, error) {
	s.calls++
	return providerutils.SandboxRunResult{}, nil
}

func (s *ordinaryOnlySandbox) Spawn(context.Context, providerutils.SandboxProcessOptions) (providerutils.SandboxProcess, error) {
	s.calls++
	return nil, nil
}

func (s *ordinaryOnlySandbox) WriteTextFile(_ context.Context, opts providerutils.SandboxWriteTextFileOptions) error {
	s.calls++
	return os.WriteFile(opts.Path, []byte(opts.Content), 0o600)
}

func TestGuardOperationsRequireCleanLaunch(t *testing.T) {
	s := &ordinaryOnlySandbox{}
	dir := filepath.ToSlash(t.TempDir())
	target := dir + "/ordinary"
	if err := os.WriteFile(target, []byte("original"), 0o600); err != nil {
		t.Fatal(err)
	}
	entries := []string{".fx"}
	decision := IsSandboxWriteProtectedPathOptions{Sandbox: s, WorkDir: dir, Paths: []string{target}, WriteProtectedPaths: entries}
	if got, err := IsSandboxWriteProtectedPath(t.Context(), decision); err != nil || !got {
		t.Fatalf("protection = %v, %v", got, err)
	}
	if got, err := GuardedWriteSupported(t.Context(), s); got || !errors.Is(err, guardlaunch.ErrUnsupported) {
		t.Fatalf("support = %v, %v", got, err)
	}
	if _, err := GuardedWriteFileSize(t.Context(), s, target); !errors.Is(err, guardlaunch.ErrUnsupported) {
		t.Fatalf("size error = %v", err)
	}
	if got, err := GuardedWriteReplaceable(t.Context(), s, target); got || !errors.Is(err, guardlaunch.ErrUnsupported) {
		t.Fatalf("replaceability = %v, %v", got, err)
	}
	opts := GuardedWriteOptions{Sandbox: s, WorkDir: dir, Path: target, Content: "replacement", WriteProtectedPaths: entries}
	if err := GuardedWriteTextFile(t.Context(), opts); !errors.Is(err, ErrWriteProtectedPath) {
		t.Fatalf("write decision error = %v", err)
	}
	if err := guardedWriteTextFile(t.Context(), opts, true); !errors.Is(err, guardlaunch.ErrUnsupported) {
		t.Fatalf("guard script error = %v", err)
	}
	if content, err := os.ReadFile(target); err != nil || string(content) != "original" || s.calls != 0 {
		t.Fatalf("target = %q, err = %v, ordinary calls = %d", content, err, s.calls)
	}
}
