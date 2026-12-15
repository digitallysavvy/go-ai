package main

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"testing"
)

// Module-wide signal guard (kill-audit-2). A process id, or a process-group
// id named after one, is safe to signal only while its process cannot have
// been reaped: a child that the signalling code itself still holds un-waited
// (os.Process / procgroup), or the signaller's own live group. Every other
// pid (read from a file, a listing, an argument, or remembered after a
// reaper may have run) can name an unrelated process by the time the signal
// is sent. This test scans every .go file of the repository (test files
// included) and scripts/*.sh, and fails on any signal call that is not one
// of the reviewed shapes below. Each allowed shape names the file, the
// function, the kind of call and why it cannot reach a reaped id.
//
// Kinds (Go):
//
//	raw      syscall/unix Kill, Killpg, Tgkill, Tkill, PidfdSendSignal (a
//	         second argument of literal 0 is an existence probe, sends
//	         nothing, and is not reported)
//	find     os.FindProcess (a handle on a pid the caller did not start)
//	handle   <x>.Process.Kill() / <x>.Process.Signal(...)
//	cmdctx   exec.CommandContext in a non-test file (its cancel races the
//	         reap on darwin; use exec.Command and procgroup)
//	shell    a string literal holding a shell kill command: in non-test files
//	         any kill with arguments, pkill or killall; in test files a kill of
//	         a variable or a job ($pid, $!, %1; not $$ or -0), pkill, killall
//
// Kinds (scripts/*.sh): shell, any kill other than `kill -0`.

type killShape struct {
	file, fn, kind string
	reason         string
}

var killAllowed = []killShape{
	// procgroup: the one place that sends raw group kills.
	{"pkg/internal/procgroup/proc_unix.go", "killTree", "raw", "group kill only under Proc.mu while the leader is provably unreaped (waitid WNOWAIT / kqueue NOTE_EXIT / SZOMB poll), pid > 1 checked first"},
	{"pkg/internal/procgroup/proc_unix.go", "killTree", "handle", "the leader's os.Process handle: ordered against the reap by os.Process"},
	{"pkg/internal/procgroup/proc_unix.go", "killLeftovers", "raw", "the exited leader is an unreaped zombie (its group id is reserved), under Proc.mu before Wait, pid > 1"},
	{"pkg/internal/procgroup/proc_other.go", "killTree", "handle", "no groups here: the os.Process handle only"},
	{"pkg/internal/procgroup/proc_windows.go", "killTree", "handle", "Windows: the os.Process handle only"},
	{"pkg/internal/procgroup/procgroup.go", "", "handle", "handleKill hook default: the os.Process handle, used when no raw kill is allowed"},
	// harness pidguard: remote-sandbox kill, identity checked in the same shell line.
	{"pkg/harness/internal/pidguard/pidguard.go", "Signal", "shell", "isolated sandbox only: `spb_is PID IDENTITY && kill -SIG PID` on one line, pid > 1"},
	{"pkg/harness/internal/pidguard/pidguard.go", "", "shell", "the parser's pattern of the guarded line, and Canonical's test-facing text; never executed"},
	// The stdio MCP transport holds its child un-waited until Close reaps it.
	{"pkg/mcp/stdio_transport.go", "", "handle", "the transport's own child, through its os.Process handle before its Wait"},
	// proctest: the pty helper's own session leader.
	{"pkg/internal/procgroup/proctest/tty.go", "killUnreapedGroup", "raw", "the pty child's group while that child is a direct un-waited child of the helper (see its doc)"},
	// Tests with their own un-waited direct child.
	{"pkg/internal/procgroup/noreap_unix_test.go", "", "raw", "the victim is the test's direct child, signalled before its Wait (the subject of the no-reap test)"},
	{"pkg/internal/procgroup/exit_unix_test.go", "", "handle", "the test's direct child before its Wait"},
	{"pkg/mcp/r116verifylifecycle_unix_test.go", "TestR116VerifyStdioSignals", "handle", "the host is the test's direct child, held un-waited until the deferred Wait"},
	{"pkg/harness/bridge/r91_base_tsbridge_test.go", "", "handle", "the node bridge is the test's direct child; Kill precedes the Wait in the same cleanup"},
	// Shell commands that signal themselves or a waiting parent.
	{"pkg/harness/harnessutil/r115guard_test.go", "r115guardSignal", "shell", "`kill -TERM $PPID` from a shim whose parent is blocked waiting for it (cannot be reaped)"},
	{"scripts/heartbeat.sh", "", "shell", "the leader signals its own live group (it is a member), or its child before it reaped it (the only reaper; SIGCHLD set to default)"},
	// The guard tests' own planted examples.
	{"pkg/harness/internal/pidguard/harness_nosignal_test.go", "", "shell", "planted source text of the detector self-test"},
	{".github/scripts/cichecks/killguard_test.go", "", "shell", "this guard's planted examples and allow-list reasons (text, never run)"},
	{".github/scripts/cichecks/r121infragates_test.go", "TestGateLockReleasesAfterAbruptExit", "handle", "the lock holder is the test's direct child: each Kill precedes its Wait in the same goroutine (the cleanup only while ProcessState is nil)"},
	{"pkg/harness/internal/pidguard/pidguard_test.go", "", "shell", "pidguard's parser cases and a shell whose kill builtin is replaced by an echo"},
	// exec.CommandContext outside the module's product packages.
	{"examples/anthropic-code-execution-bash/main.go", "executeBash", "cmdctx", "an example that cannot import pkg/internal; darwin window of a few instructions on the leader pid only (kill-audit-2 L-1)"},
	{".github/scripts/mutate/run.go", "GoTest", "cmdctx", "CI tool outside pkg/; darwin window of a few instructions on the leader pid only"},
	{".github/scripts/cichecks/revertrun.go", "goTest", "cmdctx", "CI tool outside pkg/; darwin window of a few instructions on the leader pid only"},
	{".github/scripts/mutchanged/main.go", "goTest", "cmdctx", "CI tool outside pkg/ (cannot import pkg/internal/procgroup), the same go test runner shape as mutate GoTest; darwin window of a few instructions on the leader pid only"},
}

