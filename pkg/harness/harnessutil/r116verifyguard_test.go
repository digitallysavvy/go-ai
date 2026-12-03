package harnessutil

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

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
	defer os.Remove(a)
	_, err := os.Lstat(filepath.Join(dir, "VGCASE"))
	return err == nil
}

// r116vgNormInsensitive: NFC and NFD spellings name the same file.
func r116vgNormInsensitive(dir string) bool {
	a := filepath.Join(dir, "vgné")
	if os.WriteFile(a, nil, 0o644) != nil {
		return false
	}
	defer os.Remove(a)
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
			var lines []string
			for _, c := range classes {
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
				lines = append(lines, fmt.Sprintf("VG-ORD %s | %s | asks=%v | write-err=%s", ts.name, c.name, asks, errText))
				if c.mustWork && (asks || werr != nil) {
					t.Errorf("%s: an ordinary edit now asks (%v) or fails (%v)", c.name, asks, werr)
				}
				if !c.mustWork && werr == nil && !asks {
					// A read-only file may only be written when the script
					// replaced it faithfully; it never is.
					t.Errorf("%s: written without asking", c.name)
				}
			}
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
		for _, r := range rows {
			t.Run(r.name, func(t *testing.T) {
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

func (s *r116vgLeaky) Run(ctx context.Context, opts providerutils.SandboxProcessOptions) (providerutils.SandboxRunResult, error) {
	type out struct {
		res providerutils.SandboxRunResult
		err error
	}
	ch := make(chan out, 1)
	go func() {
		r, err := s.inner.Run(context.Background(), opts)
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

func (r116vgBlocking) Run(ctx context.Context, _ providerutils.SandboxProcessOptions) (providerutils.SandboxRunResult, error) {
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
	run := gmSample(focus, census, gmCap(450), gmSeed, true)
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
  case " ${FUNCNAME[*]-} " in *" lc "*|*" is_ascii "*) return $__st ;; esac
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
		cmd := exec.CommandContext(t.Context(), "bash", "-c", cmdline)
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
		if f := strings.Fields(fn); len(f) > 0 && (f[0] == "lc" || f[0] == "is_ascii") {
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
		if f := strings.Fields(fn); len(f) > 0 && (f[0] == "lc" || f[0] == "is_ascii") {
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
	cmd := exec.CommandContext(ctx, "bash", "-c", cmdline)
	cmd.Dir = lay.root
	cmd.Env = append(os.Environ(), "BASH_ENV="+rc, "R116_REQ="+req, "R116_ACK="+ack, "TMPDIR="+lay.tmp, "PATH="+tools+":"+os.Getenv("PATH"))
	out, err := cmd.Output()
	if err != nil || !isExactToken(string(out), guardedWriteDoneOutput) {
		t.Fatalf("the traced script did not succeed: %v out=%q", err, out)
	}
	close(stop)
	_, _ = reqF.WriteString("\n")
	<-finished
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
		<-finished
		_ = reqF.Close()
		_ = ackF.Close()
	})
	inner.env = append(inner.env, "BASH_ENV="+rc, "R116_REQ="+req, "R116_ACK="+ack)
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
				for _, c := range gmFSClasses(t) {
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
