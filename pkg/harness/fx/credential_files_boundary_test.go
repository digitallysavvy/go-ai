package fx

// W11a (harness credential files): the host-side credential file boundary.
//
// Boundary: a refreshed credential written to the user's own auth file is
// readable by the owner only (mode 0600), lands at the target by rename (no
// temporary file left), and its content is written to no other path. Twin
// writers (one per adapter, plus fx's file store): claudecode
// writeClaudeCredentialFile, codex writeCodexAuthFile, opencode writeAuthStore,
// grokbuild persistAuthRecords, fx persistCredential and fx fileStore. The
// symlink row records a known difference between them (cr-th-E.md,
// "credential temp files"): a temp name an attacker can predict
// (<path>.<pid>.tmp, written with os.WriteFile) follows a planted symlink; fx's
// fileStore uses a random name and O_EXCL. The expectation is pinned so that a
// fix flips it on purpose. Only the rows of this package are here; the same
// table is in the sibling packages.

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/jsonorder"
)

const bpSecret = "bp-credential-secret-value"

var bpWriters = []struct {
	name                        string
	write                       func(path string) error
	symlinkable, followsSymlink bool
}{
	{"fx persistCredential", func(p string) error {
		return persistCredential(p, &Credential{AccessToken: bpSecret, RefreshToken: "r", ExpiresAt: 1})
	}, true, true},
	{"fx fileStore", func(p string) error {
		o := &jsonorder.Object{}
		o.Set("token", bpSecret)
		return fileStore(p).write(context.Background(), o)
	}, true, false},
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
			entries, _ := os.ReadDir(dir)
			if len(entries) != 1 {
				t.Errorf("%s left %d files in the directory, want only the credential file", w.name, len(entries))
			}
			if b, _ := os.ReadFile(path); !strings.Contains(string(b), bpSecret) {
				t.Errorf("%s: the credential is not at the target", w.name)
			}
		})
		if !w.symlinkable {
			continue
		}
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
			_ = w.write(path)
			b, _ := os.ReadFile(victim)
			follows := strings.Contains(string(b), bpSecret)
			if follows != w.followsSymlink {
				t.Errorf("%s: writes through a planted temp symlink = %v, pinned %v (cr-th-E.md credential temp files)", w.name, follows, w.followsSymlink)
			}
		})
	}
}
