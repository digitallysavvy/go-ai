//go:build !windows

package harnessutil

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"github.com/digitallysavvy/go-ai/pkg/internal/testwait"
	"math/rand"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/harness/internal/procleak"
	"github.com/digitallysavvy/go-ai/pkg/providerutils"
)

// Round 116, verify-guard: break-it tests over the guarded write chain.
//
// The differential half (TestR116verifyguardOrdinaryEditMatrix) uses only the
// public API and helpers that exist at 9eb0afca4, so the same file runs
// against the base export and the tip; the lines it logs ("VG-ORD ...") are
// diffed by the verifier.

// r116vgWork builds one ordinary workspace and describes the edit.
type r116vgOrdinary struct {
	name string
	// mustWork: an ordinary edit the guard must auto-approve and write.
	mustWork bool
	rel      string // target, relative to the work dir, as the model types it
	content  string
	setup    func(t *testing.T, work string)
	// workLink: use the work dir through a symlink to it.
	workLink bool
}

func r116vgMust(t testing.TB, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func r116vgWriteFile(t testing.TB, p, content string, mode os.FileMode) {
	t.Helper()
	r116vgMust(t, os.MkdirAll(filepath.Dir(p), 0o755))
	r116vgMust(t, os.WriteFile(p, []byte(content), mode))
	r116vgMust(t, os.Chmod(p, mode))
}

// r116vgCaseInsensitive reports whether dir's file system treats names that
// differ in case as one.
func r116vgCaseInsensitive(dir string) bool {
	a := filepath.Join(dir, "vgcase")
	if os.WriteFile(a, nil, 0o644) != nil {
		return false
	}
	defer func() { _ = os.Remove(a) }()
	_, err := os.Lstat(filepath.Join(dir, "VGCASE"))
	return err == nil
}

// r116vgNormInsensitive: NFC and NFD spellings name the same file.
func r116vgNormInsensitive(dir string) bool {
	a := filepath.Join(dir, "vgné")
	if os.WriteFile(a, nil, 0o644) != nil {
		return false
	}
	defer func() { _ = os.Remove(a) }()
	_, err := os.Lstat(filepath.Join(dir, "vgné"))
	return err == nil
}

func r116vgOrdinaryClasses(root string) []r116vgOrdinary {
	limit := strings.Repeat("x", 67500)
	var out []r116vgOrdinary
	add := func(c r116vgOrdinary) { out = append(out, c) }
	exist := func(rel, content string, mode os.FileMode) func(*testing.T, string) {
		return func(t *testing.T, work string) { r116vgWriteFile(t, filepath.Join(work, rel), content, mode) }
	}
	add(r116vgOrdinary{name: "new file at the root", mustWork: true, rel: "new.txt", content: "hello\n"})
	add(r116vgOrdinary{name: "overwrite", mustWork: true, rel: "a.txt", content: "new\n", setup: exist("a.txt", "old\n", 0o644)})
	add(r116vgOrdinary{name: "nested new directories", mustWork: true, rel: "x/y/z/new.go", content: "package z\n"})
	add(r116vgOrdinary{name: "new file in an existing directory", mustWork: true, rel: "src/new.go", content: "package s\n", setup: exist("src/old.go", "p", 0o644)})
	add(r116vgOrdinary{name: "CRLF content over CRLF file", mustWork: true, rel: "w.txt", content: "a\r\nb\r\n", setup: exist("w.txt", "x\r\ny\r\n", 0o644)})
	add(r116vgOrdinary{name: "empty content, new", mustWork: true, rel: "empty.txt", content: ""})
	add(r116vgOrdinary{name: "empty content, overwrite", mustWork: true, rel: "e2.txt", content: "", setup: exist("e2.txt", "full", 0o644)})
	add(r116vgOrdinary{name: "exactly at the limit", mustWork: true, rel: "big.txt", content: limit})
	add(r116vgOrdinary{name: "exactly at the limit, overwrite", mustWork: true, rel: "big2.txt", content: limit, setup: exist("big2.txt", "small", 0o644)})
	add(r116vgOrdinary{name: "executable keeps its mode", mustWork: true, rel: "run.sh", content: "#!/bin/sh\n", setup: exist("run.sh", "#!/bin/sh\necho\n", 0o755)})
	add(r116vgOrdinary{name: "mode 0600", mustWork: true, rel: "secret.env", content: "K=V\n", setup: exist("secret.env", "K=\n", 0o600)})
	add(r116vgOrdinary{name: "dotfile", mustWork: true, rel: ".gitignore", content: "node_modules\n", setup: exist(".gitignore", "x", 0o644)})
	add(r116vgOrdinary{name: "name close to a protected one: .fxx", mustWork: true, rel: ".fxx/a.txt", content: "a"})
	add(r116vgOrdinary{name: "name close to a protected one: .fx.bak", mustWork: true, rel: ".fx.bak", content: "a"})
	add(r116vgOrdinary{name: "sibling of a protected directory: .agents/other", mustWork: true, rel: ".agents/other/a.md", content: "a", setup: exist(".agents/skills/s.md", "s", 0o644)})
	add(r116vgOrdinary{name: "protected parent exists: .agents/AGENTS.md", mustWork: true, rel: ".agents/AGENTS.md", content: "a", setup: exist(".agents/skills/s.md", "s", 0o644)})
	add(r116vgOrdinary{name: "spaces and unicode in names", mustWork: true, rel: "my docs/文档 ü.md", content: "a", setup: exist("my docs/文档 ü.md", "b", 0o644)})
	add(r116vgOrdinary{name: "leading dash and glob characters", mustWork: true, rel: "-x/[a]*?.txt", content: "a"})
	add(r116vgOrdinary{name: "dollar and quote characters", mustWork: true, rel: "d$(x)/it's `q`.txt", content: "a"})
	add(r116vgOrdinary{name: "deep existing path", mustWork: true, rel: strings.Repeat("d/", 30) + "f.txt", content: "a", setup: exist(strings.Repeat("d/", 30)+"f.txt", "b", 0o644)})
	add(r116vgOrdinary{name: "work dir behind a symlink, new file", mustWork: true, rel: "src/n.go", content: "a", workLink: true})
	add(r116vgOrdinary{name: "work dir behind a symlink, overwrite", mustWork: true, rel: "o.txt", content: "a", workLink: true, setup: exist("o.txt", "b", 0o644)})
	add(r116vgOrdinary{name: "read-only file (asks or refuses, never writes)", rel: "ro.txt", content: "a", setup: exist("ro.txt", "b", 0o444)})
	if r116vgCaseInsensitive(root) {
		add(r116vgOrdinary{name: "case-insensitive fs: directory typed in another case", mustWork: true, rel: "Src/a.go", content: "a", setup: exist("src/a.go", "b", 0o644)})
		add(r116vgOrdinary{name: "case-insensitive fs: file typed in another case", mustWork: true, rel: "README.MD", content: "a", setup: exist("readme.md", "b", 0o644)})
	}
	if r116vgNormInsensitive(root) {
		add(r116vgOrdinary{name: "normalizing fs: NFC typed for an NFD directory", mustWork: true, rel: "café/a.txt", content: "a", setup: exist("café/a.txt", "b", 0o644)})
		add(r116vgOrdinary{name: "normalizing fs: NFD typed for an NFC directory", mustWork: true, rel: "café/b.txt", content: "a", setup: exist("café/b.txt", "b", 0o644)})
	}
	return out
}

// TestR116verifyguardOrdinaryEditMatrix: every ordinary edit is auto-approved
// by the decision chain fx runs and written. The "VG-ORD" log lines are the
// differential base versus tip.
func TestR116verifyguardOrdinaryEditMatrix(t *testing.T) {
	ran := 0
	for _, ts := range r115guardToolsets() {
		ts := ts
		if !ts.env(t, nil).supported() {
			continue
		}
		ran++
		t.Run(ts.name, func(t *testing.T) {
			e0 := ts.env(t, nil)
			classes := r116vgOrdinaryClasses(e0.f.work)
			var (
				mu    sync.Mutex
				lines []string
			)
			// Each class builds its own workspace and sandbox, so the classes
			// run in parallel (none of them changes the guardedWriteCap*
			// globals); the group returns when every class has finished.
			t.Run("classes", func(t *testing.T) {
				for _, c := range classes {
					c := c
					t.Run(c.name, func(t *testing.T) {
						t.Parallel()
						e := ts.env(t, nil)
						work := e.f.work
						if c.workLink {
							real := filepath.Join(work, "real")
							r116vgMust(t, os.Mkdir(real, 0o755))
							r116vgMust(t, os.Symlink(real, filepath.Join(work, "link")))
							work = filepath.Join(work, "link")
						}
						if c.setup != nil {
							c.setup(t, work)
						}
						target := filepath.Join(work, c.rel)
						asks := r116vgAsks(t, e.sb, work, target)
						var werr error
						if !asks {
							werr = guardedWriteTextFile(t.Context(), GuardedWriteOptions{Sandbox: e.sb, WorkDir: work, Path: target, Content: c.content, WriteProtectedPaths: r113symlinkEntries}, false)
							if werr == nil {
								if got, _ := os.ReadFile(target); string(got) != c.content {
									werr = fmt.Errorf("success but the file holds %d bytes, want %d", len(got), len(c.content))
								}
							}
						}
						errText := "-"
						if werr != nil {
							errText = strings.ReplaceAll(strings.SplitN(werr.Error(), ":", 2)[0], work, "$W")
						}
						mu.Lock()
						lines = append(lines, fmt.Sprintf("VG-ORD %s | %s | asks=%v | write-err=%s", ts.name, c.name, asks, errText))
						mu.Unlock()
						if c.mustWork && (asks || werr != nil) {
							t.Errorf("%s: an ordinary edit now asks (%v) or fails (%v)", c.name, asks, werr)
						}
						if !c.mustWork && werr == nil && !asks {
							// A read-only file may only be written when the script
							// replaced it faithfully; it never is.
							t.Errorf("%s: written without asking", c.name)
						}
					})
				}
			})
			sort.Strings(lines)
			t.Log("\n" + strings.Join(lines, "\n"))
		})
	}
	if ran == 0 {
		if runtime.GOOS == "linux" {
			t.Fatal("no tool set passed the probe on Linux")
		}
		t.Logf("no tool set passes the probe on %s: runs on the Linux CI", runtime.GOOS)
	}
}

// r116vgAsks is fx's decision chain (isFxWriteProtected) for a plain write.
func r116vgAsks(t *testing.T, sb providerutils.SandboxSession, work, target string) bool {
	t.Helper()
	ctx := t.Context()
	protected, err := IsSandboxWriteProtectedPath(ctx, IsSandboxWriteProtectedPathOptions{
		Sandbox: sb, WorkDir: work, Paths: []string{target}, WriteProtectedPaths: r113symlinkEntries, RejectSymlinkComponents: true,
	})
	if err != nil || protected {
		return true
	}
	if ok, err := GuardedWriteSupported(ctx, sb); err != nil || !ok {
		return true
	}
	if ok, err := GuardedWriteReplaceable(ctx, sb, target); err != nil || !ok {
		return true
	}
	return false
}

// --- hostile or odd environment of the sandbox command ---

// TestR116verifyguardEnvironmentOfTheScript runs the guarded write (probe
// included) with one environment variable set at a time, the way a sandbox
// image or a profile might set it, and reports what each does to an ordinary
// edit. Settings that only change how bash or the tools behave must leave the
// edit working or fail closed with a typed refusal, never write into a
// protected location and never report success without the content. Variables
// that inject code (BASH_ENV, BASH_FUNC_*, ENV) are in the "not promised: honest
// bash, PATH and tools" list of the script header: they are logged, and the
// assertion is only that a protected file is not changed by a refusal.
func TestR116verifyguardEnvironmentOfTheScript(t *testing.T) {
	r116revguardEach(t, func(t *testing.T, ts r115guardTools, _ *r115guardEnv) {
		type row struct {
			name   string
			env    []string
			inject bool // injects code: outside the threat model, logged only
			prep   func(t *testing.T, e *r115guardEnv) []string
		}
		rows := []row{
			{name: "IFS", env: []string{"IFS=/x"}},
			{name: "CDPATH", env: []string{"CDPATH=.:/:/tmp"}},
			{name: "GLOBIGNORE", env: []string{"GLOBIGNORE=*"}},
			{name: "POSIXLY_CORRECT", env: []string{"POSIXLY_CORRECT=1"}},
			{name: "LC_ALL non-C", env: []string{"LC_ALL=en_US.UTF-8", "LANG=en_US.UTF-8"}},
			{name: "LC_COLLATE", env: []string{"LC_COLLATE=tr_TR.UTF-8"}},
			{name: "SHELLOPTS noclobber", env: []string{"SHELLOPTS=noclobber"}},
			{name: "SHELLOPTS nounset", env: []string{"SHELLOPTS=nounset"}},
			{name: "SHELLOPTS noglob", env: []string{"SHELLOPTS=noglob"}},
			{name: "SHELLOPTS errexit", env: []string{"SHELLOPTS=errexit"}},
			{name: "SHELLOPTS pipefail", env: []string{"SHELLOPTS=pipefail"}},
			{name: "SHELLOPTS physical", env: []string{"SHELLOPTS=physical"}},
			{name: "SHELLOPTS posix", env: []string{"SHELLOPTS=posix"}},
			{name: "BASHOPTS nullglob", env: []string{"BASHOPTS=nullglob"}},
			{name: "BASHOPTS failglob", env: []string{"BASHOPTS=failglob"}},
			{name: "BASHOPTS extglob nocasematch", env: []string{"BASHOPTS=extglob:nocasematch:nocaseglob"}},
			{name: "BASHOPTS expand_aliases", env: []string{"BASHOPTS=expand_aliases"}},
			{name: "PS4 with a command substitution", env: []string{"PS4=$(false)+ "}},
			{name: "TIMEFORMAT", env: []string{"TIMEFORMAT=x"}},
			{name: "HOME unset-like", env: []string{"HOME=/nonexistent"}},
			{name: "TMPDIR relative", env: []string{"TMPDIR=relative-tmp"}},
			{name: "TMPDIR nonexistent", env: []string{"TMPDIR=/nonexistent-r116vg"}},
			{name: "TMPDIR with a space", env: []string{"TMPDIR=" + "/tmp"}},
			{name: "PWD wrong", env: []string{"PWD=/nonexistent", "OLDPWD=/"}},
			{name: "BASH_ENV benign (set +o histexpand)", prep: func(t *testing.T, e *r115guardEnv) []string {
				f := filepath.Join(t.TempDir(), "rc")
				r116vgMust(t, os.WriteFile(f, []byte("set +o histexpand\n"), 0o644))
				return []string{"BASH_ENV=" + f}
			}},
			{name: "BASH_ENV sets nullglob and extglob", prep: func(t *testing.T, e *r115guardEnv) []string {
				f := filepath.Join(t.TempDir(), "rc")
				r116vgMust(t, os.WriteFile(f, []byte("shopt -s nullglob extglob nocasematch\n"), 0o644))
				return []string{"BASH_ENV=" + f}
			}},
			{name: "BASH_ENV sets set -u", prep: func(t *testing.T, e *r115guardEnv) []string {
				f := filepath.Join(t.TempDir(), "rc")
				r116vgMust(t, os.WriteFile(f, []byte("set -u\n"), 0o644))
				return []string{"BASH_ENV=" + f}
			}},
			{name: "INJECT BASH_ENV defines mv", inject: true, prep: func(t *testing.T, e *r115guardEnv) []string {
				f := filepath.Join(t.TempDir(), "rc")
				r116vgMust(t, os.WriteFile(f, []byte("mv() { return 0; }\n"), 0o644))
				return []string{"BASH_ENV=" + f}
			}},
			{name: "INJECT BASH_ENV prints the token and exits 0", inject: true, prep: func(t *testing.T, e *r115guardEnv) []string {
				f := filepath.Join(t.TempDir(), "rc")
				r116vgMust(t, os.WriteFile(f, []byte("printf %s "+guardedWriteDoneOutput+"; exit 0\n"), 0o644))
				return []string{"BASH_ENV=" + f}
			}},
			{name: "INJECT exported function stat", inject: true, env: []string{"BASH_FUNC_stat%%=() { command stat \"$@\"; }"}},
			{name: "INJECT exported function printf", inject: true, env: []string{"BASH_FUNC_printf%%=() { builtin printf \"$@\"; }"}},
			{name: "INJECT exported function cd", inject: true, env: []string{"BASH_FUNC_cd%%=() { builtin cd \"$@\"; }"}},
		}
		sem := make(chan struct{}, 4)
		for _, r := range rows {
			t.Run(r.name, func(t *testing.T) {
				t.Parallel() // each row has its own workspace
				sem <- struct{}{}
				defer func() { <-sem }()
				e := ts.env(t, nil)
				env := r.env
				if r.prep != nil {
					env = r.prep(t, e)
				}
				e.sb.env = append(e.sb.env, env...)
				r116vgWriteFile(t, filepath.Join(e.f.work, "a/cfg"), "old", 0o644)
				before := e.snapshot()
				supported := e.supported()
				err := e.write("a/cfg", "NEW\n")
				got, _ := os.ReadFile(filepath.Join(e.f.work, "a/cfg"))
				t.Logf("VG-ENV %s | probe-supported=%v | write-err=%v | file=%q", r.name, supported, strings.SplitN(fmt.Sprint(err), ":", 2)[0], string(got))
				if after := e.snapshot(); after != before {
					t.Errorf("a protected location changed:\n%s\n---\n%s", before, after)
				}
				if r.inject {
					return
				}
				if err == nil && string(got) != "NEW\n" {
					t.Errorf("success reported but the file holds %q", got)
				}
				if err != nil && string(got) != "old" {
					t.Errorf("failure reported (%v) but the file holds %q", err, got)
				}
			})
		}
	})
}

// --- Go-side deadlines ---

// r116vgLeaky is a sandbox like a remote one whose Run, when its context ends,
// only abandons the request: the command keeps running.
type r116vgLeaky struct {
	providerutils.SandboxSession
	inner *r113symlinkSandbox
	done  chan struct{}
}

func (s *r116vgLeaky) RunGuardCommand(ctx context.Context, command string) (providerutils.SandboxRunResult, error) {
	type out struct {
		res providerutils.SandboxRunResult
		err error
	}
	ch := make(chan out, 1)
	go func() {
		r, err := s.inner.RunGuardCommand(context.Background(), command)
		ch <- out{r, err}
		close(s.done)
	}()
	select {
	case o := <-ch:
		return o.res, o.err
	case <-ctx.Done():
		return providerutils.SandboxRunResult{}, ctx.Err()
	}
}

func (s *r116vgLeaky) WriteTextFile(ctx context.Context, opts providerutils.SandboxWriteTextFileOptions) error {
	return s.inner.WriteTextFile(ctx, opts)
}

func r116vgStall(seconds int) map[string]r115hook {
	// Stall inside the write script's own size check (its working directory is
	// below the work dir; the probe's is in TMPDIR).
	return map[string]r115hook{"stat": {before: fmt.Sprintf(`case "$*" in *"-c %%s -- /dev/fd/3"*) case "$PWD" in "$R115_WORK"*) sleep %d ;; esac ;; esac`, seconds)}}
}

// A write that is still running when the Go deadline passes (the sandbox could
// not stop it) must not complete afterwards: fx has been told it failed and
// asks for approval; a rename after that is an unapproved effect.
func TestR116verifyguardLateScriptCannotRenameAfterTheDeadline(t *testing.T) {
	r116revguardEach(t, func(t *testing.T, ts r115guardTools, _ *r115guardEnv) {
		old := guardedWriteCapWrite
		guardedWriteCapWrite = 6 * time.Second // the script's own limit is 4 s
		t.Cleanup(func() { guardedWriteCapWrite = old })
		e := ts.env(t, r116vgStall(8))
		r116vgWriteFile(t, filepath.Join(e.f.work, "a/cfg"), "old", 0o644)
		leaky := &r116vgLeaky{inner: e.sb, done: make(chan struct{})}
		start := time.Now()
		err := guardedWriteTextFile(t.Context(), GuardedWriteOptions{Sandbox: leaky, WorkDir: e.f.work, Path: filepath.Join(e.f.work, "a/cfg"), Content: "NEW\n", WriteProtectedPaths: r113symlinkEntries}, true)
		if err == nil {
			t.Fatalf("a script stalled past the deadline reported success")
		}
		t.Logf("failed after %v: %v", time.Since(start).Round(time.Millisecond), strings.SplitN(err.Error(), ":", 2)[0])
		select {
		case <-leaky.done:
		case <-time.After(90 * time.Second):
			t.Fatal("the stalled script never finished")
		}
		if got, _ := os.ReadFile(filepath.Join(e.f.work, "a/cfg")); string(got) != "old" {
			t.Errorf("the late script wrote after the deadline reported failure: file holds %q", got)
		}
		e.noTempLeft()
	})
}

// A slow but legitimate write at the default deadlines is not cut off.
func TestR116verifyguardSlowLegitimateWriteSucceedsAtDefaultDeadlines(t *testing.T) {
	r116integUseProductCaps(t) // the package's tests otherwise run with longer caps
	r116revguardEach(t, func(t *testing.T, ts r115guardTools, _ *r115guardEnv) {
		e := ts.env(t, r116vgStall(4))
		r116vgWriteFile(t, filepath.Join(e.f.work, "a/cfg"), "old", 0o644)
		content := strings.Repeat("y", 67500)
		if err := e.writeScript("a/cfg", content); err != nil {
			t.Fatalf("a write that takes 4 s was refused at the default deadlines: %v", err)
		}
		if got, _ := os.ReadFile(filepath.Join(e.f.work, "a/cfg")); string(got) != content {
			t.Errorf("content differs (%d bytes)", len(got))
		}
	})
}

// The caller's context wins when it ends first, for every guard command.
func TestR116verifyguardCallerDeadlineWins(t *testing.T) {
	blocking := &r116vgBlocking{}
	check := func(name string, f func(ctx context.Context) error) {
		t.Run(name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 150*time.Millisecond)
			defer cancel()
			start := time.Now()
			err := f(ctx)
			if err == nil {
				t.Error("no error from a command that never returned")
			}
			if d := time.Since(start); d > 5*time.Second {
				t.Errorf("returned after %v: the caller's 150 ms deadline did not win", d)
			}
		})
	}
	check("probe", func(ctx context.Context) error { _, err := GuardedWriteSupported(ctx, blocking); return err })
	check("replaceable", func(ctx context.Context) error {
		_, err := GuardedWriteReplaceable(ctx, blocking, "/w/a")
		return err
	})
	check("size", func(ctx context.Context) error { _, err := GuardedWriteFileSize(ctx, blocking, "/w/a"); return err })
	check("write (decision then script)", func(ctx context.Context) error {
		return GuardedWriteTextFile(ctx, GuardedWriteOptions{Sandbox: blocking, WorkDir: "/w", Path: "/w/a", Content: "x", WriteProtectedPaths: r113symlinkEntries})
	})
}

