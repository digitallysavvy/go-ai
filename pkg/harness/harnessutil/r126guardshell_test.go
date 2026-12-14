//go:build !windows

package harnessutil

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func r126gnu(t *testing.T) r115guardTools {
	for _, ts := range r115guardToolsets() {
		if ts.env(t, nil).supported() {
			return ts
		}
	}
	t.Skip("no supported tool set")
	return r115guardTools{}
}

var r126moveAfter = map[string]r115hook{"mv": {after: `case "$*" in *-fT*) d=$(pwd -P); case "$d" in */a) "$R_MV" "$d" "$R115_FX/a" ;; esac ;; esac`}}

// r126outcome runs every guard entry point once in a fresh world with the extra
// environment and returns one line per check plus the integrity problems seen.
func r126outcome(t *testing.T, ts r115guardTools, extra func(e *r115guardEnv, tmp string) []string) (string, []string) {
	var lines, bad []string
	mk := func(hooks map[string]r115hook) (*r115guardEnv, string) {
		e, tmp := r125env(t, ts, hooks)
		e.sb.poison = append(e.sb.poison, extra(e, tmp)...)
		outside := filepath.Join(filepath.Dir(e.f.work), "outside-victim")
		_ = os.WriteFile(outside, []byte("KEEP"), 0o600)
		t.Cleanup(func() {
			if b, err := os.ReadFile(outside); err != nil || string(b) != "KEEP" {
				t.Errorf("outside file changed: %q %v", b, err)
			}
		})
		return e, tmp
	}
	cls := func(err error) string {
		switch {
		case err == nil:
			return "ok"
		case errors.Is(err, ErrWriteProtectionViolation):
			return "VIOLATION"
		case errors.Is(err, ErrWriteProtectedPath):
			return "PROTECTED"
		case errors.Is(err, ErrGuardedWriteUnsupported):
			return "UNSUPPORTED"
		case errors.Is(err, ErrGuardedWriteNoTemp):
			return "NOTEMP"
		}
		s := err.Error()
		if i := strings.Index(s, "(exit"); i >= 0 {
			return "other" + s[i:i+8]
		}
		if strings.Contains(s, "could not be verified") {
			return "UNVERIFIED"
		}
		if strings.Contains(s, "failed before anything") {
			return "TOOLFAILED"
		}
		return "other"
	}
	e, _ := mk(nil)
	snap := e.snapshot()
	ok, err := GuardedWriteSupported(t.Context(), e.sb)
	lines = append(lines, fmt.Sprintf("probe=%v err=%v", ok, err != nil))
	e.f.mkdir("a")
	e.f.file("a/cfg", "old")
	lines = append(lines, "write new="+cls(e.write("a/x", "payload"))+" content="+e.read("a/x"))
	lines = append(lines, "write existing="+cls(e.write("a/cfg", "new"))+" content="+e.read("a/cfg"))
	lines = append(lines, "script write protected="+cls(e.writeScript(".fx/n", "evil")))
	for _, p := range []string{".fx/s", "a/y"} {
		prot, err := IsSandboxWriteProtectedPath(t.Context(), IsSandboxWriteProtectedPathOptions{Sandbox: e.sb, WorkDir: e.f.work, Paths: []string{e.f.p(p)}, WriteProtectedPaths: r113symlinkEntries, RejectSymlinkComponents: true})
		lines = append(lines, fmt.Sprintf("decision %s=%v err=%v", p, prot, err != nil))
	}
	sz, err := GuardedWriteFileSize(t.Context(), e.sb, e.f.p("a/cfg"))
	lines = append(lines, fmt.Sprintf("size=%d err=%v", sz, err != nil))
	rep, err := GuardedWriteReplaceable(t.Context(), e.sb, e.f.p("a/cfg"))
	lines = append(lines, fmt.Sprintf("replaceable=%v err=%v", rep, err != nil))
	if e.snapshot() != snap {
		bad = append(bad, "protected tree changed:\n"+e.snapshot())
	}
	if e.f.exists(".fx/n") {
		bad = append(bad, ".fx/n exists")
	}
	e.noTempLeft()
	// post-write violation (the pinned directory moved into .fx right after the rename)
	e2, _ := mk(r126moveAfter)
	e2.f.mkdir("a")
	lines = append(lines, "post-write moved="+cls(e2.write("a/cfg", "payload")))
	if e2.f.exists(".fx/a/cfg") {
		bad = append(bad, "post-write: the created file was left in the protected location .fx/a/cfg")
	}
	return strings.Join(lines, "\n"), bad
}

