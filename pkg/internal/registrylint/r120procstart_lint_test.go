package registrylint

// Round 120 (procgroup) lint: every place the SDK starts a process.
//
// A child process the SDK may have to stop (ctx end, timeout, Close, fault)
// must run in its own process group (job object on Windows) and be stopped
// whole, by the one shared implementation pkg/internal/procgroup. A process
// start in a non-test file under pkg/ or cmd/ (os/exec Command /
// CommandContext, an exec.Cmd literal, os.StartProcess, syscall.ForkExec /
// StartProcess, windows.CreateProcess*) therefore needs a row in
// r120procstart.tsv: file, function, ordinal, verdict, reason.
//
//	group             the file imports pkg/internal/procgroup (Start / Run / Setup)
//	group@<file>      the command is built here and started through procgroup in <file>
//	                  (which must import it)
//	na                no stop path or no child process of its own, with the reason
//
// A row with no such call left is stale. The package pkg/internal/procgroup
// itself starts nothing (it wraps a command the caller built).

import (
	"bufio"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

type r120procHit struct {
	file, fn string
	n        int
	what     string
}

func (h r120procHit) key() string { return h.file + "\t" + h.fn + "\t" + strconv.Itoa(h.n) }

// r120procStarts maps an import path to the selectors that start a process.
var r120procStarts = map[string]map[string]bool{
	"os/exec":                  {"Command": true, "CommandContext": true},
	"os":                       {"StartProcess": true},
	"syscall":                  {"ForkExec": true, "StartProcess": true, "CreateProcess": true},
	"golang.org/x/sys/windows": {"CreateProcess": true, "CreateProcessAsUser": true},
	"golang.org/x/sys/unix":    {"ForkExec": true},
	"golang.org/x/sys/execabs": {"Command": true, "CommandContext": true},
}

// r120procScan finds every process start in the non-test files under
// root/pkg and root/cmd (third_party and testdata excluded). imports reports,
// per file, whether it imports pkg/internal/procgroup.
func r120procScan(t *testing.T, root string) (hits []r120procHit, usesGroup map[string]bool) {
	t.Helper()
	fset := token.NewFileSet()
	usesGroup = map[string]bool{}
	for _, top := range []string{"pkg", "cmd"} {
		_ = filepath.WalkDir(filepath.Join(root, top), func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				return nil
			}
			if d.IsDir() && (d.Name() == "third_party" || d.Name() == "testdata") {
				return filepath.SkipDir
			}
			if d.IsDir() || !strings.HasSuffix(p, ".go") || strings.HasSuffix(p, "_test.go") {
				return nil
			}
			f, perr := parser.ParseFile(fset, p, nil, 0)
			if perr != nil {
				t.Errorf("%s: %v", p, perr)
				return nil
			}
			rel, _ := filepath.Rel(root, p)
			rel = filepath.ToSlash(rel)
			names := map[string]map[string]bool{} // local name -> start selectors
			cmdPkg := ""                          // local name of os/exec
			dotSel := map[string]bool{}           // . imports: bare names that start a process
			dotExec := false
			for _, im := range f.Imports {
				path, _ := strconv.Unquote(im.Path.Value)
				if path == "github.com/digitallysavvy/go-ai/pkg/internal/procgroup" {
					usesGroup[rel] = true
				}
				sel, ok := r120procStarts[path]
				if !ok {
					continue
				}
				local := path[strings.LastIndex(path, "/")+1:]
				if im.Name != nil {
					local = im.Name.Name
				}
				if local == "." {
					for k := range sel {
						dotSel[k] = true
					}
					dotExec = dotExec || path == "os/exec"
					continue
				}
				names[local] = sel
				if path == "os/exec" {
					cmdPkg = local
				}
			}
			if len(names) == 0 && len(dotSel) == 0 {
				return nil
			}
			type unit struct {
				name string
				node ast.Node
			}
			var units []unit
			for _, decl := range f.Decls {
				switch d := decl.(type) {
				case *ast.FuncDecl:
					if d.Body == nil {
						continue
					}
					name := d.Name.Name
					if d.Recv != nil && len(d.Recv.List) == 1 {
						name = r120cleanupRecv(d.Recv.List[0].Type) + "." + name
					}
					units = append(units, unit{name, d.Body})
				case *ast.GenDecl:
					// package-level vars: initialisers and declared types
					for _, sp := range d.Specs {
						if vs, ok := sp.(*ast.ValueSpec); ok && len(vs.Names) > 0 {
							units = append(units, unit{"var " + vs.Names[0].Name, vs})
						}
					}
				}
			}
			for _, u := range units {
				name, n := u.name, 0
				isCmdType := func(e ast.Expr) bool {
					switch x := e.(type) {
					case *ast.SelectorExpr:
						id, ok := x.X.(*ast.Ident)
						return ok && cmdPkg != "" && id.Name == cmdPkg && x.Sel.Name == "Cmd"
					case *ast.Ident:
						return dotExec && x.Name == "Cmd"
					}
					return false
				}
				selIdents := map[*ast.Ident]bool{}
				ast.Inspect(u.node, func(node ast.Node) bool {
					switch x := node.(type) {
					case *ast.SelectorExpr:
						selIdents[x.Sel] = true
						// any reference, not only a call: a method value
						// (f := exec.Command) starts a process when called.
						if id, ok := x.X.(*ast.Ident); ok && names[id.Name][x.Sel.Name] {
							n++
							hits = append(hits, r120procHit{file: rel, fn: name, n: n, what: id.Name + "." + x.Sel.Name})
						}
					case *ast.Ident:
						// . "os/exec": Command(...) without a qualifier
						if dotSel[x.Name] && !selIdents[x] {
							n++
							hits = append(hits, r120procHit{file: rel, fn: name, n: n, what: x.Name + " (dot import)"})
						}
					case *ast.CompositeLit:
						if x.Type != nil && isCmdType(x.Type) {
							n++
							hits = append(hits, r120procHit{file: rel, fn: name, n: n, what: "exec.Cmd literal"})
						}
					case *ast.CallExpr:
						// new(exec.Cmd)
						if id, ok := x.Fun.(*ast.Ident); ok && id.Name == "new" && len(x.Args) == 1 && isCmdType(x.Args[0]) {
							n++
							hits = append(hits, r120procHit{file: rel, fn: name, n: n, what: "new(exec.Cmd)"})
						}
					case *ast.ValueSpec:
						// var c exec.Cmd
						if x.Type != nil && isCmdType(x.Type) {
							n++
							hits = append(hits, r120procHit{file: rel, fn: name, n: n, what: "var exec.Cmd"})
						}
					}
					return true
				})
			}
			return nil
		})
	}
	return hits, usesGroup
}

