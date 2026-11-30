package main

import (
	"bytes"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"sort"
	"strconv"
	"strings"
)

// Mutant is one textual edit of one source file. It is found by parsing the
// file, so a function that was renamed or removed makes generation fail
// instead of silently dropping its mutants.
type Mutant struct {
	// ID is stable while the function is unchanged: file, function, the
	// ordinal of the mutation site inside the function, and the edit.
	ID    string
	File  string // module-relative path, slash separated
	Func  string
	Line  int
	Start int // byte offsets of the replaced range in the original file
	End   int
	Old   string
	New   string
	Kind  string // flip, guard, bound
	Tests []string
}

// Describe is the one-line description printed with a survivor.
func (m Mutant) Describe() string {
	return fmt.Sprintf("%s:%d in %s: `%s` -> `%s` (%s)", m.File, m.Line, m.Func, m.Old, m.New, m.Kind)
}

// Target names the functions of one file to mutate and the test packages that
// must catch every mutant of them.
type Target struct {
	File  string
	Funcs []string // "name" or "Recv.name"; every function must exist in the file
	Tests []string // package patterns for go test, relative to the module root
	Why   string
	// Max caps the mutants of this target (0: no cap); the kept ones are
	// spread evenly over the target's functions. `-all` ignores it.
	Max int
}

var flips = map[token.Token]token.Token{
	token.EQL: token.NEQ, token.NEQ: token.EQL,
	token.LSS: token.LEQ, token.LEQ: token.LSS,
	token.GTR: token.GEQ, token.GEQ: token.GTR,
	token.LAND: token.LOR, token.LOR: token.LAND,
}

func isComparison(op token.Token) bool {
	switch op {
	case token.EQL, token.NEQ, token.LSS, token.LEQ, token.GTR, token.GEQ:
		return true
	}
	return false
}

// funcName is "Recv.name" for a method (the receiver type without a star or
// type arguments) and "name" for a function.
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

// Generate lists the mutants of the named functions of src (the content of
// file). Three kinds, in source order inside each function:
//
//	flip:  == != < <= > >= && || swapped for their neighbor;
//	guard: the condition of an if statement replaced by false (the guard is
//	       removed; the branch never runs);
//	bound: an integer literal compared with something moved by one, both ways.
func Generate(file string, src []byte, funcs []string, tests []string) ([]Mutant, error) {
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, file, src, parser.SkipObjectResolution)
	if err != nil {
		return nil, err
	}
	byName := map[string]*ast.FuncDecl{}
	for _, d := range f.Decls {
		if fd, ok := d.(*ast.FuncDecl); ok && fd.Body != nil {
			byName[funcName(fd)] = fd
		}
	}
	var out []Mutant
	for _, name := range funcs {
		fd, ok := byName[name]
		if !ok {
			return nil, fmt.Errorf("%s: no function %q (renamed or removed: update targets.go)", file, name)
		}
		ordinal := 0
		add := func(kind string, from, to ast.Node, repl string) {
			s, e := fset.Position(from.Pos()).Offset, fset.Position(to.End()).Offset
			old := string(src[s:e])
			if old == repl {
				return
			}
			ordinal++
			out = append(out, Mutant{
				ID:   fmt.Sprintf("%s:%s:%d:%s", file, name, ordinal, compact(old)+" => "+compact(repl)),
				File: file, Func: name, Line: fset.Position(from.Pos()).Line,
				Start: s, End: e, Old: old, New: repl, Kind: kind, Tests: tests,
			})
		}
		ast.Inspect(fd.Body, func(n ast.Node) bool {
			switch x := n.(type) {
			case *ast.FuncLit:
				return true
			case *ast.IfStmt:
				if id, ok := x.Cond.(*ast.Ident); !ok || id.Name != "false" {
					add("guard", x.Cond, x.Cond, "false")
				}
			case *ast.BinaryExpr:
				if to, ok := flips[x.Op]; ok {
					// Replace only the operator token: text between the operands.
					opStart := fset.Position(x.OpPos).Offset
					opEnd := opStart + len(x.Op.String())
					ordinal++
					out = append(out, Mutant{
						ID:   fmt.Sprintf("%s:%s:%d:%s => %s", file, name, ordinal, x.Op, to),
						File: file, Func: name, Line: fset.Position(x.OpPos).Line,
						Start: opStart, End: opEnd, Old: x.Op.String(), New: to.String(), Kind: "flip", Tests: tests,
					})
				}
				if isComparison(x.Op) {
					for _, side := range []ast.Expr{x.X, x.Y} {
						lit, ok := side.(*ast.BasicLit)
						if !ok || lit.Kind != token.INT {
							continue
						}
						v, err := strconv.ParseInt(strings.ReplaceAll(lit.Value, "_", ""), 0, 64)
						if err != nil {
							continue
						}
						add("bound", lit, lit, strconv.FormatInt(v+1, 10))
						add("bound", lit, lit, strconv.FormatInt(v-1, 10))
					}
				}
			}
			return true
		})
	}
	return out, nil
}

func compact(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	if len(s) > 60 {
		s = s[:57] + "..."
	}
	return s
}

// Apply returns src with the mutant's range replaced. It checks that the
// range still holds the text the mutant was generated from.
func Apply(src []byte, m Mutant) ([]byte, error) {
	if m.Start < 0 || m.End > len(src) || m.Start > m.End || string(src[m.Start:m.End]) != m.Old {
		return nil, fmt.Errorf("%s: source no longer holds %q at %d..%d", m.File, m.Old, m.Start, m.End)
	}
	var b bytes.Buffer
	b.Grow(len(src) + len(m.New))
	b.Write(src[:m.Start])
	b.WriteString(m.New)
	b.Write(src[m.End:])
	return b.Bytes(), nil
}

// All generates the mutants of every target below root.
func All(root string, targets []Target, ignoreMax bool) ([]Mutant, error) {
	var all []Mutant
	for _, t := range targets {
		src, err := os.ReadFile(root + "/" + t.File)
		if err != nil {
			return nil, err
		}
		ms, err := Generate(t.File, src, t.Funcs, t.Tests)
		if err != nil {
			return nil, err
		}
		if len(ms) == 0 {
			return nil, fmt.Errorf("%s: the target yields no mutant (functions %v)", t.File, t.Funcs)
		}
		if t.Max > 0 && !ignoreMax {
			ms = Sample(ms, t.Max, 0)
		}
		all = append(all, ms...)
	}
	return all, nil
}

// Sample picks n mutants spread evenly over the list, starting at an offset
// derived from seed, so a sample covers every target. n <= 0 or n >= len
// returns all.
func Sample(ms []Mutant, n int, seed int64) []Mutant {
	if n <= 0 || n >= len(ms) {
		return ms
	}
	step := float64(len(ms)) / float64(n)
	off := float64(uint64(seed)%1000) / 1000 * step
	out := make([]Mutant, 0, n)
	seen := map[int]bool{}
	for i := 0; i < n; i++ {
		idx := int(off + float64(i)*step)
		if idx >= len(ms) {
			idx = len(ms) - 1
		}
		for seen[idx] {
			idx = (idx + 1) % len(ms)
		}
		seen[idx] = true
		out = append(out, ms[idx])
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}
