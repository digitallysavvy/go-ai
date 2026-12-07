package harnessutil

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
)

func pfSecret() string { return strings.Join([]string{"pf", "credential", "value"}, "-") }

func pfNoTmp(t *testing.T, dir string, want int) {
	t.Helper()
	entries, _ := os.ReadDir(dir)
	if len(entries) != want {
		var names []string
		for _, e := range entries {
			names = append(names, e.Name())
		}
		t.Errorf("directory has %v, want %d entries", names, want)
	}
}

func TestWritePrivateFileFailureLeavesNoTemp(t *testing.T) {
	boom := errors.New("injected")
	orig := privateFileOps
	defer func() { privateFileOps = orig }()
	for _, step := range []string{"write", "sync", "close", "rename"} {
		t.Run(step, func(t *testing.T) {
			privateFileOps = orig
			switch step {
			case "write":
				privateFileOps.write = func(*os.File, []byte) error { return boom }
			case "sync":
				privateFileOps.sync = func(*os.File) error { return boom }
			case "close":
				// the real Close runs too, so the descriptor is released
				privateFileOps.close = func(f *os.File) error { _ = f.Close(); return boom }
			case "rename":
				privateFileOps.rename = func(string, string) error { return boom }
			}
			dir := t.TempDir()
			if err := WritePrivateFile(filepath.Join(dir, "auth.json"), []byte(pfSecret())); !errors.Is(err, boom) {
				t.Fatalf("err = %v, want injected", err)
			}
			pfNoTmp(t, dir, 0)
		})
	}
}

func TestWritePrivateFileReadOnlyDirLeavesNoTemp(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("needs POSIX permissions and a non-root user")
	}
	dir := t.TempDir()
	if err := os.Chmod(dir, 0o500); err != nil {
		t.Fatal(err)
	}
	defer os.Chmod(dir, 0o700) //nolint:errcheck
	if err := WritePrivateFile(filepath.Join(dir, "auth.json"), []byte("x")); err == nil {
		t.Fatal("expected an error")
	}
	_ = os.Chmod(dir, 0o700)
	pfNoTmp(t, dir, 0)
}

func TestWritePrivateFileDirModeAndExistingDir(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX modes")
	}
	root := t.TempDir()
	path := filepath.Join(root, "a", "b", "auth.json")
	if err := WritePrivateFile(path, []byte(pfSecret())); err != nil {
		t.Fatal(err)
	}
	for _, d := range []string{filepath.Join(root, "a"), filepath.Join(root, "a", "b")} {
		if info, _ := os.Stat(d); info.Mode().Perm() != 0o700 {
			t.Errorf("%s mode %v, want 0700", d, info.Mode().Perm())
		}
	}
	if info, _ := os.Stat(path); info.Mode().Perm() != 0o600 {
		t.Errorf("file mode %v, want 0600", info.Mode().Perm())
	}
	// an existing directory keeps its mode
	existing := filepath.Join(root, "shared")
	if err := os.Mkdir(existing, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(existing, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := WritePrivateFile(filepath.Join(existing, "auth.json"), []byte("x")); err != nil {
		t.Fatal(err)
	}
	if info, _ := os.Stat(existing); info.Mode().Perm() != 0o755 {
		t.Errorf("existing dir mode changed to %v", info.Mode().Perm())
	}
}

func TestWritePrivateFileTargetSymlinkIsReplaced(t *testing.T) {
	dir := t.TempDir()
	victim := filepath.Join(dir, "victim.txt")
	if err := os.WriteFile(victim, []byte("original"), 0o644); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "auth.json")
	if err := os.Symlink(victim, path); err != nil {
		t.Skip("no symlinks")
	}
	if err := WritePrivateFile(path, []byte(pfSecret())); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(victim); string(b) != "original" {
		t.Errorf("the symlink target was written through: %q", b)
	}
	if info, err := os.Lstat(path); err != nil || info.Mode()&os.ModeSymlink != 0 {
		t.Errorf("target is still a symlink (err %v)", err)
	}
	if b, _ := os.ReadFile(path); string(b) != pfSecret() {
		t.Errorf("content %q", b)
	}
}

func TestWritePrivateFileConcurrent(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "auth.json")
	var wg sync.WaitGroup
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := WritePrivateFile(path, []byte(pfSecret()+"\n")); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	if b, _ := os.ReadFile(path); string(b) != pfSecret()+"\n" {
		t.Errorf("content %q", b)
	}
	pfNoTmp(t, dir, 1)
}

// The parent directory cannot be created (a regular file is in the way):
// the MkdirAll error is returned and nothing is written (cr-r110-infra 3).
func TestWritePrivateFileMkdirFailure(t *testing.T) {
	root := t.TempDir()
	blocker := filepath.Join(root, "notadir")
	if err := os.WriteFile(blocker, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	err := WritePrivateFile(filepath.Join(blocker, "sub", "auth.json"), []byte(pfSecret()))
	if err == nil {
		t.Fatal("expected an error")
	}
	var pe *os.PathError
	if !errors.As(err, &pe) {
		t.Fatalf("err = %T %v, want the *os.PathError of MkdirAll", err, err)
	}
	pfNoTmp(t, root, 1)
	if b, _ := os.ReadFile(blocker); string(b) != "x" {
		t.Fatalf("the blocking file changed: %q", b)
	}
}
