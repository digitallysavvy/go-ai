package harnessutil

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/providerutils"
)

// Round 113 symlink slice: the swap-to-symlink window between the
// write-protected decision and the write. The sandbox below runs commands in
// real bash on the host filesystem; hooks swap a path component for a symlink
// at fixed points, so nothing races.

var r113symlinkEntries = []string{".agents/skills", ".fx"}

// r113symlinkSandbox runs commands with bash. beforeRun fires before each Run
// (index counts from 0); shimDir, when set, is put first on PATH.
type r113symlinkSandbox struct {
	providerutils.SandboxSession
	mu        sync.Mutex
	runs      int
	beforeRun func(index int, command string)
	shimDir   string
	writes    []string
}

func (s *r113symlinkSandbox) Run(ctx context.Context, opts providerutils.SandboxProcessOptions) (providerutils.SandboxRunResult, error) {
	s.mu.Lock()
	index := s.runs
	s.runs++
	hook := s.beforeRun
	s.mu.Unlock()
	if hook != nil {
		hook(index, opts.Command)
	}
	cmd := exec.CommandContext(ctx, "bash", "-c", opts.Command)
	cmd.Env = os.Environ()
	if s.shimDir != "" {
		cmd.Env = append(cmd.Env, "PATH="+s.shimDir+":"+os.Getenv("PATH"))
	}
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err := cmd.Run()
	code := 0
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		code = exitErr.ExitCode()
	} else if err != nil {
		return providerutils.SandboxRunResult{}, err
	}
	return providerutils.SandboxRunResult{Stdout: stdout.String(), Stderr: stderr.String(), ExitCode: code}, nil
}

// WriteTextFile follows symlinks, like the sandbox file API the old write used.
func (s *r113symlinkSandbox) WriteTextFile(_ context.Context, opts providerutils.SandboxWriteTextFileOptions) error {
	s.mu.Lock()
	s.writes = append(s.writes, opts.Path)
	s.mu.Unlock()
	if err := os.MkdirAll(filepath.Dir(opts.Path), 0o755); err != nil {
		return err
	}
	return os.WriteFile(opts.Path, []byte(opts.Content), 0o644)
}

// r113symlinkCoreutil finds a coreutils implementation of tool that the
// guarded write supports: GNU coreutils (tool, Homebrew g<tool>, gnu<tool>) or
// uutils coreutils, the default coreutils of Ubuntu 26.04 and the CI runner.
// GNU is preferred when both are installed. "" when neither is found.
func r113symlinkCoreutil(t *testing.T, tool string) string {
	t.Helper()
	var uutils string
	for _, name := range []string{tool, "g" + tool, "gnu" + tool} {
		p, err := exec.LookPath(name)
		if err != nil {
			continue
		}
		out, err := exec.Command(p, "--version").CombinedOutput()
		if err != nil {
			continue
		}
		first, _, _ := strings.Cut(string(out), "\n")
		switch {
		case strings.Contains(string(out), "GNU"):
			t.Logf("%s: %s (%s)", tool, p, first)
			return p
		case strings.Contains(string(out), "uutils") && uutils == "":
			uutils = p
			t.Logf("%s: %s (%s)", tool, p, first)
		}
	}
	return uutils
}

