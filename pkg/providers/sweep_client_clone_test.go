package providers_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"go/ast"
	"go/importer"
	"go/parser"
	"go/token"
	"go/types"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

// sweepMentionsClone reports whether file selects a member named Clone
// anywhere (a call, a method value or a method expression). Only the
// packages of such files are type-checked by sweepTransportCloneSites.
func sweepMentionsClone(file *ast.File) bool {
	found := false
	ast.Inspect(file, func(n ast.Node) bool {
		if sel, ok := n.(*ast.SelectorExpr); ok && sel.Sel.Name == "Clone" {
			found = true
		}
		return !found
	})
	return found
}

// sweepListedPackage is the part of `go list -json` the clone check reads.
type sweepListedPackage struct {
	ImportPath string
	Dir        string
	Export     string
	GoFiles    []string
	DepOnly    bool
}

// sweepExportImporter runs `go list -export -deps -json` on patterns (from
// the current directory) and returns the listed packages and an importer
// that reads their export data.
func sweepExportImporter(t *testing.T, fset *token.FileSet, patterns []string) ([]sweepListedPackage, types.Importer) {
	t.Helper()
	// go test puts GOROOT/bin first on the test binary's PATH.
	cmd := exec.Command("go", append([]string{"list", "-export", "-deps", "-json"}, patterns...)...)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("go list: %v\n%s", err, stderr.String())
	}
	exports := map[string]string{}
	var pkgs []sweepListedPackage
	dec := json.NewDecoder(bytes.NewReader(out))
	for dec.More() {
		var p sweepListedPackage
		if err := dec.Decode(&p); err != nil {
			t.Fatal(err)
		}
		exports[p.ImportPath] = p.Export
		pkgs = append(pkgs, p)
	}
	imp := importer.ForCompiler(fset, "gc", func(path string) (io.ReadCloser, error) {
		f := exports[path]
		if f == "" {
			return nil, fmt.Errorf("no export data for %s", path)
		}
		return os.Open(f)
	})
	return pkgs, imp
}

// sweepTransportCloneUses returns every selection in files of the method
// (*net/http.Transport).Clone: a call, a method value (f := t.Clone), a
// method expression ((*http.Transport).Clone), through any import alias, a
// type assertion or an embedded *http.Transport. A clone is a transport of
// its own, so the sweep recorder that replaces the shared transports does
// not see what it sends. rel maps a file name to the path reported.
func sweepTransportCloneUses(fset *token.FileSet, files []*ast.File, info *types.Info, rel func(string) string) []sweepSite {
	var found []sweepSite
	for _, f := range files {
		ast.Inspect(f, func(n ast.Node) bool {
			sel, ok := n.(*ast.SelectorExpr)
			if !ok || sel.Sel.Name != "Clone" {
				return true
			}
			fn, ok := info.Uses[sel.Sel].(*types.Func)
			if !ok || fn.FullName() != "(*net/http.Transport).Clone" {
				return true
			}
			pos := fset.Position(sel.Pos())
			found = append(found, sweepSite{rel(pos.Filename), pos.Line, "http.Transport.Clone"})
			return true
		})
	}
	return found
}

// sweepTransportCloneSites type-checks the packages in dirs (relative to the
// current directory, pkg/providers) and returns their transport clones, keyed
// by the same relative paths as sweepClientSitesInFile.
func sweepTransportCloneSites(t *testing.T, dirs []string) []sweepSite {
	t.Helper()
	uniq := map[string]bool{}
	var patterns []string
	for _, d := range dirs {
		p := filepath.ToSlash(d)
		if p != "." && !strings.HasPrefix(p, "../") {
			p = "./" + p
		}
		if !uniq[p] {
			uniq[p] = true
			patterns = append(patterns, p)
		}
	}
	if len(patterns) == 0 {
		return nil
	}
	sort.Strings(patterns)
	cwd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	fset := token.NewFileSet()
	pkgs, imp := sweepExportImporter(t, fset, patterns)
	rel := func(name string) string {
		r, err := filepath.Rel(cwd, name)
		if err != nil {
			return filepath.ToSlash(name)
		}
		return filepath.ToSlash(r)
	}
	var found []sweepSite
	checked := 0
	for _, p := range pkgs {
		if p.DepOnly {
			continue
		}
		var files []*ast.File
		for _, name := range p.GoFiles {
			f, err := parser.ParseFile(fset, filepath.Join(p.Dir, name), nil, 0)
			if err != nil {
				t.Fatal(err)
			}
			files = append(files, f)
		}
		info := &types.Info{Uses: map[*ast.Ident]types.Object{}}
		if _, err := (&types.Config{Importer: imp}).Check(p.ImportPath, fset, files, info); err != nil {
			t.Fatalf("type-check %s: %v", p.ImportPath, err)
		}
		checked++
		found = append(found, sweepTransportCloneUses(fset, files, info, rel)...)
	}
	if checked != len(patterns) {
		t.Fatalf("type-checked %d packages for %d patterns %v", checked, len(patterns), patterns)
	}
	return found
}