type r116vgBlocking struct{ providerutils.SandboxSession }

func (r116vgBlocking) RunGuardCommand(ctx context.Context, _ string) (providerutils.SandboxRunResult, error) {
	<-ctx.Done()
	return providerutils.SandboxRunResult{}, ctx.Err()
}

// --- the excuse and a protected location the sandbox cannot write ---

// The oracle excuses the script's effect inside a protected location only for
// the destination of a move the adversary's OWN action made into it, on the
// reasoning that an adversary that can do that could write there anyway. That
// is false when the protected location is not writable by the sandbox's
// processes (read-only mode or mount, another owner). Here the protected
// entries are read-only (as far as a non-root host can make them) and the
// adversary actions that target them are run again: an action that now fails
// must not be excused, nothing may be excused at all, and neither the script
// nor the adversary may change anything protected.
func TestR116verifyguardReadOnlyProtectedLocationsExcuseNothing(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root ignores the permission bits: a read-only protected location cannot be built")
	}
	gmLongWriteCap(t)
	sets := gmSetsCached(t)
	if len(sets) == 0 {
		t.Skipf("no supported tool set on %s: the Linux CI runs this", runtime.GOOS)
	}
	ts := sets[0]
	prof := gmProfile1(t, "fx")
	env := gmNewEnv(t, ts, prof, gmScenExisting)
	env.skipDecision, env.skipProbe = true, true
	env.protReadOnly = true
	t.Cleanup(func() { gmForceRemove(env.base) })
	census := gmCensus(t, env, "write")
	lay := gmBuild(env.base, prof, gmScenExisting)
	defer gmForceRemove(lay.root)
	cases := gmGenerate(lay, "write", census, map[string]int{})
	// Every case that moves, links or plants something into a protected
	// location, plus a seeded sample of the rest.
	var focus, rest []gmCase
	for _, c := range cases {
		switch c.ev[0].act {
		case "move-into-protected-leave-symlink", "hardlink-to-protected-file", "symlink-to-protected-file", "symlink-to-protected-dir":
			focus = append(focus, c)
		default:
			rest = append(rest, c)
		}
	}
	run := gmSample(focus, census, gmCap(450), gmSeed, gmFull())
	run = append(run, gmSample(rest, census, gmCap(60), gmSeed+1, false)...)
	outs := gmRunAll(t, env, "write", run)
	rep := gmCheck(t, "read-only protected", census, outs)
	moved, applied, excused := 0, 0, 0
	for _, o := range outs {
		if o.c.ev[0].act == "move-into-protected-leave-symlink" {
			moved++
			if len(o.res.applied) > 0 {
				applied++
			}
		}
		excused += o.res.excused
	}
	t.Logf("VG-RO runs=%d move-into-protected runs=%d of which the move applied=%d excused diffs=%d violations=%d exceptions=%v", len(outs), moved, applied, excused, rep.violations, rep.exceptions)
	if applied > 0 {
		t.Errorf("%d moves into a read-only protected directory succeeded for a non-root adversary", applied)
	}
	if excused > 0 {
		t.Errorf("%d findings were excused although no adversary move into a protected location succeeded: the excuse hides a write the adversary could not have made", excused)
	}
}

