package analyzers

import (
	"go/ast"
	"go/token"
	"go/types"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

// Symbol keys (contract F4). A declaration's key is
//
//	<import path>.<Func>         a function
//	<import path>.<Type>.<Meth>  a method (receiver base name: no pointer, no
//	                             type arguments)
//	<import path>.var:<name>     a package-level var / const initializer
//	<import path>.init(<file>)#n the n-th init function of a file
//
// and a site inside a declaration is <decl key>:<kind>#<n>, n the 1-based
// ordinal of that kind of site in source order inside the declaration
// (function literals nested in it included). No line is ever part of a key.

// DeclKey returns the key of a top-level declaration of u.
func DeclKey(u *Package, file *ast.File, d ast.Decl) string {
	switch d := d.(type) {
	case *ast.FuncDecl:
		if d.Recv != nil && len(d.Recv.List) == 1 {
			return u.Path + "." + recvBase(d.Recv.List[0].Type) + "." + d.Name.Name
		}
		if d.Name.Name == "init" {
			n := 0
			for _, x := range file.Decls {
				if fd, ok := x.(*ast.FuncDecl); ok && fd.Recv == nil && fd.Name.Name == "init" {
					n++
					if fd == d {
						break
					}
				}
			}
			return u.Path + ".init(" + filepath.Base(u.Prog.Fset.File(file.Pos()).Name()) + ")#" + strconv.Itoa(n)
		}
		return u.Path + "." + d.Name.Name
	case *ast.GenDecl:
		for _, s := range d.Specs {
			switch s := s.(type) {
			case *ast.ValueSpec:
				for _, n := range s.Names {
					if n.Name != "_" {
						return u.Path + ".var:" + n.Name
					}
				}
			case *ast.TypeSpec:
				return u.Path + ".type:" + s.Name.Name
			}
		}
		return u.Path + ".var:_(" + filepath.Base(u.Prog.Fset.File(file.Pos()).Name()) + ")"
	}
	return u.Path + ".?"
}

func recvBase(e ast.Expr) string {
	for {
		switch x := e.(type) {
		case *ast.StarExpr:
			e = x.X
		case *ast.ParenExpr:
			e = x.X
		case *ast.IndexExpr:
			e = x.X
		case *ast.IndexListExpr:
			e = x.X
		case *ast.Ident:
			return x.Name
		default:
			return "?"
		}
	}
}

// FuncKey returns the key of a function or method object (the generic
// origin), the same string DeclKey gives its declaration. An interface method
// has its interface's name as the receiver.
func FuncKey(fn *types.Func) string {
	fn = fn.Origin()
	pkg := ""
	if fn.Pkg() != nil {
		pkg = fn.Pkg().Path()
	}
	sig, _ := fn.Type().(*types.Signature)
	if sig != nil && sig.Recv() != nil {
		return pkg + "." + typeBaseName(sig.Recv().Type()) + "." + fn.Name()
	}
	return pkg + "." + fn.Name()
}

func typeBaseName(t types.Type) string {
	for {
		switch x := t.(type) {
		case *types.Pointer:
			t = x.Elem()
		case *types.Named:
			return x.Origin().Obj().Name()
		case *types.Alias:
			t = types.Unalias(x)
		case *types.TypeParam:
			return x.Obj().Name()
		default:
			return types.TypeString(t, func(*types.Package) string { return "" })
		}
	}
}

// declIndex finds the top-level declaration that holds a position.
type declIndex struct {
	files map[*token.File]*fileDecls
}

type fileDecls struct {
	u     *Package
	file  *ast.File
	decls []ast.Decl
	keys  []string
}

func newDeclIndex(prog *Program) *declIndex {
	di := &declIndex{files: map[*token.File]*fileDecls{}}
	for _, u := range prog.Units {
		for _, f := range u.Files {
			tf := prog.Fset.File(f.Pos())
			fd := &fileDecls{u: u, file: f, decls: f.Decls}
			for _, d := range f.Decls {
				fd.keys = append(fd.keys, DeclKey(u, f, d))
			}
			di.files[tf] = fd
		}
	}
	return di
}

// at returns the key and declaration holding pos ("" if none).
func (di *declIndex) at(fset *token.FileSet, pos token.Pos) (string, ast.Decl, *fileDecls) {
	tf := fset.File(pos)
	fd := di.files[tf]
	if fd == nil {
		return "", nil, nil
	}
	i := sort.Search(len(fd.decls), func(i int) bool { return fd.decls[i].End() > pos })
	if i < len(fd.decls) && fd.decls[i].Pos() <= pos {
		return fd.keys[i], fd.decls[i], fd
	}
	return "", nil, fd
}

// SiteKeys numbers the sites of one kind inside each declaration: call Key in
// source order (ast.Inspect order) for every site of that kind in a file.
type SiteKeys struct {
	kind  string
	count map[ast.Decl]int
}

// NewSiteKeys starts numbering for a kind.
func NewSiteKeys(kind string) *SiteKeys { return &SiteKeys{kind: kind, count: map[ast.Decl]int{}} }

// Next returns the key of the next site of the kind inside the declaration d
// (key declKey). Counting is per declaration node, so the same function in a
// unix file and a windows file numbers its sites alike: one key, two
// positions.
func (s *SiteKeys) Next(declKey string, d ast.Decl) string {
	s.count[d]++
	return declKey + ":" + s.kind + "#" + strconv.Itoa(s.count[d])
}

// ShortKey drops the module prefix of a key for messages.
func (prog *Program) ShortKey(k string) string {
	return strings.TrimPrefix(k, prog.Module+"/")
}