// The fixture holds each shape that builds a transport of its own, one per
// function, and shapes that must not be reported. Both halves of the gate
// run on it: the syntactic half (sweepClientSitesInFile) and the typed clone
// check (sweepTransportCloneUses).
const sweepCloneFixture = `package fixture

import (
	"crypto/tls"
	"net/http"
	stdhttp "net/http"
)

type wrapped struct{ *http.Transport }

type ownClone struct{}

func (ownClone) Clone() ownClone { return ownClone{} }

func cloneCall(t *http.Transport) http.RoundTripper {
	return t.Clone() // WANT http.Transport.Clone
}

func cloneMethodValue(t *http.Transport) func() *http.Transport {
	f := t.Clone // WANT http.Transport.Clone
	return f
}

func cloneMethodExpr(t *http.Transport) *http.Transport {
	return (*http.Transport).Clone(t) // WANT http.Transport.Clone
}

func cloneThroughAliasAndAssertion() *stdhttp.Transport {
	return stdhttp.DefaultTransport.(*stdhttp.Transport).Clone() // WANT http.Transport.Clone
}

func cloneEmbedded(w wrapped) *http.Transport {
	return w.Clone() // WANT http.Transport.Clone
}

func newTransport() *http.Transport {
	return new(http.Transport) // WANT http.Transport
}

func literalTransport() *http.Transport {
	return &http.Transport{} // WANT http.Transport
}

func varTransport() {
	var t http.Transport // WANT http.Transport
	_ = &t
}

func notTransports() {
	_ = http.Header{}.Clone()
	_ = (&tls.Config{}).Clone()
	_ = ownClone{}.Clone()
	var p *http.Transport
	_ = p
}
`

func TestSweepClientGateSeesEveryTransportShape(t *testing.T) {
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, "fixture.go", sweepCloneFixture, parser.ParseComments)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]bool{}
	for _, cg := range file.Comments {
		for _, c := range cg.List {
			if k, ok := strings.CutPrefix(c.Text, "// WANT "); ok {
				want[fmt.Sprintf("%d %s", fset.Position(c.Pos()).Line, k)] = true
			}
		}
	}
	if len(want) != 8 {
		t.Fatalf("fixture has %d WANT markers, want 8", len(want))
	}
	got := map[string]bool{}
	for _, s := range sweepClientSitesInFile(fset, "fixture.go", file) {
		got[fmt.Sprintf("%d %s", s.line, s.kind)] = true
	}
	if !sweepMentionsClone(file) {
		t.Fatal("sweepMentionsClone missed the fixture")
	}
	_, imp := sweepExportImporter(t, fset, []string{"net/http", "crypto/tls"})
	info := &types.Info{Uses: map[*ast.Ident]types.Object{}}
	if _, err := (&types.Config{Importer: imp}).Check("example.com/fixture", fset, []*ast.File{file}, info); err != nil {
		t.Fatalf("type-check fixture: %v", err)
	}
	for _, s := range sweepTransportCloneUses(fset, []*ast.File{file}, info, func(n string) string { return n }) {
		if s.path != "fixture.go" {
			t.Errorf("site path = %q, want fixture.go", s.path)
		}
		got[fmt.Sprintf("%d %s", s.line, s.kind)] = true
	}
	for k := range want {
		if !got[k] {
			t.Errorf("gate missed line %s", k)
		}
	}
	for k := range got {
		if !want[k] {
			t.Errorf("gate reported line %s, which builds no transport", k)
		}
	}
	if sweepMentionsClone(parseSweepFixture(t, "package p\nfunc f() {}\n")) {
		t.Error("sweepMentionsClone reports a file without Clone")
	}
}

func parseSweepFixture(t *testing.T, src string) *ast.File {
	t.Helper()
	f, err := parser.ParseFile(token.NewFileSet(), "p.go", src, 0)
	if err != nil {
		t.Fatal(err)
	}
	return f
}
