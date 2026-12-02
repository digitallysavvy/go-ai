package harnessutil

import (
	"bytes"
	"context"
	"github.com/digitallysavvy/go-ai/pkg/providerutils"
	"os"
	"os/exec"
	"path/filepath"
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
