//go:build !windows

package harnessutil

// Round 115 guard slice: the guarded write run against REAL tools. Every
// swap below happens at one exact command of the script (a shim that runs a
// snippet before or after the real tool), never by timing. The shims call the
// real binaries by absolute path resolved before they were installed
// ($R_<TOOL> in a snippet); a shim started from inside another shim (a snippet
// that calls a tool name a shim shadows) exits 97 and fails the test.

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"github.com/digitallysavvy/go-ai/pkg/internal/testwait"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/providerutils"
)

// r115guardToolNames are the external commands the guard script, the probe
// and the decision script run (find, awk-like tools are not used).
var r115guardToolNames = []string{"stat", "mktemp", "mv", "realpath", "chmod", "base64", "mkdir", "ln", "rm"}

// r115guardTools is one set of implementations of those tools.
type r115guardTools struct {
	name   string
	paths  map[string]string // tool -> absolute path
	impl   map[string]string // tool -> GNU, uutils or other
	uutils bool
}

func (ts r115guardTools) String() string {
	var parts []string
	for _, tool := range r115guardToolNames {
		parts = append(parts, tool+"="+ts.paths[tool]+" ("+ts.impl[tool]+")")
	}
	return ts.name + ": " + strings.Join(parts, " ")
}

func r115guardImpl(path string) string {
	out, err := exec.Command(path, "--version").CombinedOutput()
	switch {
	case err != nil:
		return "other"
	case strings.Contains(string(out), "uutils"):
		return "uutils"
	case strings.Contains(string(out), "GNU"):
		return "GNU"
	}
	return "other"
}

var (
	r115guardSetsOnce sync.Once
	r115guardSets     []r115guardTools
)

// r115guardToolsets returns the distinct tool sets this host offers: the
// default PATH tools (what a sandbox on this host runs), GNU coreutils under
// g<tool> / gnu<tool> names (Homebrew, the Ubuntu 26.04 runner) and uutils
// coreutils under uu-<tool> names. A set is listed only when it differs from
// the default.
func r115guardToolsets() []r115guardTools {
	r115guardSetsOnce.Do(func() {
		def := r115guardTools{name: "default", paths: map[string]string{}, impl: map[string]string{}}
		for _, tool := range r115guardToolNames {
			p, err := exec.LookPath(tool)
			if err != nil {
				return
			}
			def.paths[tool], def.impl[tool] = p, r115guardImpl(p)
			def.uutils = def.uutils || def.impl[tool] == "uutils"
		}
		sets := []r115guardTools{def}
		pick := func(name, want string, prefixes []string) {
			ts := r115guardTools{name: name, paths: map[string]string{}, impl: map[string]string{}}
			found := 0
			for _, tool := range r115guardToolNames {
				ts.paths[tool], ts.impl[tool] = def.paths[tool], def.impl[tool]
				for _, prefix := range prefixes {
					if p, err := exec.LookPath(prefix + tool); err == nil && r115guardImpl(p) == want {
						ts.paths[tool], ts.impl[tool] = p, want
						break
					}
				}
				if ts.impl[tool] == want {
					found++
				}
			}
			same := true
			for _, tool := range r115guardToolNames {
				same = same && ts.paths[tool] == def.paths[tool]
			}
			// A set needs the tools the script depends on in the wanted
			// implementation, and must differ from the default.
			if found < 4 || same {
				return
			}
			ts.uutils = want == "uutils"
			sets = append(sets, ts)
		}
		pick("gnu", "GNU", []string{"", "g", "gnu"})
		pick("uutils", "uutils", []string{"", "uu-", "uu_", "uutils-"})
		r115guardSets = sets
	})
	return r115guardSets
}

// r115hook is a snippet run before and / or after the real tool. capture
// stores the tool's stdout in $R115_OUT and prints it after the after-snippet
// (for mktemp / stat, whose output is a name or text).
type r115hook struct {
	before, after string
	capture       bool
}

// r115guardShim installs a wrapper for every tool of the set (exec of the
// absolute path, plus the hooks) and returns the PATH directory and the extra
// environment ($R_STAT ... and the marker files).
func (ts r115guardTools) shim(t *testing.T, hooks map[string]r115hook) (dir string, env []string) {
	t.Helper()
	dir = t.TempDir()
	state := t.TempDir()
	marker := filepath.Join(state, "recursion")
	runs := filepath.Join(state, "hook-runs")
	for _, tool := range r115guardToolNames {
		h := hooks[tool]
		body := "#!/bin/bash\n" +
			"if [ -n \"${R115_IN_SHIM:-}\" ]; then echo \"" + tool + " shim started inside a shim hook\" >> \"$R115_MARKER\"; exit 97; fi\n" +
			"export R115_IN_SHIM=1\n"
		if h.before != "" || h.after != "" {
			body += "echo x >> \"$R115_RUNS\"\n"
		}
		body += h.before + "\n"
		if h.capture {
			body += "R115_OUT=$('" + ts.paths[tool] + "' \"$@\"); status=$?\n" + h.after + "\nprintf '%s\\n' \"$R115_OUT\"\nexit $status\n"
		} else {
			body += "'" + ts.paths[tool] + "' \"$@\"; status=$?\n" + h.after + "\nexit $status\n"
		}
		if err := os.WriteFile(filepath.Join(dir, tool), []byte(body), 0o755); err != nil {
			t.Fatal(err)
		}
		env = append(env, "R_"+strings.ToUpper(tool)+"="+ts.paths[tool])
	}
	env = append(env, "R115_MARKER="+marker, "R115_RUNS="+runs)
	t.Cleanup(func() {
		if b, err := os.ReadFile(marker); err == nil {
			t.Errorf("a shim hook called a tool name a shim shadows: %s", strings.TrimSpace(string(b)))
		}
		if b, err := os.ReadFile(runs); err == nil && strings.Count(string(b), "\n") > 400 {
			t.Errorf("shim hooks ran %d times", strings.Count(string(b), "\n"))
		}
	})
	return dir, env
}

// r115guardEnv is one test's world: a fresh workspace with a protected .fx,
// the shimmed tools of a set and a real-bash sandbox.
type r115guardEnv struct {
	t  *testing.T
	ts r115guardTools
	f  *r113symlinkFS
	sb *r113symlinkSandbox
}

func (ts r115guardTools) env(t *testing.T, hooks map[string]r115hook) *r115guardEnv {
	t.Helper()
	f := r113symlinkNew(t)
	f.file(".fx/s", "ORIGINAL")
	dir, env := ts.shim(t, hooks)
	env = append(env, "R115_FX="+f.p(".fx"), "R115_WORK="+f.work, "TMPDIR="+t.TempDir())
	return &r115guardEnv{t: t, ts: ts, f: f, sb: &r113symlinkSandbox{shimDir: dir, env: env}}
}

func (e *r115guardEnv) write(rel, content string) error {
	return e.f.guard(e.sb, rel, content, false)
}

// writeScript runs the script without the preliminary decision.
func (e *r115guardEnv) writeScript(rel, content string) error {
	return e.f.guard(e.sb, rel, content, true)
}

// snapshot lists every entry below the protected directories with its mode and
// content: an unprotected write that touches anything there changes it.
func (e *r115guardEnv) snapshot() string {
	var lines []string
	for _, root := range []string{".fx", ".agents"} {
		_ = filepath.Walk(e.f.p(root), func(p string, info os.FileInfo, err error) error {
			if err != nil {
				return nil
			}
			rel, _ := filepath.Rel(e.f.work, p)
			line := fmt.Sprintf("%s %v", rel, info.Mode())
			if info.Mode().IsRegular() {
				b, _ := os.ReadFile(p)
				line += " " + string(b)
			}
			lines = append(lines, line)
			return nil
		})
	}
	sort.Strings(lines)
	return strings.Join(lines, "\n")
}

func (e *r115guardEnv) noTempLeft() {
	e.t.Helper()
	left, _ := filepath.Glob(filepath.Join(e.f.work, "*", ".go-ai-write.*"))
	top, _ := filepath.Glob(filepath.Join(e.f.work, ".go-ai-write.*"))
	if all := append(left, top...); len(all) != 0 {
		e.t.Errorf("temp files left: %v", all)
	}
}

func (e *r115guardEnv) read(rel string) string {
	b, _ := os.ReadFile(e.f.p(rel))
	return string(b)
}

// supported runs the probe with this env's tools.
func (e *r115guardEnv) supported() bool {
	ok, err := GuardedWriteSupported(e.t.Context(), e.sb)
	if err != nil {
		e.t.Fatal(err)
	}
	return ok
}

// r115guardRows lists every check that needs a supported userland. Each runs
// against every tool set the host offers (see r115guardRun).
var r115guardRows = []struct {
	name string
	run  func(t *testing.T, ts r115guardTools)
}{
	{"Basics", r115guardBasics},
	{"Content", r115guardContent},
	{"OddNames", r115guardOddNames},
	{"TooLarge", r115guardTooLarge},
	{"RefusesAtDecision", r115guardRefusesAtDecision},
	{"ScriptChecksProtectedLocations", r115guardScriptChecks},
	{"ExistingFileSemantics", r115guardExistingFile},
	{"ParallelNewDirectory", r115guardParallelNewDirectory},
	{"WorkDirBehindSymlink", r115guardWorkDirBehindSymlink},
	{"SwapRows", r115guardSwapRows},
	{"SwapAfterPinWritesToThePinnedDirectory", r115guardSwapAfterPin},
	{"PostWriteViolation", r115guardPostWriteViolation},
	{"ProbeSwapAndCleanup", r115guardProbeSwap},
	{"ToolFailureAtEveryCall", r115guardToolFailures},
	{"SignalLeavesNoTemp", r115guardSignal},
	{"NoSpaceOnTempFile", r115guardNoSpace},
}

