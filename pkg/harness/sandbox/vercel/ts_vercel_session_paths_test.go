//go:build unix

package vercel

// Port of the "VercelSandboxSession path methods" describe of
// packages/sandbox-vercel/src/vercel-sandbox-session.test.ts. As in TS, the
// adapter's path scripts run with the local bash in a temp directory (the
// fake server's CommandFn is the analogue of TS createLocalSandbox), so the
// scripts themselves are tested.

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"syscall"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/providerutils"
)

type tsPathFixture struct {
	dir string
	s   *Session
}

// tsPathExec runs the command locally in dir (TS createLocalSandbox runCommand).
func tsPathExec(t *testing.T, dir string, env map[string]string) func(_, command string, args []string, _ string, _ map[string]string) CommandScript {
	return func(_, command string, args []string, _ string, _ map[string]string) CommandScript {
		cmd := exec.Command(command, args...)
		cmd.Dir = dir
		cmd.Env = os.Environ()
		if os.Geteuid() == 0 {
			// Root bypasses the directory permission checks the cases assert,
			// so the scripts run as the unprivileged "nobody" user instead.
			cmd.SysProcAttr = &syscall.SysProcAttr{Credential: &syscall.Credential{Uid: unprivilegedID, Gid: unprivilegedID}}
		}
		for k, v := range env {
			cmd.Env = append(cmd.Env, k+"="+strings.ReplaceAll(v, "{dir}", dir))
		}
		var stdout, stderr bytes.Buffer
		cmd.Stdout, cmd.Stderr = &stdout, &stderr
		code := 0
		if err := cmd.Run(); err != nil {
			var ee *exec.ExitError
			if !errors.As(err, &ee) {
				t.Errorf("run %s: %v", command, err)
				code = 1
			} else {
				code = ee.ExitCode()
			}
		}
		return CommandScript{Stdout: stdout.String(), Stderr: stderr.String(), ExitCode: code}
	}
}

// newTSPathFixture is the TS beforeEach: the same files, directories, links
// and named pipe.
func newTSPathFixture(t *testing.T, env map[string]string) *tsPathFixture {
	t.Helper()
	if _, err := exec.LookPath("bash"); err != nil {
		t.Fatalf("the adapter's path scripts need bash, as in TS: %v", err)
	}
	dir := t.TempDir()
	if os.Geteuid() == 0 {
		// The scripts run as an unprivileged user (see tsPathExec): give it a
		// directory it can search and own.
		var err error
		if dir, err = os.MkdirTemp("", "tspath-"); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.RemoveAll(dir) })
		if err := os.Chmod(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Chown(dir, unprivilegedID, unprivilegedID); err != nil {
			t.Fatal(err)
		}
	}
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(os.WriteFile(filepath.Join(dir, "file.txt"), []byte("hello"), 0o644))
	must(os.Mkdir(filepath.Join(dir, "dir"), 0o755))
	must(os.WriteFile(filepath.Join(dir, "dir", "nested.txt"), nil, 0o644))
	must(os.WriteFile(filepath.Join(dir, ".hidden"), nil, 0o644))
	must(os.WriteFile(filepath.Join(dir, "with space\nand newline"), nil, 0o644))
	must(os.Symlink(filepath.Join(dir, "file.txt"), filepath.Join(dir, "file-link")))
	must(os.Symlink(filepath.Join(dir, "dir"), filepath.Join(dir, "dir-link")))
	must(os.Symlink(filepath.Join(dir, "missing"), filepath.Join(dir, "broken-link")))
	must(syscall.Mkfifo(filepath.Join(dir, "fifo"), 0o644))
	f := newFakeServer()
	t.Cleanup(f.Close)
	f.CommandFn = tsPathExec(t, dir, env)
	return &tsPathFixture{dir: dir, s: NewSession(newTestSandbox(t, f, "sbx_test"))}
}

func (x *tsPathFixture) wantStat(t *testing.T, path, typ string, size int64, anySize bool) {
	t.Helper()
	st, err := x.s.Stat(context.Background(), path)
	if err != nil || st == nil || st.Type != typ || (!anySize && int64(st.Size) != size) {
		t.Fatalf("stat %q = %+v, %v; want type %s size %d", path, st, err, typ, size)
	}
}