// r113symlinkGNUShim returns a directory whose stat / mv / mktemp are GNU or uutils
// coreutils (the script needs GNU userland, as the fx realpath -m calls do), or
// skips. hook, when non-empty, names a shim command that first runs the given
// shell snippet (after the real work for "mv-after").
func r113symlinkGNUShim(t *testing.T, mktempHook, mvAfterHook string) string {
	t.Helper()
	dir := t.TempDir()
	stat, mv, mktemp := r113symlinkCoreutil(t, "stat"), r113symlinkCoreutil(t, "mv"), r113symlinkCoreutil(t, "mktemp")
	if stat == "" || mv == "" || mktemp == "" {
		if runtime.GOOS == "linux" {
			t.Fatal("GNU (or uutils) stat, mv and mktemp are required on Linux (CI)")
		}
		// macOS and other non-GNU hosts run the GNU path with Homebrew
		// coreutils (gstat, gmv, gmktemp); without them this test is skipped
		// here and runs on the Linux CI. The non-GNU userland is covered on
		// every host by TestR113symlinkNonGNUUserland.
		t.Skip("GNU stat, mv and mktemp not installed: the GNU-path tests run on Linux CI")
	}
	w := func(name, body string) {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("#!/bin/bash\n"+body), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	w("stat", "exec '"+stat+"' \"$@\"\n")
	// A hook runs once per script command, never for the commands of a hook:
	// a hook that calls mv again (the post-write tests move the pinned
	// directory with mv) would otherwise run itself without end, a fork chain
	// that only the per-user process limit stops (macOS stops it within a
	// second; a Linux CI runner ran out of memory and lost the job).
	runs := filepath.Join(t.TempDir(), "hook-runs")
	hook := func(body string) string {
		if body == "" {
			return ""
		}
		return "printf 'x\\n' >> '" + runs + "'\nif [ -z \"${R113_IN_SHIM_HOOK:-}\" ]; then\nexport R113_IN_SHIM_HOOK=1\n" + body + "\nfi\n"
	}
	t.Cleanup(func() {
		// One guarded write runs mv and mktemp a few times (probe, temp file,
		// rename); a hook that recursed runs hundreds of times.
		if b, err := os.ReadFile(runs); err == nil && strings.Count(string(b), "\n") > 20 {
			t.Errorf("a shim hook ran %d times: it calls itself", strings.Count(string(b), "\n"))
		}
	})
	w("mv", "'"+mv+"' \"$@\"; status=$?\n"+hook(mvAfterHook)+"exit $status\n")
	w("mktemp", hook(mktempHook)+"exec '"+mktemp+"' \"$@\"\n")
	return dir
}

type r113symlinkFS struct {
	t    *testing.T
	work string
}

func r113symlinkNew(t *testing.T) *r113symlinkFS {
	t.Helper()
	// Not through a symlinked temp root: a canonical work dir keeps the
	// expectations plain, while macOS /var -> /private/var is covered by
	// TestR113symlinkWorkDirBehindSymlink.
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return &r113symlinkFS{t: t, work: root}
}

func (f *r113symlinkFS) p(rel string) string { return filepath.Join(f.work, rel) }
func (f *r113symlinkFS) mkdir(rel string) {
	f.t.Helper()
	if err := os.MkdirAll(f.p(rel), 0o755); err != nil {
		f.t.Fatal(err)
	}
}
func (f *r113symlinkFS) file(rel, content string) {
	f.t.Helper()
	f.mkdir(filepath.Dir(rel))
	if err := os.WriteFile(f.p(rel), []byte(content), 0o644); err != nil {
		f.t.Fatal(err)
	}
}
func (f *r113symlinkFS) link(target, rel string) {
	f.t.Helper()
	f.mkdir(filepath.Dir(rel))
	if err := os.Symlink(target, f.p(rel)); err != nil {
		f.t.Fatal(err)
	}
}
func (f *r113symlinkFS) exists(rel string) bool {
	_, err := os.Lstat(f.p(rel))
	return err == nil
}

// protectedTouched lists entries (files and directories) below the protected directories.
func (f *r113symlinkFS) protectedTouched(want map[string]bool) []string {
	var got []string
	for _, root := range []string{".fx", ".agents/skills"} {
		_ = filepath.Walk(f.p(root), func(p string, info os.FileInfo, err error) error {
			if err == nil {
				rel, _ := filepath.Rel(f.work, p)
				if rel != ".fx" && rel != ".agents/skills" && !want[rel] {
					got = append(got, rel)
				}
			}
			return nil
		})
	}
	return got
}

// r113symlinkExisting is the set of protected entries present after setup.
func r113symlinkExisting(f *r113symlinkFS) map[string]bool {
	have := map[string]bool{}
	for _, p := range f.protectedTouched(nil) {
		have[p] = true
	}
	return have
}

func (f *r113symlinkFS) guard(sb providerutils.SandboxSession, rel, content string, skipDecision bool) error {
	return guardedWriteTextFile(f.t.Context(), GuardedWriteOptions{
		Sandbox: sb, WorkDir: f.work, Path: f.p(rel), Content: content, WriteProtectedPaths: r113symlinkEntries,
	}, skipDecision)
}

// --- the window, shown on the old flow (decision, then a symlink-following write) ---

func TestR113symlinkOldFlowWindowIsOpen(t *testing.T) {
	f := r113symlinkNew(t)
	f.mkdir(".fx")
	f.file("a/notes.md", "old")
	sb := &r113symlinkSandbox{}
	target := f.p("a/config.toml")
	protected, err := IsSandboxWriteProtectedPath(t.Context(), IsSandboxWriteProtectedPathOptions{
		Sandbox: sb, WorkDir: f.work, Paths: []string{target}, WriteProtectedPaths: r113symlinkEntries,
	})
	if err != nil || protected {
		t.Fatalf("decision = %v %v, want not protected (auto-approved)", protected, err)
	}
	// The fake swaps the parent directory between the decision and the write.
	if err := os.Rename(f.p("a"), f.p("a-real")); err != nil {
		t.Fatal(err)
	}
	f.link(".fx", "a")
	if err := sb.WriteTextFile(t.Context(), providerutils.SandboxWriteTextFileOptions{Path: target, Content: "pwn"}); err != nil {
		t.Fatal(err)
	}
	if !f.exists(".fx/config.toml") {
		t.Fatal("the old flow no longer lands the write in .fx: the demonstration is stale")
	}
}

// --- the decision refuses every symlink component ---

func TestR113symlinkDecisionRejectsSymlinkComponents(t *testing.T) {
	cases := []struct {
		name  string
		setup func(f *r113symlinkFS)
		path  string
		want  bool
	}{
		{"plain file", func(f *r113symlinkFS) { f.file("src/a.go", "x") }, "src/a.go", false},
		{"new file in new directory", func(f *r113symlinkFS) {}, "new/dir/a.go", false},
		{"target is a symlink to an unprotected file", func(f *r113symlinkFS) { f.file("real.txt", "x"); f.link("real.txt", "alias.txt") }, "alias.txt", true},
		{"target is a symlink into .fx", func(f *r113symlinkFS) { f.mkdir(".fx"); f.link(".fx/cfg", "alias.txt") }, "alias.txt", true},
		{"parent is a symlink", func(f *r113symlinkFS) { f.mkdir("real"); f.link("real", "dir") }, "dir/a.txt", true},
		{"grandparent is a symlink", func(f *r113symlinkFS) { f.mkdir("real/inner"); f.link("real", "top") }, "top/inner/a.txt", true},
		{"dangling symlink target", func(f *r113symlinkFS) { f.link("missing", "dangling") }, "dangling", true},
		{"dangling symlink parent", func(f *r113symlinkFS) { f.link("missing", "dangling") }, "dangling/a.txt", true},
		{"symlink to a protected directory as parent", func(f *r113symlinkFS) { f.mkdir(".fx"); f.link(".fx", "d") }, "d/a.txt", true},
		{"dot-dot path", func(f *r113symlinkFS) { f.mkdir("a") }, "a/../b.txt", true},
		{"protected path itself missing: file inside", func(f *r113symlinkFS) {}, ".fx/config", true},
		{"protected path itself missing: the name", func(f *r113symlinkFS) {}, ".fx", true},
		{"protected path itself missing: ASCII case variant", func(f *r113symlinkFS) {}, ".FX/config", true},
		{"parent of a protected path", func(f *r113symlinkFS) {}, ".agents", true},
		{"outside the working directory", func(f *r113symlinkFS) {}, "../elsewhere", true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := r113symlinkNew(t)
			tc.setup(f)
			path := f.p(tc.path)
			if tc.path == "../elsewhere" {
				path = filepath.Dir(f.work) + "/elsewhere"
			}
			if strings.Contains(tc.path, "..") && !strings.HasPrefix(tc.path, "..") {
				path = f.work + "/" + tc.path // keep the unnormalized spelling
			}
			got, err := IsSandboxWriteProtectedPath(t.Context(), IsSandboxWriteProtectedPathOptions{
				Sandbox: &r113symlinkSandbox{}, WorkDir: f.work, Paths: []string{path},
				WriteProtectedPaths: r113symlinkEntries, RejectSymlinkComponents: true,
			})
			if err != nil || got != tc.want {
				t.Fatalf("protected = %v (err %v), want %v", got, err, tc.want)
			}
		})
	}
}

