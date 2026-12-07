package fx

// W11a (harness credential files): the host-side credential file boundary.
//
// Boundary: a refreshed credential written to the user's own auth file is
// readable by the owner only (mode 0600), lands at the target by rename (no
// temporary file left), and its content is written to no other path. Twin
// writers (one per adapter, plus fx's file store): claudecode
// writeClaudeCredentialFile, codex writeCodexAuthFile, opencode writeAuthStore,
// grokbuild persistAuthRecords, fx persistCredential and fx fileStore. The
// rows pin the secure behavior (cr-th-E.md D1, fixed in round 109): a random
// O_EXCL temp name that never follows a planted symlink, a target that is a
// symlink is replaced rather than written through, directories created at 0700,
// no temp file left on failure, concurrent writers leave one valid file. Only
// the rows of this package are here; the same table is in the sibling packages.

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/jsonorder"
)

const bpSecret = "bp-credential-secret-value"

var bpWriters = []struct {
	name  string
	write func(path string) error
}{
	{"fx persistCredential", func(p string) error {
		return persistCredential(p, &Credential{AccessToken: bpSecret, RefreshToken: "r", ExpiresAt: 1})
	}},
	{"fx fileStore", func(p string) error {
		o := &jsonorder.Object{}
		o.Set("token", bpSecret)
		return fileStore(p).write(context.Background(), o)
	}},
}

func bpNoTemp(t *testing.T, name, dir string, want int) {
	t.Helper()
	entries, _ := os.ReadDir(dir)
	if len(entries) != want {
		var names []string
		for _, e := range entries {
			names = append(names, e.Name())
		}
		t.Errorf("%s: directory has %v, want %d entries", name, names, want)
	}
}

func TestBoundaryPathsCredentialFile(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX modes")
	}
	for _, w := range bpWriters {
		t.Run(w.name+"/mode and rename", func(t *testing.T) {
			dir := t.TempDir()
			path := filepath.Join(dir, "auth.json")
			if err := w.write(path); err != nil {
				t.Fatal(err)
			}
			info, err := os.Stat(path)
			if err != nil {
				t.Fatal(err)
			}
			if info.Mode().Perm() != 0o600 {
				t.Errorf("%s: mode %v, want 0600", w.name, info.Mode().Perm())
			}
			bpNoTemp(t, w.name, dir, 1)
			if b, _ := os.ReadFile(path); !strings.Contains(string(b), bpSecret) {
				t.Errorf("%s: the credential is not at the target", w.name)
			}
		})
		t.Run(w.name+"/planted symlink at the temp name", func(t *testing.T) {
			dir := t.TempDir()
			path := filepath.Join(dir, "auth.json")
			victim := filepath.Join(dir, "victim.txt")
			if err := os.WriteFile(victim, []byte("original"), 0o644); err != nil {
				t.Fatal(err)
			}
			tmp := path + "." + strconv.Itoa(os.Getpid()) + ".tmp"
			if err := os.Symlink(victim, tmp); err != nil {
				t.Skip("no symlinks")
			}
			if err := w.write(path); err != nil {
				t.Fatalf("%s: %v", w.name, err)
			}
			if b, _ := os.ReadFile(victim); string(b) != "original" {
				t.Errorf("%s: the planted link's target was written: %q", w.name, b)
			}
			if info, _ := os.Stat(path); info == nil || info.Mode().Perm() != 0o600 {
				t.Errorf("%s: the real file is missing or not 0600", w.name)
			}
			if b, _ := os.ReadFile(path); !strings.Contains(string(b), bpSecret) {
				t.Errorf("%s: the credential is not at the target", w.name)
			}
			// the planted link itself is the only extra entry; no *.tmp file of ours
			entries, _ := os.ReadDir(dir)
			for _, e := range entries {
				if strings.HasSuffix(e.Name(), ".tmp") && e.Name() != filepath.Base(tmp) {
					t.Errorf("%s: temp file %s left behind", w.name, e.Name())
				}
			}
		})
		t.Run(w.name+"/target is a symlink", func(t *testing.T) {
			dir := t.TempDir()
			path := filepath.Join(dir, "auth.json")
			victim := filepath.Join(dir, "victim.txt")
			if err := os.WriteFile(victim, []byte("original"), 0o644); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(victim, path); err != nil {
				t.Skip("no symlinks")
			}
			if err := w.write(path); err != nil {
				t.Fatalf("%s: %v", w.name, err)
			}
			if b, _ := os.ReadFile(victim); string(b) != "original" {
				t.Errorf("%s: wrote through the target symlink: %q", w.name, b)
			}
			if info, err := os.Lstat(path); err != nil || info.Mode()&os.ModeSymlink != 0 || info.Mode().Perm() != 0o600 {
				t.Errorf("%s: target should be a regular 0600 file replacing the link (err %v)", w.name, err)
			}
			bpNoTemp(t, w.name, dir, 2)
		})
		t.Run(w.name+"/parent directory 0700", func(t *testing.T) {
			root := t.TempDir()
			dir := filepath.Join(root, "new", "auth-dir")
			if err := w.write(filepath.Join(dir, "auth.json")); err != nil {
				t.Fatalf("%s: %v", w.name, err)
			}
			for _, d := range []string{filepath.Join(root, "new"), dir} {
				if info, err := os.Stat(d); err != nil || info.Mode().Perm() != 0o700 {
					t.Errorf("%s: created directory %s mode %v (err %v), want 0700", w.name, d, info.Mode().Perm(), err)
				}
			}
		})
		t.Run(w.name+"/read-only directory leaves no temp file", func(t *testing.T) {
			if os.Geteuid() == 0 {
				t.Skip("root ignores directory modes")
			}
			dir := t.TempDir()
			if err := os.Chmod(dir, 0o500); err != nil {
				t.Fatal(err)
			}
			defer os.Chmod(dir, 0o700) //nolint:errcheck
			if err := w.write(filepath.Join(dir, "auth.json")); err == nil {
				t.Errorf("%s: expected an error in a read-only directory", w.name)
			}
			_ = os.Chmod(dir, 0o700)
			bpNoTemp(t, w.name, dir, 0)
		})
		t.Run(w.name+"/concurrent writers", func(t *testing.T) {
			dir := t.TempDir()
			path := filepath.Join(dir, "auth.json")
			var wg sync.WaitGroup
			for i := 0; i < 20; i++ {
				wg.Add(1)
				go func() {
					defer wg.Done()
					if err := w.write(path); err != nil {
						t.Errorf("%s: %v", w.name, err)
					}
				}()
			}
			wg.Wait()
			b, _ := os.ReadFile(path)
			if !strings.Contains(string(b), bpSecret) || !json.Valid(b) {
				t.Errorf("%s: file is not valid credential JSON: %q", w.name, b)
			}
			bpNoTemp(t, w.name, dir, 1)
		})
	}
}