func (x *tsPathFixture) wantStatNil(t *testing.T, path string) {
	t.Helper()
	if st, err := x.s.Stat(context.Background(), path); err != nil || st != nil {
		t.Fatalf("stat %q = %+v, %v; want nil", path, st, err)
	}
}

func (x *tsPathFixture) wantStatExists(t *testing.T, path string) {
	t.Helper()
	if st, err := x.s.Stat(context.Background(), path); err != nil || st == nil {
		t.Fatalf("stat %q = %+v, %v; want a result", path, st, err)
	}
}

func wantErrContains(t *testing.T, err error, want string) {
	t.Helper()
	if err == nil || !strings.Contains(err.Error(), want) {
		t.Fatalf("err = %v, want it to contain %q", err, want)
	}
}

func wantEntries(t *testing.T, got []providerutils.SandboxDirectoryEntry, err error, want ...providerutils.SandboxDirectoryEntry) {
	t.Helper()
	if err != nil || got == nil || len(got) != len(want) {
		t.Fatalf("entries = %#v, %v; want %#v", got, err, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("entries = %#v; want %#v", got, want)
		}
	}
}

// unprivilegedID is the uid/gid ("nobody") the path scripts run as when the
// test process is root, so the permission cases behave as for any other user.
const unprivilegedID = 65534