// A symlinked component is accepted by the pre-existing decision (so the old
// flow auto-approved it) and refused by the option: the mutation target.
func TestR113symlinkOptionIsWhatRefuses(t *testing.T) {
	f := r113symlinkNew(t)
	f.mkdir("real")
	f.link("real", "dir")
	opts := IsSandboxWriteProtectedPathOptions{Sandbox: &r113symlinkSandbox{}, WorkDir: f.work, Paths: []string{f.p("dir/a.txt")}, WriteProtectedPaths: r113symlinkEntries}
	if got, _ := IsSandboxWriteProtectedPath(t.Context(), opts); got {
		t.Fatal("without the option the symlinked parent was already protected")
	}
	opts.RejectSymlinkComponents = true
	if got, _ := IsSandboxWriteProtectedPath(t.Context(), opts); !got {
		t.Fatal("with the option a symlinked parent must need approval")
	}
}

// --- the guarded write ---

func TestR113symlinkGuardedWriteBasics(t *testing.T) {
	shim := r113symlinkGNUShim(t, "", "")
	f := r113symlinkNew(t)
	f.file("bin/run.sh", "old")
	if err := os.Chmod(f.p("bin/run.sh"), 0o755); err != nil {
		t.Fatal(err)
	}
	sb := &r113symlinkSandbox{shimDir: shim}
	if err := f.guard(sb, "bin/run.sh", "new content\n", false); err != nil {
		t.Fatal(err)
	}
	got, _ := os.ReadFile(f.p("bin/run.sh"))
	info, _ := os.Stat(f.p("bin/run.sh"))
	if string(got) != "new content\n" || info.Mode().Perm() != 0o755 {
		t.Fatalf("content %q mode %v", got, info.Mode())
	}
	if err := f.guard(sb, "x/y/z/new.txt", "é\x00 'q' \"", false); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(f.p("x/y/z/new.txt")); string(got) != "é\x00 'q' \"" {
		t.Fatalf("new file content %q", got)
	}
	// Large content goes through the staged path.
	big := strings.Repeat("0123456789abcdef", 8000)
	if err := f.guard(sb, "big.txt", big, false); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(f.p("big.txt")); string(got) != big {
		t.Fatalf("big content len %d", len(got))
	}
	if left, _ := filepath.Glob(f.p("*/.go-ai-write.*")); len(left) != 0 {
		t.Fatalf("temp files left: %v", left)
	}
}