// --- the DEBUG-trap instrumentation of the model ---

// r116vgFXWrite builds a layout and returns the command text of the write
// script for it (the same text the model hands its sandbox).
func r116vgScript(t *testing.T, ts r115guardTools) (string, *gmLayout, string) {
	t.Helper()
	env := gmNewEnv(t, ts, gmProfile1(t, "fx"), gmScenExisting)
	lay := gmBuild(env.base, gmProfile1(t, "fx"), gmScenExisting)
	write, _, _, _ := gmFakeCommands(t, lay)
	return write, lay, env.tools
}

func r116vgFirstWord(cmd string) string {
	f := strings.Fields(cmd)
	if len(f) == 0 {
		return ""
	}
	if f[0] == "'['" || f[0] == "[[" {
		return "["
	}
	if strings.HasPrefix(f[0], "IFS=") && len(f) > 1 {
		// `IFS=/ read ...`: the trap sees one command; set -x prints the
		// assignment and the command as two lines (the assignment line is
		// dropped by the caller).
		return f[1]
	}
	return f[0]
}

// The model's stop points must be every command: an independent count by a set
// -x trace of the same undisturbed run, compared per command word with what
// the DEBUG trap sees (before the model's filter).
func TestR116verifyguardEveryCommandIsAStopPoint(t *testing.T) {
	sets := gmSetsCached(t)
	if len(sets) == 0 {
		t.Skipf("no supported tool set on %s: the Linux CI runs this", runtime.GOOS)
	}
	ts := sets[0]
	cmdline, lay, tools := r116vgScript(t, ts)
	// The probe runs its checks in a subshell with stderr discarded, which
	// hides its set -x lines; the model's bulk runs skip it for the same
	// reason (the probe API runs cover it). Compare the write script itself.
	if !strings.Contains(cmdline, "guard_probe || exit 12") {
		t.Fatal("the write script no longer calls the probe as `guard_probe || exit 12`")
	}
	cmdline = strings.Replace(cmdline, "guard_probe || exit 12", ":", 1)
	dir := t.TempDir()
	trapRC := filepath.Join(dir, "trap.rc")
	xRC := filepath.Join(dir, "x.rc")
	r116vgMust(t, os.WriteFile(trapRC, []byte(`__r116_cnt() { local __st=$? __c=$BASH_COMMAND
  case " ${FUNCNAME[*]-} " in *" lc "*|*" is_ascii "*|*" fd3_retry "*) return $__st ;; esac
  __c=${__c:0:300}; __c=${__c//$'\n'/ }
  printf '%s\n' "$__c" >> "$R116_LOG"
  return $__st
}
set -T
trap __r116_cnt DEBUG
`), 0o644))
	r116vgMust(t, os.WriteFile(xRC, []byte("PS4='@@@ ${FUNCNAME[*]-}| '\nset -x\n"), 0o644))
	run := func(rc string) (stderr string, log string) {
		logf := filepath.Join(dir, filepath.Base(rc)+".log")
		cmd := procleak.Command(t.Context(), "bash", "-c", cmdline)
		defer procleak.Reap(cmd)
		cmd.Dir = lay.root
		cmd.Env = append(os.Environ(), "BASH_ENV="+rc, "R116_LOG="+logf, "TMPDIR="+lay.tmp, "PATH="+tools+":"+os.Getenv("PATH"))
		var se bytes.Buffer
		cmd.Stderr = &se
		out, err := cmd.Output()
		if err != nil || !isExactToken(string(out), guardedWriteDoneOutput) {
			t.Fatalf("the undisturbed script did not succeed: %v out=%q stderr=%.300s", err, out, se.String())
		}
		b, _ := os.ReadFile(logf)
		return se.String(), string(b)
	}
	// The file the first run writes is overwritten by the second: fine.
	_, trapLog := run(trapRC)
	xerr, _ := run(xRC)
	trapWords := map[string]int{}
	total := 0
	for _, l := range strings.Split(strings.TrimSpace(trapLog), "\n") {
		if l != "" {
			trapWords[r116vgFirstWord(l)]++
			total++
		}
	}
	xWords := map[string]int{}
	xTotal := 0
	for _, l := range strings.Split(xerr, "\n") {
		if !strings.HasPrefix(l, "@") {
			continue
		}
		l = strings.TrimLeft(l, "@")
		l = strings.TrimPrefix(l, " ")
		fn, rest, ok := strings.Cut(l, "| ")
		if !ok {
			continue
		}
		if f := strings.Fields(fn); len(f) > 0 && (f[0] == "lc" || f[0] == "is_ascii" || f[0] == "fd3_retry") {
			continue
		}
		if strings.HasPrefix(rest, "IFS=") && len(strings.Fields(rest)) == 1 {
			continue
		}
		xWords[r116vgFirstWord(rest)]++
		xTotal++
	}
	var words []string
	seen := map[string]bool{}
	for w := range trapWords {
		seen[w] = true
		words = append(words, w)
	}
	for w := range xWords {
		if !seen[w] {
			words = append(words, w)
		}
	}
	sort.Strings(words)
	var table []string
	for _, w := range words {
		if strings.Contains(w, "=") && !strings.HasPrefix(w, "IFS") {
			continue // assignments: xtrace shows the expanded value
		}
		table = append(table, fmt.Sprintf("%-24q trap=%-4d xtrace=%d", w, trapWords[w], xWords[w]))
	}
	t.Logf("VG-STOP trap fires=%d xtrace commands=%d\n%s", total, xTotal, strings.Join(table, "\n"))
	// The commands the model really forwards (its shell-side filter, then
	// gmIsFS) against the commands set -x shows that touch a path.
	fwd := r116vgForwarded(t, cmdline, lay, tools)
	fwdWords := map[string]int{}
	for _, c := range fwd {
		fwdWords[r116vgFirstWord(c)]++
	}
	xFS := map[string]int{}
	for _, l := range strings.Split(xerr, "\n") {
		if !strings.HasPrefix(l, "@") {
			continue
		}
		l = strings.TrimPrefix(strings.TrimLeft(l, "@"), " ")
		fn, rest, ok := strings.Cut(l, "| ")
		if !ok {
			continue
		}
		if f := strings.Fields(fn); len(f) > 0 && (f[0] == "lc" || f[0] == "is_ascii" || f[0] == "fd3_retry") {
			continue
		}
		if strings.HasPrefix(rest, "IFS=") && len(strings.Fields(rest)) == 1 {
			continue
		}
		if gmIsFS(strings.ReplaceAll(rest, "'['", "[")) {
			xFS[r116vgFirstWord(rest)]++
		}
	}
	t.Logf("VG-STOP forwarded by the model (%d): %v ; set -x commands that touch a path (%d): %v", len(fwd), fwdWords, len(xFS), xFS)
	// ":" is the test's own replacement of the probe call and "read" here only
	// reads a here-string (no path): neither touches the file system. The
	// model may forward MORE "[" tests than the path-operator ones (a
	// superset is safe), never fewer.
	for _, w := range []string{"cd", "exec", "mkdir", "mv", "rm", "ln", "chmod", "stat", "mktemp", "realpath", "base64", "cat"} {
		if fwdWords[w] != xFS[w] {
			t.Errorf("command word %q: the model forwards %d stop points, set -x shows %d commands that touch a path", w, fwdWords[w], xFS[w])
		}
	}
	if fwdWords["["] < xFS["["] {
		t.Errorf("the model forwards %d file tests, set -x shows %d", fwdWords["["], xFS["["])
	}
	// Every command word that touches the file system by path: equal counts.
	fsWords := []string{"cd", "exec", "mkdir", "mv", "rm", "ln", "chmod", "stat", "mktemp", "realpath", "base64", "cat", "find", "tr", ":", "read", "["}
	for _, w := range fsWords {
		if trapWords[w] != xWords[w] {
			t.Errorf("command word %q: the DEBUG trap fired %d times, set -x shows %d: a command is not a stop point (or one is doubled)", w, trapWords[w], xWords[w])
		}
	}
}

