//go:build !windows

package harnessutil

// Round 116 review of the guarded write: invariants attacked with real tools
// (the r115guard tool sets and shims) and a structural check that derives the
// external commands from the script text.

import (
	"context"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strings"
	"syscall"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/providerutils"
)

// r116revguardEach runs fn on every tool set the host offers whose userland
// passes the probe. On Linux at least one set must pass (the CI runner has GNU
// bash and coreutils); elsewhere the test says it did not run.
func r116revguardEach(t *testing.T, fn func(t *testing.T, ts r115guardTools, e *r115guardEnv)) {
	t.Helper()
	ran := 0
	for _, ts := range r115guardToolsets() {
		ts := ts
		if !ts.env(t, nil).supported() {
			continue
		}
		ran++
		t.Run(ts.name, func(t *testing.T) { fn(t, ts, ts.env(t, nil)) })
	}
	if ran == 0 {
		if runtime.GOOS == "linux" {
			t.Fatal("no tool set passed the probe on Linux")
		}
		t.Logf("no tool set passes the probe on %s: this test runs on the Linux CI", runtime.GOOS)
	}
}

// After the descriptor is open the adversary swaps the temp NAME for another
// file (a symlink, a hard link to a protected file, a plain file of its own).
// The content went to the descriptor, so the inode that is renamed to the
// target name is not the one that was written: reporting success would claim
// content at the name that is not there ("never reports success without having
// written the exact content to the requested name").
func TestR116revguardSwappedTempNameIsNeverSuccess(t *testing.T) {
	swaps := map[string]string{
		"symlink to a protected file":   `"$R_LN" -s "$R115_FX/s" "$t"`,
		"hard link to a protected file": `"$R_LN" "$R115_FX/s" "$t"`,
		"plain file of its own":         `printf EVIL > "$t"`,
	}
	for _, when := range []string{"base64 before", "mv before"} {
		for name, swap := range swaps {
			t.Run(when+"/"+name, func(t *testing.T) {
				tool, mode := "base64", `*-d*`
				if when == "mv before" {
					tool, mode = "mv", `*-fT*`
				}
				body := `case "$*" in ` + mode + `) for t in ./.go-ai-write.*; do "$R_RM" -f "$t"; ` + swap + `; done ;; esac`
				r116revguardEach(t, func(t *testing.T, ts r115guardTools, _ *r115guardEnv) {
					e := ts.env(t, map[string]r115hook{tool: {before: r115inWork(body)}})
					e.f.mkdir("a")
					before := e.snapshot()
					err := e.write("a/cfg", "PAYLOAD")
					if got := e.snapshot(); got != before {
						t.Fatalf("the protected directory changed:\n%s\n%s", before, got)
					}
					if err == nil {
						info, lerr := os.Lstat(e.f.p("a/cfg"))
						if lerr != nil || !info.Mode().IsRegular() || e.read("a/cfg") != "PAYLOAD" {
							t.Fatalf("success reported but a/cfg is %v (%v) with content %q", info, lerr, e.read("a/cfg"))
						}
					} else if e.f.exists("a/cfg") {
						// Round 116 verify-guard: a name that can lead somewhere
						// else (a symlink, a file with another hard link) is
						// removed; a plain regular file with one link stays: it
						// can be another writer's file, replaced after ours.
						info, lerr := os.Lstat(e.f.p("a/cfg"))
						if name != "plain file of its own" || lerr != nil || !info.Mode().IsRegular() {
							t.Errorf("an error was reported but a/cfg exists (%q)", e.read("a/cfg"))
						}
					}
				})
			})
		}
	}
}

// 67,500 bytes is the largest content the guarded write takes (90,000 base64
// characters); it must really run through the script and the tools, content
// with every byte value included.
func TestR116revguardLimitBoundaryRuns(t *testing.T) {
	r116revguardEach(t, func(t *testing.T, ts r115guardTools, e *r115guardEnv) {
		all := make([]byte, 256)
		for i := range all {
			all[i] = byte(i)
		}
		content := strings.Repeat(string(all), 67500/256+1)[:67500]
		if !GuardedWriteContentFits(content) || GuardedWriteContentFits(content+"x") {
			t.Fatal("the limit moved")
		}
		if err := e.write("big/x.bin", content); err != nil {
			t.Fatal(err)
		}
		if e.read("big/x.bin") != content {
			t.Fatalf("content differs: %d bytes", len(e.read("big/x.bin")))
		}
		// An existing file of the same size is replaced the same way.
		if err := e.write("big/x.bin", content[1:]+"z"); err != nil {
			t.Fatal(err)
		}
		if e.read("big/x.bin") != content[1:]+"z" {
			t.Fatal("overwrite differs")
		}
		e.noTempLeft()
	})
}