// r115guardRun runs every row on one tool set. A set whose userland the probe
// rejects runs the fail-closed checks instead and says so; a supported set
// runs the full rows including the swap rows.
func r115guardRun(t *testing.T, ts r115guardTools) (supported bool) {
	t.Helper()
	t.Logf("%s", ts)
	e := ts.env(t, nil)
	supported = e.supported()
	if !supported {
		t.Logf("probe on %s: UNSUPPORTED (fail closed: every fx edit asks for approval)", ts.name)
		r115guardFailsClosedOnUnsupported(t, ts)
		return false
	}
	t.Logf("probe on %s: SUPPORTED (the guarded write runs)", ts.name)
	sem := make(chan struct{}, 4)
	for _, row := range r115guardRows {
		t.Run(row.name, func(t *testing.T) {
			t.Parallel() // each row builds its own workspace (round 116 crharness)
			sem <- struct{}{}
			defer func() { <-sem }()
			row.run(t, ts)
		})
	}
	return true
}

// Every tool set the host offers except those holding uutils tools (they run
// in TestR115guardUutils, which must not skip where uutils is the default).
func TestR115guardMatrix(t *testing.T) {
	sets := r115guardToolsets()
	supportedAny := false
	ran := 0
	for _, ts := range sets {
		if ts.uutils {
			continue
		}
		ran++
		t.Run(ts.name, func(t *testing.T) {
			if r115guardRun(t, ts) {
				supportedAny = true
			}
		})
	}
	if runtime.GOOS == "linux" && !supportedAny {
		t.Fatalf("no tool set passed the probe on Linux (ran %d of %d sets): the swap rows did not run", ran, len(sets))
	}
	if !supportedAny {
		t.Logf("no supported tool set on %s: the swap rows run on the Linux CI (GNU) and where Homebrew coreutils are installed", runtime.GOOS)
	}
}

// uutils coreutils (the default stat / mktemp / realpath of Ubuntu 26.04 and
// the CI runner): the real script runs against the real tools. Either the
// probe accepts the userland and every row (including the swap rows) passes,
// or the probe rejects it and the write fails closed. The test cannot tell
// which is right in advance (it is decided by behaviour, not by version
// text), so it asserts whichever the probe chose; it skips only on a host
// with no uutils tool at all, and says so.
func TestR115guardUutils(t *testing.T) {
	var uu []r115guardTools
	for _, ts := range r115guardToolsets() {
		if ts.uutils {
			uu = append(uu, ts)
		}
	}
	if len(uu) == 0 {
		t.Skipf("no uutils coreutils on this %s host: the guarded write is NOT covered on uutils here; the Ubuntu 26.04 CI runner covers it", runtime.GOOS)
	}
	for _, ts := range uu {
		t.Run(ts.name, func(t *testing.T) {
			supported := r115guardRun(t, ts)
			t.Logf("uutils probe decision (%s): supported=%v", ts.name, supported)
		})
	}
}

// --- rows ---

func r115guardBasics(t *testing.T, ts r115guardTools) {
	e := ts.env(t, nil)
	e.f.file("bin/run.sh", "old")
	if err := os.Chmod(e.f.p("bin/run.sh"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := e.write("bin/run.sh", "new content\n"); err != nil {
		t.Fatal(err)
	}
	info, _ := os.Stat(e.f.p("bin/run.sh"))
	if e.read("bin/run.sh") != "new content\n" || info.Mode().Perm() != 0o755 {
		t.Fatalf("content %q mode %v", e.read("bin/run.sh"), info.Mode())
	}
	// A new file gets the default mode of a plain create (0666 &^ umask), new
	// directories are created.
	oldMask := syscall.Umask(0o022)
	defer syscall.Umask(oldMask)
	if err := e.write("x/y/z/new.txt", "é\x00 'q' \""); err != nil {
		t.Fatal(err)
	}
	if got := e.read("x/y/z/new.txt"); got != "é\x00 'q' \"" {
		t.Fatalf("new file content %q", got)
	}
	if info, _ := os.Stat(e.f.p("x/y/z/new.txt")); info.Mode().Perm() != 0o644 {
		t.Fatalf("new file mode = %v, want 0644", info.Mode().Perm())
	}
	e.noTempLeft()
	if len(e.sb.writes) != 0 {
		t.Fatalf("the host file API was used: %v", e.sb.writes)
	}
}

func r115guardContent(t *testing.T, ts r115guardTools) {
	all := make([]byte, 256)
	for i := range all {
		all[i] = byte(i)
	}
	cases := map[string]string{
		"empty": "", "crlf": "a\r\nb\r\n", "nul": "a\x00b", "allbytes": string(all), "noeol": "x", "dashes": "-n -e\n",
		"nearLimit": strings.Repeat("0123456789abcdef", 4200), // 67200 bytes: 89600 base64 characters
	}
	for name, c := range cases {
		e := ts.env(t, nil)
		if err := e.write("d/x.txt", c); err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		if got := e.read("d/x.txt"); !bytes.Equal([]byte(got), []byte(c)) {
			t.Errorf("%s: mismatch len %d vs %d", name, len(got), len(c))
		}
	}
}

func r115guardOddNames(t *testing.T, ts r115guardTools) {
	names := []string{"a b.txt", "-n", "--", "$(touch PWNED).txt", "`touch PWNED2`", "q'uote", `d"q`, "*", "[a-z]", "a;b", "a&b", strings.Repeat("n", 200), "-", "!bang", "a\tb", "%s", "\x01ctl"}
	e := ts.env(t, nil)
	for _, n := range names {
		for _, dirpart := range []string{"sub dir/-d/$(x)/"} {
			rel := dirpart + n
			if err := e.write(rel, "hello\r\n"); err != nil {
				t.Errorf("name %q dir %q: %v", n, dirpart, err)
				continue
			}
			if got := e.read(rel); got != "hello\r\n" {
				t.Errorf("name %q: read %q", n, got)
			}
		}
	}
	if e.f.exists("PWNED.txt") || e.f.exists("PWNED2") || e.f.exists("PWNED") {
		t.Error("injection through a file name")
	}
	e.noTempLeft()
}

// Content over the inline limit is refused before anything runs: no staging
// through the host file API (that write follows a swapped symlink).
func r115guardTooLarge(t *testing.T, ts r115guardTools) {
	e := ts.env(t, nil)
	big := strings.Repeat("0123456789abcdef", 8000)
	if GuardedWriteContentFits(big) {
		t.Fatal("128000 bytes must not fit")
	}
	err := e.write("big.txt", big)
	if !errors.Is(err, ErrGuardedWriteTooLarge) {
		t.Fatalf("err = %v, want ErrGuardedWriteTooLarge", err)
	}
	if e.sb.runs != 0 || len(e.sb.writes) != 0 || e.f.exists("big.txt") {
		t.Fatalf("something ran: %d commands, host writes %v", e.sb.runs, e.sb.writes)
	}
	if !GuardedWriteContentFits(strings.Repeat("x", 67500)) || GuardedWriteContentFits(strings.Repeat("x", 67501)) {
		t.Fatal("the limit moved: 67500 bytes (90000 base64 characters) fit, one more does not")
	}
}

func r115guardRefusesAtDecision(t *testing.T, ts r115guardTools) {
	cases := []struct {
		name, path string
		setup      func(f *r113symlinkFS)
	}{
		{"target is a symlink into .fx", "alias", func(f *r113symlinkFS) { f.link(".fx/cfg", "alias") }},
		{"parent is a symlink into .fx", "d/cfg", func(f *r113symlinkFS) { f.link(".fx", "d") }},
		{"grandparent is a symlink into .agents/skills", "g/h/cfg", func(f *r113symlinkFS) { f.mkdir(".agents/skills/h"); f.link(".agents/skills", "g") }},
		{"dangling symlink", "dangling", func(f *r113symlinkFS) { f.link(".fx/missing", "dangling") }},
		{"dot-dot spelling into .fx", "a/../.fx/cfg", func(f *r113symlinkFS) { f.mkdir("a") }},
		{"protected path missing", ".agents/skills/cfg", func(f *r113symlinkFS) {}},
		{"case variant", ".FX/cfg", func(f *r113symlinkFS) {}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			e := ts.env(t, nil)
			tc.setup(e.f)
			before := e.snapshot()
			path := e.f.p(tc.path)
			if strings.Contains(tc.path, "..") {
				path = e.f.work + "/" + tc.path
			}
			err := GuardedWriteTextFile(t.Context(), GuardedWriteOptions{Sandbox: e.sb, WorkDir: e.f.work, Path: path, Content: "pwn", WriteProtectedPaths: r113symlinkEntries})
			if !errors.Is(err, ErrWriteProtectedPath) {
				t.Fatalf("err = %v, want ErrWriteProtectedPath", err)
			}
			if e.snapshot() != before {
				t.Fatal("protected locations changed")
			}
		})
	}
}

// The script's own checks, with the decision skipped.
func r115guardScriptChecks(t *testing.T, ts r115guardTools) {
	cases := []struct {
		name, path string
		setup      func(f *r113symlinkFS)
		wantErr    error
	}{
		{"inside an existing .fx", ".fx/cfg", func(f *r113symlinkFS) {}, ErrWriteProtectedPath},
		{"inside a missing protected directory (name)", ".agents/skills/cfg", func(f *r113symlinkFS) {}, ErrWriteProtectedPath},
		{"the protected name itself", ".fx", func(f *r113symlinkFS) {}, ErrWriteProtectedPath},
		{"ASCII case variant of a missing protected name", ".Agents/Skills/x", func(f *r113symlinkFS) {}, ErrWriteProtectedPath},
		{"nested below the protected directory", ".fx/a/b/c", func(f *r113symlinkFS) {}, ErrWriteProtectedPath},
		{"a parent of a protected path", ".agents", func(f *r113symlinkFS) {}, ErrWriteProtectedPath},
		{"parent through a symlink into .fx", "d/cfg", func(f *r113symlinkFS) { f.link(".fx", "d") }, ErrWriteProtectedPath},
		{"parent through a symlink to an unprotected directory", "d/cfg", func(f *r113symlinkFS) { f.mkdir("real"); f.link("real", "d") }, ErrWriteProtectedPath},
		// The final name being a symlink is not followed; the script refuses it
		// as not an ordinary file (the approval decision would have asked).
		{"target symlink into .fx", "alias", func(f *r113symlinkFS) { f.link(".fx/s", "alias") }, ErrWriteProtectedPath},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			e := ts.env(t, nil)
			tc.setup(e.f)
			before := e.snapshot()
			err := e.writeScript(tc.path, "pwn")
			if !errors.Is(err, tc.wantErr) {
				t.Fatalf("err = %v, want %v", err, tc.wantErr)
			}
			if e.snapshot() != before {
				t.Fatal("protected locations changed")
			}
			if strings.HasPrefix(tc.path, ".agents") && e.f.exists(".agents") {
				t.Fatal("a missing protected directory was created")
			}
			e.noTempLeft()
		})
	}
}