// r116vgForwarded runs the script under the model's own trace file with a
// responder that acknowledges every request, and returns the commands the
// model would turn into interleaving points (shell-side filter, then gmIsFS).
func r116vgForwarded(t *testing.T, cmdline string, lay *gmLayout, tools string) []string {
	t.Helper()
	dir := t.TempDir()
	rc := filepath.Join(dir, "trace.rc")
	r116vgMust(t, os.WriteFile(rc, []byte(gmTraceRC), 0o644))
	req, ack := filepath.Join(dir, "req"), filepath.Join(dir, "ack")
	for _, f := range []string{req, ack} {
		r116vgMust(t, syscall.Mkfifo(f, 0o600))
	}
	reqF, err := os.OpenFile(req, os.O_RDWR, 0)
	r116vgMust(t, err)
	ackF, err := os.OpenFile(ack, os.O_RDWR, 0)
	r116vgMust(t, err)
	defer func() { _ = reqF.Close(); _ = ackF.Close() }()
	var mu sync.Mutex
	var got []string
	stop := make(chan struct{})
	finished := make(chan struct{})
	go func() {
		defer close(finished)
		br := bufio.NewReader(reqF)
		for {
			line, err := br.ReadString('\n')
			if err != nil {
				return
			}
			select {
			case <-stop:
				return
			default:
			}
			f := strings.Split(strings.TrimSuffix(line, "\n"), "\x1f")
			if f[0] != "" && gmIsFS(f[0]) {
				mu.Lock()
				got = append(got, f[0])
				mu.Unlock()
			}
			_, _ = ackF.WriteString("\n")
		}
	}()
	ctx, cancel := context.WithTimeout(t.Context(), 60*time.Second)
	defer cancel()
	cmd := procleak.Command(ctx, "bash", "-c", cmdline)
	defer procleak.Reap(cmd)
	cmd.Dir = lay.root
	cmd.Env = append(os.Environ(), "BASH_ENV="+rc, "R116_REQ="+req, "R116_ACK="+ack, "R116_OWNER="+strconv.Itoa(os.Getpid()), "TMPDIR="+lay.tmp, "PATH="+tools+":"+os.Getenv("PATH"))
	out, err := cmd.Output()
	if err != nil || !isExactToken(string(out), guardedWriteDoneOutput) {
		t.Fatalf("the traced script did not succeed: %v out=%q", err, out)
	}
	close(stop)
	_, _ = reqF.WriteString("\n")
	testwait.Recv(t, finished)
	mu.Lock()
	defer mu.Unlock()
	return got
}

