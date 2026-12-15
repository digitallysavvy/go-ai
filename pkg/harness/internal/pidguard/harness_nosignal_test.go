package pidguard

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

// Guard (kill-audit-2 H-1): no non-test Go file under pkg/harness builds a
// shell kill command line or calls a raw signal function. Signals in the
// harness go through a sandbox process handle (SandboxProcess.Kill, which the
// local sandbox implements with pkg/internal/procgroup) or, for a sandbox
// whose processes are isolated from the host, through this package's guarded
// signal commands. pkg/internal/procgroup is outside pkg/harness.

// harnessSignalAllow lists the files that may hold a signal site, with the
// reason.
var harnessSignalAllow = map[string]string{
	"internal/pidguard/pidguard.go": "builds the identity-guarded signal commands for isolated sandboxes only (and reads them back for tests)",
}

var (
	shellKillText  = regexp.MustCompile(`(^|[^A-Za-z0-9_.-])(kill\s+(-|[0-9$%"'(])|(pkill|killall)\s+\S)`)
	shellKillWord  = regexp.MustCompile(`^\s*(kill|pkill|killall)\s*$`)
	rawSignalFuncs = map[string]map[string]bool{
		"syscall": {"Kill": true, "Killpg": true, "Tgkill": true, "PidfdSendSignal": true},
		"unix":    {"Kill": true, "Killpg": true, "Tgkill": true, "PidfdSendSignal": true},
		"os":      {"FindProcess": true},
	}
)

// signalSites returns a description of each signal site in one Go source.
func signalSites(fset *token.FileSet, file *ast.File) []string {
	var out []string
	ast.Inspect(file, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.BasicLit:
			if n.Kind != token.STRING {
				return true
			}
			text, err := strconv.Unquote(n.Value)
			if err != nil {
				text = n.Value
			}
			if shellKillText.MatchString(text) || shellKillWord.MatchString(text) {
				out = append(out, fset.Position(n.Pos()).String()+": shell kill text "+n.Value)
			}
		case *ast.CallExpr:
			sel, ok := n.Fun.(*ast.SelectorExpr)
			if !ok {
				return true
			}
			if x, ok := sel.X.(*ast.Ident); ok && rawSignalFuncs[x.Name][sel.Sel.Name] {
				out = append(out, fset.Position(n.Pos()).String()+": "+x.Name+"."+sel.Sel.Name)
			}
			if x, ok := sel.X.(*ast.Ident); sel.Sel.Name == "Signal" && (!ok || x.Name != "pidguard") {
				out = append(out, fset.Position(n.Pos()).String()+": .Signal call")
			}
		}
		return true
	})
	return out
}

func TestHarnessNonTestFilesSendNoRawSignal(t *testing.T) {
	root, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}
	if filepath.Base(root) != "harness" {
		t.Fatalf("root = %s, want pkg/harness", root)
	}
	seen := 0
	err = filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if name := d.Name(); name == "testdata" || name == "node_modules" {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		rel, _ := filepath.Rel(root, path)
		rel = filepath.ToSlash(rel)
		fset := token.NewFileSet()
		file, err := parser.ParseFile(fset, path, nil, parser.SkipObjectResolution)
		if err != nil {
			return err
		}
		seen++
		sites := signalSites(fset, file)
		if len(sites) == 0 {
			return nil
		}
		if _, ok := harnessSignalAllow[rel]; ok {
			return nil
		}
		for _, s := range sites {
			t.Errorf("pkg/harness/%s: %s (signal a process through its sandbox handle, or through pidguard for an isolated sandbox)", rel, s)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if seen < 100 {
		t.Fatalf("scanned %d files; the walk did not reach pkg/harness", seen)
	}
	for rel := range harnessSignalAllow {
		fset := token.NewFileSet()
		file, err := parser.ParseFile(fset, filepath.Join(root, rel), nil, parser.SkipObjectResolution)
		if err != nil {
			t.Fatalf("allow-listed %s: %v", rel, err)
		}
		if len(signalSites(fset, file)) == 0 {
			t.Errorf("allow-listed %s has no signal site any more; remove it from the list", rel)
		}
	}
}

// The detector finds each hazardous spelling.
func TestHarnessSignalDetectorSelfTest(t *testing.T) {
	planted := map[string]string{
		"shell kill in Sprintf":   `package x; import "fmt"; var _ = fmt.Sprintf("kill -%s %s", "TERM", "1")`,
		"shell kill by pid":       `package x; var _ = "kill 1234"`,
		"shell kill of variable":  `package x; var _ = "sleep 1; kill $pid"`,
		"shell kill of job":       "package x; var _ = `kill %1`",
		"pkill":                   `package x; var _ = "pkill -f bridge.mjs"`,
		"killall":                 `package x; var _ = "killall node"`,
		"exec kill":               `package x; import "os/exec"; var _ = exec.Command("kill", "-9", "1")`,
		"syscall.Kill":            `package x; import "syscall"; func f() { _ = syscall.Kill(-1, 9) }`,
		"syscall.Killpg":          `package x; import "syscall"; func f() { _ = syscall.Killpg(1, 9) }`,
		"unix.Kill":               `package x; import "golang.org/x/sys/unix"; func f() { _ = unix.Kill(1, 9) }`,
		"os.FindProcess":          `package x; import "os"; func f() { p, _ := os.FindProcess(1); _ = p }`,
		"Process.Signal":          `package x; import "os"; func f(p *os.Process) { _ = p.Signal(os.Kill) }`,
		"kill after a subshell":   `package x; var _ = "true && kill -KILL 99"`,
		"kill in a raw multiline": "package x; var _ = `\nfor p in $x; do\n  kill \"$p\"\ndone`",
	}
	for name, src := range planted {
		fset := token.NewFileSet()
		file, err := parser.ParseFile(fset, name+".go", src, parser.SkipObjectResolution)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if len(signalSites(fset, file)) == 0 {
			t.Errorf("%s: not detected", name)
		}
	}
	for name, src := range map[string]string{
		"prose":           `package x; var _ = "the bridge was killed by its parent"`,
		"skill":           `package x; var _ = "skill -h"`,
		"handle kill":     `package x; type p interface{ Kill() error }; func f(q p) { _ = q.Kill() }`,
		"kill in an id":   `package x; var _ = "kill-switch"`,
		"comment mention": "package x\n// kill -TERM 1 is never built here\nvar _ = 1",
	} {
		fset := token.NewFileSet()
		file, err := parser.ParseFile(fset, name+".go", src, parser.SkipObjectResolution|parser.ParseComments)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if sites := signalSites(fset, file); len(sites) != 0 {
			t.Errorf("%s: false positive %q", name, sites)
		}
	}
}