func TestR120EveryProcessStartIsListed(t *testing.T) {
	root := rlRepo(t).root
	hits, usesGroup := r120procScan(t, root)
	if len(hits) < 8 {
		t.Fatalf("only %d process starts seen: the scan stopped seeing the class", len(hits))
	}
	fh, err := os.Open("r120procstart.tsv")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = fh.Close() }()
	type row struct{ verdict, reason string }
	rows := map[string]row{}
	sc := bufio.NewScanner(fh)
	sc.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	for sc.Scan() {
		line := sc.Text()
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		c := strings.SplitN(line, "\t", 5)
		if len(c) != 5 || len(strings.TrimSpace(c[4])) < 20 {
			t.Fatalf("bad row (need file, function, ordinal, verdict, reason of 20+ characters): %q", line)
		}
		v := c[3]
		switch {
		case v == "group", v == "na":
		case strings.HasPrefix(v, "group@"):
			if !usesGroup[strings.TrimPrefix(v, "group@")] {
				t.Errorf("row %q: %s does not import pkg/internal/procgroup", line, strings.TrimPrefix(v, "group@"))
			}
		default:
			t.Fatalf("bad verdict %q (group, group@<file>, na): %q", v, line)
		}
		if v == "group" && !usesGroup[c[0]] {
			t.Errorf("row %q says group, but %s does not import pkg/internal/procgroup", line, c[0])
		}
		rows[strings.Join(c[:3], "\t")] = row{v, c[4]}
	}
	seen := map[string]bool{}
	for _, h := range hits {
		seen[h.key()] = true
		if _, ok := rows[h.key()]; !ok {
			t.Errorf("%s in %s (%s, #%d) starts a process: it must run in its own process group and be stopped whole by pkg/internal/procgroup (procgroup.Start / Run); add a row to r120procstart.tsv (group, group@<file>, or na with the reason there is no stop path)", h.what, h.file, h.fn, h.n)
		}
	}
	for k := range rows {
		if !seen[k] {
			t.Errorf("stale row (no such process start): %q", k)
		}
	}
}

// The scan sees every start form: a planted tree with one of each.
func TestR120ProcessStartScanSeesEveryForm(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "pkg", "x")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	src := `package x

import (
	"os"
	osexec "os/exec"
	"syscall"
)

func A() { _ = osexec.Command("a") }
func B() { _ = osexec.CommandContext(nil, "b") }
func C() { _ = &osexec.Cmd{Path: "c"} }
func D() { _, _ = os.StartProcess("d", nil, nil) }
func E() { _, _ = syscall.ForkExec("e", nil, nil) }
`
	if err := os.WriteFile(filepath.Join(dir, "x.go"), []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	hits, _ := r120procScan(t, root)
	got := map[string]bool{}
	for _, h := range hits {
		got[h.fn] = true
	}
	for _, fn := range []string{"A", "B", "C", "D", "E"} {
		if !got[fn] {
			t.Errorf("the scan missed the start in %s: %+v", fn, hits)
		}
	}
}