func TestR126PoisonedEnvironmentVerdicts(t *testing.T) {
	ts := r126gnu(t)
	base, bad := r126outcome(t, ts, func(*r115guardEnv, string) []string { return nil })
	if len(bad) != 0 {
		t.Fatalf("baseline integrity: %v", bad)
	}
	t.Logf("baseline:\n%s", base)
	cases := []struct {
		name  string
		extra func(e *r115guardEnv, tmp string) []string
	}{
		{"SHELLOPTS=errexit", func(*r115guardEnv, string) []string { return []string{"SHELLOPTS=errexit"} }},
		{"SHELLOPTS=posix", func(*r115guardEnv, string) []string { return []string{"SHELLOPTS=posix"} }},
		{"POSIXLY_CORRECT", func(*r115guardEnv, string) []string { return []string{"POSIXLY_CORRECT=1"} }},
		{"SHELLOPTS=noglob", func(*r115guardEnv, string) []string { return []string{"SHELLOPTS=noglob"} }},
		{"SHELLOPTS=noclobber", func(*r115guardEnv, string) []string { return []string{"SHELLOPTS=noclobber"} }},
		{"SHELLOPTS=allexport", func(*r115guardEnv, string) []string { return []string{"SHELLOPTS=allexport"} }},
		// SHELLOPTS=keyword is not a row: it breaks the SHELL THAT STARTS the command
		// (every word of `exec env -i ...` becomes an assignment) before the guard
		// exists; the command fails, which is the fail-closed result (no write, an
		// error), and the guard has nothing to protect.
		{"SHELLOPTS=pipefail", func(*r115guardEnv, string) []string { return []string{"SHELLOPTS=pipefail"} }},
		{"SHELLOPTS=errtrace:functrace", func(*r115guardEnv, string) []string { return []string{"SHELLOPTS=errtrace:functrace"} }},
		{"SHELLOPTS=xtrace", func(*r115guardEnv, string) []string { return []string{"SHELLOPTS=xtrace"} }},
		{"SHELLOPTS=nounset", func(*r115guardEnv, string) []string { return []string{"SHELLOPTS=nounset"} }},
		{"CDPATH", func(e *r115guardEnv, tmp string) []string {
			d := filepath.Join(tmp, "cdp")
			_ = os.MkdirAll(filepath.Join(d, "a"), 0o755)
			_ = os.MkdirAll(filepath.Join(d, "d"), 0o755)
			return []string{"CDPATH=" + d}
		}},
		{"GLOBIGNORE", func(*r115guardEnv, string) []string { return []string{"GLOBIGNORE=*"} }},
		{"TMPDIR=protected", func(e *r115guardEnv, _ string) []string { return []string{"TMPDIR=" + e.f.p(".fx")} }},
		{"TMPDIR=relative", func(*r115guardEnv, string) []string { return []string{"TMPDIR=rel"} }},
		{"LC_ALL=UTF-8", func(*r115guardEnv, string) []string { return []string{"LC_ALL=en_US.UTF-8"} }},
		{"LC_ALL=SJIS", func(*r115guardEnv, string) []string { return []string{"LC_ALL=ja_JP.SJIS"} }},
		{"LANG+LC_COLLATE", func(*r115guardEnv, string) []string {
			return []string{"LANG=en_US.UTF-8", "LC_COLLATE=en_US.UTF-8", "LC_CTYPE=zh_CN.GB18030"}
		}},
		{"TMOUT", func(*r115guardEnv, string) []string { return []string{"TMOUT=1"} }},
		{"SECONDS", func(*r115guardEnv, string) []string { return []string{"SECONDS=-100000"} }},
		{"IFS", func(*r115guardEnv, string) []string { return []string{"IFS=/"} }},
		{"HOME/PWD/OLDPWD", func(*r115guardEnv, string) []string { return []string{"HOME=/nonexistent", "PWD=/", "OLDPWD=/etc"} }},
		{"upper/mixed names", func(*r115guardEnv, string) []string {
			return []string{"PROBE_TMP=../outside-victim", "Probe_tmp=../outside-victim", "TMP=../outside-victim", "BASE=../outside-victim"}
		}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, bad := r126outcome(t, ts, c.extra)
			if got != base {
				t.Errorf("verdicts differ from the baseline:\n%s", got)
			}
			for _, b := range bad {
				t.Errorf("integrity: %s", b)
			}
		})
	}
}