// GuardedWriteReplaceable promises what the script then does. A setgid
// directory gives a new file the directory's group; the script keeps the
// owner and group of an existing file and refuses (exit 14) when its temp file
// would get another group. A file whose group is the user's own group, in a
// setgid directory of another group, must therefore not be reported
// replaceable (the edit asks for approval instead of failing after it was
// auto-approved).
func TestR116revguardReplaceableMatchesTheScriptInASetgidDirectory(t *testing.T) {
	other := -1
	groups, _ := os.Getgroups()
	for _, g := range groups {
		if g != os.Getegid() {
			other = g
			break
		}
	}
	if other < 0 {
		t.Skipf("the user has no supplementary group (groups %v): a setgid directory of another group cannot be made", groups)
	}
	r116revguardEach(t, func(t *testing.T, ts r115guardTools, e *r115guardEnv) {
		e.f.file("sg/f.txt", "old")
		if err := os.Chown(e.f.p("sg"), -1, other); err != nil {
			t.Skipf("chown to group %d: %v", other, err)
		}
		if err := os.Chmod(e.f.p("sg"), os.ModeSetgid|0o775); err != nil {
			t.Fatal(err)
		}
		if err := os.Chown(e.f.p("sg/f.txt"), -1, os.Getegid()); err != nil {
			t.Fatal(err)
		}
		path := e.f.p("sg/f.txt")
		replaceable, err := GuardedWriteReplaceable(t.Context(), e.sb, path)
		if err != nil {
			t.Fatal(err)
		}
		werr := e.write("sg/f.txt", "NEW")
		if replaceable && werr != nil {
			t.Errorf("reported replaceable, then the auto-approved write failed: %v", werr)
		}
		if werr == nil && e.read("sg/f.txt") != "NEW" {
			t.Errorf("content %q", e.read("sg/f.txt"))
		}
		var st syscall.Stat_t
		if err := syscall.Stat(path, &st); err == nil && werr == nil && int(st.Gid) != os.Getegid() {
			t.Errorf("group of the replaced file = %d, want %d", st.Gid, os.Getegid())
		}
	})
}

// The commands the guard scripts run, derived from the script text: every
// command word that is not a shell keyword, builtin, function or assignment
// must be one of the tools the shims, the toolsets and the structural
// write-shape check know (r115guardToolNames). A new external command in any
// script fails here until it has a shim row.
func TestR116revguardExternalCommandsAreDerivedFromTheScripts(t *testing.T) {
	var scripts []string
	capture := func(c string) { scripts = append(scripts, c) }
	fake := &r115guardFake{run: func(_ context.Context, c string) (providerutils.SandboxRunResult, error) {
		capture(c)
		return providerutils.SandboxRunResult{}, nil
	}}
	root := t.TempDir()
	_ = guardedWriteTextFile(t.Context(), GuardedWriteOptions{Sandbox: fake, WorkDir: root, Path: root + "/a/x", Content: "x", WriteProtectedPaths: r113symlinkEntries}, true)
	_, _ = GuardedWriteSupported(t.Context(), fake)
	_, _ = GuardedWriteReplaceable(t.Context(), fake, root+"/a/x")
	_, _ = GuardedWriteFileSize(t.Context(), fake, root+"/a/x")
	if len(scripts) != 4 {
		t.Fatalf("captured %d scripts", len(scripts))
	}
	known := map[string]bool{}
	for _, n := range r115guardToolNames {
		known[n] = true
	}
	found := map[string]bool{}
	for _, c := range scripts {
		for _, w := range r116revguardCommandWords(c) {
			found[w] = true
			if !known[w] {
				t.Errorf("external command %q is run by a guard script but has no shim / toolset row (r115guardToolNames)", w)
			}
		}
	}
	// Every listed tool is really used (a stale row hides a missing one).
	var unused []string
	for n := range known {
		if !found[n] {
			unused = append(unused, n)
		}
	}
	sort.Strings(unused)
	if len(unused) != 0 {
		t.Errorf("tools in r115guardToolNames that no guard script runs: %v", unused)
	}
}