// What the script does for existing targets that a plain in-place write treats
// differently from a rename: each is refused with exit 14 and left untouched.
func r115guardExistingFile(t *testing.T, ts r115guardTools) {
	e := ts.env(t, nil)
	refuse := func(name string, setup func(rel string)) {
		t.Helper()
		rel := "ex/" + name
		setup(rel)
		// The script's own check (the decision skipped) says why; the full
		// path (decision first) refuses too, one way or the other.
		err := e.writeScript(rel, "NEW")
		if !errors.Is(err, ErrWriteProtectedPath) || !strings.Contains(err.Error(), "cannot be replaced in place") {
			t.Errorf("%s: err = %v, want ErrWriteProtectedPath (cannot be replaced in place)", name, err)
		}
		if err := e.write(rel, "NEW"); !errors.Is(err, ErrWriteProtectedPath) {
			t.Errorf("%s: with the decision: err = %v, want ErrWriteProtectedPath", name, err)
		}
		if info, lerr := os.Lstat(e.f.p(rel)); lerr == nil && info.Mode().IsRegular() {
			if b, _ := os.ReadFile(e.f.p(rel)); string(b) == "NEW" {
				t.Errorf("%s: written", name)
			}
		}
	}
	if os.Getuid() != 0 {
		refuse("readonly", func(rel string) { e.f.file(rel, "old"); _ = os.Chmod(e.f.p(rel), 0o444) })
	}
	refuse("hardlinked", func(rel string) {
		e.f.file(rel, "old")
		if err := os.Link(e.f.p(rel), e.f.p(rel+".other")); err != nil {
			t.Fatal(err)
		}
	})
	if b, _ := os.ReadFile(e.f.p("ex/hardlinked.other")); string(b) != "old" {
		t.Errorf("the other hard link changed: %q", b)
	}
	refuse("fifo", func(rel string) {
		e.f.mkdir("ex")
		if err := syscall.Mkfifo(e.f.p(rel), 0o644); err != nil {
			t.Fatal(err)
		}
	})
	refuse("dir", func(rel string) { e.f.mkdir(rel) })
	refuse("symlink", func(rel string) { e.f.file("ex/real-target", "old"); e.f.link("real-target", rel) })
	if b, _ := os.ReadFile(e.f.p("ex/real-target")); string(b) != "old" {
		t.Errorf("the symlink target changed: %q", b)
	}
	if os.Getuid() != 0 {
		// A writable file in a directory the user cannot write: a plain write
		// succeeds, the rename cannot.
		e.f.file("nw/a", "old")
		_ = os.Chmod(e.f.p("nw"), 0o555)
		err := e.write("nw/a", "NEW")
		_ = os.Chmod(e.f.p("nw"), 0o755)
		if !errors.Is(err, ErrWriteProtectedPath) || e.read("nw/a") != "old" {
			t.Errorf("unwritable directory: err = %v content %q", err, e.read("nw/a"))
		}
	}
	// setuid / setgid / sticky are never carried over; the rest is kept.
	e.f.file("modes/run.sh", "old")
	_ = os.Chmod(e.f.p("modes/run.sh"), os.ModeSetuid|os.ModeSetgid|0o755)
	e.f.file("modes/secret", "old")
	_ = os.Chmod(e.f.p("modes/secret"), 0o600)
	e.f.file("modes/rw", "old")
	_ = os.Chmod(e.f.p("modes/rw"), 0o664)
	for rel, want := range map[string]os.FileMode{"modes/run.sh": 0o755, "modes/secret": 0o600, "modes/rw": 0o664} {
		if err := e.write(rel, "NEW"); err != nil {
			t.Fatalf("%s: %v", rel, err)
		}
		if info, _ := os.Stat(e.f.p(rel)); info.Mode() != want {
			t.Errorf("%s mode = %v, want %v", rel, info.Mode(), want)
		}
	}
	// A sticky directory: rename over our own file is allowed.
	e.f.file("sticky/mine", "old")
	_ = os.Chmod(e.f.p("sticky"), os.ModeSticky|0o777)
	if err := e.write("sticky/mine", "NEW"); err != nil || e.read("sticky/mine") != "NEW" {
		t.Errorf("sticky directory: err = %v content %q", err, e.read("sticky/mine"))
	}
	e.noTempLeft()
}

// Parallel edits that create the same new directory both succeed (mkdir
// failing with EEXIST is not an error).
func r115guardParallelNewDirectory(t *testing.T, ts r115guardTools) {
	e := ts.env(t, nil)
	var wg sync.WaitGroup
	var failed atomic.Int32
	for i := 0; i < 6; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := e.write(fmt.Sprintf("new/deep/dir/f%d.txt", i), "x"); err != nil {
				failed.Add(1)
				t.Errorf("parallel write %d: %v", i, err)
			}
		}()
	}
	wg.Wait()
	if failed.Load() != 0 {
		return
	}
	for i := 0; i < 6; i++ {
		if e.read(fmt.Sprintf("new/deep/dir/f%d.txt", i)) != "x" {
			t.Errorf("f%d missing", i)
		}
	}
}

func r115guardWorkDirBehindSymlink(t *testing.T, ts r115guardTools) {
	e := ts.env(t, nil)
	e.f.mkdir("real/ws/.fx")
	link := e.f.p("ws-link")
	if err := os.Symlink(e.f.p("real/ws"), link); err != nil {
		t.Fatal(err)
	}
	if err := GuardedWriteTextFile(t.Context(), GuardedWriteOptions{Sandbox: e.sb, WorkDir: link, Path: link + "/src/a.txt", Content: "ok", WriteProtectedPaths: r113symlinkEntries}); err != nil {
		t.Fatal(err)
	}
	if e.read("real/ws/src/a.txt") != "ok" {
		t.Fatalf("content %q", e.read("real/ws/src/a.txt"))
	}
	err := GuardedWriteTextFile(t.Context(), GuardedWriteOptions{Sandbox: e.sb, WorkDir: link, Path: link + "/.fx/cfg", Content: "no", WriteProtectedPaths: r113symlinkEntries})
	if !errors.Is(err, ErrWriteProtectedPath) {
		t.Fatalf("err = %v", err)
	}
}

// --- swap rows: one swap at one exact command ---

// r115guardSwapRow is a swap at a named point of the script. Every row ends
// with the protected directory byte-identical (check) unless it says
// otherwise.
type r115guardSwapRow struct {
	point string // the table row of the report
	setup func(e *r115guardEnv)
	hooks map[string]r115hook
	path  string
	// probeOnly rows exercise GuardedWriteSupported instead of a write.
	probeOnly bool
	check     func(t *testing.T, e *r115guardEnv, err error)
}