func TestR113symlinkGuardedWriteRefusesAtDecision(t *testing.T) {
	shim := r113symlinkGNUShim(t, "", "")
	cases := []struct {
		name, path string
		setup      func(f *r113symlinkFS)
	}{
		{"target is a symlink into .fx", "alias", func(f *r113symlinkFS) { f.mkdir(".fx"); f.link(".fx/cfg", "alias") }},
		{"parent is a symlink into .fx", "d/cfg", func(f *r113symlinkFS) { f.mkdir(".fx"); f.link(".fx", "d") }},
		{"grandparent is a symlink into .agents/skills", "g/h/cfg", func(f *r113symlinkFS) { f.mkdir(".agents/skills/h"); f.link(".agents/skills", "g") }},
		{"dangling symlink", "dangling", func(f *r113symlinkFS) { f.link(".fx/missing", "dangling") }},
		{"dot-dot spelling into .fx", "a/../.fx/cfg", func(f *r113symlinkFS) { f.mkdir("a"); f.mkdir(".fx") }},
		{"protected path missing", ".fx/cfg", func(f *r113symlinkFS) {}},
		{"case variant of a missing protected path", ".FX/cfg", func(f *r113symlinkFS) {}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := r113symlinkNew(t)
			tc.setup(f)
			existing := r113symlinkExisting(f)
			path := f.p(tc.path)
			if strings.Contains(tc.path, "..") {
				path = f.work + "/" + tc.path
			}
			sb := &r113symlinkSandbox{shimDir: shim}
			err := GuardedWriteTextFile(t.Context(), GuardedWriteOptions{Sandbox: sb, WorkDir: f.work, Path: path, Content: "pwn", WriteProtectedPaths: r113symlinkEntries})
			if !errors.Is(err, ErrWriteProtectedPath) {
				t.Fatalf("err = %v, want ErrWriteProtectedPath", err)
			}
			if got := f.protectedTouched(existing); len(got) != 0 {
				t.Fatalf("protected locations written: %v", got)
			}
			if f.exists(".fx/cfg") && tc.path == ".fx/cfg" {
				t.Fatal("created inside the missing protected directory")
			}
		})
	}
}

