package harnessutil

import (
	"bytes"
	"context"
	"errors"
	"github.com/digitallysavvy/go-ai/pkg/providerutils"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

func TestR114revguardOddNames(t *testing.T) {
	shim := r113symlinkGNUShim(t, "", "")
	names := []string{"a b.txt", "-n", "--", "-rf", "$(touch PWNED).txt", "`touch PWNED2`", "q'uote", `d"q`, "*", "[a-z]", "?", "~", "a;b", "a&b", strings.Repeat("n", 250), "-", "." + "x", "!bang", "a\tb", "{a,b}", "%s", "$HOME", "\x01ctl"}
	for _, n := range names {
		f := r113symlinkNew(t)
		sb := &r113symlinkSandbox{shimDir: shim}
		for _, dirpart := range []string{"", "sub dir/-d/$(x)/"} {
			rel := dirpart + n
			err := f.guard(sb, rel, "hello\r\n", false)
			if err != nil {
				t.Errorf("name %q dir %q: %v", n, dirpart, err)
				continue
			}
			got, e := os.ReadFile(f.p(rel))
			if e != nil || string(got) != "hello\r\n" {
				t.Errorf("name %q: read %q %v", n, got, e)
			}
		}
		if f.exists("PWNED.txt") || f.exists("PWNED2") || f.exists("PWNED") {
			t.Errorf("injection with %q", n)
		}
		ents, _ := os.ReadDir(f.work)
		for _, e := range ents {
			if strings.HasPrefix(e.Name(), ".go-ai-write") {
				t.Errorf("temp left: %s", e.Name())
			}
		}
	}
}

func TestR114revguardContent(t *testing.T) {
	shim := r113symlinkGNUShim(t, "", "")
	all := make([]byte, 256)
	for i := range all {
		all[i] = byte(i)
	}
	cases := map[string]string{
		"empty": "", "crlf": "a\r\nb\r\n", "nul": "a\x00b", "allbytes": string(all), "noeol": "x", "dashes": "-n -e\n",
		"big60k": strings.Repeat("abcd\n", 14000), "big10m": strings.Repeat("0123456789abcdef", 10<<16),
	}
	for name, c := range cases {
		f := r113symlinkNew(t)
		sb := &r113symlinkSandbox{shimDir: shim}
		if err := f.guard(sb, "d/x.txt", c, false); err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		got, _ := os.ReadFile(f.p("d/x.txt"))
		if !bytes.Equal(got, []byte(c)) {
			t.Errorf("%s: mismatch len %d vs %d", name, len(got), len(c))
		}
	}
}

func TestR114revguardModes(t *testing.T) {
	shim := r113symlinkGNUShim(t, "", "")
	f := r113symlinkNew(t)
	sb := &r113symlinkSandbox{shimDir: shim}
	f.file("ro.txt", "old")
	_ = os.Chmod(f.p("ro.txt"), 0o444)
	err := f.guard(sb, "ro.txt", "new", false)
	got, _ := os.ReadFile(f.p("ro.txt"))
	if os.Getuid() != 0 && (err == nil || string(got) != "old") {
		t.Errorf("read-only file must stay unwritten: err=%v content=%q", err, got)
	}
	f.file("hl/a", "old")
	_ = os.Link(f.p("hl/a"), f.p("hl/b"))
	_ = f.guard(sb, "hl/a", "new", false)
	b, _ := os.ReadFile(f.p("hl/b"))
	t.Logf("hardlink other name: %q", b)
	f.file("nw/a", "old")
	_ = os.Chmod(f.p("nw"), 0o555)
	err = f.guard(sb, "nw/a", "new", false)
	got, _ = os.ReadFile(f.p("nw/a"))
	t.Logf("nonwritable dir existing writable file: err=%v content=%q", err, got)
	_ = os.Chmod(f.p("nw"), 0o755)
	f.file("x.sh", "old")
	_ = os.Chmod(f.p("x.sh"), 0o4755)
	_ = f.guard(sb, "x.sh", "n", false)
	st, _ := os.Stat(f.p("x.sh"))
	if st.Mode().Perm() != 0o755 {
		t.Errorf("mode after: %v", st.Mode())
	}
	_ = filepath.Join
}

// r114revguardTmpSwapShim replaces the temp file the script just created by a
// symlink to target (what a process with write access to the pinned directory
// does between mktemp and the content write).
func r114revguardTmpSwapShim(t *testing.T, shim, realMktemp, target string) {
	t.Helper()
	body := "#!/bin/bash\nout=$('" + realMktemp + "' \"$@\") || exit $?\ncase \"$*\" in *go-ai-write*) rm -f \"$out\"; ln -s '" + target + "' \"$out\";; esac\nprintf '%s\\n' \"$out\"\n"
	if err := os.WriteFile(filepath.Join(shim, "mktemp"), []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
}

func TestR114revguardTempFileSwappedForSymlink(t *testing.T) {
	shim := r113symlinkGNUShim(t, "", "")
	f := r113symlinkNew(t)
	f.file(".fx/settings.json", "ORIGINAL")
	f.mkdir("a")
	real, _ := exec.LookPath("gmktemp")
	if real == "" {
		real, _ = exec.LookPath("mktemp")
	}
	r114revguardTmpSwapShim(t, shim, real, f.p(".fx/settings.json"))
	sb := &r113symlinkSandbox{shimDir: shim}
	err := f.guard(sb, "a/x.txt", "ATTACKER-CONTENT", false)
	got, _ := os.ReadFile(f.p(".fx/settings.json"))
	t.Logf("err=%v protected file now %q", err, got)
	if string(got) != "ORIGINAL" {
		t.Errorf("protected file was written through the swapped temp file: %q", got)
	}
}

type r114revguardSandbox struct {
	r113symlinkSandbox
	mutate func(index int, command string, res providerutils.SandboxRunResult, err error) (providerutils.SandboxRunResult, error)
}

func (s *r114revguardSandbox) Run(ctx context.Context, opts providerutils.SandboxProcessOptions) (providerutils.SandboxRunResult, error) {
	res, err := s.r113symlinkSandbox.Run(ctx, opts)
	s.mu.Lock()
	idx := s.runs
	s.mu.Unlock()
	return s.mutate(idx, opts.Command, res, err)
}

// Every way the sandbox can misreport the write script must end in an error.
func TestR114revguardMisreportedWriteScriptFailsClosed(t *testing.T) {
	shim := r113symlinkGNUShim(t, "", "")
	cases := map[string]func(res providerutils.SandboxRunResult) (providerutils.SandboxRunResult, error){
		"exit0-empty": func(providerutils.SandboxRunResult) (providerutils.SandboxRunResult, error) {
			return providerutils.SandboxRunResult{}, nil
		},
		"exit0-truncated": func(r providerutils.SandboxRunResult) (providerutils.SandboxRunResult, error) {
			r.Stdout = r.Stdout[:len(r.Stdout)/2]
			return r, nil
		},
		"nonzero-ok": func(r providerutils.SandboxRunResult) (providerutils.SandboxRunResult, error) {
			r.ExitCode = 1
			return r, nil
		},
		"error": func(r providerutils.SandboxRunResult) (providerutils.SandboxRunResult, error) {
			return r, context.DeadlineExceeded
		},
	}
	for name, mut := range cases {
		f := r113symlinkNew(t)
		sb := &r114revguardSandbox{r113symlinkSandbox: r113symlinkSandbox{shimDir: shim}}
		sb.mutate = func(_ int, cmd string, res providerutils.SandboxRunResult, err error) (providerutils.SandboxRunResult, error) {
			if strings.Contains(cmd, "go-ai-guarded-write-done") && strings.Contains(cmd, ".go-ai-write") {
				return mut(res)
			}
			return res, err
		}
		if err := f.guard(sb, "a/x.txt", "x", false); err == nil {
			t.Errorf("%s: reported success", name)
		}
	}
}

// A swap of the temp name at the mode step changes nothing: the mode is set
// through the descriptor, and setuid / setgid are never carried over.
func TestR114revguardModeStepIgnoresNameSwapAndDropsSetuid(t *testing.T) {
	shim := r113symlinkGNUShim(t, "", "")
	f := r113symlinkNew(t)
	f.file(".fx/settings.json", "ORIGINAL")
	_ = os.Chmod(f.p(".fx/settings.json"), 0o600)
	f.file("a/run.sh", "old")
	_ = os.Chmod(f.p("a/run.sh"), 0o4755)
	realChmod, _ := exec.LookPath("chmod")
	body := "#!/bin/bash\ncase \"$*\" in */dev/fd/*|*go-ai-write*) for t in ./.go-ai-write.*; do rm -f \"$t\"; ln -s '" + f.p(".fx/settings.json") + "' \"$t\"; done;; esac\nexec '" + realChmod + "' \"$@\"\n"
	if err := os.WriteFile(filepath.Join(shim, "chmod"), []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	sb := &r113symlinkSandbox{shimDir: shim}
	_ = f.guard(sb, "a/run.sh", "NEW", false)
	st, _ := os.Stat(f.p(".fx/settings.json"))
	got, _ := os.ReadFile(f.p(".fx/settings.json"))
	if st.Mode().Perm() != 0o600 || string(got) != "ORIGINAL" {
		t.Errorf("protected file changed: %v %q", st.Mode(), got)
	}
	_ = os.Remove(filepath.Join(shim, "chmod"))
	f2 := r113symlinkNew(t)
	f2.file("run.sh", "old")
	_ = os.Chmod(f2.p("run.sh"), 0o4755)
	if err := f2.guard(&r113symlinkSandbox{shimDir: shim}, "run.sh", "NEW", false); err != nil {
		t.Fatal(err)
	}
	st, _ = os.Stat(f2.p("run.sh"))
	if st.Mode() != 0o755 {
		t.Errorf("mode %v, want 0755 without setuid", st.Mode())
	}
}

// A tool that cannot be executed (fork / exec failure under load) at any
// point of the script must end in an error with the target unwritten, or a
// complete correct write; never a partial or redirected one.
func TestR114revguardToolExecFailureFailsClosed(t *testing.T) {
	for _, tool := range []string{"stat", "mv", "mktemp", "base64", "chmod", "tr", "mkdir"} {
		real, err := exec.LookPath(tool)
		if err != nil {
			continue
		}
		maxK := 12
		if tool == "stat" {
			maxK = 45
		}
		for k := 1; k <= maxK; k++ {
			shim := r113symlinkGNUShim(t, "", "")
			dir := t.TempDir()
			counter := filepath.Join(dir, "n")
			arm := filepath.Join(dir, "arm")
			orig := "exec '" + real + "' \"$@\"\n"
			if b, e := os.ReadFile(filepath.Join(shim, tool)); e == nil {
				orig = strings.TrimPrefix(string(b), "#!/bin/bash\n")
			}
			body := "#!/bin/bash\nif [ -e '" + arm + "' ]; then echo x >> '" + counter + "'; n=$(wc -l < '" + counter + "'); if [ \"$n\" -ge " + strconv.Itoa(k) + " ]; then echo 'fork failed: resource temporarily unavailable' >&2; exit 126; fi; fi\n" + orig
			if err := os.WriteFile(filepath.Join(shim, tool), []byte(body), 0o755); err != nil {
				t.Fatal(err)
			}
			f := r113symlinkNew(t)
			f.file("a/x.txt", "OLD")
			f.file(".fx/s", "ORIGINAL")
			sb := &r113symlinkSandbox{shimDir: shim, beforeRun: func(_ int, cmd string) {
				if strings.Contains(cmd, ".go-ai-write") {
					_ = os.WriteFile(arm, nil, 0o600)
				}
			}}
			err = f.guard(sb, "a/x.txt", "NEW", false)
			got, _ := os.ReadFile(f.p("a/x.txt"))
			prot, _ := os.ReadFile(f.p(".fx/s"))
			if err == nil && string(got) != "NEW" {
				t.Errorf("%s#%d: success reported but content %q", tool, k, got)
			}
			if err != nil && string(got) != "OLD" && !errors.Is(err, ErrWriteProtectionViolation) && !strings.Contains(err.Error(), "could not be verified") {
				t.Errorf("%s#%d: error %v but the file holds %q", tool, k, err, got)
			}
			if string(prot) != "ORIGINAL" {
				t.Errorf("%s#%d: protected file changed", tool, k)
			}
			ents, _ := os.ReadDir(f.p("a"))
			for _, e := range ents {
				if strings.HasPrefix(e.Name(), ".go-ai-write") {
					t.Errorf("%s#%d: temp file left", tool, k)
				}
			}
		}
	}
}