func r115guardSwapRows(t *testing.T, ts r115guardTools) {
	rows := []r115guardSwapRow{
		{
			point: "mkdir before: segment planted as a symlink into .fx (EEXIST ignored, pin follows it)",
			hooks: map[string]r115hook{"mkdir": {before: `case "$*" in *"./seg"*) "$R_LN" -s "$R115_FX" "./seg" ;; esac`}},
			path:  "seg/cfg",
			check: func(t *testing.T, e *r115guardEnv, err error) {
				if err == nil {
					t.Error("a symlinked component was accepted")
				}
				if e.read(".fx/cfg") != "" {
					t.Error("content reached .fx/cfg")
				}
			},
		},
		{
			point: "mkdir after: the created segment swapped for a symlink into .fx before the cd",
			hooks: map[string]r115hook{"mkdir": {after: `case "$*" in *"./seg"*) "$R_RM" -rf "./seg" && "$R_LN" -s "$R115_FX" "./seg" ;; esac`}},
			path:  "seg/cfg",
			check: func(t *testing.T, e *r115guardEnv, err error) {
				if err == nil {
					t.Error("a swapped component was accepted")
				}
			},
		},
		{
			point: "mkdir after (second level): the first level moved away and replaced by a symlink after it was pinned",
			hooks: map[string]r115hook{"mkdir": {after: `case "$*" in *"./inner"*) "$R_MV" ../one ../one-moved && "$R_LN" -s "$R115_FX" ../one ;; esac`}},
			path:  "one/inner/cfg",
			check: func(t *testing.T, e *r115guardEnv, err error) {
				// The ancestor was renamed after it was pinned: pwd -P of the
				// entered directory no longer equals the expected location.
				if err == nil {
					t.Error("a renamed ancestor was accepted")
				}
				if e.read(".fx/inner/cfg") != "" {
					t.Error("content reached .fx")
				}
			},
		},
		{
			point: "stat snapshot before: the existing name replaced by a symlink to a protected file",
			setup: func(e *r115guardEnv) { e.f.file("a/cfg", "old") },
			hooks: map[string]r115hook{"stat": {before: `case "$*" in *"-- ./cfg"*) "$R_RM" -f ./cfg && "$R_LN" -s "$R115_FX/s" ./cfg ;; esac`}},
			path:  "a/cfg",
			check: func(t *testing.T, e *r115guardEnv, err error) {
				if !errors.Is(err, ErrWriteProtectedPath) {
					t.Errorf("err = %v, want a refusal (a symlink is not an ordinary file)", err)
				}
			},
		},
		{
			point: "mktemp -u after: the returned name planted as a symlink to a protected regular file",
			setup: func(e *r115guardEnv) { e.f.mkdir("a") },
			hooks: map[string]r115hook{"mktemp": {capture: true, after: `case "$*" in *-u*) "$R_LN" -s "$R115_FX/s" "$R115_OUT" ;; esac`}},
			path:  "a/cfg",
			check: func(t *testing.T, e *r115guardEnv, err error) {
				if err == nil {
					t.Error("a write through a planted temp name was reported as success")
				}
			},
		},
		{
			point: "mktemp -u after: the returned name planted as a symlink to a character device (bash opens it without O_EXCL)",
			setup: func(e *r115guardEnv) { e.f.mkdir("a") },
			hooks: map[string]r115hook{"mktemp": {capture: true, after: `case "$*" in *-u*) "$R_LN" -s /dev/null "$R115_OUT" ;; esac`}},
			path:  "a/cfg",
			check: func(t *testing.T, e *r115guardEnv, err error) {
				if err == nil {
					t.Error("a temp name that is not a regular file was accepted")
				}
				if e.f.exists("a/cfg") {
					t.Error("a/cfg was created from a non-regular temp name")
				}
			},
		},
		{
			point: "mktemp -u after: the returned name planted as a dangling symlink to a missing protected file",
			setup: func(e *r115guardEnv) { e.f.mkdir("a") },
			hooks: map[string]r115hook{"mktemp": {capture: true, after: `case "$*" in *-u*) "$R_LN" -s "$R115_FX/created-by-attacker-target" "$R115_OUT" ;; esac`}},
			path:  "a/cfg",
			check: func(t *testing.T, e *r115guardEnv, err error) {
				if err == nil {
					t.Error("a write through a dangling planted temp name was reported as success")
				}
				if e.f.exists(".fx/created-by-attacker-target") {
					t.Error("the dangling target was created")
				}
			},
		},
		{
			point: "chmod before: the temp name swapped for a symlink to a protected file (mode step goes through the descriptor)",
			setup: func(e *r115guardEnv) {
				e.f.file("a/run.sh", "old")
				_ = os.Chmod(e.f.p("a/run.sh"), os.ModeSetuid|0o755)
			},
			hooks: map[string]r115hook{"chmod": {before: `case "$*" in */dev/fd/*) for t in ./.go-ai-write.*; do "$R_RM" -f "$t"; "$R_LN" -s "$R115_FX/s" "$t"; done ;; esac`}},
			path:  "a/run.sh",
			check: func(t *testing.T, e *r115guardEnv, err error) {
				if info, _ := os.Stat(e.f.p(".fx/s")); info.Mode().Perm() != 0o644 {
					t.Errorf("protected file mode changed to %v", info.Mode())
				}
			},
		},
		{
			point: "base64 before: the temp name swapped for a symlink to a protected file after the descriptor was opened (content goes to the descriptor)",
			setup: func(e *r115guardEnv) { e.f.mkdir("a") },
			hooks: map[string]r115hook{"base64": {before: `case "$*" in *-d*) for t in ./.go-ai-write.*; do "$R_RM" -f "$t"; "$R_LN" -s "$R115_FX/s" "$t"; done ;; esac`}},
			path:  "a/cfg",
			check: func(t *testing.T, e *r115guardEnv, err error) {
				if e.read(".fx/s") != "ORIGINAL" {
					t.Errorf("protected file written through the swapped temp name: %q", e.read(".fx/s"))
				}
			},
		},
		{
			point: "mv before: the final name replaced by a symlink to a protected file (rename replaces it, never follows)",
			setup: func(e *r115guardEnv) { e.f.file("a/cfg", "old") },
			hooks: map[string]r115hook{"mv": {before: `case "$*" in *-fT*) "$R_RM" -f ./cfg && "$R_LN" -s "$R115_FX/s" ./cfg ;; esac`}},
			path:  "a/cfg",
			check: func(t *testing.T, e *r115guardEnv, err error) {
				if err != nil {
					t.Errorf("err = %v", err)
				}
				if info, _ := os.Lstat(e.f.p("a/cfg")); info == nil || info.Mode()&os.ModeSymlink != 0 || e.read("a/cfg") != "PAYLOAD" {
					t.Errorf("a/cfg = %q (symlink replaced?)", e.read("a/cfg"))
				}
			},
		},
		{
			point: "mv before: the final name replaced by a directory (rename fails, nothing written)",
			setup: func(e *r115guardEnv) { e.f.file("a/cfg", "old") },
			hooks: map[string]r115hook{"mv": {before: `case "$*" in *-fT*) "$R_RM" -f ./cfg && "$R_MKDIR" ./cfg ;; esac`}},
			path:  "a/cfg",
			check: func(t *testing.T, e *r115guardEnv, err error) {
				if err == nil {
					t.Error("a rename over a directory was reported as success")
				}
			},
		},
		{
			point: "decision and script names: a path inside the canonical target of a protected symlink",
			setup: func(e *r115guardEnv) {
				e.f.mkdir("real-fx")
				_ = os.RemoveAll(e.f.p(".fx"))
				e.f.link("real-fx", ".fx")
				e.f.file("real-fx/s", "ORIGINAL")
			},
			path: "real-fx/cfg",
			check: func(t *testing.T, e *r115guardEnv, err error) {
				if !errors.Is(err, ErrWriteProtectedPath) {
					t.Errorf("err = %v: a path inside the canonical target of a protected symlink must be refused", err)
				}
			},
		},
		{
			point:     "probe: a file name planted as a symlink to a protected file before the probe creates it (exclusive create, no truncation)",
			hooks:     map[string]r115hook{"mkdir": {before: `case "$*" in d) "$R_LN" -s "$R115_FX/s" f ;; esac`}},
			probeOnly: true,
		},
		{
			point:     "probe: the probe's temp name swapped for a symlink to a protected file before its chmod (mode step goes through the descriptor)",
			hooks:     map[string]r115hook{"chmod": {before: `case "$*" in */dev/fd/*) for t in ./.go-ai-write.*; do "$R_RM" -f "$t"; "$R_LN" -s "$R115_FX/s" "$t"; done ;; esac`}},
			probeOnly: true,
		},
		{
			point:     "probe: mktemp -d result swapped for a symlink into .fx before the cd",
			hooks:     map[string]r115hook{"mktemp": {capture: true, after: `case "$*" in *-d*) "$R_RM" -rf "$R115_OUT"; "$R_LN" -s "$R115_FX" "$R115_OUT" ;; esac`}},
			probeOnly: true,
			check: func(t *testing.T, e *r115guardEnv, err error) {
				// the probe must report unsupported and create nothing in .fx
			},
		},
	}
	for _, row := range rows {
		t.Run(row.point, func(t *testing.T) {
			e := ts.env(t, row.hooks)
			if row.setup != nil {
				row.setup(e)
			}
			before := e.snapshot()
			var err error
			if !row.probeOnly {
				// The swaps act on the write script only: the probe that runs at
				// its top (and the decision) must run unswapped, or the row
				// would test the probe. The write's own commands run in the
				// workspace; the probe's run in its private directory.
				wrapped := map[string]r115hook{}
				for tool, h := range row.hooks {
					wrapped[tool] = r115hook{before: r115inWork(h.before), after: r115inWork(h.after), capture: h.capture}
				}
				e = ts.env(t, wrapped)
				if row.setup != nil {
					row.setup(e)
				}
				before = e.snapshot()
			}
			if row.probeOnly {
				ok, perr := GuardedWriteSupported(t.Context(), e.sb)
				if perr != nil {
					t.Fatal(perr)
				}
				if ok {
					t.Error("the probe accepted a swapped probe directory")
				}
				if e.snapshot() != before {
					t.Errorf("the probe changed the protected directory:\nbefore:\n%s\nafter:\n%s", before, e.snapshot())
				}
				return
			}
			err = e.write(row.path, "PAYLOAD")
			if row.check != nil {
				row.check(t, e, err)
			}
			if got := e.snapshot(); got != before {
				t.Errorf("the protected directory changed (err %v):\nbefore:\n%s\nafter:\n%s", err, before, got)
			}
			e.noTempLeftExceptSwapped()
		})
	}
}