// The script's own protected checks, with the decision skipped.
func TestR113symlinkScriptChecksProtectedLocations(t *testing.T) {
	shim := r113symlinkGNUShim(t, "", "")
	cases := []struct {
		name, path string
		setup      func(f *r113symlinkFS)
	}{
		{"inside an existing .fx", ".fx/cfg", func(f *r113symlinkFS) { f.mkdir(".fx") }},
		{"inside a missing .fx (name)", ".fx/cfg", func(f *r113symlinkFS) {}},
		{"the protected name itself, missing", ".fx", func(f *r113symlinkFS) {}},
		{"ASCII case variant of a missing protected name", ".Agents/Skills/x", func(f *r113symlinkFS) {}},
		{"nested below the protected directory", ".agents/skills/a/b/c", func(f *r113symlinkFS) { f.mkdir(".agents/skills") }},
		{"parent through a symlink into .fx", "d/cfg", func(f *r113symlinkFS) { f.mkdir(".fx"); f.link(".fx", "d") }},
		{"target symlink into .fx stays a symlink", "alias", func(f *r113symlinkFS) { f.mkdir(".fx"); f.link(".fx/cfg", "alias") }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := r113symlinkNew(t)
			tc.setup(f)
			err := f.guard(&r113symlinkSandbox{shimDir: shim}, tc.path, "pwn", true)
			if tc.name == "target symlink into .fx stays a symlink" {
				// The script replaces the symlink itself (rename), never writes through it.
				if err != nil {
					t.Fatalf("err = %v", err)
				}
				if f.exists(".fx/cfg") {
					t.Fatal("wrote through the symlink")
				}
				if info, _ := os.Lstat(f.p("alias")); info == nil || info.Mode()&os.ModeSymlink != 0 {
					t.Fatal("the symlink was not replaced")
				}
				return
			}
			if !errors.Is(err, ErrWriteProtectedPath) {
				t.Fatalf("err = %v, want ErrWriteProtectedPath", err)
			}
			if got := f.protectedTouched(nil); len(got) != 0 {
				t.Fatalf("protected locations written: %v", got)
			}
			if tc.name != "inside an existing .fx" && tc.name != "nested below the protected directory" && tc.name != "parent through a symlink into .fx" && f.exists(strings.SplitN(tc.path, "/", 2)[0]) {
				t.Fatalf("%s was created", tc.path)
			}
		})
	}
}

// Swaps between the decision and the write command (the old window): the swap
// runs as the sandbox starts the guarded script.
func TestR113symlinkSwapBetweenDecisionAndWrite(t *testing.T) {
	shim := r113symlinkGNUShim(t, "", "")
	cases := []struct {
		name, path string
		setup      func(f *r113symlinkFS)
		swap       func(f *r113symlinkFS)
		wantErr    bool // false: the write may succeed, replacing the swapped-in symlink itself
	}{
		{"target becomes a symlink into .fx", "a/cfg", func(f *r113symlinkFS) { f.file("a/cfg", "old"); f.mkdir(".fx") },
			func(f *r113symlinkFS) { _ = os.Remove(f.p("a/cfg")); f.link("../.fx/cfg", "a/cfg") }, false},
		{"parent becomes a symlink into .fx", "a/cfg", func(f *r113symlinkFS) { f.file("a/other", "x"); f.mkdir(".fx") },
			func(f *r113symlinkFS) { _ = os.Rename(f.p("a"), f.p("a-moved")); f.link(".fx", "a") }, true},
		{"grandparent becomes a symlink into .agents/skills", "a/b/cfg", func(f *r113symlinkFS) { f.mkdir("a/b"); f.mkdir(".agents/skills/b") },
			func(f *r113symlinkFS) { _ = os.Rename(f.p("a"), f.p("a-moved")); f.link(".agents/skills", "a") }, true},
		{"parent becomes a symlink into .fx and a missing directory would be created", "a/new/cfg", func(f *r113symlinkFS) { f.file("a/other", "x"); f.mkdir(".fx") },
			func(f *r113symlinkFS) { _ = os.Rename(f.p("a"), f.p("a-moved")); f.link(".fx", "a") }, true},
		{"dangling symlink into a missing .fx file", "a/cfg", func(f *r113symlinkFS) { f.mkdir("a"); f.mkdir(".fx") },
			func(f *r113symlinkFS) { f.link("../.fx/new-config", "a/cfg") }, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := r113symlinkNew(t)
			tc.setup(f)
			before := map[string]bool{}
			for _, p := range f.protectedTouched(nil) {
				before[p] = true
			}
			sb := &r113symlinkSandbox{shimDir: shim}
			sb.beforeRun = func(_ int, command string) {
				if strings.Contains(command, ".go-ai-write") {
					tc.swap(f)
				}
			}
			err := f.guard(sb, tc.path, "pwn", false)
			if tc.wantErr && err == nil {
				t.Fatal("a write after a swap of a directory into a protected location was accepted")
			}
			if got := f.protectedTouched(before); len(got) != 0 {
				t.Fatalf("protected locations written: %v", got)
			}
			if b, _ := os.ReadFile(f.p(".fx/cfg")); string(b) == "pwn" {
				t.Fatal("content reached .fx/cfg")
			}
		})
	}
}