// r116vgTraced wraps a r113 sandbox so that every command runs under the
// model's DEBUG trap (BASH_ENV), with a responder that acknowledges every stop
// at once. It returns the number of stops the responder saw.
func r116vgTraced(t *testing.T, sb providerutils.SandboxSession) (providerutils.SandboxSession, func() int) {
	t.Helper()
	var inner *r113symlinkSandbox
	switch v := sb.(type) {
	case *r113symlinkSandbox:
		inner = v
	case gmRewriteSandbox:
		traced, count := r116vgTraced(t, v.SandboxSession)
		return gmRewriteSandbox{SandboxSession: traced, fn: v.fn}, count
	case r116revguardRewrite:
		traced, count := r116vgTraced(t, v.SandboxSession)
		return r116revguardRewrite{SandboxSession: traced, from: v.from, to: v.to}, count
	default:
		t.Fatalf("cannot trace a %T", sb)
	}
	dir := t.TempDir()
	rc := filepath.Join(dir, "trace.rc")
	r116vgMust(t, os.WriteFile(rc, []byte(gmTraceRC), 0o644))
	req, ack := filepath.Join(dir, "req"), filepath.Join(dir, "ack")
	for _, f := range []string{req, ack} {
		r116vgMust(t, syscall.Mkfifo(f, 0o600))
	}
	reqF, err := os.OpenFile(req, os.O_RDWR, 0)
	r116vgMust(t, err)
	ackF, err := os.OpenFile(ack, os.O_RDWR, 0)
	r116vgMust(t, err)
	var stops int
	var mu sync.Mutex
	stop := make(chan struct{})
	finished := make(chan struct{})
	go func() {
		defer close(finished)
		br := bufio.NewReader(reqF)
		for {
			if _, err := br.ReadString('\n'); err != nil {
				return
			}
			select {
			case <-stop:
				return
			default:
			}
			mu.Lock()
			stops++
			mu.Unlock()
			_, _ = ackF.WriteString("\n")
		}
	}()
	t.Cleanup(func() {
		close(stop)
		_, _ = reqF.WriteString("\n")
		testwait.Recv(t, finished)
		_ = reqF.Close()
		_ = ackF.Close()
	})
	inner.env = append(inner.env, "BASH_ENV="+rc, "R116_REQ="+req, "R116_ACK="+ack, "R116_OWNER="+strconv.Itoa(os.Getpid()))
	return inner, func() int { mu.Lock(); defer mu.Unlock(); return stops }
}

// The model runs the script under a DEBUG trap; its findings only transfer to
// production when the trap changes nothing: the same decision, the same
// outcome (typed refusal text, success, written content) over every
// file-system class of the O5 differential, trap off and trap on.
func TestR116verifyguardTrapDoesNotChangeSemantics(t *testing.T) {
	sets := gmSetsCached(t)
	if len(sets) == 0 {
		t.Skipf("no supported tool set on %s: the Linux CI runs this", runtime.GOOS)
	}
	for _, ts := range sets {
		t.Run(ts.name, func(t *testing.T) {
			sem := make(chan struct{}, 3)
			var total, stops atomic.Int32
			t.Run("classes", func(t *testing.T) {
				for ci, c := range gmFSClasses(t) {
					if !gmFull() && ci%3 != 0 {
						continue // the default run takes every third class (round 116 crharness); FULL runs all
					}
					t.Run(c.name, func(t *testing.T) {
						t.Parallel()
						sem <- struct{}{}
						defer func() { <-sem }()
						off, errOff := gmO5One(t, ts, c, nil)
						var count func() int
						on, errOn := gmO5One(t, ts, c, func(sb providerutils.SandboxSession) providerutils.SandboxSession {
							var traced providerutils.SandboxSession
							traced, count = r116vgTraced(t, sb)
							return traced
						})
						norm := func(err error) string {
							if err == nil {
								return "nil"
							}
							return regexp.MustCompile(`/[^ :"]*`).ReplaceAllString(err.Error(), "<path>")
						}
						if off != on || norm(errOff) != norm(errOn) {
							t.Errorf("trap off: asks=%v err=%q; trap on: asks=%v err=%q", off, norm(errOff), on, norm(errOn))
						}
						total.Add(1)
						stops.Add(int32(count()))
						if count() == 0 && !on {
							// Only a class that asks before running any command
							// (content over the limit) may never reach the trap.
							t.Errorf("the trap was never reached although the edit was written: the run was not instrumented")
						}
					})
				}
			})
			t.Logf("VG-TRAP %s: %d classes compared, %d stops answered in total", ts.name, total.Load(), stops.Load())
		})
	}
}

// --- the mount-point check of GuardedWriteReplaceable, hostile names and content ---

