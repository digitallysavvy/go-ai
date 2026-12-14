package registrylint

// Round 116, class "dropped": a caller-supplied value fails to convert and the
// SDK swallows the failure and sends a request (or returns a result) without
// it, or with a truncated form of it.
//
// This lint is a Go AST detector over every non-test file under pkg/. It lists
// every call that converts or validates data and whose error result is
// discarded or not propagated, plus every comma-ok type assertion whose
// failure is silent. Every hit must have a row in r116dropped_allow.tsv with
// the reason it is safe (SDK-built or response-side data, a documented
// coercion that matches TypeScript, and so on). A hit without a row fails the
// test, so a new instance of the class fails CI.
//
// Hit forms (kind column):
//
//	blank     x, _ := conv(...)  or  _ = conv(...)  or  _, _ = conv(...)
//	bare      conv(...)  as a statement, result dropped
//	swallow   v, err := conv(...); if err != nil { continue | break | return nil | log only }
//	nilonly   v, err := conv(...); if err == nil { use v }  with no else
//	overwrite err from conv(...) is overwritten or never read before the block ends
//	assertx   v, _ := x.(T)
//	asserty   v, ok := x.(T) whose !ok / ok branch is silent (continue, break,
//	          return of zero values, or no else at all)
//
// Callee classes: std (an import-path table of converting functions), mod (a
// function or method of this module whose last result is error, found by
// declaration; methods are matched by name) and the writer methods of
// multipart writers tracked through local data flow.
//
// Set R116_DUMP=/path to write the complete hit list.

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/printer"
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

type r116Hit struct {
	File   string // slash path relative to the module root
	Line   int
	Func   string
	Kind   string
	Callee string
	Class  string // std | mod | modm | mp | assert
	Key    string // File|Func|Kind|Callee|ordinal
	Text   string
}

// std converting functions: import path -> function names; "*" = any name with
// the given prefix (written as "Parse*").
var r116Std = map[string][]string{
	"encoding/json":   {"Marshal", "MarshalIndent", "Unmarshal", "Indent", "Compact", "NewEncoder.Encode", "NewDecoder.Decode"},
	"strconv":         {"Parse*", "Atoi", "Unquote", "UnquoteChar", "QuotedPrefix"},
	"net/url":         {"Parse", "ParseRequestURI", "ParseQuery", "QueryUnescape", "PathUnescape", "JoinPath"},
	"encoding/base64": {"*Encoding.DecodeString", "*Encoding.Decode"},
	"encoding/hex":    {"DecodeString", "Decode"},
	"time":            {"Parse", "ParseDuration", "ParseInLocation"},
	"io":              {"ReadAll", "Copy", "CopyN", "ReadFull", "CopyBuffer", "WriteString"},
	"io/ioutil":       {"ReadAll"},
	"mime":            {"ParseMediaType", "ExtensionsByType"},
	"net/http":        {"NewRequest", "NewRequestWithContext"},
	"regexp":          {"Compile", "MatchString"},
	"net":             {"SplitHostPort", "ParseCIDR"},
	"encoding/xml":    {"Marshal", "Unmarshal", "MarshalIndent"},
	"net/mail":        {"ParseAddress"},
	"os":              {"ReadFile"},
}

var r116ConvName = regexp.MustCompile(`(?i)(marshal|unmarshal|parse|encode|decode|convert|validate|tojson|fromjson|normalize|sanitize|clone|schema|serialize|stringify|json|build|resolve|transform|coerce|compile|canonical|copy)`)

var r116MPMethods = map[string]bool{
	"CreateFormField": true, "CreateFormFile": true, "CreatePart": true,
	"WriteField": true, "SetBoundary": true, "Close": true, "Write": true,
	"WriteString": true, "Flush": true,
}

type r116Index struct {
	funcs   map[string]bool // dir|Name -> returns error last
	methods map[string]bool // method name -> some method returns error last
	modPath string
}

func r116ReturnsErr(ft *ast.FuncType) bool {
	if ft.Results == nil || len(ft.Results.List) == 0 {
		return false
	}
	last := ft.Results.List[len(ft.Results.List)-1]
	id, ok := last.Type.(*ast.Ident)
	return ok && id.Name == "error"
}