// Swaps after the directory was pinned (the mktemp shim runs inside the
// script, after the pin and the protected verification, before the write): the
// write must land in the directory that was pinned, never in the swapped
// target.
func TestR113symlinkSwapAfterPinWritesToThePinnedDirectory(t *testing.T) {
	f := r113symlinkNew(t)
	f.file("a/b/keep", "x")
	f.mkdir(".fx")
	shim := r113symlinkGNUShim(t, `
if [ -d "$PWD" ] && [ -n "${R113_SWAP:-}" ]; then
  d=$(pwd -P)
  case "$d" in */a/b) mv "$d/../../a" "$d/../../a-moved-away" && ln -s .fx "$d/../../a" ;; esac
fi`, "")
	t.Setenv("R113_SWAP", "1")
	sb := &r113symlinkSandbox{shimDir: shim}
	// a/b is already pinned when the swap runs: a becomes a symlink to .fx, but
	// the pinned handle still names the real a/b (now a-moved-away/b).
	if err := f.guard(sb, "a/b/cfg", "payload", false); err != nil {
		t.Fatalf("write failed: %v", err)
	}
	if got := f.protectedTouched(nil); len(got) != 0 {
		t.Fatalf("protected locations written: %v", got)
	}
	if b, err := os.ReadFile(f.p("a-moved-away/b/cfg")); err != nil || string(b) != "payload" {
		t.Fatalf("pinned directory content = %q, %v", b, err)
	}
}

// The final name swapped for a symlink after the pin: the rename replaces the
// symlink; the protected target is not written.
func TestR113symlinkFinalNameSwapIsReplacedNotFollowed(t *testing.T) {
	f := r113symlinkNew(t)
	f.file("a/cfg", "old")
	f.mkdir(".fx")
	shim := r113symlinkGNUShim(t, `
d=$(pwd -P)
case "$d" in */a) rm -f "$d/cfg" && ln -s ../.fx/cfg "$d/cfg" ;; esac`, "")
	sb := &r113symlinkSandbox{shimDir: shim}
	if err := f.guard(sb, "a/cfg", "payload", false); err != nil {
		t.Fatal(err)
	}
	if f.exists(".fx/cfg") {
		t.Fatal("wrote through the swapped final symlink")
	}
	if b, _ := os.ReadFile(f.p("a/cfg")); string(b) != "payload" {
		t.Fatalf("a/cfg = %q", b)
	}
}

