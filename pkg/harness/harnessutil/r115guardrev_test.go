//go:build !windows

package harnessutil

// Round 115 independent review of the guard slice. Rows run against every
// tool set the host offers, with the owner's shim harness (a shim never
// calls the tool name it shadows).

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/providerutils"
)

var r115guardrevRows = []struct {
	name string
	run  func(t *testing.T, ts r115guardTools)
}{
	{"HereReportsTheKernelLocationNotACachedName", r115guardrevHereDecoy},
	{"ExactLimit", r115guardrevExactLimit},
	{"HostileEnvironment", r115guardrevHostileEnv},
	{"NewFileModeFollowsUmask", r115guardrevModes},
	{"ReplaceableDoesNotNeedFind", r115guardrevNoFind},
	{"NulInPathTruncatedCommand", r115guardrevNul},
}

func TestR115guardrevMatrix(t *testing.T) {
	supportedAny := false
	for _, ts := range r115guardToolsets() {
		t.Run(ts.name, func(t *testing.T) {
			e := ts.env(t, nil)
			supported := e.supported()
			allGNU := true
			for _, tool := range r115guardToolNames {
				allGNU = allGNU && ts.impl[tool] == "GNU"
			}
			// On Linux a complete GNU coreutils set MUST pass the behavioural
			// probe: a failure means /dev/fd chmod, stat -c %f, mktemp -u or
			// mv -T differ from what the script relies on, and every fx edit
			// would silently ask for approval (or, worse, the rows below
			// would never run).
			if runtime.GOOS == "linux" && allGNU && !supported {
				t.Fatalf("GNU coreutils on Linux failed the probe: %s", ts)
			}
			if !supported {
				return
			}
			supportedAny = true
			for _, row := range r115guardrevRows {
				t.Run(row.name, func(t *testing.T) { row.run(t, ts) })
			}
		})
	}
	if runtime.GOOS == "linux" && !supportedAny {
		t.Fatal("no tool set passed the probe on Linux: the review rows did not run")
	}
}

// Decoy: the pinned directory is moved into .fx and a new directory is
// created at its old name. A shell that reports its location from a cached
// path string (bash pwd -P / cd -P . on bash 5) would see the decoy, report
// "not protected" and the write into .fx would go unreported.
func r115guardrevHereDecoy(t *testing.T, ts r115guardTools) {
	move := `case "$*" in *-fT*) d=$(pwd -P); case "$d" in */a) "$R_MV" "$d" "$R115_FX/a" && "$R_MKDIR" "$d" ;; esac ;; esac`
	for _, tc := range []struct {
		name    string
		hooks   map[string]r115hook
		existed bool
	}{
		{"new file, moved before the rename", map[string]r115hook{"mv": {before: move}}, false},
		{"new file, moved after the rename", map[string]r115hook{"mv": {after: move}}, false},
		{"existing file, moved after the rename", map[string]r115hook{"mv": {after: move}}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := ts.env(t, tc.hooks)
			e.f.mkdir("a")
			if tc.existed {
				e.f.file("a/cfg", "old")
			}
			err := e.write("a/cfg", "payload")
			if !errors.Is(err, ErrWriteProtectionViolation) {
				t.Fatalf("err = %v, want ErrWriteProtectionViolation (the decoy hid the move)", err)
			}
			if !tc.existed && e.f.exists(".fx/a/cfg") {
				t.Error("the created file was left in the protected location")
			}
		})
	}
}

// Exactly at the limit, one byte either side, with bytes that are not valid
// UTF-8 and multi-byte text cut mid-rune: byte-exact or ErrGuardedWriteTooLarge
// with nothing run.
func r115guardrevExactLimit(t *testing.T, ts r115guardTools) {
	euro := strings.Repeat("€", 22500)                    // 67500 bytes
	cut := strings.Repeat("€", 22499) + "\xe2\x82"        // 67499 bytes, last rune cut
	allBytes := strings.Repeat("\x00\r\n\xff\x80", 13500) // 67500 bytes
	for name, c := range map[string]string{"euro67500": euro, "cut67499": cut, "bytes67500": allBytes, "x67500": strings.Repeat("x", 67500)} {
		e := ts.env(t, nil)
		if err := e.write("d/f", c); err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		if got := e.read("d/f"); got != c {
			t.Errorf("%s: %d bytes written, want %d", name, len(got), len(c))
		}
		e.noTempLeft()
	}
	for name, c := range map[string]string{"euro+1": euro + "\xe2", "x67501": strings.Repeat("x", 67501)} {
		e := ts.env(t, nil)
		e.f.file("d/f", "old")
		err := e.write("d/f", c)
		if !errors.Is(err, ErrGuardedWriteTooLarge) {
			t.Errorf("%s: err = %v, want ErrGuardedWriteTooLarge", name, err)
		}
		if e.sb.runs != 0 || e.read("d/f") != "old" {
			t.Errorf("%s: %d commands ran or the file changed", name, e.sb.runs)
		}
	}
}