func r116Scan(t *testing.T) ([]r116Hit, string) {
	t.Helper()
	wd, _ := os.Getwd()
	root := wd
	for {
		if _, err := os.Stat(filepath.Join(root, "go.mod")); err == nil {
			break
		}
		p := filepath.Dir(root)
		if p == root {
			t.Fatalf("no go.mod above %s", wd)
		}
		root = p
	}
	modPath, err := rlModulePath(root)
	if err != nil {
		t.Fatal(err)
	}
	fset := token.NewFileSet()
	type pf struct {
		rel string
		dir string
		f   *ast.File
	}
	var files []pf
	idx := &r116Index{funcs: map[string]bool{}, methods: map[string]bool{}, modPath: modPath}
	err = filepath.WalkDir(filepath.Join(root, "pkg"), func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		f, perr := parser.ParseFile(fset, path, nil, parser.SkipObjectResolution)
		if perr != nil {
			return perr
		}
		rel, _ := filepath.Rel(root, path)
		rel = filepath.ToSlash(rel)
		dir := filepath.ToSlash(filepath.Dir(rel))
		files = append(files, pf{rel, dir, f})
		for _, d := range f.Decls {
			fd, ok := d.(*ast.FuncDecl)
			if !ok {
				continue
			}
			if fd.Recv == nil {
				idx.funcs[dir+"|"+fd.Name.Name] = r116ReturnsErr(fd.Type)
			} else if r116ReturnsErr(fd.Type) {
				idx.methods[fd.Name.Name] = true
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	sort.Slice(files, func(i, j int) bool { return files[i].rel < files[j].rel })
	var hits []r116Hit
	for _, f := range files {
		hits = append(hits, r116File(fset, idx, f.rel, f.dir, f.f)...)
	}
	// ordinals
	seen := map[string]int{}
	for i := range hits {
		base := fmt.Sprintf("%s|%s|%s|%s", hits[i].File, hits[i].Func, hits[i].Kind, hits[i].Callee)
		seen[base]++
		hits[i].Key = base + "|" + strconv.Itoa(seen[base])
	}
	return hits, root
}

type r116Ctx struct {
	fset    *token.FileSet
	idx     *r116Index
	rel     string
	dir     string
	imports map[string]string // local name -> import path
	fn      string
	mp      map[string]bool // identifiers known to be multipart writers / parts
	enc     map[string]bool // identifiers known to be json encoders / decoders
	hits    []r116Hit
	curText string
}

func r116File(fset *token.FileSet, idx *r116Index, rel, dir string, f *ast.File) []r116Hit {
	c := &r116Ctx{fset: fset, idx: idx, rel: rel, dir: dir, imports: map[string]string{}}
	for _, im := range f.Imports {
		p, _ := strconv.Unquote(im.Path.Value)
		name := filepath.Base(p)
		if strings.HasPrefix(name, "v") && len(name) <= 3 && strings.Contains(p, "/") { // .../v5
			name = filepath.Base(filepath.Dir(p))
		}
		if im.Name != nil {
			name = im.Name.Name
		}
		c.imports[name] = p
	}
	for _, d := range f.Decls {
		fd, ok := d.(*ast.FuncDecl)
		if !ok || fd.Body == nil {
			continue
		}
		c.fn = fd.Name.Name
		if fd.Recv != nil && len(fd.Recv.List) > 0 {
			c.fn = r116TypeName(fd.Recv.List[0].Type) + "." + fd.Name.Name
		}
		c.mp = map[string]bool{}
		c.enc = map[string]bool{}
		c.params(fd.Type)
		c.block(fd.Body)
	}
	// package-level var initialisers: x, _ := ... is not possible, skip
	return c.hits
}

func (c *r116Ctx) params(ft *ast.FuncType) {
	if ft.Params == nil {
		return
	}
	for _, p := range ft.Params.List {
		if r116IsMPType(p.Type) {
			for _, n := range p.Names {
				c.mp[n.Name] = true
			}
		}
	}
}

func r116IsMPType(e ast.Expr) bool {
	if s, ok := e.(*ast.StarExpr); ok {
		e = s.X
	}
	if se, ok := e.(*ast.SelectorExpr); ok {
		if id, ok := se.X.(*ast.Ident); ok && id.Name == "multipart" {
			return true
		}
	}
	return false
}

func r116TypeName(e ast.Expr) string {
	switch x := e.(type) {
	case *ast.StarExpr:
		return r116TypeName(x.X)
	case *ast.Ident:
		return x.Name
	case *ast.IndexExpr:
		return r116TypeName(x.X)
	case *ast.IndexListExpr:
		return r116TypeName(x.X)
	}
	return "?"
}

// calleeClass classifies a call expression: returns class and display name, or "".
func (c *r116Ctx) calleeClass(call *ast.CallExpr) (class, name string) {
	switch fn := call.Fun.(type) {
	case *ast.SelectorExpr:
		sel := fn.Sel.Name
		// package-qualified
		if id, ok := fn.X.(*ast.Ident); ok {
			if path, ok := c.imports[id.Name]; ok {
				// The checked door of encoding/json (round 121): the same
				// call as the std function it wraps, under the same row.
				if path == c.idx.modPath+"/pkg/providerutils/jsonstr" {
					switch sel {
					case "StdMarshal", "StdMarshalIndent", "StdUnmarshal":
						return "std", "encoding/json." + strings.TrimPrefix(sel, "Std")
					case "StdEncode", "StdDecode":
						return "std", "json." + strings.TrimPrefix(sel, "Std")
					}
				}
				if names, ok := r116Std[path]; ok {
					for _, n := range names {
						if r116StdMatch(n, sel) {
							return "std", path + "." + sel
						}
					}
					return "", ""
				}
				if strings.HasPrefix(path, c.idx.modPath+"/") {
					d := strings.TrimPrefix(path, c.idx.modPath+"/")
					if c.idx.funcs[d+"|"+sel] {
						return "mod", path[len(c.idx.modPath)+1:] + "." + sel
					}
				}
				return "", ""
			}
			if c.mp[id.Name] && r116MPMethods[sel] {
				return "mp", id.Name + "." + sel
			}
			if c.enc[id.Name] && (sel == "Encode" || sel == "Decode") {
				return "std", "json." + sel
			}
		}
		// encoding.X.DecodeString / chained json.NewEncoder(w).Encode
		if inner, ok := fn.X.(*ast.CallExpr); ok {
			if isel, ok := inner.Fun.(*ast.SelectorExpr); ok {
				if id, ok := isel.X.(*ast.Ident); ok && c.imports[id.Name] == "encoding/json" && (isel.Sel.Name == "NewEncoder" || isel.Sel.Name == "NewDecoder") && (sel == "Encode" || sel == "Decode") {
					return "std", "json." + sel
				}
			}
		}
		if sel2, ok := fn.X.(*ast.SelectorExpr); ok {
			if id, ok := sel2.X.(*ast.Ident); ok && (c.imports[id.Name] == "encoding/base64" || c.imports[id.Name] == "encoding/hex") && (sel == "DecodeString" || sel == "Decode") {
				return "std", c.imports[id.Name] + "." + sel2.Sel.Name + "." + sel
			}
		}
		if c.idx.methods[sel] {
			return "modm", "." + sel
		}
	case *ast.Ident:
		if c.idx.funcs[c.dir+"|"+fn.Name] {
			return "mod", c.dir + "." + fn.Name
		}
	case *ast.IndexExpr:
		if id, ok := fn.X.(*ast.Ident); ok && c.idx.funcs[c.dir+"|"+id.Name] {
			return "mod", c.dir + "." + id.Name
		}
	}
	return "", ""
}

// relevant: module callees count only when their name says they convert or
// validate data; std and multipart callees are always relevant.
func (c *r116Ctx) relevant(class, name string) bool {
	if class == "std" || class == "mp" {
		return true
	}
	base := name[strings.LastIndex(name, ".")+1:]
	return r116ConvName.MatchString(base)
}

func r116StdMatch(pat, sel string) bool {
	if strings.Contains(pat, ".") { // chained or encoding forms handled elsewhere
		return false
	}
	if strings.HasSuffix(pat, "*") {
		return strings.HasPrefix(sel, strings.TrimSuffix(pat, "*"))
	}
	return pat == sel
}

func (c *r116Ctx) add(pos token.Pos, kind, class, callee string) {
	p := c.fset.Position(pos)
	c.hits = append(c.hits, r116Hit{File: c.rel, Line: p.Line, Func: c.fn, Kind: kind, Class: class, Callee: callee, Text: c.curText})
}

func (c *r116Ctx) block(b *ast.BlockStmt) {
	ast.Inspect(b, func(n ast.Node) bool {
		switch x := n.(type) {
		case *ast.BlockStmt:
			c.list(x.List)
		case *ast.CaseClause:
			c.list(x.Body)
		case *ast.CommClause:
			c.list(x.Body)
		case *ast.IfStmt:
			if as, ok := x.Init.(*ast.AssignStmt); ok {
				c.assign(as, []ast.Stmt{x}, -1, true)
			}
		case *ast.FuncLit:
			// function literals share the enclosing identifiers; fine
		}
		return true
	})
}

func (c *r116Ctx) list(stmts []ast.Stmt) {
	for i, s := range stmts {
		switch x := s.(type) {
		case *ast.AssignStmt:
			c.assign(x, stmts, i, false)
		case *ast.ExprStmt:
			if call, ok := x.X.(*ast.CallExpr); ok {
				if cl, nm := c.calleeClass(call); cl != "" && c.relevant(cl, nm) {
					c.add(x.Pos(), "bare", cl, nm)
				}
			}
		}
	}
}

func isBlank(e ast.Expr) bool {
	id, ok := e.(*ast.Ident)
	return ok && id.Name == "_"
}

func (c *r116Ctx) assign(as *ast.AssignStmt, stmts []ast.Stmt, i int, inIfInit bool) {
	if len(as.Rhs) != 1 {
		return
	}
	c.curText = ""
	if ta, ok := as.Rhs[0].(*ast.TypeAssertExpr); ok && ta.Type != nil {
		var sb strings.Builder
		_ = printer.Fprint(&sb, c.fset, ta.X)
		c.curText = sb.String()
	} else if call, ok := as.Rhs[0].(*ast.CallExpr); ok && len(call.Args) > 0 {
		var sb strings.Builder
		_ = printer.Fprint(&sb, c.fset, call.Args[0])
		c.curText = sb.String()
	}
	c.curText = strings.Join(strings.Fields(c.curText), " ")
	if len(c.curText) > 80 {
		c.curText = c.curText[:80]
	}
	// type assertions
	if ta, ok := as.Rhs[0].(*ast.TypeAssertExpr); ok && ta.Type != nil && len(as.Lhs) == 2 {
		if isBlank(as.Lhs[1]) {
			if !isBlank(as.Lhs[0]) {
				c.add(as.Pos(), "assertx", "assert", r116Show(c.fset, ta.Type))
			}
			return
		}
		if okID, ok := as.Lhs[1].(*ast.Ident); ok {
			if c.assertSilent(okID.Name, stmts, i, inIfInit, as) {
				c.add(as.Pos(), "asserty", "assert", r116Show(c.fset, ta.Type))
			}
		}
		return
	}
	call, ok := as.Rhs[0].(*ast.CallExpr)
	if !ok {
		return
	}
	// data-flow tracking for multipart writers and json coders
	if sel, ok := call.Fun.(*ast.SelectorExpr); ok && len(as.Lhs) >= 1 {
		if id, ok := as.Lhs[0].(*ast.Ident); ok && id.Name != "_" {
			if x, ok := sel.X.(*ast.Ident); ok {
				if c.imports[x.Name] == "mime/multipart" && sel.Sel.Name == "NewWriter" {
					c.mp[id.Name] = true
				}
				if c.imports[x.Name] == "encoding/json" && (sel.Sel.Name == "NewEncoder" || sel.Sel.Name == "NewDecoder") {
					c.enc[id.Name] = true
				}
				if c.mp[x.Name] && (sel.Sel.Name == "CreateFormField" || sel.Sel.Name == "CreateFormFile" || sel.Sel.Name == "CreatePart") {
					c.mp[id.Name] = true
				}
			}
		}
	}
	class, name := c.calleeClass(call)
	if class == "" || !c.relevant(class, name) {
		return
	}
	last := as.Lhs[len(as.Lhs)-1]
	if isBlank(last) {
		// x := conv() with a single value that is not the error is not a hit
		c.add(as.Pos(), "blank", class, name)
		return
	}
	errID, ok := last.(*ast.Ident)
	if !ok {
		return // assigned to a field or index: stored, not dropped
	}
	c.sequence(as, errID.Name, stmts, i, inIfInit, class, name)
}

func (c *r116Ctx) sequence(as *ast.AssignStmt, e string, stmts []ast.Stmt, i int, inIfInit bool, class, name string) {
	if inIfInit {
		ifs := stmts[0].(*ast.IfStmt)
		c.judgeIf(as, ifs, e, class, name)
		return
	}
	for j := i + 1; j < len(stmts); j++ {
		sj := stmts[j]
		if !r116Refs(sj, e) {
			continue
		}
		if ifs, ok := sj.(*ast.IfStmt); ok && ifs.Init == nil {
			if c.judgeIf(as, ifs, e, class, name) {
				return
			}
			return
		}
		if as2, ok := sj.(*ast.AssignStmt); ok && r116AssignsOnly(as2, e) {
			c.add(as.Pos(), "overwrite", class, name)
		}
		return
	}
	c.add(as.Pos(), "overwrite", class, name)
}

// judgeIf inspects "if err != nil {...}" / "if err == nil {...}". Returns true
// when the condition was about e.
func (c *r116Ctx) judgeIf(as *ast.AssignStmt, ifs *ast.IfStmt, e string, class, name string) bool {
	neq, eq := r116CmpNil(ifs.Cond, e)
	switch {
	case neq:
		if r116SilentBody(ifs.Body, e) {
			c.add(as.Pos(), "swallow", class, name)
		}
		return true
	case eq:
		if ifs.Else == nil {
			c.add(as.Pos(), "nilonly", class, name)
		} else if blk, ok := ifs.Else.(*ast.BlockStmt); ok && r116SilentBody(blk, e) {
			c.add(as.Pos(), "swallow", class, name)
		}
		return true
	}
	return r116Refs(ifs.Cond, e)
}

func r116CmpNil(cond ast.Expr, e string) (neq, eq bool) {
	ast.Inspect(cond, func(n ast.Node) bool {
		be, ok := n.(*ast.BinaryExpr)
		if !ok {
			return true
		}
		l, lok := be.X.(*ast.Ident)
		r, rok := be.Y.(*ast.Ident)
		if lok && rok && l.Name == e && r.Name == "nil" {
			if be.Op == token.NEQ {
				neq = true
			}
			if be.Op == token.EQL {
				eq = true
			}
		}
		return true
	})
	return
}

func r116Refs(n ast.Node, e string) bool {
	found := false
	ast.Inspect(n, func(x ast.Node) bool {
		if id, ok := x.(*ast.Ident); ok && id.Name == e {
			found = true
		}
		return !found
	})
	return found
}

func r116AssignsOnly(as *ast.AssignStmt, e string) bool {
	lhs := false
	for _, l := range as.Lhs {
		if id, ok := l.(*ast.Ident); ok && id.Name == e {
			lhs = true
		}
	}
	if !lhs {
		return false
	}
	for _, r := range as.Rhs {
		if r116Refs(r, e) {
			return false
		}
	}
	return true
}

func r116IsLogCall(call *ast.CallExpr) bool {
	sel, ok := call.Fun.(*ast.SelectorExpr)
	if !ok {
		return false
	}
	if id, ok := sel.X.(*ast.Ident); ok {
		switch id.Name {
		case "log", "slog", "logger", "l", "fmt":
			return id.Name != "fmt" || strings.HasPrefix(sel.Sel.Name, "Print") || strings.HasPrefix(sel.Sel.Name, "Fprint")
		}
	}
	return false
}

// r116SilentBody: the failure branch neither propagates nor records e. It is
// silent when e is referenced only inside log calls (or not at all) and the
// body has no panic and no return carrying a non-zero value.
func r116SilentBody(b *ast.BlockStmt, e string) bool {
	silent := true
	visit := func(n ast.Node) {
		ast.Inspect(n, func(x ast.Node) bool {
			if !silent {
				return false
			}
			switch v := x.(type) {
			case *ast.CallExpr:
				if r116IsLogCall(v) {
					return false // references to e inside log calls do not count
				}
				if id, ok := v.Fun.(*ast.Ident); ok && id.Name == "panic" {
					silent = false
				}
			case *ast.ReturnStmt:
				for _, r := range v.Results {
					if !r116IsZeroExpr(r) {
						silent = false
					}
				}
			case *ast.Ident:
				if v.Name == e {
					silent = false
				}
			case *ast.AssignStmt, *ast.SendStmt, *ast.IncDecStmt:
				// any state change in the branch (warnings = append(...), flag = true)
				// is treated as recording the failure: not silent
				if as, ok := v.(*ast.AssignStmt); ok {
					for _, l := range as.Lhs {
						if !isBlank(l) {
							silent = false
						}
					}
				} else {
					silent = false
				}
			}
			return silent
		})
	}
	visit(b)
	return silent
}

func r116IsZeroExpr(e ast.Expr) bool {
	switch x := e.(type) {
	case *ast.Ident:
		return x.Name == "nil" || x.Name == "false"
	case *ast.BasicLit:
		return x.Value == `""` || x.Value == "0" || x.Value == "``" || x.Value == "0.0"
	case *ast.CompositeLit:
		return len(x.Elts) == 0
	case *ast.UnaryExpr:
		return x.Op == token.AND && r116IsZeroExpr(x.X)
	case *ast.CallExpr:
		// zero conversions like int(0), string("")
		if len(x.Args) == 1 {
			if id, ok := x.Fun.(*ast.Ident); ok {
				switch id.Name {
				case "string", "int", "int64", "float64", "bool":
					return r116IsZeroExpr(x.Args[0])
				}
			}
		}
	}
	return false
}

// assertSilent: "v, ok := x.(T)" where the ok == false path is silent.
func (c *r116Ctx) assertSilent(ok string, stmts []ast.Stmt, i int, inIfInit bool, as *ast.AssignStmt) bool {
	var ifs *ast.IfStmt
	if inIfInit {
		ifs = stmts[0].(*ast.IfStmt)
	} else {
		for j := i + 1; j < len(stmts); j++ {
			if !r116Refs(stmts[j], ok) {
				continue
			}
			if x, isIf := stmts[j].(*ast.IfStmt); isIf && x.Init == nil {
				ifs = x
			}
			break
		}
	}
	if ifs == nil {
		// ok never consulted (or consulted in a non-if form)
		return !r116UsedAnywhere(stmts, i, ok)
	}
	// negated condition: !ok [|| ...]
	if r116HasNot(ifs.Cond, ok) {
		return r116SilentBody(ifs.Body, "\x00")
	}
	// positive condition: if ok [&& ...] { ... } with no else: the failure falls through
	if r116Refs(ifs.Cond, ok) && ifs.Else == nil {
		return true
	}
	if r116Refs(ifs.Cond, ok) && ifs.Else != nil {
		if blk, isB := ifs.Else.(*ast.BlockStmt); isB {
			return r116SilentBody(blk, "\x00")
		}
	}
	return false
}

func r116UsedAnywhere(stmts []ast.Stmt, i int, name string) bool {
	for j := i + 1; j < len(stmts); j++ {
		if r116Refs(stmts[j], name) {
			return true
		}
	}
	return false
}

func r116HasNot(cond ast.Expr, ok string) bool {
	has := false
	ast.Inspect(cond, func(n ast.Node) bool {
		if u, isU := n.(*ast.UnaryExpr); isU && u.Op == token.NOT {
			if id, isID := u.X.(*ast.Ident); isID && id.Name == ok {
				has = true
			}
		}
		return !has
	})
	return has
}

func r116Show(fset *token.FileSet, e ast.Expr) string {
	var sb strings.Builder
	ast.Inspect(e, func(n ast.Node) bool {
		switch x := n.(type) {
		case *ast.Ident:
			sb.WriteString(x.Name)
		case *ast.StarExpr:
			sb.WriteString("*")
		case *ast.MapType:
			sb.WriteString("map")
		case *ast.ArrayType:
			sb.WriteString("[]")
		case *ast.InterfaceType:
			sb.WriteString("interface{}")
		}
		return true
	})
	return sb.String()
}

// r116TierA is the production code whose conversions can touch a caller value
// on its way out (providers, shared provider code, the pkg/ai entry points and
// the packages that build requests or tool calls). Harness, TUI, codemode and
// test fixtures never send a caller value to a model provider.
var r116TierA = regexp.MustCompile(`^pkg/(providers|providerutils|ai|agent|mcp|middleware|provider|schema|workflow|langchain|llamaindex|registry|core|jsonparser|modelcatalog)/`)

var r116TierAExcluded = regexp.MustCompile(`/internal/(tsfixture|third_party)/`)

// r116OptionText: a type assertion counts when the asserted expression reads
// provider options, settings or metadata (a wrong-typed value is then silently
// ignored); assertions over response bodies, chunks and parsed JSON do not.
var r116OptionText = regexp.MustCompile(`(?i)(provideroptions|opts\b|options|^po\b|settings|extra|metadata|params)`)

func r116InScope(h r116Hit) bool {
	if !r116TierA.MatchString(h.File) || r116TierAExcluded.MatchString(h.File) {
		return false
	}
	if h.Kind == "assertx" || h.Kind == "asserty" {
		if !strings.HasPrefix(h.File, "pkg/providers/") && !strings.HasPrefix(h.File, "pkg/providerutils/") {
			return false
		}
		// A blank assertion (v, _ := x.(T)) always counts in provider code,
		// whatever the receiver is called (raw, rawOpts, languageConfig, n):
		// a name list missed `n, _ := raw["x"].(int)`. The comma-ok form with a
		// silent branch keeps the name filter (it is far more common in response
		// parsing and has no blank to look for).
		return h.Kind == "assertx" || r116OptionText.MatchString(h.Text)
	}
	return true
}

func r116GroupOf(h r116Hit) string {
	return h.File + "|" + h.Func + "|" + h.Kind + "|" + h.Callee
}

type r116Allow struct {
	n       int
	verdict string
	reason  string
}

var r116Verdicts = map[string]bool{
	"response": true, "sdk": true, "local": true, "guarded": true, "testonly": true, "fallthrough": true,
	"role": true, "validated": true, "cr-covered": true, "cr": true, "ts-match": true,
}

func r116ReadAllow(t *testing.T, root string) map[string]r116Allow {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(root, "pkg", "internal", "registrylint", "r116dropped_allow.tsv"))
	if err != nil {
		t.Fatalf("read r116dropped_allow.tsv: %v", err)
	}
	out := map[string]r116Allow{}
	for i, ln := range strings.Split(string(b), "\n") {
		if ln == "" || strings.HasPrefix(ln, "#") {
			continue
		}
		c := strings.Split(ln, "\t")
		if len(c) != 4 {
			t.Fatalf("r116dropped_allow.tsv line %d: want group, n, verdict, reason", i+1)
		}
		n, err := strconv.Atoi(c[1])
		if err != nil || n < 1 {
			t.Fatalf("r116dropped_allow.tsv line %d: bad count %q", i+1, c[1])
		}
		if !r116Verdicts[c[2]] {
			t.Fatalf("r116dropped_allow.tsv line %d: unknown verdict %q", i+1, c[2])
		}
		if strings.TrimSpace(c[3]) == "" {
			t.Fatalf("r116dropped_allow.tsv line %d: a row needs a reason", i+1)
		}
		if _, dup := out[c[0]]; dup {
			t.Fatalf("r116dropped_allow.tsv line %d: duplicate group %q", i+1, c[0])
		}
		out[c[0]] = r116Allow{n, c[2], c[3]}
	}
	return out
}

// TestR116DroppedDetector fails when production code gains a call that
// converts data and drops its error (or a comma-ok assertion on provider
// options that ignores a wrong type) without a reviewed row in
// r116dropped_allow.tsv. A row says why the hit cannot drop a caller value
// (verdict + reason); the verdict "cr" marks a known defect whose fix is a
// change request to another slice. To add a row: decide with the data-flow
// question "is the converted value a caller input on its way to a request or a
// result, or SDK-built / response data?", and for a caller input prove
// error-and-zero-requests with a test in r116sweepdropped_test.go
// (pkg/providers, pkg/ai).
func TestR116DroppedDetector(t *testing.T) {
	hits, root := r116Scan(t)
	if out := os.Getenv("R116_DUMP"); out != "" {
		var sb strings.Builder
		for _, h := range hits {
			fmt.Fprintf(&sb, "%s\t%d\t%s\t%s\n", h.Key, h.Line, h.Class, h.Text)
		}
		if err := os.WriteFile(out, []byte(sb.String()), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	allow := r116ReadAllow(t, root)
	have := map[string]int{}
	where := map[string]string{}
	for _, h := range hits {
		if !r116InScope(h) {
			continue
		}
		g := r116GroupOf(h)
		have[g]++
		if where[g] == "" {
			where[g] = fmt.Sprintf("%s:%d", h.File, h.Line)
		}
	}
	if len(have) < 500 {
		t.Fatalf("the detector found only %d hit groups: it lost its scope", len(have))
	}
	var missing, changed, stale []string
	for _, g := range rlSortedKeys(have) {
		a, ok := allow[g]
		switch {
		case !ok:
			missing = append(missing, fmt.Sprintf("%s  (%s, %d hit(s))", g, where[g], have[g]))
		case a.n != have[g]:
			changed = append(changed, fmt.Sprintf("%s: row says %d, found %d (%s)", g, a.n, have[g], where[g]))
		}
	}
	for _, g := range rlSortedKeys(allow) {
		if have[g] == 0 {
			stale = append(stale, g)
		}
	}
	if len(missing) > 0 {
		t.Errorf("%d hit group(s) of the class \"dropped\" (a conversion whose error is discarded or not propagated) have no row in r116dropped_allow.tsv:\n  %s", len(missing), strings.Join(missing, "\n  "))
	}
	if len(changed) > 0 {
		t.Errorf("hit count changed (review the new instance, then update n):\n  %s", strings.Join(changed, "\n  "))
	}
	if len(stale) > 0 {
		t.Errorf("rows without a hit (delete them):\n  %s", strings.Join(stale, "\n  "))
	}
}

// r116SnippetHits runs the detector over one source file of a throwaway
// module, so the detector itself can be tested.
func r116SnippetHits(t *testing.T, src string) []r116Hit {
	t.Helper()
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, "x.go", src, parser.SkipObjectResolution)
	if err != nil {
		t.Fatal(err)
	}
	idx := &r116Index{funcs: map[string]bool{}, methods: map[string]bool{"Convert": true}, modPath: "example.com/m"}
	for _, d := range f.Decls {
		if fd, ok := d.(*ast.FuncDecl); ok && fd.Recv == nil {
			idx.funcs["pkg/x|"+fd.Name.Name] = r116ReturnsErr(fd.Type)
		}
	}
	return r116File(fset, idx, "pkg/x/x.go", "pkg/x", f)
}

// TestR116DroppedDetectorFindsEveryForm: the detector is not vacuous. Every
// form of the class must be reported, and the propagating forms must not.
func TestR116DroppedDetectorFindsEveryForm(t *testing.T) {
	const src = `package x

import (
	"encoding/json"
	"io"
	"mime/multipart"
	"net/url"
	"strconv"
)

func convertAll(v any) ([]byte, error) { return nil, nil }

func blank(v any) {
	b, _ := json.Marshal(v)
	_ = b
	n, _ := strconv.Atoi("1")
	_ = n
	_, _ = url.Parse("x")
}

func bare(v any) {
	json.Unmarshal(nil, v)
}

func swallow(v any) []byte {
	b, err := json.Marshal(v)
	if err != nil {
		return nil
	}
	return b
}

func swallowContinue(vs []any) {
	for _, v := range vs {
		b, err := json.Marshal(v)
		if err != nil {
			continue
		}
		_ = b
	}
}

func nilonly(v any) (out string) {
	if b, err := convertAll(v); err == nil {
		out = string(b)
	}
	return
}

func overwrite(v any) error {
	_, err := convertAll(v)
	_, err = convertAll(v)
	return err
}

func asserts(m map[string]any) {
	a, _ := m["a"].(string)
	_ = a
	if b, ok := m["b"].(string); ok {
		_ = b
	}
	c, ok := m["c"].(bool)
	if !ok {
		return
	}
	_ = c
}

func multipartWrite(w *multipart.Writer, r io.Reader) {
	part, _ := w.CreateFormField("a")
	part.Write([]byte("x"))
	io.Copy(part, r)
	w.Close()
}

func propagates(v any) ([]byte, error) {
	b, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	b2, err := convertAll(v)
	if err != nil {
		panic(err)
	}
	if _, ok := v.(string); !ok {
		return nil, io.EOF
	}
	return append(b, b2...), nil
}
`
	got := map[string]int{}
	for _, h := range r116SnippetHits(t, src) {
		got[h.Func+"|"+h.Kind]++
	}
	want := []string{
		"blank|blank", "bare|bare", "swallow|swallow", "swallowContinue|swallow", "nilonly|nilonly",
		"overwrite|overwrite", "asserts|assertx", "asserts|asserty", "multipartWrite|blank", "multipartWrite|bare",
	}
	for _, w := range want {
		if got[w] == 0 {
			t.Errorf("the detector missed %s (found %v)", w, got)
		}
	}
	for k := range got {
		if strings.HasPrefix(k, "propagates|") {
			t.Errorf("the detector reports a propagating function: %s", k)
		}
	}
	if got["blank|blank"] != 3 {
		t.Errorf("blank forms: want 3 (Marshal, Atoi, url.Parse), got %d", got["blank|blank"])
	}
}
