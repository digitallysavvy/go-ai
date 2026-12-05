//go:build !windows

package harnessutil

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/providerutils"
)

// The size limit of a guarded write: the base64 form of the content must fit
// 90,000 characters (67,500 bytes); a negative size never fits.
// Kills write_protected_guard.go GuardedWriteSizeFits `n >= 0 && ...` mutants.
func TestR116mutGuardedWriteSizeFits(t *testing.T) {
	for n, want := range map[int]bool{-1: false, -67500: false, 0: true, 1: true, 67499: true, 67500: true, 67501: false, 90000: false} {
		if got := GuardedWriteSizeFits(n); got != want {
			t.Errorf("GuardedWriteSizeFits(%d) = %v, want %v", n, got, want)
		}
	}
	if !GuardedWriteContentFits(strings.Repeat("a", 67500)) || GuardedWriteContentFits(strings.Repeat("a", 67501)) {
		t.Error("GuardedWriteContentFits boundary")
	}
}

// GuardedWriteFileSize reads the size from the script's output: only the
// prefix and plain digits (at most 15) with exit 0 count; anything else, and a
// path that is not one absolute line, is an error and the script is not run.
// Kills write_protected_guard.go GuardedWriteFileSize guard / `||` / bound mutants.
func TestR116mutGuardedWriteFileSize(t *testing.T) {
	const prefix = "go-ai-size:"
	run := func(res providerutils.SandboxRunResult, err error) (int64, int32, error) {
		sb := &r115guardFake{run: func(context.Context, string) (providerutils.SandboxRunResult, error) { return res, err }}
		n, e := GuardedWriteFileSize(context.Background(), sb, "/work/f.txt")
		return n, sb.runs.Load(), e
	}
	for name, c := range map[string]struct {
		res  providerutils.SandboxRunResult
		want int64
		ok   bool
	}{
		"zero":                 {providerutils.SandboxRunResult{Stdout: prefix + "0"}, 0, true},
		"number":               {providerutils.SandboxRunResult{Stdout: prefix + "12345"}, 12345, true},
		"trailing newline":     {providerutils.SandboxRunResult{Stdout: prefix + "7\n"}, 7, true},
		"15 digits":            {providerutils.SandboxRunResult{Stdout: prefix + "999999999999999"}, 999999999999999, true},
		"16 digits":            {providerutils.SandboxRunResult{Stdout: prefix + "1000000000000000"}, 0, false},
		"exit code":            {providerutils.SandboxRunResult{Stdout: prefix + "5", ExitCode: 1}, 0, false},
		"no prefix":            {providerutils.SandboxRunResult{Stdout: "5"}, 0, false},
		"prefix in the middle": {providerutils.SandboxRunResult{Stdout: "x" + prefix + "5"}, 0, false},
		"no digits":            {providerutils.SandboxRunResult{Stdout: prefix}, 0, false},
		"newline only":         {providerutils.SandboxRunResult{Stdout: prefix + "\n"}, 0, false},
		"sign":                 {providerutils.SandboxRunResult{Stdout: prefix + "-5"}, 0, false},
		"letters":              {providerutils.SandboxRunResult{Stdout: prefix + "5x"}, 0, false},
		"two lines":            {providerutils.SandboxRunResult{Stdout: prefix + "5\n6"}, 0, false},
		"empty":                {providerutils.SandboxRunResult{}, 0, false},
	} {
		n, runs, err := run(c.res, nil)
		if (err == nil) != c.ok || n != c.want || runs != 1 {
			t.Errorf("%s: %d %v (runs %d), want %d ok=%v", name, n, err, runs, c.want, c.ok)
		}
	}
	if _, _, err := run(providerutils.SandboxRunResult{Stdout: prefix + "5"}, errors.New("transport")); err == nil {
		t.Error("a Run error must be an error, not a size")
	}
	for _, path := range []string{"relative/f", "", "/work/a\nb"} {
		sb := &r115guardFake{run: func(context.Context, string) (providerutils.SandboxRunResult, error) {
			return providerutils.SandboxRunResult{Stdout: prefix + "5"}, nil
		}}
		if _, err := GuardedWriteFileSize(context.Background(), sb, path); err == nil || sb.runs.Load() != 0 {
			t.Errorf("path %q: err %v, runs %d: nothing may be run for it", path, err, sb.runs.Load())
		}
	}
}

type r116mutSandbox struct {
	providerutils.SandboxSession
	runs, writes int
	runErr       error
	wrote        providerutils.SandboxWriteTextFileOptions
}