func TestTSVercelSessionPathMethods(t *testing.T) {
	ctx := context.Background()
	entry := func(n, ty string) providerutils.SandboxDirectoryEntry {
		return providerutils.SandboxDirectoryEntry{Name: n, Type: ty}
	}

	// TS: packages/sandbox-vercel/src/vercel-sandbox-session.test.ts :: VercelSandboxSession path methods > stat > returns the type and size of a file
	t.Run("stat returns the type and size of a file", func(t *testing.T) {
		newTSPathFixture(t, nil).wantStat(t, "file.txt", "file", 5, false)
	})
	// TS: packages/sandbox-vercel/src/vercel-sandbox-session.test.ts :: VercelSandboxSession path methods > stat > returns directory for a directory
	t.Run("stat returns directory for a directory", func(t *testing.T) {
		x := newTSPathFixture(t, nil)
		x.wantStat(t, filepath.Join(x.dir, "dir"), "directory", 0, true)
	})
	// TS: packages/sandbox-vercel/src/vercel-sandbox-session.test.ts :: VercelSandboxSession path methods > stat > follows symbolic links
	t.Run("stat follows symbolic links", func(t *testing.T) {
		newTSPathFixture(t, nil).wantStat(t, "file-link", "file", 5, false)
	})
	// TS: packages/sandbox-vercel/src/vercel-sandbox-session.test.ts :: VercelSandboxSession path methods > stat > returns null for a missing path
	t.Run("stat returns null for a missing path", func(t *testing.T) {
		x := newTSPathFixture(t, nil)
		x.wantStatNil(t, "missing.txt")
		x.wantStatNil(t, "file.txt/child")
	})
	// TS: packages/sandbox-vercel/src/vercel-sandbox-session.test.ts :: VercelSandboxSession path methods > stat > returns null for a broken symbolic link
	t.Run("stat returns null for a broken symbolic link", func(t *testing.T) {
		newTSPathFixture(t, nil).wantStatNil(t, "broken-link")
	})
	// TS: packages/sandbox-vercel/src/vercel-sandbox-session.test.ts :: VercelSandboxSession path methods > stat > returns other for a named pipe
	t.Run("stat returns other for a named pipe", func(t *testing.T) {
		newTSPathFixture(t, nil).wantStat(t, "fifo", "other", 0, false)
	})
	// TS: packages/sandbox-vercel/src/vercel-sandbox-session.test.ts :: VercelSandboxSession path methods > stat > rejects instead of returning null when a parent directory is not searchable
	t.Run("stat rejects when a parent directory is not searchable", func(t *testing.T) {
		x := newTSPathFixture(t, nil)
		locked := filepath.Join(x.dir, "locked")
		if err := os.Mkdir(locked, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(locked, "secret.txt"), nil, 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(locked, 0o000); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(locked, 0o755) })
		_, err := x.s.Stat(ctx, "locked/secret.txt")
		wantErrContains(t, err, "Permission denied")
		_, err = x.s.ListDirectory(ctx, "locked/missing")
		wantErrContains(t, err, "Permission denied")
		_, err = x.s.DeleteFile(ctx, "locked/secret.txt")
		wantErrContains(t, err, "Permission denied")
	})
	// TS: packages/sandbox-vercel/src/vercel-sandbox-session.test.ts :: VercelSandboxSession path methods > stat > rejects instead of returning null when a symbolic link target is not searchable
	t.Run("stat rejects when a symbolic link target is not searchable", func(t *testing.T) {
		x := newTSPathFixture(t, nil)
		locked := filepath.Join(x.dir, "locked")
		if err := os.MkdirAll(filepath.Join(locked, "target"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(filepath.Join(locked, "target"), filepath.Join(x.dir, "locked-link")); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(locked, 0o000); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(locked, 0o755) })
		_, err := x.s.Stat(ctx, "locked-link")
		wantErrContains(t, err, "Permission denied")
		_, err = x.s.ListDirectory(ctx, "locked-link")
		wantErrContains(t, err, "Permission denied")
	})
	// TS: packages/sandbox-vercel/src/vercel-sandbox-session.test.ts :: VercelSandboxSession path methods > stat > rejects for a symbolic link loop
	t.Run("stat rejects for a symbolic link loop", func(t *testing.T) {
		x := newTSPathFixture(t, nil)
		if err := os.Symlink(filepath.Join(x.dir, "loop"), filepath.Join(x.dir, "loop")); err != nil {
			t.Fatal(err)
		}
		_, err := x.s.Stat(ctx, "loop")
		wantErrContains(t, err, "Too many levels of symbolic links")
		_, err = x.s.ListDirectory(ctx, "loop")
		wantErrContains(t, err, "Too many levels of symbolic links")
	})
	// TS: packages/sandbox-vercel/src/vercel-sandbox-session.test.ts :: VercelSandboxSession path methods > stat > rejects when the signal is already aborted
	t.Run("stat rejects when the signal is already aborted", func(t *testing.T) {
		x := newTSPathFixture(t, nil)
		cctx, cancel := context.WithCancel(ctx)
		cancel()
		if st, err := x.s.Stat(cctx, "file.txt"); err == nil || st != nil {
			t.Fatalf("stat = %+v, %v; want an error", st, err)
		}
	})

	// TS: packages/sandbox-vercel/src/vercel-sandbox-session.test.ts :: VercelSandboxSession path methods > listDirectory > lists entries with their types, including hidden entries
	t.Run("listDirectory lists entries with their types, including hidden entries", func(t *testing.T) {
		x := newTSPathFixture(t, nil)
		got, err := x.s.ListDirectory(ctx, ".")
		sort.Slice(got, func(i, j int) bool { return got[i].Name < got[j].Name })
		// TS sorts with localeCompare; the expected list is the TS snapshot (it
		// happens to be in byte order too, so the Go sort is the same order).
		wantEntries(t, got, err,
			entry(".hidden", "file"), entry("broken-link", "symlink"), entry("dir", "directory"),
			entry("dir-link", "symlink"), entry("fifo", "other"), entry("file-link", "symlink"),
			entry("file.txt", "file"), entry("with space\nand newline", "file"))
	})
	// TS: packages/sandbox-vercel/src/vercel-sandbox-session.test.ts :: VercelSandboxSession path methods > listDirectory > resolves `..` after a symbolic link in the filesystem
	t.Run("listDirectory resolves .. after a symbolic link in the filesystem", func(t *testing.T) {
		x := newTSPathFixture(t, nil)
		if err := os.MkdirAll(filepath.Join(x.dir, "deep", "inner"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(filepath.Join(x.dir, "deep", "inner"), filepath.Join(x.dir, "inner-link")); err != nil {
			t.Fatal(err)
		}
		got, err := x.s.ListDirectory(ctx, "inner-link/..")
		wantEntries(t, got, err, entry("inner", "directory"))
	})
	// TS: packages/sandbox-vercel/src/vercel-sandbox-session.test.ts :: VercelSandboxSession path methods > listDirectory > returns an empty array for an empty directory
	t.Run("listDirectory returns an empty array for an empty directory", func(t *testing.T) {
		x := newTSPathFixture(t, nil)
		if err := os.Mkdir(filepath.Join(x.dir, "empty"), 0o755); err != nil {
			t.Fatal(err)
		}
		got, err := x.s.ListDirectory(ctx, "empty")
		wantEntries(t, got, err)
	})
	// TS: packages/sandbox-vercel/src/vercel-sandbox-session.test.ts :: VercelSandboxSession path methods > listDirectory > returns null for a missing directory
	t.Run("listDirectory returns null for a missing directory", func(t *testing.T) {
		got, err := newTSPathFixture(t, nil).s.ListDirectory(ctx, "missing")
		if err != nil || got != nil {
			t.Fatalf("got %#v, %v; want nil", got, err)
		}
	})
	// TS: packages/sandbox-vercel/src/vercel-sandbox-session.test.ts :: VercelSandboxSession path methods > listDirectory > rejects for a file
	t.Run("listDirectory rejects for a file", func(t *testing.T) {
		_, err := newTSPathFixture(t, nil).s.ListDirectory(ctx, "file.txt")
		wantErrContains(t, err, "Not a directory")
	})
	// TS: packages/sandbox-vercel/src/vercel-sandbox-session.test.ts :: VercelSandboxSession path methods > listDirectory > lists a directory through a symbolic link
	t.Run("listDirectory lists a directory through a symbolic link", func(t *testing.T) {
		got, err := newTSPathFixture(t, nil).s.ListDirectory(ctx, "dir-link")
		wantEntries(t, got, err, entry("nested.txt", "file"))
	})
	// TS: packages/sandbox-vercel/src/vercel-sandbox-session.test.ts :: VercelSandboxSession path methods > listDirectory > returns null for a broken symbolic link
	t.Run("listDirectory returns null for a broken symbolic link", func(t *testing.T) {
		got, err := newTSPathFixture(t, nil).s.ListDirectory(ctx, "broken-link")
		if err != nil || got != nil {
			t.Fatalf("got %#v, %v; want nil", got, err)
		}
	})
	// TS: packages/sandbox-vercel/src/vercel-sandbox-session.test.ts :: VercelSandboxSession path methods > listDirectory > rejects for a directory that can be entered but not read
	t.Run("listDirectory rejects for a directory that can be entered but not read", func(t *testing.T) {
		x := newTSPathFixture(t, nil)
		d := filepath.Join(x.dir, "dir")
		if err := os.Chmod(d, 0o311); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(d, 0o755) })
		_, err := x.s.ListDirectory(ctx, "dir")
		wantErrContains(t, err, "Permission denied")
	})
	// TS: packages/sandbox-vercel/src/vercel-sandbox-session.test.ts :: VercelSandboxSession path methods > listDirectory > lists a directory named `-`
	t.Run("listDirectory lists a directory named -", func(t *testing.T) {
		x := newTSPathFixture(t, nil)
		if err := os.Mkdir(filepath.Join(x.dir, "-"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(x.dir, "-", "inside.txt"), nil, 0o644); err != nil {
			t.Fatal(err)
		}
		got, err := x.s.ListDirectory(ctx, "-")
		wantEntries(t, got, err, entry("inside.txt", "file"))
	})
	// TS: packages/sandbox-vercel/src/vercel-sandbox-session.test.ts :: VercelSandboxSession path methods > listDirectory > ignores CDPATH
	t.Run("listDirectory ignores CDPATH", func(t *testing.T) {
		// TS: createLocalSandbox(directory, { CDPATH: join(directory, 'other') });
		// "{dir}" in an env value stands for the fixture directory.
		x := newTSPathFixture(t, map[string]string{"CDPATH": "{dir}/other"})
		other := filepath.Join(x.dir, "other")
		if err := os.MkdirAll(filepath.Join(other, "dir"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(other, "dir", "wrong.txt"), nil, 0o644); err != nil {
			t.Fatal(err)
		}
		got, err := x.s.ListDirectory(ctx, "dir")
		wantEntries(t, got, err, entry("nested.txt", "file"))
	})

	// TS: packages/sandbox-vercel/src/vercel-sandbox-session.test.ts :: VercelSandboxSession path methods > deleteFile > deletes a file
	t.Run("deleteFile deletes a file", func(t *testing.T) {
		x := newTSPathFixture(t, nil)
		if ok, err := x.s.DeleteFile(ctx, "file.txt"); !ok || err != nil {
			t.Fatalf("delete = %v, %v; want true", ok, err)
		}
		x.wantStatNil(t, "file.txt")
	})
	// TS: packages/sandbox-vercel/src/vercel-sandbox-session.test.ts :: VercelSandboxSession path methods > deleteFile > returns false for a missing file
	t.Run("deleteFile returns false for a missing file", func(t *testing.T) {
		if ok, err := newTSPathFixture(t, nil).s.DeleteFile(ctx, "missing.txt"); ok || err != nil {
			t.Fatalf("delete = %v, %v; want false", ok, err)
		}
	})
	// TS: packages/sandbox-vercel/src/vercel-sandbox-session.test.ts :: VercelSandboxSession path methods > deleteFile > rejects for a directory
	t.Run("deleteFile rejects for a directory", func(t *testing.T) {
		x := newTSPathFixture(t, nil)
		_, err := x.s.DeleteFile(ctx, "dir")
		wantErrContains(t, err, "it is a directory")
		x.wantStatExists(t, "dir")
	})
	// TS: packages/sandbox-vercel/src/vercel-sandbox-session.test.ts :: VercelSandboxSession path methods > deleteFile > deletes a symbolic link to a directory but not the directory
	t.Run("deleteFile deletes a symbolic link to a directory but not the directory", func(t *testing.T) {
		x := newTSPathFixture(t, nil)
		if ok, err := x.s.DeleteFile(ctx, "dir-link"); !ok || err != nil {
			t.Fatalf("delete = %v, %v; want true", ok, err)
		}
		x.wantStatNil(t, "dir-link")
		x.wantStatExists(t, "dir/nested.txt")
	})
	// TS: packages/sandbox-vercel/src/vercel-sandbox-session.test.ts :: VercelSandboxSession path methods > deleteFile > rejects for a symbolic link to a directory with a trailing slash
	t.Run("deleteFile rejects for a symbolic link to a directory with a trailing slash", func(t *testing.T) {
		x := newTSPathFixture(t, nil)
		_, err := x.s.DeleteFile(ctx, "dir-link/")
		wantErrContains(t, err, "it is a directory")
		x.wantStatExists(t, "dir-link")
		x.wantStatExists(t, "dir/nested.txt")
	})
	// TS: packages/sandbox-vercel/src/vercel-sandbox-session.test.ts :: VercelSandboxSession path methods > deleteFile > deletes a broken symbolic link
	t.Run("deleteFile deletes a broken symbolic link", func(t *testing.T) {
		x := newTSPathFixture(t, nil)
		if ok, err := x.s.DeleteFile(ctx, "broken-link"); !ok || err != nil {
			t.Fatalf("delete = %v, %v; want true", ok, err)
		}
		got, err := x.s.ListDirectory(ctx, ".")
		if err != nil {
			t.Fatal(err)
		}
		for _, e := range got {
			if e.Name == "broken-link" {
				t.Fatalf("broken-link still listed: %#v", got)
			}
		}
	})
	// TS: packages/sandbox-vercel/src/vercel-sandbox-session.test.ts :: VercelSandboxSession path methods > deleteFile > deletes a file in a symbolically linked directory
	t.Run("deleteFile deletes a file in a symbolically linked directory", func(t *testing.T) {
		x := newTSPathFixture(t, nil)
		if ok, err := x.s.DeleteFile(ctx, "dir-link/nested.txt"); !ok || err != nil {
			t.Fatalf("delete = %v, %v; want true", ok, err)
		}
		x.wantStatNil(t, "dir/nested.txt")
	})

	// TS: packages/sandbox-vercel/src/vercel-sandbox-session.test.ts :: VercelSandboxSession path methods > passes paths as arguments instead of interpolating them
	t.Run("passes paths as arguments instead of interpolating them", func(t *testing.T) {
		x := newTSPathFixture(t, nil)
		path := "$(touch injected)"
		x.wantStatNil(t, path)
		if got, err := x.s.ListDirectory(ctx, path); err != nil || got != nil {
			t.Fatalf("list = %#v, %v; want nil", got, err)
		}
		if ok, err := x.s.DeleteFile(ctx, path); ok || err != nil {
			t.Fatalf("delete = %v, %v; want false", ok, err)
		}
		x.wantStatNil(t, "injected")
	})
}