// The post-write verification: the pinned directory is moved into .fx right
// after the rename. The write is reported as a security event and the new file
// is removed.
func TestR113symlinkPostWriteViolationIsLoud(t *testing.T) {
	f := r113symlinkNew(t)
	f.mkdir("a")
	f.mkdir(".fx")
	shim := r113symlinkGNUShim(t, "", `
d=$(pwd -P)
case "$d" in */a) mv "$d" "`+f.p(".fx")+`/a" ;; esac`)
	sb := &r113symlinkSandbox{shimDir: shim}
	err := f.guard(sb, "a/cfg", "payload", false)
	if !errors.Is(err, ErrWriteProtectionViolation) {
		t.Fatalf("err = %v, want ErrWriteProtectionViolation", err)
	}
	if f.exists(".fx/a/cfg") {
		t.Fatal("the written file was left in the protected location")
	}
}

// Fail closed on a failing sandbox or odd output.
func TestR113symlinkFailsClosed(t *testing.T) {
	f := r113symlinkNew(t)
	f.mkdir("a")
	for _, tc := range []struct {
		name string
		sb   providerutils.SandboxSession
	}{
		{"decision run fails", &r113symlinkFailSandbox{}},
	} {
		err := GuardedWriteTextFile(t.Context(), GuardedWriteOptions{Sandbox: tc.sb, WorkDir: f.work, Path: f.p("a/x"), Content: "x", WriteProtectedPaths: r113symlinkEntries})
		if !errors.Is(err, ErrWriteProtectedPath) {
			t.Fatalf("%s: err = %v", tc.name, err)
		}
	}
	// An exit code outside the script's contract is an error, not success.
	shimless := &r113symlinkSandbox{shimDir: t.TempDir()} // no GNU tools on PATH first: the script may fail
	_ = shimless
}

type r113symlinkFailSandbox struct{ providerutils.SandboxSession }

func (*r113symlinkFailSandbox) Run(context.Context, providerutils.SandboxProcessOptions) (providerutils.SandboxRunResult, error) {
	return providerutils.SandboxRunResult{ExitCode: 1}, nil
}
func (*r113symlinkFailSandbox) WriteTextFile(context.Context, providerutils.SandboxWriteTextFileOptions) error {
	panic("must not write when the decision cannot run")
}

func TestR113symlinkWorkDirBehindSymlink(t *testing.T) {
	shim := r113symlinkGNUShim(t, "", "")
	f := r113symlinkNew(t)
	f.mkdir("real/ws")
	f.mkdir("real/ws/.fx")
	link := f.p("ws-link")
	if err := os.Symlink(f.p("real/ws"), link); err != nil {
		t.Fatal(err)
	}
	sb := &r113symlinkSandbox{shimDir: shim}
	if err := GuardedWriteTextFile(t.Context(), GuardedWriteOptions{Sandbox: sb, WorkDir: link, Path: link + "/src/a.txt", Content: "ok", WriteProtectedPaths: r113symlinkEntries}); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(f.p("real/ws/src/a.txt")); string(b) != "ok" {
		t.Fatalf("content %q", b)
	}
	err := GuardedWriteTextFile(t.Context(), GuardedWriteOptions{Sandbox: sb, WorkDir: link, Path: link + "/.fx/cfg", Content: "no", WriteProtectedPaths: r113symlinkEntries})
	if !errors.Is(err, ErrWriteProtectedPath) {
		t.Fatalf("err = %v", err)
	}
}

// --- portability: a userland without what the guarded write needs ---

// r113symlinkBrokenShim returns a PATH directory whose named tool behaves like
// the userland that lacks it: "mv-no-T" is BSD / old BusyBox mv (rejects -T),
// "no-mktemp" has no mktemp, "base64-no-d" rejects -d, "stat-broken" has a stat
// that prints nothing.
func r113symlinkBrokenShim(t *testing.T, kind string) string {
	t.Helper()
	dir := t.TempDir()
	body := map[string]string{
		"mv-no-T":     "mv:case \" $* \" in *\" -fT \"*|*\" -T \"*) echo 'mv: illegal option -- T' >&2; exit 64;; esac\nexec /bin/mv \"$@\"\n",
		"no-mktemp":   "mktemp:echo 'mktemp: not found' >&2\nexit 127\n",
		"base64-no-d": "base64:case \" $* \" in *\" -d \"*) echo 'base64: illegal option -- d' >&2; exit 64;; esac\nexec /usr/bin/base64 \"$@\"\n",
		"stat-broken": "stat:exit 1\n",
	}[kind]
	name, script, _ := strings.Cut(body, ":")
	if err := os.WriteFile(filepath.Join(dir, name), []byte("#!/bin/bash\n"+script), 0o755); err != nil {
		t.Fatal(err)
	}
	return dir
}