func (s *r116mutSandbox) Run(context.Context, providerutils.SandboxProcessOptions) (providerutils.SandboxRunResult, error) {
	s.runs++
	return providerutils.SandboxRunResult{}, s.runErr
}

func (s *r116mutSandbox) WriteTextFile(_ context.Context, o providerutils.SandboxWriteTextFileOptions) error {
	s.writes++
	s.wrote = o
	return nil
}

// The preconditions of a guarded write run before any command: invalid
// protected entries, a path that is not a normalized path below the working
// directory, content over the limit and a failing decision all refuse with
// nothing run and nothing written; with no protected paths the ordinary file
// write is used.
// Kills write_protected_guard.go guardedWriteTextFile guard / bound mutants.
func TestR116mutGuardedWritePreconditions(t *testing.T) {
	entries := []string{".fx"}
	write := func(opts GuardedWriteOptions) (*r116mutSandbox, error) {
		sb := &r116mutSandbox{runErr: errors.New("decision transport failure")}
		opts.Sandbox = sb
		return sb, GuardedWriteTextFile(context.Background(), opts)
	}
	for name, opts := range map[string]GuardedWriteOptions{
		"absolute entry":          {WorkDir: "/work", Path: "/work/a", Content: "x", WriteProtectedPaths: []string{"/abs"}},
		"entry with ..":           {WorkDir: "/work", Path: "/work/a", Content: "x", WriteProtectedPaths: []string{"a/../b"}},
		"empty entry":             {WorkDir: "/work", Path: "/work/a", Content: "x", WriteProtectedPaths: []string{""}},
		"path outside":            {WorkDir: "/work", Path: "/other/a", Content: "x", WriteProtectedPaths: entries},
		"path is the working dir": {WorkDir: "/work", Path: "/work", Content: "x", WriteProtectedPaths: entries},
		"root":                    {WorkDir: "/", Path: "/", Content: "x", WriteProtectedPaths: entries},
		"relative working dir":    {WorkDir: "work", Path: "/work/a", Content: "x", WriteProtectedPaths: entries},
		"not normalized":          {WorkDir: "/work", Path: "/work/a/../b", Content: "x", WriteProtectedPaths: entries},
		"too large":               {WorkDir: "/work", Path: "/work/a", Content: strings.Repeat("a", 67501), WriteProtectedPaths: entries},
	} {
		sb, err := write(opts)
		if err == nil || sb.runs != 0 || sb.writes != 0 {
			t.Errorf("%s: err %v, runs %d, writes %d", name, err, sb.runs, sb.writes)
		}
	}
	if _, err := write(GuardedWriteOptions{WorkDir: "/work", Path: "/work/a", Content: strings.Repeat("a", 67501), WriteProtectedPaths: entries}); !errors.Is(err, ErrGuardedWriteTooLarge) {
		t.Errorf("too large: %v", err)
	}
	// Exactly at the limit the size check passes and the decision runs; its failure
	// is a refusal that needs approval (fail closed), and nothing is written.
	sb, err := write(GuardedWriteOptions{WorkDir: "/work", Path: "/work/a", Content: strings.Repeat("a", 67500), WriteProtectedPaths: entries})
	if err == nil || errors.Is(err, ErrGuardedWriteTooLarge) || sb.runs != 1 || sb.writes != 0 || !errors.Is(err, ErrWriteProtectedPath) {
		t.Errorf("at the limit: err %v, runs %d, writes %d", err, sb.runs, sb.writes)
	}
	// No protected paths: the ordinary write, no command.
	sb, err = write(GuardedWriteOptions{WorkDir: "/work", Path: "/work/a", Content: "hello"})
	if err != nil || sb.runs != 0 || sb.writes != 1 || sb.wrote.Path != "/work/a" || sb.wrote.Content != "hello" {
		t.Errorf("no protected paths: err %v, runs %d, writes %d, %+v", err, sb.runs, sb.writes, sb.wrote)
	}
}

// Exit 16 says that nothing was written at the name and carries the tool's
// message; it is not the generic failure.
// Kills write_protected_guard.go guardedWriteOutcome `case guardedWriteExitToolFailed`.
func TestR116mutGuardedWriteOutcomeToolFailedText(t *testing.T) {
	err := guardedWriteOutcome("/work/a", providerutils.SandboxRunResult{ExitCode: guardedWriteExitToolFailed, Stderr: " boom \n"}, nil)
	if err == nil || !strings.Contains(err.Error(), "failed before anything was written at that name: boom") {
		t.Errorf("%v", err)
	}
}