// killSkipDirs are not scanned: generated or vendored trees and scratch.
var killSkipDirs = map[string]bool{".git": true, "node_modules": true, ".scratch": true, "vendor": true, "testdata": true}

type killHit struct {
	file, fn, kind, text string
	line                 int
}

var (
	// shellKillAny: a kill command with arguments, pkill or killall.
	shellKillAny = regexp.MustCompile(`(^|[^A-Za-z0-9_.-])(kill\s+(-|[0-9$%"'(])|(pkill|killall)(\s|$))`)
	// shellKillVar: a kill whose target is a variable or a job.
	shellKillVar = regexp.MustCompile(`(^|[^A-Za-z0-9_.-])kill(\s+-[A-Za-z0-9]+)*\s+("?\$|%)`)
	shellPKill   = regexp.MustCompile(`(^|[^A-Za-z0-9_.-])(pkill|killall)(\s|$)`)
	shellProbe   = regexp.MustCompile(`(^|[^A-Za-z0-9_.-])kill\s+-0\s`)
	shellSelf    = regexp.MustCompile(`(^|[^A-Za-z0-9_.-])kill(\s+-[A-Za-z0-9]+)*\s+"?\$\$`)
	shellWord    = regexp.MustCompile(`(^|[^A-Za-z0-9_$-])kill([ \t(]|$)`)
)

func shellHazard(s string, testFile bool) bool {
	s = shellProbe.ReplaceAllString(s, " ")
	if !testFile {
		return shellKillAny.MatchString(s)
	}
	if shellPKill.MatchString(s) {
		return true
	}
	for _, m := range shellKillVar.FindAllStringIndex(s, -1) {
		if !shellSelf.MatchString(s[m[0]:]) {
			return true
		}
	}
	return false
}