var (
	r116revguardKeywords = map[string]bool{
		"if": true, "then": true, "else": true, "elif": true, "fi": true, "for": true, "in": true, "do": true, "done": true,
		"while": true, "until": true, "case": true, "esac": true, "function": true, "select": true, "time": true,
		"for_in": true, "!": true, "{": true, "}": true, "[[": true, "]]": true,
	}
	r116revguardBuiltins = map[string]bool{
		"[": true, "]": true, ":": true, "true": true, "false": true, "exit": true, "return": true, "cd": true, "pwd": true,
		"set": true, "exec": true, "trap": true, "printf": true, "echo": true, "read": true, "export": true, "local": true,
		"shift": true, "unset": true, "test": true, "eval": true, "break": true, "continue": true, "type": true, "ulimit": true,
	}
	r116revguardWord  = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_.+-]*$`)
	r116revguardFuncs = regexp.MustCompile(`(?m)^\s*([A-Za-z_][A-Za-z0-9_]*)\(\)\s*\{`)
)

// r116revguardCommandWords returns the external command names a bash script
// runs. It strips comments, single-quoted text and the base64 payload, then
// reads the first word of every simple command (after ; & | ( { $( && ||
// newline and the keywords then / do / else).
func r116revguardCommandWords(script string) []string {
	script = strings.ReplaceAll(strings.TrimSuffix(strings.TrimPrefix(script, "bash -c '"), "'"), `'\''`, "'")
	funcs := map[string]bool{}
	for _, m := range r116revguardFuncs.FindAllStringSubmatch(script, -1) {
		funcs[m[1]] = true
	}
	var lines []string
	for _, l := range strings.Split(script, "\n") {
		trimmed := strings.TrimSpace(l)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		lines = append(lines, trimmed)
	}
	text := strings.Join(lines, "\n")
	// Remove single-quoted strings (they hold data: printf formats, stat
	// formats, the base64 payload, quoted file names), keeping the quotes.
	text = regexp.MustCompile(`'[^']*'`).ReplaceAllString(text, "''")
	// Here-strings and the case pattern lists are not commands: drop case
	// patterns "pat) ;;" fragments by treating `)` that closes a pattern as a
	// separator only through the generic splitter below.
	text = regexp.MustCompile(`\$\(\([^)]*\)\)`).ReplaceAllString(text, "0")
	text = regexp.MustCompile(`for [A-Za-z_][A-Za-z0-9_]* in`).ReplaceAllString(text, "for_in")
	splitter := regexp.MustCompile(`\n|;|&&|\|\||\||&|\$\(|\(|\)|\{`)
	seen := map[string]bool{}
	var out []string
	for _, part := range splitter.Split(text, -1) {
		part = strings.TrimSpace(part)
		for {
			trimmed := part
			for kw := range r116revguardKeywords {
				if trimmed == kw {
					trimmed = ""
				} else if strings.HasPrefix(trimmed, kw+" ") {
					trimmed = strings.TrimSpace(strings.TrimPrefix(trimmed, kw+" "))
				}
			}
			if trimmed == part {
				break
			}
			part = trimmed
		}
		part = strings.TrimSpace(strings.TrimPrefix(part, "fd3_retry ")) // round 119: the retry wrapper runs the command that follows it
		if part == "" {
			continue
		}
		// Variable assignments (x=..., x+=...) and the redirection-only forms.
		first := strings.Fields(part)[0]
		for strings.Contains(first, "=") && len(strings.Fields(part)) > 1 {
			part = strings.TrimSpace(strings.TrimPrefix(part, first))
			first = strings.Fields(part)[0]
		}
		if strings.Contains(first, "=") || strings.HasPrefix(first, "$") || strings.HasPrefix(first, `"`) || strings.HasPrefix(first, "*") ||
			strings.HasPrefix(first, "-") || strings.HasPrefix(first, "<") || strings.HasPrefix(first, ">") || strings.HasPrefix(first, "[") && first != "[" {
			continue
		}
		first = strings.Trim(first, `;"`)
		if !r116revguardWord.MatchString(first) || r116revguardKeywords[first] || r116revguardBuiltins[first] || funcs[first] {
			continue
		}
		if !seen[first] {
			seen[first] = true
			out = append(out, first)
		}
	}
	sort.Strings(out)
	return out
}