// r115inWork runs snippet only for a command whose current directory is the
// workspace (the write script after the pin), never for the probe's private
// directory.
func r115inWork(snippet string) string {
	if snippet == "" {
		return ""
	}
	return `case "$(pwd -P)" in "$R115_WORK"|"$R115_WORK"/*)
` + snippet + `
;; esac`
}

// A planted temp name legitimately stays (it is the attacker's file); every
// other row must leave none of the script's temp files.
func (e *r115guardEnv) noTempLeftExceptSwapped() {
	e.t.Helper()
	all, _ := filepath.Glob(filepath.Join(e.f.work, "*", ".go-ai-write.*"))
	for _, p := range all {
		if info, err := os.Lstat(p); err == nil && info.Mode()&os.ModeSymlink != 0 {
			continue // planted by the swap, not created by the script
		}
		e.t.Errorf("temp file left: %s", p)
	}
}

// The pin holds: a swap after the directory was pinned never redirects the
// write into the swapped target. Round 116 (guardmodel): the directory the
// content went into is no longer the requested path, so the call must not
// report success either (it used to: the final check only asked whether the
// pinned directory was protected). It fails with the "could not be verified"
// outcome (exit 15) and removes the file it created.
func r115guardSwapAfterPin(t *testing.T, ts r115guardTools) {
	e := ts.env(t, map[string]r115hook{"mktemp": {before: `case "$*" in *-u*) d=$(pwd -P); case "$d" in */a/b) "$R_MV" "$d/../../a" "$d/../../a-moved-away" && "$R_LN" -s "$R115_FX" "$d/../../a" ;; esac ;; esac`}})
	e.f.file("a/b/keep", "x")
	before := e.snapshot()
	err := e.write("a/b/cfg", "payload")
	if err == nil || !strings.Contains(err.Error(), "could not be verified") {
		t.Fatalf("a directory that moved away while the script ran must not be reported as written: %v", err)
	}
	if e.snapshot() != before {
		t.Fatal("protected locations written")
	}
	if e.f.exists("a-moved-away/b/cfg") {
		t.Fatalf("the file created in the moved directory was not removed: %q", e.read("a-moved-away/b/cfg"))
	}
}

// The pinned directory is moved into .fx just before the rename (and, for an
// existing file, the old content cannot be restored): the post-write check
// reports a security event; a file the call created is removed.
func r115guardPostWriteViolation(t *testing.T, ts r115guardTools) {
	moveBefore := func(e *r115guardEnv) map[string]r115hook {
		return map[string]r115hook{"mv": {before: `case "$*" in *-fT*) d=$(pwd -P); case "$d" in */a) "$R_MV" "$d" "$R115_FX/a" ;; esac ;; esac`}}
	}
	moveAfter := map[string]r115hook{"mv": {after: `case "$*" in *-fT*) d=$(pwd -P); case "$d" in */a) "$R_MV" "$d" "$R115_FX/a" ;; esac ;; esac`}}
	for _, tc := range []struct {
		name    string
		hooks   func(e *r115guardEnv) map[string]r115hook
		existed bool
		after   bool
	}{
		{"new file, moved before the rename", moveBefore, false, false},
		{"new file, moved right after the rename", func(*r115guardEnv) map[string]r115hook { return moveAfter }, false, true},
		{"existing file, moved right after the rename", func(*r115guardEnv) map[string]r115hook { return moveAfter }, true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := ts.env(t, tc.hooks(nil))
			e.f.mkdir("a")
			if tc.existed {
				e.f.file("a/cfg", "old")
			}
			err := e.write("a/cfg", "payload")
			if !errors.Is(err, ErrWriteProtectionViolation) {
				t.Fatalf("err = %v, want ErrWriteProtectionViolation", err)
			}
			if !strings.Contains(err.Error(), e.f.p("a/cfg")) {
				t.Errorf("error does not name the path: %v", err)
			}
			if tc.existed {
				if !strings.Contains(err.Error(), "NOT restored") {
					t.Errorf("error does not say the old content is gone: %v", err)
				}
			} else if e.f.exists(".fx/a/cfg") {
				t.Error("the created file was left in the protected location")
			}
		})
	}
}

// The probe cleans up after itself, and a hostile swap of its directory
// creates nothing in the target.
func r115guardProbeSwap(t *testing.T, ts r115guardTools) {
	e := ts.env(t, nil)
	tmp := ""
	for _, kv := range e.sb.env {
		if strings.HasPrefix(kv, "TMPDIR=") {
			tmp = strings.TrimPrefix(kv, "TMPDIR=")
		}
	}
	if !e.supported() {
		t.Fatal("unsupported")
	}
	if ents, _ := os.ReadDir(tmp); len(ents) != 0 {
		t.Fatalf("the probe left %d entries in TMPDIR", len(ents))
	}
}

// A tool that fails at any point of the script (fork failure under load) ends
// in an error with the old content, or a complete correct write; never a
// partial or redirected one, never a temp file.
func r115guardToolFailures(t *testing.T, ts r115guardTools) {
	for _, tool := range []string{"stat", "mv", "mktemp", "base64", "chmod", "mkdir", "realpath"} {
		ks := map[string][]int{"stat": {1, 3, 5, 8}, "mktemp": {1, 2, 3}, "mv": {1, 2}, "base64": {1}, "chmod": {1}, "mkdir": {1, 2}, "realpath": {1, 4, 8}}[tool]
		for _, k := range ks {
			e := ts.env(t, nil) // tool-failing wrappers are installed below, over the same tools
			dir := t.TempDir()
			counter, arm := filepath.Join(dir, "n"), filepath.Join(dir, "arm")
			body := "#!/bin/bash\nif [ -e '" + arm + "' ]; then echo x >> '" + counter + "'; n=$(/usr/bin/wc -l < '" + counter + "'); if [ \"$n\" -ge " + fmt.Sprint(k) + " ]; then echo 'fork failed: resource temporarily unavailable' >&2; exit 126; fi; fi\nexec '" + e.sb.shimDir + "/" + tool + "' \"$@\"\n"
			failDir := t.TempDir()
			for _, name := range r115guardToolNames {
				script := "#!/bin/bash\nexec '" + e.sb.shimDir + "/" + name + "' \"$@\"\n"
				if name == tool {
					script = body
				}
				if err := os.WriteFile(filepath.Join(failDir, name), []byte(script), 0o755); err != nil {
					t.Fatal(err)
				}
			}
			e.sb.shimDir = failDir
			e.f.file("a/x.txt", "OLD")
			e.sb.beforeRun = func(_ int, cmd string) {
				if strings.Contains(cmd, ".go-ai-write.") && strings.Contains(cmd, guardedWriteDoneOutput) {
					_ = os.WriteFile(arm, nil, 0o600)
				}
			}
			// The failing wrapper calls the shim, which would trip the
			// shim-in-shim guard only if a hook called a shim; the wrappers do
			// not export R115_IN_SHIM, so the shim runs normally.
			before := e.snapshot()
			err := e.write("a/x.txt", "NEW")
			got := e.read("a/x.txt")
			if err == nil && got != "NEW" {
				t.Errorf("%s#%d: success reported but content %q", tool, k, got)
			}
			if err != nil && got != "OLD" && got != "NEW" {
				t.Errorf("%s#%d: error %v and the file holds %q", tool, k, err, got)
			}
			if e.snapshot() != before {
				t.Errorf("%s#%d: protected directory changed", tool, k)
			}
			e.noTempLeft()
		}
	}
}

// SIGTERM to the script (a sandbox timeout kill) at the content write: no
// file at the target name is half written; the EXIT trap removes the temp.
func r115guardSignal(t *testing.T, ts r115guardTools) {
	e := ts.env(t, map[string]r115hook{"base64": {before: r115inWork(`case "$*" in *-d*) kill -TERM $PPID; ;; esac`)}})
	e.f.file("a/x.txt", "OLD")
	err := e.write("a/x.txt", "NEW")
	if err == nil {
		t.Fatal("a killed script was reported as success")
	}
	if e.read("a/x.txt") != "OLD" {
		t.Fatalf("a/x.txt = %q after a killed write", e.read("a/x.txt"))
	}
	left, _ := filepath.Glob(e.f.p("a/.go-ai-write.*"))
	t.Logf("killed script: %v (temp files left: %v; a SIGKILL or a bash that skips the EXIT trap can leave an empty .go-ai-write.* file, never a written target)", err, left)
}