// scanGoSignals reports the signal calls of one Go file.
func scanGoSignals(path string, src []byte) ([]killHit, error) {
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, path, src, parser.SkipObjectResolution)
	if err != nil {
		return nil, err
	}
	testFile := strings.HasSuffix(path, "_test.go")
	names := map[string]string{} // local name -> import path
	for _, im := range f.Imports {
		p, _ := strconv.Unquote(im.Path.Value)
		name := p[strings.LastIndex(p, "/")+1:]
		if im.Name != nil {
			name = im.Name.Name
		}
		names[name] = p
	}
	var hits []killHit
	add := func(n ast.Node, fn, kind string) {
		pos := fset.Position(n.Pos())
		end := fset.Position(n.End())
		text := ""
		if pos.Offset >= 0 && end.Offset <= len(src) && end.Offset > pos.Offset {
			text = string(src[pos.Offset:end.Offset])
		}
		if len(text) > 120 {
			text = text[:120]
		}
		hits = append(hits, killHit{file: path, fn: fn, kind: kind, text: text, line: pos.Line})
	}
	var visit func(n ast.Node, fn string)
	visit = func(root ast.Node, fn string) {
		ast.Inspect(root, func(n ast.Node) bool {
			switch x := n.(type) {
			case *ast.FuncDecl:
				if x != root {
					if x.Body != nil {
						visit(x.Body, x.Name.Name)
					}
					return false
				}
			case *ast.BasicLit:
				if x.Kind == token.STRING {
					if s, err := strconv.Unquote(x.Value); err == nil && shellHazard(s, testFile) {
						add(x, fn, "shell")
					}
				}
			case *ast.CallExpr:
				sel, ok := x.Fun.(*ast.SelectorExpr)
				if !ok {
					return true
				}
				if id, ok := sel.X.(*ast.Ident); ok {
					switch p := names[id.Name]; {
					case p == "syscall" || p == "golang.org/x/sys/unix":
						switch sel.Sel.Name {
						case "Kill", "Killpg", "Tgkill", "Tkill", "PidfdSendSignal":
							if sel.Sel.Name == "Kill" && len(x.Args) == 2 {
								if lit, ok := x.Args[1].(*ast.BasicLit); ok && lit.Value == "0" {
									return true // existence probe
								}
							}
							add(x, fn, "raw")
						}
					case p == "os" && sel.Sel.Name == "FindProcess":
						add(x, fn, "find")
					case p == "os/exec" && sel.Sel.Name == "CommandContext" && !testFile:
						add(x, fn, "cmdctx")
					}
				}
				if (sel.Sel.Name == "Kill" || sel.Sel.Name == "Signal") && isProcessField(sel.X) {
					add(x, fn, "handle")
				}
			}
			return true
		})
	}
	for _, d := range f.Decls {
		if fd, ok := d.(*ast.FuncDecl); ok {
			if fd.Body != nil {
				visit(fd.Body, fd.Name.Name)
			}
			continue
		}
		visit(d, "")
	}
	return hits, nil
}

// isProcessField: <x>.Process (an exec.Cmd's os.Process).
func isProcessField(e ast.Expr) bool {
	s, ok := e.(*ast.SelectorExpr)
	return ok && s.Sel.Name == "Process"
}

// scanShellSignals reports the kill lines of a shell script.
func scanShellSignals(path string, src []byte) []killHit {
	var hits []killHit
	for i, line := range strings.Split(string(src), "\n") {
		code := strings.TrimSpace(line)
		if strings.HasPrefix(code, "#") || !shellWord.MatchString(code) {
			continue
		}
		rest := shellProbe.ReplaceAllString(code, " ")
		if !shellWord.MatchString(rest) {
			continue
		}
		hits = append(hits, killHit{file: path, kind: "shell", text: code, line: i + 1})
	}
	return hits
}

func allowedShape(h killHit) bool {
	for _, a := range killAllowed {
		if a.file == h.file && a.kind == h.kind && (a.fn == "" || a.fn == h.fn) {
			return true
		}
	}
	return false
}

