package main

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
)

// Rel turns the import path of a profile file into a path relative to the
// module root ("pkg/ai/x.go"). A file outside the module keeps its name.
func Rel(module, file string) string {
	return strings.TrimPrefix(file, module+"/")
}

// PkgStat is the statement count of one package directory.
type PkgStat struct {
	Pkg     string
	Stmts   int
	Covered int
}

// Percent is the coverage of the package, floored to four decimals so that
// the stored baseline compares exactly (no float noise at tolerance 0).
func (s PkgStat) Percent() float64 { return Percent(s.Covered, s.Stmts) }

// Percent floors 100*covered/stmts to four decimals; no statements is 100.
func Percent(covered, stmts int) float64 {
	if stmts == 0 {
		return 100
	}
	return float64(covered*1000000/stmts) / 10000
}

// PackageStats sums the profile by package directory, sorted by name.
func PackageStats(module string, p *Profile) []PkgStat {
	m := map[string]*PkgStat{}
	for _, b := range p.Blocks {
		pkg := path.Dir(Rel(module, b.File))
		s := m[pkg]
		if s == nil {
			s = &PkgStat{Pkg: pkg}
			m[pkg] = s
		}
		s.Stmts += b.NumStmt
		if b.Count > 0 {
			s.Covered += b.NumStmt
		}
	}
	out := make([]PkgStat, 0, len(m))
	for _, s := range m {
		out = append(out, *s)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Pkg < out[j].Pkg })
	return out
}

// Total sums all packages.
func Total(ps []PkgStat) (stmts, covered int) {
	for _, s := range ps {
		stmts += s.Stmts
		covered += s.Covered
	}
	return
}

// FuncInfo is a function declaration's position span.
type FuncInfo struct {
	Name           string
	SL, SC, EL, EC int
}

// FuncStat is the statement count of one function.
type FuncStat struct {
	File    string // relative
	Name    string
	Line    int
	Stmts   int
	Covered int
}

// Uncovered is the number of statements the tests did not run.
func (f FuncStat) Uncovered() int { return f.Stmts - f.Covered }

// parsedFile caches what the program reads from a source file.
type parsedFile struct {
	fset  *token.FileSet
	file  *ast.File
	funcs []FuncInfo
	src   []byte
}

// Sources reads and parses Go files under a root, once each.
type Sources struct {
	Root  string
	cache map[string]*parsedFile
}

// NewSources returns a reader rooted at dir.
func NewSources(root string) *Sources { return &Sources{Root: root, cache: map[string]*parsedFile{}} }

// Parse returns the parsed file, or nil when it cannot be read or parsed.
func (s *Sources) Parse(rel string) *parsedFile {
	if pf, ok := s.cache[rel]; ok {
		return pf
	}
	var pf *parsedFile
	src, err := os.ReadFile(filepath.Join(s.Root, filepath.FromSlash(rel)))
	if err == nil {
		fset := token.NewFileSet()
		f, perr := parser.ParseFile(fset, rel, src, parser.ParseComments)
		if perr == nil {
			pf = &parsedFile{fset: fset, file: f, src: src}
			for _, d := range f.Decls {
				fd, ok := d.(*ast.FuncDecl)
				if !ok || fd.Body == nil {
					continue
				}
				a, b := fset.Position(fd.Pos()), fset.Position(fd.End())
				pf.funcs = append(pf.funcs, FuncInfo{funcName(fd), a.Line, a.Column, b.Line, b.Column})
			}
		}
	}
	s.cache[rel] = pf
	return pf
}

func funcName(fd *ast.FuncDecl) string {
	if fd.Recv == nil || len(fd.Recv.List) == 0 {
		return fd.Name.Name
	}
	t := fd.Recv.List[0].Type
	for {
		switch x := t.(type) {
		case *ast.StarExpr:
			t = x.X
			continue
		case *ast.IndexExpr:
			t = x.X
			continue
		case *ast.IndexListExpr:
			t = x.X
			continue
		case *ast.Ident:
			return x.Name + "." + fd.Name.Name
		}
		return "?." + fd.Name.Name
	}
}

func before(l1, c1, l2, c2 int) bool { return l1 < l2 || (l1 == l2 && c1 <= c2) }

// FuncStats attributes the profile's blocks to the functions that contain
// them. A block outside every function (a package-level function literal) is
// counted under "(package level)". Files that cannot be read are counted
// under "(unreadable)".
func FuncStats(module string, p *Profile, src *Sources) []FuncStat {
	type key struct {
		file string
		i    int
	}
	m := map[key]*FuncStat{}
	for _, b := range p.Blocks {
		rel := Rel(module, b.File)
		pf := src.Parse(rel)
		k := key{rel, -1}
		var name string
		line := b.SL
		if pf == nil {
			name = "(unreadable)"
		} else {
			name = "(package level)"
			for i, f := range pf.funcs {
				if before(f.SL, f.SC, b.SL, b.SC) && before(b.SL, b.SC, f.EL, f.EC) {
					k.i, name, line = i, f.Name, f.SL
					break
				}
			}
		}
		s := m[k]
		if s == nil {
			s = &FuncStat{File: rel, Name: name, Line: line}
			m[k] = s
		}
		s.Stmts += b.NumStmt
		if b.Count > 0 {
			s.Covered += b.NumStmt
		}
	}
	out := make([]FuncStat, 0, len(m))
	for _, s := range m {
		out = append(out, *s)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].File != out[j].File {
			return out[i].File < out[j].File
		}
		return out[i].Line < out[j].Line
	})
	return out
}