// --- the unsupported userland ---

// r115guardFailsClosedOnUnsupported: the probe says no, the write touches
// nothing and says ErrGuardedWriteUnsupported.
func r115guardFailsClosedOnUnsupported(t *testing.T, ts r115guardTools) {
	e := ts.env(t, nil)
	e.f.mkdir("a")
	err := e.writeScript("a/new/dir/x.txt", "payload")
	if !errors.Is(err, ErrGuardedWriteUnsupported) {
		t.Fatalf("unsupported userland: err = %v, want ErrGuardedWriteUnsupported", err)
	}
	if e.f.exists("a/new") || e.f.exists("a/x.txt") {
		t.Fatal("the unsupported sandbox was written to")
	}
	e.noTempLeft()
}

// Broken userlands (BSD / old BusyBox mv without -T, no mktemp, base64 without
// -d, stat that prints nothing, chmod that ignores descriptors, a bash whose
// noclobber follows): each is detected by the probe BY BEHAVIOUR, on any host,
// layered over a working set when there is one.
func TestR115guardBrokenUserlandsFailClosed(t *testing.T) {
	sets := r115guardToolsets()
	if len(sets) == 0 {
		t.Skip("the host lacks a tool the guard uses")
	}
	ts := sets[0]
	for _, s := range sets {
		if !s.uutils && s.name != "default" {
			ts = s // a working GNU set when the host has one
		}
	}
	for _, kind := range []string{"mv-no-T", "no-mktemp", "base64-no-d", "stat-broken", "stat-no-f-format", "chmod-noop", "mktemp-creates-on-u", "mktemp-bad-shape", "realpath-wrong", "mkdir-follows"} {
		t.Run(kind, func(t *testing.T) {
			hooks := map[string]r115hook{}
			dir, env := ts.shim(t, hooks)
			broken := map[string][2]string{
				"mv-no-T":             {"mv", `case " $* " in *" -fT "*|*" -T "*) echo 'mv: illegal option -- T' >&2; exit 64;; esac`},
				"no-mktemp":           {"mktemp", `echo 'mktemp: not found' >&2; exit 127`},
				"base64-no-d":         {"base64", `case " $* " in *" -d "*) echo 'base64: illegal option -- d' >&2; exit 64;; esac`},
				"stat-broken":         {"stat", `exit 1`},
				"stat-no-f-format":    {"stat", `case "$*" in *%f*) echo 'stat: bad format' >&2; exit 1;; esac`},
				"chmod-noop":          {"chmod", `case "$*" in */dev/fd/*) exit 0;; esac`},
				"mktemp-creates-on-u": {"mktemp", `case "$*" in *-u*) /usr/bin/touch "./.go-ai-write.AAAAAAAAAAAA"; echo ./.go-ai-write.AAAAAAAAAAAA; exit 0;; esac`},
				"mktemp-bad-shape":    {"mktemp", `case "$*" in *-u*) echo "/tmp/abs"; exit 0;; esac`},
				"realpath-wrong":      {"realpath", `echo /wrong; exit 0`},
				"mkdir-follows":       {"mkdir", `case "$*" in *" l"|"l") exit 0;; esac`},
			}[kind]
			wrapper := filepath.Join(dir, broken[0])
			orig, _ := os.ReadFile(wrapper)
			text := strings.Replace(string(orig), "export R115_IN_SHIM=1\n", "export R115_IN_SHIM=1\n"+broken[1]+"\n", 1)
			if err := os.WriteFile(wrapper, []byte(text), 0o755); err != nil {
				t.Fatal(err)
			}
			f := r113symlinkNew(t)
			f.file(".fx/s", "ORIGINAL")
			f.mkdir("a")
			sb := &r113symlinkSandbox{shimDir: dir, env: env}
			ok, err := GuardedWriteSupported(t.Context(), sb)
			if err != nil || ok {
				t.Fatalf("GuardedWriteSupported = %v, %v; want false, nil", ok, err)
			}
			if kind != "stat-broken" && kind != "stat-no-f-format" {
				err = f.guard(sb, "a/new/dir/x.txt", "payload", true)
				if !errors.Is(err, ErrGuardedWriteUnsupported) {
					t.Fatalf("err = %v, want ErrGuardedWriteUnsupported", err)
				}
				if f.exists("a/new") {
					t.Fatal("the unsupported sandbox was written to")
				}
			}
		})
	}
}

// --- fail-closed table: the Go-side decision for every outcome of the script ---

type r115guardFake struct {
	providerutils.SandboxSession
	run    func(ctx context.Context, command string) (providerutils.SandboxRunResult, error)
	runs   atomic.Int32
	writes atomic.Int32
}

func (s *r115guardFake) Run(ctx context.Context, opts providerutils.SandboxProcessOptions) (providerutils.SandboxRunResult, error) {
	s.runs.Add(1)
	return s.run(ctx, opts.Command)
}

func (s *r115guardFake) WriteTextFile(context.Context, providerutils.SandboxWriteTextFileOptions) error {
	s.writes.Add(1)
	return errors.New("the host file API must not be used")
}

func r115guardFakeWrite(t *testing.T, sb *r115guardFake) error {
	t.Helper()
	root := t.TempDir()
	return guardedWriteTextFile(t.Context(), GuardedWriteOptions{
		Sandbox: sb, WorkDir: root, Path: root + "/a/x.txt", Content: "x", WriteProtectedPaths: r113symlinkEntries,
	}, true)
}

func TestR115guardOutcomeTable(t *testing.T) {
	ok := providerutils.SandboxRunResult{Stdout: guardedWriteDoneOutput}
	type row struct {
		name string
		res  providerutils.SandboxRunResult
		err  error
		// want is nil for success, otherwise a sentinel the error must wrap
		// (nil sentinel with wantText: a plain error containing the text).
		want     error
		wantText string
		success  bool
	}
	rows := []row{
		{name: "exit 0 with the closing token", res: ok, success: true},
		{name: "exit 0, token and one newline", res: providerutils.SandboxRunResult{Stdout: guardedWriteDoneOutput + "\n"}, success: true},
		{name: "exit 0 without any output", res: providerutils.SandboxRunResult{}, wantText: "ended without confirmation"},
		{name: "exit 0, truncated token", res: providerutils.SandboxRunResult{Stdout: guardedWriteDoneOutput[:10]}, wantText: "ended without confirmation"},
		{name: "exit 0, token missing its last character", res: providerutils.SandboxRunResult{Stdout: guardedWriteDoneOutput[:len(guardedWriteDoneOutput)-1]}, wantText: "ended without confirmation"},
		{name: "exit 0, extra output before", res: providerutils.SandboxRunResult{Stdout: "warning\n" + guardedWriteDoneOutput}, wantText: "ended without confirmation"},
		{name: "exit 0, extra output after", res: providerutils.SandboxRunResult{Stdout: guardedWriteDoneOutput + "\nmore"}, wantText: "ended without confirmation"},
		{name: "exit 0, token twice", res: providerutils.SandboxRunResult{Stdout: guardedWriteDoneOutput + guardedWriteDoneOutput}, wantText: "ended without confirmation"},
		{name: "exit 0, probe token instead", res: providerutils.SandboxRunResult{Stdout: GuardedWriteProbeOutput}, wantText: "ended without confirmation"},
		{name: "token but exit 1", res: providerutils.SandboxRunResult{Stdout: guardedWriteDoneOutput, ExitCode: 1}, wantText: "failed (exit 1)"},
		{name: "token but exit 10", res: providerutils.SandboxRunResult{Stdout: guardedWriteDoneOutput, ExitCode: 10}, want: ErrWriteProtectedPath},
		{name: "exit 10 changed or protected", res: providerutils.SandboxRunResult{ExitCode: 10}, want: ErrWriteProtectedPath},
		{name: "exit 11 violation, created file removed", res: providerutils.SandboxRunResult{ExitCode: 11}, want: ErrWriteProtectionViolation},
		{name: "exit 12 unsupported", res: providerutils.SandboxRunResult{ExitCode: 12}, want: ErrGuardedWriteUnsupported},
		{name: "exit 13 violation, overwritten", res: providerutils.SandboxRunResult{ExitCode: 13}, want: ErrWriteProtectionViolation},
		{name: "exit 14 cannot be replaced", res: providerutils.SandboxRunResult{ExitCode: 14}, want: ErrWriteProtectedPath},
		{name: "exit 15 unverified", res: providerutils.SandboxRunResult{ExitCode: 15}, wantText: "could not be verified"},
		{name: "exit 16 tool failed", res: providerutils.SandboxRunResult{ExitCode: 16, Stderr: "boom"}, wantText: "boom"},
		{name: "exit 17 temp file could not be created or filled", res: providerutils.SandboxRunResult{ExitCode: 17, Stderr: "No space left on device"}, want: ErrGuardedWriteNoTemp},
		{name: "exit 1", res: providerutils.SandboxRunResult{ExitCode: 1, Stderr: "x"}, wantText: "failed (exit 1)"},
		{name: "exit 2", res: providerutils.SandboxRunResult{ExitCode: 2}, wantText: "failed (exit 2)"},
		{name: "exit 126 not executable", res: providerutils.SandboxRunResult{ExitCode: 126}, wantText: "failed (exit 126)"},
		{name: "exit 127 no bash", res: providerutils.SandboxRunResult{ExitCode: 127}, wantText: "failed (exit 127)"},
		{name: "exit 137 SIGKILL", res: providerutils.SandboxRunResult{ExitCode: 137}, wantText: "failed (exit 137)"},
		{name: "exit 143 SIGTERM", res: providerutils.SandboxRunResult{ExitCode: 143}, wantText: "failed (exit 143)"},
		{name: "exit -1 killed by a signal", res: providerutils.SandboxRunResult{ExitCode: -1}, wantText: "failed (exit -1)"},
		{name: "exit 255", res: providerutils.SandboxRunResult{ExitCode: 255}, wantText: "failed (exit 255)"},
		{name: "run error: deadline", err: context.DeadlineExceeded, want: context.DeadlineExceeded},
		{name: "run error: canceled", err: context.Canceled, want: context.Canceled},
		{name: "run error: transport", err: errors.New("connection reset"), wantText: "connection reset"},
	}
	for _, tc := range rows {
		t.Run(tc.name, func(t *testing.T) {
			sb := &r115guardFake{run: func(context.Context, string) (providerutils.SandboxRunResult, error) { return tc.res, tc.err }}
			err := r115guardFakeWrite(t, sb)
			switch {
			case tc.success:
				if err != nil {
					t.Fatalf("err = %v", err)
				}
			case err == nil:
				t.Fatal("reported success")
			case tc.want != nil && !errors.Is(err, tc.want):
				t.Fatalf("err = %v, want wrapping %v", err, tc.want)
			case tc.wantText != "" && !strings.Contains(err.Error(), tc.wantText):
				t.Fatalf("err = %v, want text %q", err, tc.wantText)
			}
			if sb.writes.Load() != 0 {
				t.Fatal("the host file API was used")
			}
			if sb.runs.Load() != 1 {
				t.Fatalf("%d sandbox commands, want exactly the script", sb.runs.Load())
			}
		})
	}
}