// r116revguardCaseSensitiveRoot returns a directory on a case-sensitive file
// system: the temp dir when it is one (Linux), else $R116_CASE_SENSITIVE_DIR
// (a case-sensitive volume on macOS). It returns "" when there is none.
func r116revguardCaseSensitiveRoot(t *testing.T) string {
	t.Helper()
	for _, root := range []string{t.TempDir(), os.Getenv("R116_CASE_SENSITIVE_DIR")} {
		if root == "" {
			continue
		}
		dir, err := os.MkdirTemp(root, "r116cs")
		if err != nil {
			continue
		}
		t.Cleanup(func() { _ = os.RemoveAll(dir) })
		if err := os.WriteFile(dir+"/a", nil, 0o644); err != nil {
			continue
		}
		if err := os.WriteFile(dir+"/A", nil, 0o644); err != nil {
			continue
		}
		if entries, _ := os.ReadDir(dir); len(entries) == 2 {
			real, err := filepath.EvalSymlinks(dir)
			if err != nil {
				continue
			}
			return real
		}
	}
	return ""
}

// On a case-sensitive file system `.FX` can be a directory of its own next to
// the protected `.fx`. The approval decision tells the two apart (different
// inodes), the guarded script compares names with ASCII case folding and
// refuses `.FX/...` (exit 10). An edit the decision auto-approves must not
// then fail: the decision and the script must agree (either the edit asks for
// approval beforehand or it is written).
func TestR116revguardCaseVariantDirectoryDecisionAndScriptAgree(t *testing.T) {
	root := r116revguardCaseSensitiveRoot(t)
	if root == "" {
		if runtime.GOOS == "linux" {
			t.Fatal("no case-sensitive directory on Linux")
		}
		t.Skip("no case-sensitive file system here (set R116_CASE_SENSITIVE_DIR); the Linux CI runs this")
	}
	r116revguardEach(t, func(t *testing.T, ts r115guardTools, e *r115guardEnv) {
		work := root + "/" + strings.ReplaceAll(t.Name(), "/", "_")
		if err := os.MkdirAll(work+"/.fx", 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(work+"/.FX", 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(work+"/.fx/s", []byte("ORIGINAL"), 0o644); err != nil {
			t.Fatal(err)
		}
		e.f.work = work
		for _, rel := range []string{".FX/own.txt", ".Fx/new.txt"} {
			protected, err := IsSandboxWriteProtectedPath(t.Context(), IsSandboxWriteProtectedPathOptions{
				Sandbox: e.sb, WorkDir: work, Paths: []string{work + "/" + rel},
				WriteProtectedPaths: r113symlinkEntries, RejectSymlinkComponents: true,
			})
			if err != nil {
				t.Fatal(err)
			}
			if protected {
				continue // asks for approval: consistent
			}
			if err := e.write(rel, "PAYLOAD"); err != nil {
				t.Errorf("%s: the decision auto-approves it and the guarded write then fails: %v", rel, err)
			}
		}
		if got, _ := os.ReadFile(work + "/.fx/s"); string(got) != "ORIGINAL" {
			t.Errorf("protected file changed: %q", got)
		}
	})
}

// A decoder that exits 0 after a short write (or a write error only visible
// later) must not get its file renamed over the target: the descriptor's size
// is checked against the content before the rename. The old content stays.
func TestR116revguardShortWriteIsNotRenamedOverTheTarget(t *testing.T) {
	short := `case "$*" in *-d*) cat > /dev/null; printf 'ab' >&3; exit 0 ;; esac`
	r116revguardEach(t, func(t *testing.T, ts r115guardTools, _ *r115guardEnv) {
		e := ts.env(t, map[string]r115hook{"base64": {before: r115inWork(short)}})
		e.f.file("a/f.txt", "OLD")
		err := e.write("a/f.txt", "NEW CONTENT")
		if err == nil {
			t.Fatalf("success reported, file holds %q", e.read("a/f.txt"))
		}
		if e.read("a/f.txt") != "OLD" {
			t.Errorf("the target changed: %q", e.read("a/f.txt"))
		}
		e.noTempLeft()
	})
}

// r116revguardRewrite runs a sandbox command with one string replaced.
type r116revguardRewrite struct {
	providerutils.SandboxSession
	from, to string
}

func (r r116revguardRewrite) Run(ctx context.Context, opts providerutils.SandboxProcessOptions) (providerutils.SandboxRunResult, error) {
	opts.Command = strings.ReplaceAll(opts.Command, r.from, r.to)
	return r.SandboxSession.Run(ctx, opts)
}

// A file that is a mount point (a single-file bind mount) cannot be renamed
// over: the guarded write would fail with EBUSY after the edit was
// auto-approved, although an in-place write works. GuardedWriteReplaceable
// reads /proc/self/mountinfo and reports such a file as not replaceable (the
// edit asks). The test points the script at a mountinfo fixture; it does not
// create a real mount (that needs root).
func TestR116revguardReplaceableAsksForAMountPointFile(t *testing.T) {
	r116revguardEach(t, func(t *testing.T, ts r115guardTools, e *r115guardEnv) {
		for _, name := range []string{"plain.txt", "with space.txt", `back\slash.txt`, "tab\there.txt"} {
			e.f.file("m/"+name, "x")
			e.f.file("m/other-"+name, "x")
			target := e.f.p("m/" + name)
			esc := strings.NewReplacer(`\`, `\134`, " ", `\040`, "\t", `\011`).Replace(target)
			fixture := t.TempDir() + "/mountinfo"
			lines := "22 1 8:1 / / rw - ext4 /dev/sda1 rw\n36 22 8:2 /f " + esc + " rw,relatime - ext4 /dev/sdb1 rw\n"
			if err := os.WriteFile(fixture, []byte(lines), 0o644); err != nil {
				t.Fatal(err)
			}
			sb := r116revguardRewrite{SandboxSession: e.sb, from: "/proc/self/mountinfo", to: fixture}
			if ok, err := GuardedWriteReplaceable(t.Context(), sb, target); err != nil || ok {
				t.Errorf("%q: the mount point is replaceable = %v (err %v)", name, ok, err)
			}
			if ok, err := GuardedWriteReplaceable(t.Context(), sb, e.f.p("m/other-"+name)); err != nil || !ok {
				t.Errorf("%q: a file that is not a mount point is replaceable = %v (err %v)", name, ok, err)
			}
		}
	})
}

// A non-ASCII name is not a protected name. The script used to treat any
// non-ASCII component at the position of a protected component as that
// component (a conservative match without looking at the file system), so an
// edit of `文档/a.md` or `é.txt` was refused after the decision had
// auto-approved it (the decision compares identities when both paths exist).
// Now the script compares identities too: the same inode (a non-ASCII symlink
// to .fx) still matches, a different one does not.
func TestR116revguardNonASCIINamesAreOrdinaryEdits(t *testing.T) {
	r116revguardEach(t, func(t *testing.T, ts r115guardTools, e *r115guardEnv) {
		// Both protected paths exist (a missing one is matched conservatively
		// by the decision and the script alike: the edit then asks).
		e.f.mkdir(".agents/skills")
		for _, rel := range []string{"é.txt", "文档/a.md", "Ünï/x/y.txt", "src/é.go", "ÿ/z"} {
			e.f.file(rel, "old")
			if err := e.writeScript(rel, "NEW"); err != nil {
				t.Errorf("%s: the script refused an ordinary non-ASCII name: %v", rel, err)
			} else if e.read(rel) != "NEW" {
				t.Errorf("%s: content %q", rel, e.read(rel))
			}
			// The decision and the script agree: what the decision
			// auto-approves, the script writes.
			protected, err := IsSandboxWriteProtectedPath(t.Context(), IsSandboxWriteProtectedPathOptions{
				Sandbox: e.sb, WorkDir: e.f.work, Paths: []string{e.f.p(rel)},
				WriteProtectedPaths: r113symlinkEntries, RejectSymlinkComponents: true,
			})
			if err != nil {
				t.Fatal(err)
			}
			if !protected {
				if err := e.write(rel, "NEXT"); err != nil {
					t.Errorf("%s: auto-approved by the decision, then refused: %v", rel, err)
				}
			}
		}
		// The same inode under a non-ASCII name is still protected.
		e.f.link(".fx", "é-link")
		before := e.snapshot()
		if err := e.writeScript("é-link/cfg", "pwn"); err == nil {
			t.Error("a non-ASCII symlink to .fx was accepted")
		}
		if e.snapshot() != before {
			t.Error("protected locations changed")
		}
	})
}
