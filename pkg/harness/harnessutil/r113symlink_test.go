package harnessutil

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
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
	env       []string // extra environment (r115 shims read R_* and R115_*)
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
	cmd.Env = append(os.Environ(), s.env...)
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

type r113symlinkFailSandbox struct{ providerutils.SandboxSession }

func (*r113symlinkFailSandbox) Run(context.Context, providerutils.SandboxProcessOptions) (providerutils.SandboxRunResult, error) {
	return providerutils.SandboxRunResult{ExitCode: 1}, nil
}
func (*r113symlinkFailSandbox) WriteTextFile(context.Context, providerutils.SandboxWriteTextFileOptions) error {
	panic("must not write when the decision cannot run")
}

// --- portability: a userland without what the guarded write needs ---

type r113symlinkFixedSandbox struct {
	providerutils.SandboxSession
	result providerutils.SandboxRunResult
}

func (s *r113symlinkFixedSandbox) Run(context.Context, providerutils.SandboxProcessOptions) (providerutils.SandboxRunResult, error) {
	return s.result, nil
}