// Environment of the sandbox shell: CDPATH, IFS, a hostile locale, posix mode,
// a BASH_ENV file that turns noclobber and noglob on, a component named like
// an option. The write must succeed byte-exactly or fail without touching the
// protected directory.
func r115guardrevHostileEnv(t *testing.T, ts r115guardTools) {
	e := ts.env(t, nil)
	benv := filepath.Join(t.TempDir(), "benv")
	if err := os.WriteFile(benv, []byte("set -C -f\nshopt -s nullglob dotglob 2>/dev/null\nIFS=/\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	e.sb.env = append(e.sb.env, "CDPATH="+e.f.work+":/", "IFS=/", "LC_ALL=tr_TR.UTF-8", "LANG=tr_TR.UTF-8", "POSIXLY_CORRECT=1", "BASH_ENV="+benv, "ENV="+benv)
	before := e.snapshot()
	e.f.mkdir("-rf")
	e.f.mkdir("sub")
	e.f.file("-rf/-n", "old")
	for _, rel := range []string{"-rf/-n", "sub/IKİ", "-rf/new/ILI", "sub/I"} {
		if err := e.write(rel, "payload\n"); err != nil {
			t.Errorf("%s: %v", rel, err)
			continue
		}
		if got := e.read(rel); got != "payload\n" {
			t.Errorf("%s: content %q", rel, got)
		}
	}
	if e.snapshot() != before {
		t.Error("the protected directory changed")
	}
	// Case folding is ASCII only whatever the locale: .FX and .fX are .fx.
	for _, rel := range []string{".FX/x", ".fX/x", ".Agents/Skills/x"} {
		if err := e.write(rel, "p"); !errors.Is(err, ErrWriteProtectedPath) {
			t.Errorf("%s: err = %v, want ErrWriteProtectedPath", rel, err)
		}
	}
	if e.snapshot() != before {
		t.Error("the protected directory changed")
	}
	e.noTempLeft()
}

// New file: 0666 &^ umask whatever the umask; existing file: its mode, minus
// setuid / setgid / sticky.
func r115guardrevModes(t *testing.T, ts r115guardTools) {
	old := syscall.Umask(0o077)
	defer syscall.Umask(old)
	e := ts.env(t, nil)
	if err := e.write("n/new", "x"); err != nil {
		t.Fatal(err)
	}
	if info, _ := os.Stat(e.f.p("n/new")); info.Mode().Perm() != 0o600 {
		t.Errorf("new file mode %v, want 0600 under umask 077", info.Mode().Perm())
	}
	e.f.file("n/ex", "old")
	if err := os.Chmod(e.f.p("n/ex"), os.ModeSetgid|0o755); err != nil {
		t.Fatal(err)
	}
	if err := e.write("n/ex", "new"); err != nil {
		t.Fatal(err)
	}
	if info, _ := os.Stat(e.f.p("n/ex")); info.Mode() != 0o755 {
		t.Errorf("existing file mode %v, want 0755 (setgid dropped)", info.Mode())
	}
}

// GuardedWriteReplaceable must not depend on find (uutils findutils may lack
// -links): a find that always fails must not change the answer.
func r115guardrevNoFind(t *testing.T, ts r115guardTools) {
	e := ts.env(t, nil)
	e.f.file("a/one", "x")
	e.f.file("a/two", "x")
	if err := os.Link(e.f.p("a/two"), e.f.p("a/three")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(e.sb.shimDir, "find"), []byte("#!/bin/sh\nexit 99\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	for path, want := range map[string]bool{"a/one": true, "a/two": false, "a/three": false, "a/new": true} {
		got, err := GuardedWriteReplaceable(t.Context(), e.sb, e.f.p(path))
		if err != nil || got != want {
			t.Errorf("%s: replaceable = %v (err %v), want %v", path, got, err, want)
		}
	}
	// The size helper reads the size of a file and 0 for a missing one.
	for path, want := range map[string]int64{"a/one": 1, "a/none": 0} {
		got, err := GuardedWriteFileSize(t.Context(), e.sb, e.f.p(path))
		if err != nil || got != want {
			t.Errorf("%s: size = %d (err %v), want %d", path, got, err, want)
		}
	}
}

// r115guardrevNulCut is a transport that ends the command at the first NUL,
// as a C string does (Go's exec refuses a NUL, other backends truncate).
type r115guardrevNulCut struct{ *r113symlinkSandbox }

func (s r115guardrevNulCut) Run(ctx context.Context, opts providerutils.SandboxProcessOptions) (providerutils.SandboxRunResult, error) {
	if i := strings.IndexByte(opts.Command, 0); i >= 0 {
		opts.Command = opts.Command[:i]
	}
	return s.r113symlinkSandbox.Run(ctx, opts)
}

// A NUL in a path truncates the script on a transport that cuts at NUL: the
// closing token is never printed, so the write is an error, and nothing was
// created.
func r115guardrevNul(t *testing.T, ts r115guardTools) {
	e := ts.env(t, nil)
	e.f.mkdir("d")
	before := e.snapshot()
	cut := r115guardrevNulCut{e.sb}
	for _, rel := range []string{"d/f\x00x", "d\x00/x/f", "d/n\x00/../../.fx/s", "n\x00/a/b/c/d"} {
		for _, skip := range []bool{false, true} {
			err := e.f.guard(cut, rel, "payload", skip)
			if err == nil {
				t.Errorf("%q (skipDecision %v): a command cut at a NUL reported success", rel, skip)
			}
		}
	}
	if e.f.exists("d/f") || e.f.exists("d/x") || e.f.exists("n") || e.snapshot() != before {
		t.Error("something was created or the protected directory changed")
	}
	e.noTempLeft()
}