func TestModuleSendsNoSignalToAReapedOrForeignID(t *testing.T) {
	root := repoRoot(t)
	var hits []killHit
	goFiles, shFiles := 0, 0
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(root, p)
		rel = filepath.ToSlash(rel)
		if d.IsDir() {
			if killSkipDirs[d.Name()] || rel == "docs" {
				return filepath.SkipDir
			}
			return nil
		}
		switch {
		case strings.HasSuffix(rel, ".go"):
			src, err := os.ReadFile(p)
			if err != nil {
				return err
			}
			h, err := scanGoSignals(rel, src)
			if err != nil {
				return err
			}
			goFiles++
			hits = append(hits, h...)
		case strings.HasPrefix(rel, "scripts/") && strings.HasSuffix(rel, ".sh") && !strings.Contains(strings.TrimPrefix(rel, "scripts/"), "/"):
			src, err := os.ReadFile(p)
			if err != nil {
				return err
			}
			shFiles++
			hits = append(hits, scanShellSignals(rel, src)...)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if goFiles < 1000 || shFiles < 2 {
		t.Fatalf("scanned %d .go files and %d scripts: the walk is broken", goFiles, shFiles)
	}
	used := map[int]bool{}
	sort.Slice(hits, func(i, j int) bool {
		return hits[i].file+strconv.Itoa(hits[i].line) < hits[j].file+strconv.Itoa(hits[j].line)
	})
	for _, h := range hits {
		ok := false
		for i, a := range killAllowed {
			if a.file == h.file && a.kind == h.kind && (a.fn == "" || a.fn == h.fn) {
				used[i], ok = true, true
			}
		}
		if !ok {
			t.Errorf("%s:%d (func %s): %s signal call not in the reviewed shapes: %s", h.file, h.line, h.fn, h.kind, h.text)
		}
	}
	for i, a := range killAllowed {
		if !used[i] {
			t.Errorf("stale allowed shape (nothing matches it any more; remove it): %s %s %s", a.file, a.fn, a.kind)
		}
		if strings.TrimSpace(a.reason) == "" {
			t.Errorf("allowed shape without a reason: %s %s %s", a.file, a.fn, a.kind)
		}
	}
}

// The detector finds every planted hazardous spelling and none of the safe
// ones. Planted sources are parsed, never compiled or run.
func TestModuleSignalDetectorSelfTest(t *testing.T) {
	hazardous := map[string]struct{ file, src, kind string }{
		"syscall.Kill group":     {"x.go", `package x; import "syscall"; func f(p int) { _ = syscall.Kill(-p, syscall.SIGKILL) }`, "raw"},
		"syscall.Kill pid":       {"x_test.go", `package x; import "syscall"; func f(p int) { _ = syscall.Kill(p, 9) }`, "raw"},
		"aliased syscall":        {"x.go", `package x; import sc "syscall"; func f() { _ = sc.Kill(1, 9) }`, "raw"},
		"unix.Kill":              {"x.go", `package x; import "golang.org/x/sys/unix"; func f() { _ = unix.Kill(2, unix.SIGTERM) }`, "raw"},
		"unix.Tgkill":            {"x.go", `package x; import "golang.org/x/sys/unix"; func f() { _ = unix.Tgkill(2, 3, 9) }`, "raw"},
		"syscall.Killpg":         {"x.go", `package x; import "syscall"; func f() { _ = syscall.Killpg(2, 9) }`, "raw"},
		"unix.PidfdSendSignal":   {"x.go", `package x; import "golang.org/x/sys/unix"; func f() { _ = unix.PidfdSendSignal(3, 9, nil, 0) }`, "raw"},
		"os.FindProcess":         {"x_test.go", `package x; import "os"; func f() { p, _ := os.FindProcess(4); _ = p.Kill() }`, "find"},
		"handle Kill":            {"x_test.go", `package x; func f(c *C) { _ = c.Process.Kill() }`, "handle"},
		"handle Signal":          {"x.go", `package x; func f(c *C) { _ = c.cmd.Process.Signal(nil) }`, "handle"},
		"CommandContext":         {"x.go", `package x; import "os/exec"; func f() { _ = exec.CommandContext(nil, "sh") }`, "cmdctx"},
		"aliased CommandContext": {"x.go", `package x; import ox "os/exec"; func f() { _ = ox.CommandContext(nil, "sh") }`, "cmdctx"},
		"product kill by pid":    {"x.go", `package x; var _ = "kill 1234"`, "shell"},
		"product kill Sprintf":   {"x.go", `package x; import "fmt"; var _ = fmt.Sprintf("kill -%s %d", "TERM", 1)`, "shell"},
		"product pkill":          {"x.go", `package x; var _ = "pkill -f bridge"`, "shell"},
		"test kill of $!":        {"x_test.go", `package x; var _ = "sleep 1 & kill $!"`, "shell"},
		"test kill -9 $pid":      {"x_test.go", `package x; var _ = "kill -9 $pid"`, "shell"},
		"test kill of a job":     {"x_test.go", "package x; var _ = `kill %1`", "shell"},
		"test kill quoted var":   {"x_test.go", `package x; var _ = "kill -TERM \"$child\""`, "shell"},
		"test killall":           {"x_test.go", `package x; var _ = "killall node"`, "shell"},
		"test kill $PPID":        {"x_test.go", `package x; var _ = "kill -TERM $PPID"`, "shell"},
	}
	for name, c := range hazardous {
		hits, err := scanGoSignals(c.file, []byte(c.src))
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		found := false
		for _, h := range hits {
			found = found || h.kind == c.kind
		}
		if !found {
			t.Errorf("%s: not detected as %s (hits %+v)", name, c.kind, hits)
		}
	}
	safe := map[string]struct{ file, src string }{
		"signal 0 probe":           {"x_test.go", `package x; import "syscall"; func f(p int) bool { return syscall.Kill(p, 0) == nil }`},
		"procgroup Kill":           {"x.go", `package x; func f(p *P) { p.Kill() }`},
		"sandbox process Kill":     {"x.go", `package x; func f(p Proc) { _ = p.Kill() }`},
		"CommandContext in a test": {"x_test.go", `package x; import "os/exec"; func f() { _ = exec.CommandContext(nil, "sh") }`},
		"exec.Command":             {"x.go", `package x; import "os/exec"; func f() { _ = exec.Command("sh") }`},
		"fake expectation":         {"x_test.go", `package x; var _ = "kill -TERM 42 43"`},
		"self kill":                {"x_test.go", `package x; var _ = "kill -9 $$"`},
		"shell probe":              {"x_test.go", `package x; var _ = "kill -0 \"$pid\" || exit 1"`},
		"word in prose":            {"x.go", `package x; var _ = "the process was killed"`},
		"comment":                  {"x.go", "package x\n// kill -TERM $pid is never run here\nvar _ = 1"},
		"user Kill method":         {"x.go", `package x; import "syscall"; type T struct{}; func (T) Kill() {}; var _ = syscall.Getpid`},
	}
	for name, c := range safe {
		hits, err := scanGoSignals(c.file, []byte(c.src))
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if len(hits) != 0 {
			t.Errorf("%s: false positive %+v", name, hits)
		}
	}
	sh := "#!/bin/sh\n# kill -TERM $pid in a comment\nkill -0 \"$p\" 2>/dev/null || exit 0\nkill -TERM \"$p\"\nsleep 1 & kill $!\n( kill -9 -- -$pgid )\n"
	hits := scanShellSignals("scripts/x.sh", []byte(sh))
	var lines []int
	for _, h := range hits {
		lines = append(lines, h.line)
	}
	if len(lines) != 3 || lines[0] != 4 || lines[1] != 5 || lines[2] != 6 {
		t.Errorf("shell hits on lines %v, want [4 5 6]", lines)
	}
	if allowedShape(killHit{file: "pkg/x.go", kind: "raw"}) {
		t.Error("an unlisted file is allowed")
	}
	if !allowedShape(killHit{file: "pkg/internal/procgroup/proc_unix.go", fn: "killTree", kind: "raw"}) || allowedShape(killHit{file: "pkg/internal/procgroup/proc_unix.go", fn: "other", kind: "raw"}) {
		t.Error("the function of an allowed shape is not enforced")
	}
}