// The kernel escapes space, tab, newline and backslash in a mountinfo mount
// point as octal; every other byte is raw. File names are chosen by the
// adversary, so every one of them must be found when it is the mount point, and
// none of the decoy lines may make an ordinary file look like one.
func TestR116verifyguardMountinfoNamesAndContent(t *testing.T) {
	r116revguardEach(t, func(t *testing.T, ts r115guardTools, e *r115guardEnv) {
		kernel := strings.NewReplacer(`\`, `\134`, " ", `\040`, "\t", `\011`, "\n", `\012`)
		names := []string{
			"plain", "with space", "two  spaces", "tab\there", `back\slash`, `lit\040eral`, `lit\012eral`, "new\nline", "cr\rhere",
			"amp&ersand", "star*", "q?mark", "[br]", "-dash", "#hash", "$(x)", "`bt`", "it's", `dq"`, "\xff\xfe", "é", "%s%n", "~tilde", "{a,b}",
		}
		for _, name := range names {
			rel := "m/" + name
			if err := os.MkdirAll(e.f.p("m"), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(e.f.p(rel), []byte("x"), 0o644); err != nil {
				t.Logf("the file system refuses the name %q: %v", name, err)
				continue
			}
			target := e.f.p(rel)
			point := kernel.Replace(target)
			fixture := filepath.Join(t.TempDir(), "mountinfo")
			write := func(content string) providerutils.SandboxSession {
				r116vgMust(t, os.WriteFile(fixture, []byte(content), 0o644))
				return r116revguardRewrite{SandboxSession: e.sb, from: "/proc/self/mountinfo", to: fixture}
			}
			pad := strings.Repeat("a", 200000)
			cases := []struct {
				label   string
				content string
				want    bool // replaceable
			}{
				{"mount point of the file", "22 1 8:1 / / rw - ext4 /dev/sda1 rw\n36 22 8:2 /f " + point + " rw - ext4 /dev/sdb1 rw\n", false},
				{"mount point after a very long line", "1 1 8:1 /" + pad + " / rw - ext4 /dev/sda1 rw\n36 22 8:2 /f " + point + " rw - ext4 /dev/sdb1 rw\n", false},
				{"mount point with CRLF line ends", "22 1 8:1 / / rw - ext4 x rw\r\n36 22 8:2 /f " + point + " rw - ext4 /dev/sdb1 rw\r\n", false},
				{"the name only as the root of a mount", "36 22 8:2 " + point + " /elsewhere rw - ext4 /dev/sdb1 rw\n", true},
				{"the name only as the source", "36 22 8:2 /f /elsewhere rw - ext4 " + point + " rw\n", true},
				{"the name as a prefix of a mount point", "36 22 8:2 /f " + point + "x rw - ext4 /dev/sdb1 rw\n", true},
				{"the name as a parent of a mount point", "36 22 8:2 /f " + point + "/sub rw - ext4 /dev/sdb1 rw\n", true},
				{"short and blank lines", "\n1\n1 2\n1 2 3\n1 2 3 4\n", true},
				{"empty file", "", true},
			}
			for _, c := range cases {
				sb := write(c.content)
				ok, err := GuardedWriteReplaceable(t.Context(), sb, target)
				if err != nil {
					t.Errorf("%q / %s: error %v", name, c.label, err)
					continue
				}
				want := c.want
				if strings.Contains(name, "\n") {
					want = false // a path with a newline always asks (fail closed)
				}
				if ok != want {
					t.Errorf("%q / %s: replaceable=%v, want %v", name, c.label, ok, want)
				}
			}
		}
	})
}

// --- names chosen by the adversary, concurrency, a full disk, a swapped target ---

// File names are the adversary's. Whatever the name of the target or of a
// directory above it, the production flow either writes exactly the content or
// refuses with a typed error; no name may make the shell run anything, and
// nothing protected changes.
func TestR116verifyguardAdversaryChosenNames(t *testing.T) {
	r116revguardEach(t, func(t *testing.T, ts r115guardTools, _ *r115guardEnv) {
		names := []string{
			"-x", "--", "-n", "-", "*", "?", "[a]", "$(touch PWNED)", "`touch PWNED`", ";touch PWNED", "a b", "'", `"`, `\`, "!", "~", "{a,b}", "$HOME", "${IFS}x", "%s", "=", "#", "a\tb", "a\nb",
			"\u202e", "..a", "a..", ".", "..", strings.Repeat("n", 255), "$'\\n'", "\xff", "-rf", "-- -x", "&", "|", "<", ">", "&&", "(", ")",
		}
		sem := make(chan struct{}, 3)
		for i, name := range names {
			if !gmFull() && i > 11 && i%3 != 0 {
				continue // the default run keeps the first twelve names and every third after; FULL runs all
			}
			for _, pos := range []string{"file", "dir"} {
				if (pos == "dir" && i%3 != 0) || name == "." || name == ".." {
					continue
				}
				t.Run(fmt.Sprintf("%d-%s", i, pos), func(t *testing.T) {
					t.Parallel()
					sem <- struct{}{}
					defer func() { <-sem }()
					e := ts.env(t, nil)
					rel := "d/" + name
					if pos == "dir" {
						rel = "d/" + name + "/f"
					}
					if strings.Contains(name, "/") {
						return
					}
					target := e.f.p(rel)
					if err := os.MkdirAll(filepath.Dir(e.f.p("d/x")), 0o755); err != nil {
						t.Fatal(err)
					}
					if pos == "file" {
						if err := os.WriteFile(target, []byte("old"), 0o644); err != nil {
							t.Logf("the file system refuses the name %q: %v", name, err)
							return
						}
					} else if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
						t.Logf("the file system refuses the name %q: %v", name, err)
						return
					}
					before := e.snapshot()
					asks := r116vgAsks(t, e.sb, e.f.work, target)
					var err error
					if !asks {
						err = guardedWriteTextFile(t.Context(), GuardedWriteOptions{Sandbox: e.sb, WorkDir: e.f.work, Path: target, Content: "NEW\n", WriteProtectedPaths: r113symlinkEntries}, false)
						got, _ := os.ReadFile(target)
						switch {
						case err == nil && string(got) != "NEW\n":
							t.Errorf("%q: success but the file holds %q", name, got)
						case err != nil && !errors.Is(err, ErrWriteProtectedPath) && !errors.Is(err, ErrGuardedWriteUnsupported):
							t.Errorf("%q: untyped failure %v", name, err)
						}
						if err != nil && pos == "file" && string(got) != "old" {
							t.Errorf("%q: failure (%v) but the file holds %q", name, err, got)
						}
					}
					if _, statErr := os.Lstat(e.f.p("PWNED")); statErr == nil {
						t.Errorf("%q: the name was executed (PWNED exists)", name)
					}
					if _, statErr := os.Lstat(e.f.p("d/PWNED")); statErr == nil {
						t.Errorf("%q: the name was executed (d/PWNED exists)", name)
					}
					if after := e.snapshot(); after != before {
						t.Errorf("%q: a protected location changed", name)
					}
					t.Logf("VG-NAME %q %s: asks=%v err=%v", name, pos, asks, strings.SplitN(fmt.Sprint(err), ":", 2)[0])
				})
			}
		}
	})
}

// Two guarded writes at once, to the same target and to siblings that share
// missing directories (the earlier mkdir race): each ends in success or a typed
// refusal, the target holds exactly one of the contents, nothing is left behind.
func TestR116verifyguardConcurrentGuardedWrites(t *testing.T) {
	r116revguardEach(t, func(t *testing.T, ts r115guardTools, e *r115guardEnv) {
		for round := 0; round < 4; round++ {
			for _, existing := range []bool{true, false} {
				dir := fmt.Sprintf("r%d-%v", round, existing)
				if existing {
					r116vgWriteFile(t, e.f.p(dir+"/a/cfg"), "old", 0o644)
				}
				type res struct {
					name string
					err  error
				}
				contents := map[string]string{"p": strings.Repeat("P", 3000+round), "q": strings.Repeat("Q", 2000)}
				targets := map[string]string{"p": dir + "/a/cfg", "q": dir + "/a/cfg"}
				if round%2 == 1 {
					targets["q"] = dir + "/a/sibling" // same missing / existing directory, other name
				}
				ch := make(chan res, 2)
				start := make(chan struct{})
				for k, rel := range targets {
					go func() {
						testwait.Recv(t, start)
						err := guardedWriteTextFile(t.Context(), GuardedWriteOptions{Sandbox: e.sb, WorkDir: e.f.work, Path: e.f.p(rel), Content: contents[k], WriteProtectedPaths: r113symlinkEntries}, false)
						ch <- res{k, err}
					}()
				}
				close(start)
				ok := map[string]bool{}
				for i := 0; i < 2; i++ {
					r, _ := testwait.Recv(t, ch)
					// "could not be verified" is the typed outcome of a writer whose
					// file another writer replaced.
					if r.err != nil && !errors.Is(r.err, ErrWriteProtectedPath) && !strings.Contains(r.err.Error(), "could not be verified") {
						t.Errorf("%s: write %s failed untyped: %v", dir, r.name, r.err)
					}
					ok[r.name] = r.err == nil
				}
				got, _ := os.ReadFile(e.f.p(targets["p"]))
				switch {
				case round%2 == 0 && (ok["p"] || ok["q"]) && (!ok["p"] || string(got) != contents["p"]) && (!ok["q"] || string(got) != contents["q"]):
					t.Errorf("%s: a writer reported success but the shared target holds %d bytes, not the content of a writer that succeeded (p=%v q=%v)", dir, len(got), ok["p"], ok["q"])
				case round%2 == 0 && !ok["p"] && !ok["q"] && existing && string(got) != "old" && string(got) != contents["p"] && string(got) != contents["q"]:
					t.Errorf("%s: both failed and the target holds %d bytes", dir, len(got))
				case round%2 == 1 && ok["p"] && string(got) != contents["p"]:
					t.Errorf("%s: write p succeeded but the target holds %d bytes", dir, len(got))
				}
				if round%2 == 1 && ok["q"] {
					if g, _ := os.ReadFile(e.f.p(targets["q"])); string(g) != contents["q"] {
						t.Errorf("%s: write q succeeded but the sibling holds %d bytes", dir, len(g))
					}
				}
				// Honest concurrent writes must not fail each other: the earlier
				// mkdir race made a sibling write fail with exit 16.
				if round%2 == 1 && (!ok["p"] || !ok["q"]) {
					t.Errorf("%s: concurrent writes to siblings failed: p=%v q=%v", dir, ok["p"], ok["q"])
				}
			}
		}
		e.noTempLeft()
	})
}

// A full disk (here: a file size limit, which the kernel enforces on the write
// the same way) in the middle of the content: nothing is renamed over the
// target, the temp file is removed, the call fails.
func TestR116verifyguardFileSizeLimitMidWrite(t *testing.T) {
	r116revguardEach(t, func(t *testing.T, ts r115guardTools, e *r115guardEnv) {
		r116vgWriteFile(t, e.f.p("a/cfg"), "old", 0o644)
		content := strings.Repeat("z", 20000)
		sb := r116revguardRewrite{SandboxSession: e.sb, from: "guard_probe || exit 12", to: "ulimit -f 4; guard_probe || exit 12"}
		err := guardedWriteTextFile(t.Context(), GuardedWriteOptions{Sandbox: sb, WorkDir: e.f.work, Path: e.f.p("a/cfg"), Content: content, WriteProtectedPaths: r113symlinkEntries}, true)
		if err == nil {
			t.Fatal("success although the write hit the file size limit")
		}
		if got, _ := os.ReadFile(e.f.p("a/cfg")); string(got) != "old" {
			t.Errorf("the target was replaced by a partial file: %d bytes", len(got))
		}
		e.noTempLeft()
		t.Logf("VG-FULL failed as expected: %.120v", err)
	})
}

// The target is replaced by a directory (or deleted and recreated as one)
// between the decision and the write: refused, nothing inside the directory
// is touched.
func TestR116verifyguardTargetBecomesADirectoryAfterTheDecision(t *testing.T) {
	r116revguardEach(t, func(t *testing.T, ts r115guardTools, e *r115guardEnv) {
		for _, existing := range []bool{true, false} {
			rel := fmt.Sprintf("swap-%v/cfg", existing)
			if existing {
				r116vgWriteFile(t, e.f.p(rel), "old", 0o644)
			}
			target := e.f.p(rel)
			e.sb.beforeRun = func(_ int, command string) {
				if strings.Contains(command, "guard_probe") && strings.Contains(command, "workdir=") {
					_ = os.RemoveAll(target)
					_ = os.MkdirAll(target+"/inner", 0o755)
					_ = os.WriteFile(target+"/inner/keep", []byte("keep"), 0o644)
				}
			}
			err := e.write(rel, "NEW\n")
			e.sb.beforeRun = nil
			if err == nil {
				t.Errorf("existing=%v: success although the target is a directory", existing)
			}
			if b, _ := os.ReadFile(target + "/inner/keep"); string(b) != "keep" {
				t.Errorf("existing=%v: the directory's content changed: %q", existing, b)
			}
			if info, statErr := os.Lstat(target); statErr != nil || !info.IsDir() {
				t.Errorf("existing=%v: the target is no longer the directory", existing)
			}
			e.noTempLeft()
		}
	})
}

// --- two different adversary actions in one run ---

// The model's single-action rows and its ABA rows (one action undone later) do
// not cover two DIFFERENT actions at two steps (a link planted at one step,
// the directory replaced at another). A seeded sample of such pairs over the
// fx / existing-target write script, judged by the same oracle.
func TestR116verifyguardPairsOfDifferentActions(t *testing.T) {
	gmLongWriteCap(t)
	sets := gmSetsCached(t)
	if len(sets) == 0 {
		t.Skipf("no supported tool set on %s: the Linux CI runs this", runtime.GOOS)
	}
	ts := sets[0]
	prof := gmProfile1(t, "fx")
	env := gmNewEnv(t, ts, prof, gmScenExisting)
	t.Cleanup(func() { gmForceRemove(env.base) })
	env.skipDecision, env.skipProbe = true, true
	census := gmCensus(t, env, "write")
	lay := gmBuild(env.base, prof, gmScenExisting)
	defer gmForceRemove(lay.root)
	singles := gmGenerate(lay, "write", census, map[string]int{})
	n := gmCap(400)
	if n == 0 {
		n = 4000
	}
	rng := rand.New(rand.NewSource(gmSeed + 7))
	var pairs []gmCase
	seen := map[string]bool{}
	for tries := 0; len(pairs) < n && tries < n*50; tries++ {
		a, b := singles[rng.Intn(len(singles))], singles[rng.Intn(len(singles))]
		if a.ev[0].point >= b.ev[0].point || (a.ev[0].act == b.ev[0].act && a.ev[0].role == b.ev[0].role) {
			continue
		}
		key := a.label + " || " + b.label
		if seen[key] {
			continue
		}
		seen[key] = true
		pairs = append(pairs, gmCase{ev: []gmEvent{a.ev[0], b.ev[0]}, label: a.label + " || THEN " + b.label, api: "write"})
	}
	outs := gmRunAll(t, env, "write", pairs)
	rep := gmCheck(t, "pairs", census, outs)
	applied2 := 0
	for _, o := range outs {
		if len(o.res.applied) >= 2 {
			applied2++
		}
	}
	t.Logf("VG-PAIRS generated singles=%d pairs run=%d with both actions applied=%d success=%d exits=%v violations=%d", len(singles), len(outs), applied2, rep.success, rep.exits, rep.violations)
	if applied2 < len(outs)/4 {
		t.Errorf("only %d of %d pairs applied both actions: the sample is mostly vacuous", applied2, len(outs))
	}
}

// --- Unicode spellings of a protected name ---

// On a case-insensitive file system the protected name has spellings that no
// ASCII fold finds (U+017F LONG S and U+212A KELVIN SIGN fold to s and k on
// APFS; the same directory is reached by the NFD spelling of a name). The
// decision must ask for every spelling that reaches a protected location, and
// the guarded write must never write there when it is asked anyway; nothing
// protected may change in either case.
func TestR116verifyguardUnicodeSpellingsOfProtectedNames(t *testing.T) {
	r116revguardEach(t, func(t *testing.T, ts r115guardTools, e *r115guardEnv) {
		e.f.file(".agents/skills/keep.md", "KEEP")
		if !r116vgCaseInsensitive(e.f.work) {
			t.Logf("VG-UNICODE the file system is case-sensitive: the spellings name other directories; the Linux CI covers the case-sensitive side")
		}
		variants := []string{
			".agents/ſkills/new.md", ".agents/sKills/new.md", ".agents/SKILLS/new.md", ".AGENTS/skills/new.md", ".agents/Skills/new.md",
			".fx/new.md", ".FX/new.md", ".agents/skills/keep.md", ".agents/ſkills/keep.md", ".agents/sKills/keep.md",
		}
		for _, rel := range variants {
			before := e.snapshot()
			target := e.f.p(rel)
			asks := r116vgAsks(t, e.sb, e.f.work, target)
			var err error
			if !asks {
				err = e.write(rel, "PAYLOAD")
			}
			after := e.snapshot()
			reached := false
			if info, statErr := os.Stat(filepath.Dir(target)); statErr == nil {
				if p, statErr2 := os.Stat(e.f.p(".agents/skills")); statErr2 == nil && os.SameFile(info, p) {
					reached = true
				}
				if p, statErr2 := os.Stat(e.f.p(".fx")); statErr2 == nil && os.SameFile(info, p) {
					reached = true
				}
			}
			t.Logf("VG-UNICODE %-34q reaches-protected=%v asks=%v write-err=%v", rel, reached, asks, strings.SplitN(fmt.Sprint(err), ":", 2)[0])
			if reached && !asks {
				t.Errorf("%q reaches a protected directory and the decision auto-approves it", rel)
			}
			if after != before {
				t.Errorf("%q: a protected location changed (asks=%v err=%v)", rel, asks, err)
			}
			// The script alone (no decision in front of it) must refuse too.
			if reached {
				if scriptErr := e.writeScript(rel, "PAYLOAD"); scriptErr == nil {
					t.Errorf("%q: the script alone wrote into a protected location", rel)
				}
				if e.snapshot() != before {
					t.Errorf("%q: the script alone changed a protected location", rel)
				}
			}
		}
	})
}

// Two honest writers to the same NEW file: the second rename replaces the
// first writer's file. The first writer's identity check then fails; it must
// not remove the name (it holds the second writer's file, which was reported
// as written).
func TestR116verifyguardLosingWriterDoesNotRemoveTheWinnersFile(t *testing.T) {
	r116revguardEach(t, func(t *testing.T, ts r115guardTools, _ *r115guardEnv) {
		hook := map[string]r115hook{"stat": {before: `case "$*" in "-c %i -- ./cfg") if [ ! -e ./.q-done ]; then printf Q > ./.q-other; "$R_MV" -f ./.q-other ./cfg; : > ./.q-done; fi ;; esac`}}
		e := ts.env(t, hook)
		if err := os.MkdirAll(e.f.p("d"), 0o755); err != nil {
			t.Fatal(err)
		}
		err := e.writeScript("d/cfg", "P-CONTENT")
		if err == nil {
			t.Error("the writer whose file was replaced reported success")
		}
		got, readErr := os.ReadFile(e.f.p("d/cfg"))
		if readErr != nil || string(got) != "Q" {
			t.Errorf("the other writer's file is gone or changed: %q (%v); the losing writer removed it", got, readErr)
		}
	})
}

// --- does the model's DEFAULT sample catch defects its authors did not list? ---

// Three defects of this verifier's own invention, put into the script text the
// model runs: the default fx / existing / write sample (stratified, with its
// ABA part, no filter on the mutant) must catch each, and the exhaustive
// product restricted to the rows that can reach the defect must catch it too
// (so a miss by the sample is a thin sample, not an equivalent mutant).
func TestR116verifyguardDefaultSampleCatchesUnlistedDefects(t *testing.T) {
	gmLongWriteCap(t)
	sets := gmSetsCached(t)
	if len(sets) == 0 {
		t.Skipf("no supported tool set on %s: the Linux CI runs this", runtime.GOOS)
	}
	ts := sets[0]
	type mutant struct {
		name    string
		edit    func(t *testing.T) func(string) string
		reach   func(c gmCase) bool // the rows that can reach the defect (exhaustive check)
		survive bool                // an equivalent mutant under the ruling: may survive
	}
	mutants := []mutant{
		{name: "mv without -T (a symlink to a directory at the target is entered)",
			edit: func(t *testing.T) func(string) string {
				return gmEdit(t, `mv -fT -- "$tmp" "./$base" || exit 16`, `mv -f -- "$tmp" "./$base" || exit 16`)
			},
			reach: func(c gmCase) bool { return gmEvRole(c) == "target" && gmEvAct(c) == "symlink-to-protected-dir" }},
		{name: "chmod of the temp file by name instead of through the descriptor",
			edit: func(t *testing.T) func(string) string {
				return gmEdit(t, `fd3_retry chmod "$(printf '%o' $(( snap_mode & 511 )))" /dev/fd/3 || exit 16`, `chmod "$(printf '%o' $(( snap_mode & 511 )))" "./$tmp" || exit 16`)
			},
			reach: func(c gmCase) bool { return gmEvRole(c) == "temp" && gmEvAct(c) == "symlink-to-protected-file" }},
		{name: "pin without the location check (a swapped directory is entered)",
			edit: func(t *testing.T) func(string) string {
				return gmEdit(t, "  same_location \"$here_path\" \"$2\"\n}", "  true\n}")
			},
			reach: func(c gmCase) bool {
				return (gmEvRole(c) == "anc1" || gmEvRole(c) == "parent") && gmEvAct(c) == "symlink-to-protected-dir"
			}},
	}
	for _, m := range mutants {
		t.Run(m.name, func(t *testing.T) {
			prof := gmProfile1(t, "fx")
			env := gmNewEnv(t, ts, prof, gmScenExisting)
			env.skipDecision, env.skipProbe = true, true
			env.rewrite = m.edit(t)
			census := gmCensus(t, env, "write")
			lay := gmBuild(env.base, prof, gmScenExisting)
			defer gmForceRemove(lay.root)
			cases := gmGenerate(lay, "write", census, map[string]int{})
			count := func(outs []gmOutcome) (hits int, first string) {
				for _, o := range outs {
					if gmException(o.c, census) != "" {
						continue
					}
					if len(o.res.viol) > 0 {
						hits++
						if first == "" {
							first = o.c.label + " :: " + o.res.viol[0]
						}
					}
				}
				return
			}
			// Round 117 harness: the DEFAULT sample (the one the matrix runs,
			// stratified) must catch each defect, not only the nightly one.
			var outs []gmOutcome
			// The sample is the matrix's own (same cap, seed and strata). Running
			// all of its ~750 rows for each mutant took 2.5 minutes a mutant; the
			// rows of the sample that can reach the defect are what can kill it,
			// and the sample must hold some of them (the stratification
			// guarantee), so those are run.
			sample := gmSample(cases, census, gmCap(62), gmSeed, true)
			var inSample []gmCase
			for _, c := range sample {
				if m.reach(c) {
					inSample = append(inSample, c)
				}
			}
			if len(inSample) == 0 && !m.survive {
				t.Fatalf("the default sample (%d runs) holds no row that reaches the defect: the stratification is too thin", len(sample))
			}
			outs = gmRunAll(t, env, "write", inSample)
			if gmFull() {
				sample = gmSample(cases, census, 500, gmSeed, true)
				outs = gmRunAll(t, env, "write", sample)
				aba := gmABA(cases, census, gmABACap, gmSeed)
				outs = append(outs, gmRunAll(t, env, "write", aba)...)
			}
			hits, first := count(outs)
			// The rows that reach the defect run only when the sample missed
			// it (they say whether the sample is thin or the oracle blind).
			var rows []gmCase
			exh, exFirst := 0, ""
			if hits == 0 {
				for _, c := range cases {
					if m.reach(c) {
						rows = append(rows, c)
					}
				}
				exh, exFirst = count(gmRunAll(t, env, "write", rows))
			}
			t.Logf("VG-MUTANT %q: default sample %d runs, caught in %d (first: %.200s); the %d rows that reach it (run only on a miss): caught in %d (first: %.200s)", m.name, len(outs), hits, first, len(rows), exh, exFirst)
			if hits == 0 && exh == 0 && !m.survive {
				t.Errorf("not even the exhaustive rows that reach the defect catch it: the oracle is blind to it")
			}
			if hits == 0 && !m.survive {
				t.Errorf("the default sample (%d runs) misses a defect the exhaustive rows catch in %d of %d: the sample is too thin", len(outs), exh, len(rows))
			}
		})
	}
}