// The decision run before the script: any failure of it is a refusal and the
// script never runs.
func TestR115guardDecisionFailuresRefuse(t *testing.T) {
	for name, res := range map[string]providerutils.SandboxRunResult{
		"exit 1": {ExitCode: 1}, "exit 0 no records": {}, "no terminator": {Stdout: "W " + "L3RtcA==" + "\n"},
		"garbage": {Stdout: "hello\nE\n"}, "extra line after E": {Stdout: "E\nmore\n"}, "exit 137": {ExitCode: 137}, "exit -1": {ExitCode: -1},
	} {
		t.Run(name, func(t *testing.T) {
			root := t.TempDir()
			sb := &r115guardFake{run: func(context.Context, string) (providerutils.SandboxRunResult, error) { return res, nil }}
			err := GuardedWriteTextFile(t.Context(), GuardedWriteOptions{Sandbox: sb, WorkDir: root, Path: root + "/a/x", Content: "x", WriteProtectedPaths: r113symlinkEntries})
			if !errors.Is(err, ErrWriteProtectedPath) {
				t.Fatalf("err = %v, want ErrWriteProtectedPath", err)
			}
			if sb.runs.Load() != 1 {
				t.Fatalf("%d commands ran, want only the decision", sb.runs.Load())
			}
		})
	}
	// A Run error in the decision is "protected" (an error to the caller is not
	// success either).
	root := t.TempDir()
	sb := &r115guardFake{run: func(context.Context, string) (providerutils.SandboxRunResult, error) {
		return providerutils.SandboxRunResult{}, context.DeadlineExceeded
	}}
	if err := GuardedWriteTextFile(t.Context(), GuardedWriteOptions{Sandbox: sb, WorkDir: root, Path: root + "/a/x", Content: "x", WriteProtectedPaths: r113symlinkEntries}); err == nil {
		t.Fatal("a decision that timed out was accepted")
	}
}

// A context canceled while the script runs: the call returns promptly with the
// cancellation, nothing else ran, and it is not a success.
func TestR115guardCancelMidScript(t *testing.T) {
	started := make(chan struct{})
	sb := &r115guardFake{run: func(ctx context.Context, _ string) (providerutils.SandboxRunResult, error) {
		close(started)
		testwait.Recv(t, ctx.Done())
		return providerutils.SandboxRunResult{}, ctx.Err()
	}}
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	root := t.TempDir()
	go func() {
		done <- guardedWriteTextFile(ctx, GuardedWriteOptions{Sandbox: sb, WorkDir: root, Path: root + "/a/x.txt", Content: "x", WriteProtectedPaths: r113symlinkEntries}, true)
	}()
	testwait.Recv(t, started)
	cancel()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want context.Canceled", err)
	}
	if sb.runs.Load() != 1 {
		t.Fatalf("%d commands ran", sb.runs.Load())
	}
}

// The probe's outcome table: only exit 0 with exactly the token (and at most
// one newline) is supported; a Run error is an error, not "supported".
func TestR115guardProbeOutcomeTable(t *testing.T) {
	for name, tc := range map[string]struct {
		res       providerutils.SandboxRunResult
		err       error
		supported bool
		wantErr   bool
	}{
		"token":              {res: providerutils.SandboxRunResult{Stdout: GuardedWriteProbeOutput}, supported: true},
		"token and newline":  {res: providerutils.SandboxRunResult{Stdout: GuardedWriteProbeOutput + "\n"}, supported: true},
		"empty":              {},
		"truncated":          {res: providerutils.SandboxRunResult{Stdout: GuardedWriteProbeOutput[:8]}},
		"extra before":       {res: providerutils.SandboxRunResult{Stdout: "x" + GuardedWriteProbeOutput}},
		"extra after":        {res: providerutils.SandboxRunResult{Stdout: GuardedWriteProbeOutput + "x"}},
		"two newlines":       {res: providerutils.SandboxRunResult{Stdout: GuardedWriteProbeOutput + "\n\n"}},
		"the write token":    {res: providerutils.SandboxRunResult{Stdout: guardedWriteDoneOutput}},
		"token but exit 1":   {res: providerutils.SandboxRunResult{Stdout: GuardedWriteProbeOutput, ExitCode: 1}},
		"exit 127 (no bash)": {res: providerutils.SandboxRunResult{ExitCode: 127}},
		"killed":             {res: providerutils.SandboxRunResult{ExitCode: -1}},
		"SIGTERM":            {res: providerutils.SandboxRunResult{ExitCode: 143}},
		"run error":          {err: errors.New("transport"), wantErr: true},
		"deadline":           {err: context.DeadlineExceeded, wantErr: true},
	} {
		t.Run(name, func(t *testing.T) {
			sb := &r115guardFake{run: func(context.Context, string) (providerutils.SandboxRunResult, error) { return tc.res, tc.err }}
			ok, err := GuardedWriteSupported(t.Context(), sb)
			if ok != tc.supported || (err != nil) != tc.wantErr {
				t.Fatalf("supported = %v, err = %v; want %v, error %v", ok, err, tc.supported, tc.wantErr)
			}
		})
	}
	// Canceled mid-probe.
	started := make(chan struct{})
	sb := &r115guardFake{run: func(ctx context.Context, _ string) (providerutils.SandboxRunResult, error) {
		close(started)
		testwait.Recv(t, ctx.Done())
		return providerutils.SandboxRunResult{}, ctx.Err()
	}}
	ctx, cancel := context.WithCancel(t.Context())
	type result struct {
		ok  bool
		err error
	}
	done := make(chan result, 1)
	go func() {
		ok, err := GuardedWriteSupported(ctx, sb)
		done <- result{ok, err}
	}()
	testwait.Recv(t, started)
	cancel()
	if r := <-done; r.ok || !errors.Is(r.err, context.Canceled) {
		t.Fatalf("canceled probe = %v, %v", r.ok, r.err)
	}
}

// The command the sandbox receives stays well under the 128 KiB argument
// limit at the largest allowed content.
func TestR115guardCommandSize(t *testing.T) {
	var command string
	sb := &r115guardFake{run: func(_ context.Context, c string) (providerutils.SandboxRunResult, error) {
		command = c
		return providerutils.SandboxRunResult{Stdout: guardedWriteDoneOutput}, nil
	}}
	root := t.TempDir()
	content := strings.Repeat("\x00\xff", 33750)
	if !GuardedWriteContentFits(content) {
		t.Fatal("content should fit")
	}
	if err := guardedWriteTextFile(t.Context(), GuardedWriteOptions{Sandbox: sb, WorkDir: root, Path: root + "/a/'weird name'", Content: content, WriteProtectedPaths: r113symlinkEntries}, true); err != nil {
		t.Fatal(err)
	}
	if len(command) > 110000 {
		t.Fatalf("command is %d bytes; the single-argument limit is 131072", len(command))
	}
	t.Logf("script + largest content: %d bytes", len(command))
}

// --- structural guard: no command writes or changes a file through a name ---