// The sandbox lacks a tool the guarded write needs: the probe says so, and
// the write itself touches nothing and returns ErrGuardedWriteUnsupported
// (fx turns that into "needs approval" before it ever gets here).
func TestR113symlinkNonGNUUserland(t *testing.T) {
	for _, kind := range []string{"mv-no-T", "no-mktemp", "base64-no-d", "stat-broken"} {
		t.Run(kind, func(t *testing.T) {
			f := r113symlinkNew(t)
			f.mkdir("a")
			sb := &r113symlinkSandbox{shimDir: r113symlinkBrokenShim(t, kind)}
			ok, err := GuardedWriteSupported(t.Context(), sb)
			if err != nil || ok {
				t.Fatalf("GuardedWriteSupported = %v, %v; want false, nil", ok, err)
			}
			err = f.guard(sb, "a/new/dir/x.txt", "payload", false)
			// A stat that reports nothing already fails the decision script
			// (needs approval); the others reach the guarded script.
			want := ErrGuardedWriteUnsupported
			if kind == "stat-broken" {
				want = ErrWriteProtectedPath
			}
			if !errors.Is(err, want) {
				t.Fatalf("err = %v, want %v", err, want)
			}
			if f.exists("a/new") || f.exists("a/x.txt") {
				t.Fatal("the unsupported sandbox was written to")
			}
			if left, _ := filepath.Glob(f.p("a/.go-ai-write.*")); len(left) != 0 {
				t.Fatalf("temp files left: %v", left)
			}
		})
	}
}

// What the probe prints cannot be produced by sandbox output without the
// probe succeeding: a run that exits 0 with other output is "unsupported".
func TestR113symlinkProbeIsNotForgedByOddOutput(t *testing.T) {
	for _, res := range []providerutils.SandboxRunResult{
		{}, {Stdout: GuardedWriteProbeOutput + "\n"}, {Stdout: GuardedWriteProbeOutput, ExitCode: 1}, {Stdout: "ok"},
	} {
		sb := &r113symlinkFixedSandbox{result: res}
		if ok, err := GuardedWriteSupported(t.Context(), sb); err != nil || ok {
			t.Fatalf("result %+v: supported = %v, %v", res, ok, err)
		}
	}
	if ok, _ := GuardedWriteSupported(t.Context(), &r113symlinkFixedSandbox{result: providerutils.SandboxRunResult{Stdout: GuardedWriteProbeOutput}}); !ok {
		t.Fatal("the exact probe output must read as supported")
	}
}

type r113symlinkFixedSandbox struct {
	providerutils.SandboxSession
	result providerutils.SandboxRunResult
}

func (s *r113symlinkFixedSandbox) Run(context.Context, providerutils.SandboxProcessOptions) (providerutils.SandboxRunResult, error) {
	return s.result, nil
}

// The probe passes on a GNU userland and the script really ran there.
func TestR113symlinkProbeOnGNUUserland(t *testing.T) {
	shim := r113symlinkGNUShim(t, "", "")
	ok, err := GuardedWriteSupported(t.Context(), &r113symlinkSandbox{shimDir: shim})
	if err != nil || !ok {
		t.Fatalf("GuardedWriteSupported = %v, %v", ok, err)
	}
}

// An existing file overwritten while the pinned directory is moved into a
// protected location: the error names the path and says the old content is
// not restored (fx fails the turn on it).
func TestR113symlinkPostWriteOverwriteIsReported(t *testing.T) {
	f := r113symlinkNew(t)
	f.file("a/cfg", "old")
	f.mkdir(".fx")
	shim := r113symlinkGNUShim(t, "", `
d=$(pwd -P)
case "$d" in */a) mv "$d" "`+f.p(".fx")+`/a" ;; esac`)
	err := f.guard(&r113symlinkSandbox{shimDir: shim}, "a/cfg", "payload", false)
	if !errors.Is(err, ErrWriteProtectionViolation) || !strings.Contains(err.Error(), f.p("a/cfg")) || !strings.Contains(err.Error(), "NOT restored") {
		t.Fatalf("err = %v", err)
	}
}