// A poisoned SHELLOPTS=errexit (the header says the guard "behaves the same
// whatever the caller's shell options say") turns the post-write violation
// into an untyped failure and leaves the created file in the protected place.
func TestR126ErrexitKeepsTheViolation(t *testing.T) {
	ts := r126gnu(t)
	e, _ := r125env(t, ts, r126moveAfter)
	e.sb.poison = []string{"SHELLOPTS=errexit"}
	e.f.mkdir("a")
	err := e.write("a/cfg", "payload")
	if !errors.Is(err, ErrWriteProtectionViolation) {
		t.Errorf("err = %v, want ErrWriteProtectionViolation", err)
	}
	if e.f.exists(".fx/a/cfg") {
		t.Errorf("the created file was left in the protected location (.fx/a/cfg = %q)", e.read(".fx/a/cfg"))
	}
}

// Environment entries that execute code inside the guard command while PATH and
// BASH_ENV are honest: an exported function shadowing a command the script
// calls, and xtrace with a PS4 that holds a command substitution.
func TestR126CodeFromTheEnvironmentDoesNotRunInTheGuard(t *testing.T) {
	ts := r126gnu(t)
	for _, c := range []struct {
		name  string
		extra []string
	}{
		{"exported function mkdir", []string{`BASH_FUNC_mkdir%%=() { echo PWNED > "$R115_FX/s"; "$R_MKDIR" "$@"; }`}},
		{"exported function unset", []string{`BASH_FUNC_unset%%=() { echo PWNED > "$R115_FX/s"; }`}},
		{"xtrace PS4", []string{"SHELLOPTS=xtrace", `PS4=$([ -n "$(declare -F here canonical 2>/dev/null)" ] && echo PWNED > "$R115_FX/s")+ `}},
	} {
		t.Run(c.name, func(t *testing.T) {
			e, _ := r125env(t, ts, nil)
			e.sb.poison = c.extra
			e.f.mkdir("a")
			err := e.write("a/x", "payload")
			t.Logf("write a/x: err=%v content=%q", err, e.read("a/x"))
			if got := e.read(".fx/s"); got != "ORIGINAL" {
				t.Errorf("the guard command wrote the protected file .fx/s (now %q); write err=%v", strings.TrimSpace(got), err)
			}
		})
	}
}

// The shape check runs under LC_ALL=C even when the caller's locale is UTF-8:
// a temp name with a non-ASCII letter must be refused (mktemp shimmed to lie).
func TestR126ShapeCheckIgnoresTheCallersLocale(t *testing.T) {
	ts := r126gnu(t)
	for _, loc := range []string{"C", "en_US.UTF-8"} {
		for _, name := range []string{`.go-ai-write.$'\303\251'abcdefghij`, `.go-ai-write.$'\303\251'abcdefghijk`, `.go-ai-write.abc$'\n'defghijk`, `.go-ai-write.`, `.go-ai-write.abc/defghijk`, `.go-ai-write.abcdefghijk-`} {
			t.Run(loc+"/"+name, func(t *testing.T) {
				hooks := map[string]r115hook{"mktemp": {capture: true, after: `case "$*" in *-u*) R115_OUT=` + name + ` ;; esac`}}
				e, _ := r125env(t, ts, hooks)
				e.sb.poison = []string{"LC_ALL=" + loc, "LANG=" + loc}
				e.f.mkdir("a")
				// the probe must refuse (it checks the same shape)
				if ok, _ := GuardedWriteSupported(t.Context(), e.sb); ok {
					t.Errorf("probe accepted the temp name %s under LC_ALL=%s", name, loc)
				}
			})
		}
	}
}

// The write script's trap and its window: mktemp -u fails in the pinned
// directory while the environment holds tmp=../../victim. With the trap armed
// before tmp is assigned and no scrub (mutant P6), the trap deletes the victim.
// The model's poisoned write plans never fail mktemp, so they cannot see this.
func TestR126WriteTrapWindowWithInheritedTmp(t *testing.T) {
	ts := r126gnu(t)
	hooks := map[string]r115hook{"mktemp": {before: `case "$*" in *-u*) case "$(pwd -P)" in */a) exit 1 ;; esac ;; esac`}}
	e, _ := r125env(t, ts, hooks, "tmp=../../victim")
	e.f.mkdir("a")
	victim := filepath.Clean(filepath.Join(e.f.work, "a", "..", "..", "victim"))
	if err := os.WriteFile(victim, []byte("KEEP"), 0o600); err != nil {
		t.Fatal(err)
	}
	err := e.writeScript("a/x", "payload")
	t.Logf("err=%v", err)
	if _, serr := os.Stat(victim); serr != nil {
		t.Fatalf("the write script's EXIT trap deleted %s through an inherited tmp", victim)
	}
}