// The only commands that create, change or remove files in the guard scripts,
// by shape. A new by-name write (a plain redirection to a name, chmod of a
// name, cat > name, touch, cp, tee) has to be added here on purpose, with its
// row in the report's table.
func TestR115guardNoByNameWrites(t *testing.T) {
	var script string
	sb := &r115guardFake{run: func(_ context.Context, c string) (providerutils.SandboxRunResult, error) {
		script = c
		return providerutils.SandboxRunResult{Stdout: guardedWriteDoneOutput}, nil
	}}
	root := t.TempDir()
	if err := guardedWriteTextFile(t.Context(), GuardedWriteOptions{Sandbox: sb, WorkDir: root, Path: root + "/a/x", Content: "x", WriteProtectedPaths: r113symlinkEntries}, true); err != nil {
		t.Fatal(err)
	}
	script = strings.ReplaceAll(strings.TrimSuffix(strings.TrimPrefix(script, "bash -c '"), "'"), `'\''`, "'")
	var lines []string
	for _, l := range strings.Split(script, "\n") {
		if trimmed := strings.TrimSpace(l); trimmed != "" && !strings.HasPrefix(trimmed, "#") {
			lines = append(lines, trimmed)
		}
	}
	// External commands that change the file system, with every allowed shape.
	allowed := map[string][]string{
		"rm":    {`rm -f -- "./$tmp"`, `rm -f -- "./$base"`, `rm -rf -- "$probe_dir"`, `rm -f -- "./$probe_tmp"`},
		"chmod": {`chmod 751 /dev/fd/3`, `chmod "$(printf '%o' $(( snap_mode & 511 )))" /dev/fd/3`},
		"mv":    {`mv -fT -- f l`, `mv -fT -- "$tmp" "./$base"`},
		"mkdir": {`mkdir d`, `mkdir l`, `mkdir -- "./$seg"`},
		"ln":    {`ln -s d l`, `ln -s f lf`, `ln -s nothing ld`},
	}
	commands := regexp.MustCompile(`^(rm|chmod|mv|mkdir|ln|touch|cp|tee|dd|install|cat|sed|truncate|unlink|rmdir|find)\s`)
	separators := regexp.MustCompile(`&&|\|\||;|\|`)
	for _, l := range lines {
		for _, part := range separators.Split(l, -1) {
			part = strings.TrimSpace(part)
			for _, prefix := range []string{"if ", "then ", "! ", "( ", "do ", "fd3_retry "} {
				part = strings.TrimSpace(strings.TrimPrefix(part, prefix))
			}
			part = strings.TrimLeft(part, "!( ")
			m := commands.FindStringSubmatch(part)
			if m == nil {
				continue
			}
			// the whole command, not a prefix of it: an allowed shape followed by more
			// operands (`rm -f -- "./$probe_tmp" /etc/passwd`) is another command.
			// Only a trailing redirection of the output may follow.
			whole := strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(part), "}"))
			for _, redirect := range []string{" 2>&1", " >/dev/null", " 2>/dev/null"} {
				whole = strings.TrimSuffix(whole, redirect)
			}
			ok := false
			for _, shape := range allowed[m[1]] {
				if whole == shape {
					ok = true
				}
			}
			if !ok {
				t.Errorf("a %s command outside the allowed shapes: %q (line %q)", m[1], part, l)
			}
		}
	}
	// A trap runs its command at an exit nobody sees: only these, whole.
	allowedTraps := map[string]bool{
		`trap 'rm -f -- "./$tmp"' EXIT`: true,
		`trap - EXIT`:                   true,
		`trap 'if [ -n "$probe_tmp" ]; then rm -f -- "./$probe_tmp"; fi' EXIT`: true,
	}
	for _, l := range lines {
		if strings.Contains(l, "trap ") && !allowedTraps[strings.TrimSuffix(l, " &&")] {
			t.Errorf("a trap outside the allowed forms: %q", l)
		}
	}
	// Redirections to a name: only the exclusive creations under noclobber
	// (exec N>name after set -C), the probe's noclobber probes and the
	// descriptor / null forms.
	redir := regexp.MustCompile(`[0-9]?>>?\s*[^&\s);]+`)
	okRedir := regexp.MustCompile(`^(2>/dev/null|>/dev/null|3>"\./\$tmp"|3>"\./\$probe_tmp"|5>\./(f|lf|ld)|>f|>&3)$`)
	for _, l := range lines {
		l = strings.ReplaceAll(l, "2>&1", "")
		for _, m := range redir.FindAllString(l, -1) {
			if !okRedir.MatchString(strings.ReplaceAll(m, "> ", ">")) {
				t.Errorf("a redirection to a name outside the allowed forms: %q in %q", m, l)
			}
		}
	}
	// The creating redirections are exclusive: set -C precedes them.
	text := strings.Join(lines, "\n")
	for _, want := range []string{"set -C\nexec 3>\"./$tmp\"", "set -C\npin \"$probe_dir\""} {
		if !strings.Contains(text, want) {
			t.Errorf("missing noclobber before: %q", want)
		}
	}
}

// The temp file cannot be filled (ENOSPC, quota, EROFS look the same to the
// script): its own outcome, nothing written at the target name, the old
// content intact, no temp file left.
func r115guardNoSpace(t *testing.T, ts r115guardTools) {
	e := ts.env(t, map[string]r115hook{"base64": {before: r115inWork(`case "$*" in *-d*) echo 'base64: write error: No space left on device' >&2; exit 1 ;; esac`)}})
	e.f.file("a/x.txt", "OLD")
	err := e.write("a/x.txt", "NEW")
	if !errors.Is(err, ErrGuardedWriteNoTemp) {
		t.Fatalf("err = %v, want ErrGuardedWriteNoTemp", err)
	}
	if !strings.Contains(err.Error(), "No space left") || !strings.Contains(err.Error(), "needs approval") {
		t.Errorf("error text: %v", err)
	}
	if e.read("a/x.txt") != "OLD" {
		t.Fatalf("a/x.txt = %q", e.read("a/x.txt"))
	}
	e.noTempLeft()
}

// GuardedWriteReplaceable: what the guarded write can replace faithfully, and
// what it hands to approval (an in-place write of 8c5fdb72b worked for each of
// the refused ones except the special files).
func TestR115guardReplaceable(t *testing.T) {
	// The check uses stat -c (the tool the probe validates), so it runs with
	// the tools of a set that passes the probe, as in production where the
	// probe comes first.
	var env *r115guardEnv
	for _, ts := range r115guardToolsets() {
		if e := ts.env(t, nil); e.supported() {
			env = e
			break
		}
	}
	if env == nil {
		if runtime.GOOS == "linux" {
			t.Fatal("no tool set passed the probe on Linux")
		}
		t.Skip("no tool set passes the probe on this host")
	}
	f := env.f
	sb := env.sb
	f.file("ok/f.txt", "x")
	f.file("ro/f.txt", "x")
	_ = os.Chmod(f.p("ro/f.txt"), 0o444)
	f.file("hl/a", "x")
	if err := os.Link(f.p("hl/a"), f.p("hl/b")); err != nil {
		t.Fatal(err)
	}
	f.file("nw/f.txt", "x")
	_ = os.Chmod(f.p("nw"), 0o555)
	defer os.Chmod(f.p("nw"), 0o755) //nolint:errcheck
	f.file("real.txt", "x")
	f.link("real.txt", "sym")
	if err := syscall.Mkfifo(f.p("fifo"), 0o644); err != nil {
		t.Fatal(err)
	}
	f.mkdir("dir")
	cases := []struct {
		path string
		want bool
		root bool // outcome differs for root
	}{
		{"ok/f.txt", true, false}, {"ok/new.txt", true, false}, {"ok/new/deep/x.txt", true, false}, {"hl/a", false, false},
		{"sym", false, false}, {"fifo", false, false}, {"dir", false, false}, {"ro/f.txt", false, true},
		{"nw/f.txt", false, true}, {"nw/new.txt", false, true}, {"relative", false, false},
	}
	for _, tc := range cases {
		if tc.root && os.Getuid() == 0 {
			continue
		}
		p := f.p(tc.path)
		if tc.path == "relative" {
			p = "relative"
		}
		got, err := GuardedWriteReplaceable(t.Context(), sb, p)
		if err != nil || got != tc.want {
			t.Errorf("%s: replaceable = %v (err %v), want %v", tc.path, got, err, tc.want)
		}
	}
	// Failure modes: all "false" or an error, never true.
	for name, res := range map[string]providerutils.SandboxRunResult{"exit 1": {ExitCode: 1}, "empty": {}, "extra": {Stdout: "x go-ai-guarded-write-replaceable"}, "killed": {ExitCode: -1}} {
		if ok, err := GuardedWriteReplaceable(t.Context(), &r115guardFake{run: func(context.Context, string) (providerutils.SandboxRunResult, error) { return res, nil }}, f.p("ok/f.txt")); ok || err != nil {
			t.Errorf("%s: = %v, %v", name, ok, err)
		}
	}
	if ok, err := GuardedWriteReplaceable(t.Context(), &r115guardFake{run: func(context.Context, string) (providerutils.SandboxRunResult, error) {
		return providerutils.SandboxRunResult{}, context.DeadlineExceeded
	}}, f.p("ok/f.txt")); ok || err == nil {
		t.Errorf("run error: = %v, %v", ok, err)
	}
}
