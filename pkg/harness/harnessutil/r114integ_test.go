package harnessutil

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// r114integUutilsShim finds uutils coreutils builds of the tools the guarded
// write runs (the plain name, as on Ubuntu 26.04 where /usr/bin/stat, mktemp
// and realpath are uutils, or a uu- / uu_ prefixed install) and puts them first
// on PATH under their plain names. found lists "tool=path (version)"; the
// directory is "" when neither stat nor mktemp is uutils.
func r114integUutilsShim(t *testing.T) (dir string, found []string) {
	t.Helper()
	dir = t.TempDir()
	have := map[string]bool{}
	for _, tool := range []string{"stat", "mktemp", "realpath", "chmod", "base64", "mv", "mkdir", "tr", "rm", "ln"} {
		for _, name := range []string{tool, "uu-" + tool, "uu_" + tool} {
			p, err := exec.LookPath(name)
			if err != nil {
				continue
			}
			out, err := exec.Command(p, "--version").CombinedOutput()
			if err != nil || !strings.Contains(string(out), "uutils") {
				continue
			}
			first, _, _ := strings.Cut(string(out), "\n")
			found = append(found, tool+"="+p+" ("+first+")")
			have[tool] = true
			// The wrapper calls the uutils binary by its absolute path,
			// never a name this directory shadows.
			if err := os.WriteFile(filepath.Join(dir, tool), []byte("#!/bin/bash\nexec '"+p+"' \"$@\"\n"), 0o755); err != nil {
				t.Fatal(err)
			}
			break
		}
	}
	if !have["stat"] && !have["mktemp"] {
		return "", found
	}
	return dir, found
}

// Round 114 integrator: the guarded write on uutils coreutils (the default
// stat / mktemp / realpath of Ubuntu 26.04 and the CI runner, where the GNU
// copies are gnu<tool>). The REAL script runs against the uutils binaries:
// either the probe accepts the userland and every write below is a correct
// guarded write, or the probe rejects it and the write fails closed
// (ErrGuardedWriteUnsupported: fx then asks for approval). A host without
// uutils says so and skips; it does not count as covered.
func TestR114integGuardedWriteOnUutils(t *testing.T) {
	shim, found := r114integUutilsShim(t)
	if shim == "" {
		t.Skipf("uutils coreutils not installed on this %s host (found: %v): the guarded write was NOT run on uutils here; the Ubuntu 26.04 CI runner runs it (/usr/bin/stat is uutils there)", runtime.GOOS, found)
	}
	t.Logf("uutils tools on PATH for the sandbox: %s", strings.Join(found, "; "))
	sb := &r113symlinkSandbox{shimDir: shim}
	supported, err := GuardedWriteSupported(t.Context(), sb)
	if err != nil {
		t.Fatal(err)
	}
	f := r113symlinkNew(t)
	f.file(".fx/settings.json", "PROTECTED")
	f.file("a/old.txt", "old")
	if !supported {
		t.Logf("probe on uutils: UNSUPPORTED (fail closed: every fx edit asks for approval)")
		err := f.guard(sb, "a/new.txt", "NEW", false)
		if !errors.Is(err, ErrGuardedWriteUnsupported) {
			t.Fatalf("unsupported userland: err = %v, want ErrGuardedWriteUnsupported", err)
		}
		if _, statErr := os.Lstat(f.p("a/new.txt")); !os.IsNotExist(statErr) {
			t.Fatal("unsupported userland: the file was written")
		}
		return
	}
	t.Logf("probe on uutils: SUPPORTED (the guarded write runs)")

	// A new file and an overwrite keep the content and the mode.
	if err := f.guard(sb, "a/new.txt", "NEW\n", false); err != nil {
		t.Fatalf("new file: %v", err)
	}
	if err := os.Chmod(f.p("a/old.txt"), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := f.guard(sb, "a/old.txt", "REPLACED", false); err != nil {
		t.Fatalf("overwrite: %v", err)
	}
	for rel, want := range map[string]string{"a/new.txt": "NEW\n", "a/old.txt": "REPLACED"} {
		if got, _ := os.ReadFile(f.p(rel)); string(got) != want {
			t.Errorf("%s = %q, want %q", rel, got, want)
		}
	}
	if st, _ := os.Stat(f.p("a/old.txt")); st == nil || st.Mode().Perm() != 0o750 {
		t.Errorf("overwrite mode = %v, want 0750", st)
	}
	// A protected target and a component swapped for a symlink into the
	// protected directory are refused by the script's own checks.
	if err := f.guard(sb, ".fx/settings.json", "PWN", true); err == nil {
		t.Error("protected target was written")
	}
	f.link(".fx", "b")
	if err := f.guard(sb, "b/settings.json", "PWN", true); err == nil {
		t.Error("write through a symlinked component was not refused")
	}
	if got, _ := os.ReadFile(f.p(".fx/settings.json")); string(got) != "PROTECTED" {
		t.Errorf("protected file = %q", got)
	}
	// A read-only file stays unwritten (non-root).
	f.file("a/ro.txt", "ro")
	if err := os.Chmod(f.p("a/ro.txt"), 0o444); err != nil {
		t.Fatal(err)
	}
	if err := f.guard(sb, "a/ro.txt", "W", false); os.Getuid() != 0 && err == nil {
		t.Error("read-only file was replaced")
	}
	ents, _ := os.ReadDir(f.p("a"))
	for _, e := range ents {
		if strings.HasPrefix(e.Name(), ".go-ai-write") {
			t.Errorf("temp file left: %s", e.Name())
		}
	}
}
