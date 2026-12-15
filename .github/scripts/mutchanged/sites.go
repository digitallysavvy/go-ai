package main

import (
	"crypto/sha1"
	"encoding/hex"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"sort"
	"strings"
)

// Mutant is one textual edit of one source file.
type Mutant struct {
	File       string // module-relative, slash separated
	Line       int
	Kind       string // negate-cond, cmp-op, remove-call, zero-return
	Start, End int    // byte range of the original text replaced
	Old, New   string
}

// Describe is the one-line description printed for a survivor.
func (m Mutant) Describe() string {
	return fmt.Sprintf("%s:%d %s: `%s` -> `%s`", m.File, m.Line, m.Kind, oneLine(m.Old), oneLine(m.New))
}

// Hash orders the mutants deterministically: the same code gives the same order.
func (m Mutant) Hash() string {
	h := sha1.Sum([]byte(fmt.Sprintf("%s|%d|%s|%d|%s|%s", m.File, m.Line, m.Kind, m.Start, m.Old, m.New)))
	return hex.EncodeToString(h[:])
}

func oneLine(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	if len(s) > 80 {
		s = s[:77] + "..."
	}
	return s
}

var flipOp = map[token.Token]string{
	token.EQL: "!=", token.NEQ: "==", token.LSS: ">=", token.LEQ: ">", token.GTR: "<=", token.GEQ: "<",
	token.LAND: "||", token.LOR: "&&",
}

// FindMutants parses src and returns the mutations of the statements that
// start on one of the changed lines.
//
//	negate-cond  the condition of an if or for statement becomes !(cond)
//	cmp-op       a comparison or && / || operator becomes its opposite
//	remove-call  a call statement whose result is not used is removed
//	zero-return  in a function returning (T, ..., error), `return x, ..., nil`
//	             returns the zero value of T instead of x
func FindMutants(rel string, src []byte, changed map[int]bool) ([]Mutant, error) {
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, rel, src, parser.ParseComments)
	if err != nil {
		return nil, err
	}
	text := func(a, b token.Pos) string { return string(src[fset.Position(a).Offset:fset.Position(b).Offset]) }
	line := func(p token.Pos) int { return fset.Position(p).Line }
	var out []Mutant
	add := func(kind string, a, b token.Pos, at token.Pos, repl string) {
		if !changed[line(at)] {
			return
		}
		s, e := fset.Position(a).Offset, fset.Position(b).Offset
		out = append(out, Mutant{File: rel, Line: line(at), Kind: kind, Start: s, End: e, Old: string(src[s:e]), New: repl})
	}

	var results []ast.Expr // result types of the innermost function, flattened
	var walk func(n ast.Node)
	walkFunc := func(t *ast.FuncType, body *ast.BlockStmt) {
		saved := results
		results = nil
		if t.Results != nil {
			for _, fl := range t.Results.List {
				k := len(fl.Names)
				if k == 0 {
					k = 1
				}
				for i := 0; i < k; i++ {
					results = append(results, fl.Type)
				}
			}
		}
		walk(body)
		results = saved
	}
	walk = func(n ast.Node) {
		ast.Inspect(n, func(x ast.Node) bool {
			switch v := x.(type) {
			case *ast.FuncLit:
				walkFunc(v.Type, v.Body)
				return false
			case *ast.FuncDecl:
				if v.Body != nil {
					walkFunc(v.Type, v.Body)
				}
				return false
			case *ast.IfStmt:
				if v.Cond != nil {
					add("negate-cond", v.Cond.Pos(), v.Cond.End(), v.Cond.Pos(), "!("+text(v.Cond.Pos(), v.Cond.End())+")")
				}
			case *ast.ForStmt:
				if v.Cond != nil {
					add("negate-cond", v.Cond.Pos(), v.Cond.End(), v.Cond.Pos(), "!("+text(v.Cond.Pos(), v.Cond.End())+")")
				}
			case *ast.BinaryExpr:
				if r, ok := flipOp[v.Op]; ok {
					add("cmp-op", v.OpPos, v.OpPos+token.Pos(len(v.Op.String())), v.OpPos, r)
				}
			case *ast.ExprStmt:
				if _, ok := v.X.(*ast.CallExpr); ok && !isPanicOrExit(v.X.(*ast.CallExpr)) {
					add("remove-call", v.Pos(), v.End(), v.Pos(), "")
				}
			case *ast.ReturnStmt:
				if len(v.Results) >= 2 && len(v.Results) == len(results) && isNil(v.Results[len(v.Results)-1]) && isIdent(results[len(results)-1], "error") {
					first := v.Results[0]
					if !isNil(first) && !isZeroLit(first) {
						add("zero-return", first.Pos(), first.End(), first.Pos(), "*new("+text(results[0].Pos(), results[0].End())+")")
					}
				}
			}
			return true
		})
	}
	walk(f)
	sort.Slice(out, func(i, j int) bool {
		if out[i].Start != out[j].Start {
			return out[i].Start < out[j].Start
		}
		return out[i].Kind < out[j].Kind
	})
	return out, nil
}

func isNil(e ast.Expr) bool             { return isIdent(e, "nil") }
func isIdent(e ast.Expr, n string) bool { id, ok := e.(*ast.Ident); return ok && id.Name == n }
func isZeroLit(e ast.Expr) bool {
	if b, ok := e.(*ast.BasicLit); ok {
		return b.Value == "0" || b.Value == `""`
	}
	return isIdent(e, "false")
}

// isPanicOrExit keeps the removal of a terminating call out of the mutants:
// removing it changes control flow in a way that rarely compiles.
func isPanicOrExit(c *ast.CallExpr) bool {
	if id, ok := c.Fun.(*ast.Ident); ok && id.Name == "panic" {
		return true
	}
	if s, ok := c.Fun.(*ast.SelectorExpr); ok {
		if p, ok := s.X.(*ast.Ident); ok && p.Name == "os" && s.Sel.Name == "Exit" {
			return true
		}
	}
	return false
}

// Apply returns src with the mutant's edit.
func Apply(src []byte, m Mutant) []byte {
	out := make([]byte, 0, len(src)+len(m.New))
	out = append(out, src[:m.Start]...)
	out = append(out, m.New...)
	out = append(out, src[m.End:]...)
	return out
}

// Select picks at most max mutants, by hash order, then restores file and
// position order for a readable report.
func Select(ms []Mutant, max int) []Mutant {
	s := append([]Mutant(nil), ms...)
	sort.Slice(s, func(i, j int) bool { return s[i].Hash() < s[j].Hash() })
	if len(s) > max {
		s = s[:max]
	}
	sort.Slice(s, func(i, j int) bool {
		if s[i].File != s[j].File {
			return s[i].File < s[j].File
		}
		if s[i].Line != s[j].Line {
			return s[i].Line < s[j].Line
		}
		return s[i].Start < s[j].Start
	})
	return s
}
