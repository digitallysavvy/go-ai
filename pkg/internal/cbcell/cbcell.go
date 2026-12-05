// Package cbcell is the test helper of the round-116 callback cells: every
// func-typed exported field of an option / config struct gets a panicking
// function of its exact type (reflect.MakeFunc), plugged into a minimal valid
// configuration of the owning entry point, run in a child process. The cell
// passes when the process survives and the entry point returned, reported an
// error, or let the caller recover the panic. A lint asserts that no func-typed
// exported field of a package escapes the table.
package cbcell

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"os/exec"
	"reflect"
	"sort"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// Factory builds the owning struct, calls plug(&thatStruct) once to install
// the panicking function in the field under test, runs the entry point and
// returns what happened ("completed", "error: ...", "recovered: ..."). A hang
// is a failure of the cell (the child is killed after a deadline).
type Factory func(t *testing.T, plug func(structPtr interface{})) string

// Entry is one owning struct of the table.
type Entry struct {
	// Zero is a zero value of the struct (its type is enumerated).
	Zero interface{}
	// Run is the factory.
	Run Factory
}

// Table maps "StructName" to its entry.
type Table map[string]Entry

// Panicking returns a func of exactly type t that panics with a recognisable text.
func Panicking(t reflect.Type, what string) reflect.Value {
	return reflect.MakeFunc(t, func([]reflect.Value) []reflect.Value {
		fired.Add(1)
		panic("r116 callback panic: " + what)
	})
}

var fired atomic.Int32

// FuncFields lists the func-kind exported fields of a struct type.
func FuncFields(t reflect.Type) []string {
	var out []string
	for i := 0; i < t.NumField(); i++ {
		if f := t.Field(i); f.IsExported() && f.Type.Kind() == reflect.Func {
			out = append(out, f.Name)
		}
	}
	return out
}

const envKey = "R116_CBCELL"

// Child runs the cell named by the environment, if any, and exits the process
// after printing the outcome. Call it first in the child test function.
func Child(t *testing.T, table Table) {
	spec := os.Getenv(envKey)
	if spec == "" {
		t.Skip("child of a cbcell parent test")
	}
	structName, field, _ := strings.Cut(spec, ".")
	e, ok := table[structName]
	if !ok {
		fmt.Println("R116CB-BADSPEC", spec)
		os.Exit(9)
	}
	done := make(chan string, 1)
	go func() {
		done <- e.Run(t, func(ptr interface{}) {
			f := reflect.ValueOf(ptr).Elem().FieldByName(field)
			if !f.IsValid() || f.Kind() != reflect.Func {
				fmt.Println("R116CB-BADFIELD", spec)
				os.Exit(9)
			}
			f.Set(Panicking(f.Type(), spec))
		})
	}()
	select {
	case out := <-done:
		fmt.Println("R116CB-OUTCOME", spec, "fired="+fmt.Sprint(fired.Load()), out)
	case <-time.After(15 * time.Second):
		fmt.Println("R116CB-HANG", spec)
		os.Exit(3)
	}
}

// Parent spawns one child per (struct, func field) of the table. childTest is
// the name of the child test function.
func Parent(t *testing.T, table Table, childTest string) {
	if testing.Short() {
		t.Skip("child processes")
	}
	names := make([]string, 0, len(table))
	for n := range table {
		names = append(names, n)
	}
	sort.Strings(names)
	total := 0
	for _, n := range names {
		fields := FuncFields(reflect.TypeOf(table[n].Zero))
		if len(fields) == 0 {
			t.Errorf("%s has no func field: drop it from the table", n)
		}
		for _, f := range fields {
			total++
			spec := n + "." + f
			t.Run(spec, func(t *testing.T) {
				t.Parallel()
				cmd := exec.Command(os.Args[0], "-test.run=^"+childTest+"$", "-test.v")
				cmd.Env = append(os.Environ(), envKey+"="+spec)
				out, err := cmd.CombinedOutput()
				if err != nil || !strings.Contains(string(out), "R116CB-OUTCOME") {
					tail := string(out)
					if len(tail) > 1500 {
						tail = tail[:1500]
					}
					t.Fatalf("the process did not survive / the entry point never returned (%v):\n%s", err, tail)
				}
				if !strings.Contains(string(out), "fired=0") {
					t.Logf("REACHED %s", spec)
				} else {
					t.Logf("NOT REACHED %s: the minimal configuration never calls this function (the cell proves construction only)", spec)
				}
			})
		}
	}
	if total == 0 {
		t.Fatal("empty table")
	}
}

// Lint walks the non-test files of dir (non-recursive) and fails for every
// exported struct with a func-typed exported field that is neither in the
// table nor in exempt (struct name -> reason). A field whose type is a func
// type declared in the same package counts as func-typed. An exemption whose
// reason starts with "no func field" is enforced: the struct gaining a func
// field fails the lint.
func Lint(t *testing.T, dir string, table Table, exempt map[string]string) {
	t.Helper()
	if LintIsExtended {
		for _, m := range LintExtended(t, dir, table, exempt) {
			t.Error(m)
		}
		return
	}
	for _, m := range lint(t, dir, table, exempt) {
		t.Error(m)
	}
}

// LintIsExtended is the switch of round 118: false keeps Lint on the narrow
// round-116 shapes; true makes every Lint call judge every shape (LintExtended).
// Flipped to true by the round-118 integration once every row of
// r117cbcellshapes.tsv was covered (the two pkg/ai RefineToolInput rows were
// the last ones).
const LintIsExtended = true

func lint(t *testing.T, dir string, table Table, exempt map[string]string) (msgs []string) {
	return lintShapes(t, dir, table, exempt, true)
}

// LintExtended is Lint over every shape a callback can be held in (see
// isFuncShape). Lint itself keeps the narrower round-116 shapes so a package's
// existing table stays valid; the registrylint test r117cbcellshapes lists what
// only this one sees.
func LintExtended(t *testing.T, dir string, table Table, exempt map[string]string) []string {
	t.Helper()
	return lintShapes(t, dir, table, exempt, false)
}

func lintShapes(t *testing.T, dir string, table Table, exempt map[string]string, narrow bool) (msgs []string) {
	t.Helper()
	fset := token.NewFileSet()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var files []*ast.File
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".go") || strings.HasSuffix(e.Name(), "_test.go") {
			continue
		}
		f, err := parser.ParseFile(fset, dir+"/"+e.Name(), nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		files = append(files, f)
	}
	funcTypes := map[string]bool{}
	var specs []*ast.TypeSpec
	for _, f := range files {
		for _, d := range f.Decls {
			if g, ok := d.(*ast.GenDecl); ok {
				for _, sp := range g.Specs {
					if ts, ok := sp.(*ast.TypeSpec); ok {
						specs = append(specs, ts)
					}
				}
			}
		}
	}
	if narrow {
		for _, ts := range specs {
			if _, ok := ts.Type.(*ast.FuncType); ok {
				funcTypes[ts.Name.Name] = true
			}
		}
	} else {
		// To a fixpoint, so the order of declarations and files does not
		// matter: a func type, a type defined as (or an alias of) one, and an
		// unexported struct with an exported func-holding field (an exported
		// struct is judged on its own; an unexported one is only reachable
		// through the field that holds it).
		for changed := true; changed; {
			changed = false
			for _, ts := range specs {
				name := ts.Name.Name
				if funcTypes[name] {
					continue
				}
				holds := false
				switch tt := ts.Type.(type) {
				case *ast.FuncType:
					holds = true
				case *ast.StructType:
					if !ts.Name.IsExported() {
						for _, fl := range tt.Fields.List {
							exported := len(fl.Names) == 0
							for _, n := range fl.Names {
								exported = exported || n.IsExported()
							}
							if exported && isFuncShape(fl.Type, funcTypes, 0) {
								holds = true
							}
						}
					}
				default:
					holds = isFuncShape(ts.Type, funcTypes, 0)
				}
				if holds {
					funcTypes[name] = true
					changed = true
				}
			}
		}
	}
	for _, f := range files {
		for _, d := range f.Decls {
			g, ok := d.(*ast.GenDecl)
			if !ok {
				continue
			}
			for _, sp := range g.Specs {
				ts, ok := sp.(*ast.TypeSpec)
				if !ok || !ts.Name.IsExported() {
					continue
				}
				st, ok := ts.Type.(*ast.StructType)
				if !ok {
					continue
				}
				for _, fl := range st.Fields.List {
					isFunc := isFuncShape(fl.Type, funcTypes, 0)
					if narrow {
						isFunc = isNarrowFunc(fl.Type, funcTypes)
					}
					exported := false
					for _, n := range fl.Names {
						exported = exported || n.IsExported()
					}
					if len(fl.Names) == 0 && !narrow { // embedded: the field is named by its type
						exported = true
					}
					if !isFunc || !exported {
						continue
					}
					if _, ok := table[ts.Name.Name]; ok {
						continue
					}
					if reason, ok := exempt[ts.Name.Name]; ok {
						if strings.HasPrefix(reason, "no func field") {
							msgs = append(msgs, fmt.Sprintf("%s: struct %s is exempt as %q but has a func-typed exported field (%s): add a factory to the table or fix the exemption", dir, ts.Name.Name, reason, fieldName(fl)))
						}
						continue
					}
					msgs = append(msgs, fmt.Sprintf("%s: struct %s has a func-typed exported field (%s) and no callback cell: add a factory to the table or an exemption with a reason", dir, ts.Name.Name, fieldName(fl)))
				}
			}
		}
	}
	return msgs
}

func fieldName(fl *ast.Field) string {
	if len(fl.Names) > 0 {
		return fl.Names[0].Name
	}
	return "(embedded)"
}

// funcishName is the naming convention for callback types declared in another
// package, where the type is not visible to this syntactic scan.
func funcishName(n string) bool {
	return strings.HasSuffix(n, "Callback") || strings.HasSuffix(n, "Func") || strings.HasSuffix(n, "Hook") || strings.HasSuffix(n, "Handler")
}

// isFuncShape reports whether a field type is, or holds, a func: a func type, a
// local named func type (or an unexported local struct holding one), a channel
// or generic instantiation of those, or one named like a callback (also from another
// package: pkg.OnFooFunc), a pointer, array, slice or map of those, or an
// anonymous struct with such a field.
func isFuncShape(e ast.Expr, funcTypes map[string]bool, depth int) bool {
	if depth > 4 {
		return false
	}
	switch ft := e.(type) {
	case *ast.FuncType:
		return true
	case *ast.Ident:
		return funcTypes[ft.Name] || funcishName(ft.Name)
	case *ast.SelectorExpr:
		return funcishName(ft.Sel.Name)
	case *ast.StarExpr:
		return isFuncShape(ft.X, funcTypes, depth+1)
	case *ast.ParenExpr:
		return isFuncShape(ft.X, funcTypes, depth+1)
	case *ast.ArrayType:
		return isFuncShape(ft.Elt, funcTypes, depth+1)
	case *ast.MapType:
		return isFuncShape(ft.Value, funcTypes, depth+1)
	case *ast.ChanType:
		return isFuncShape(ft.Value, funcTypes, depth+1)
	case *ast.IndexExpr:
		// a generic instantiation holds what its type argument holds
		return isFuncShape(ft.Index, funcTypes, depth+1) || isFuncShape(ft.X, funcTypes, depth+1)
	case *ast.IndexListExpr:
		for _, a := range ft.Indices {
			if isFuncShape(a, funcTypes, depth+1) {
				return true
			}
		}
		return isFuncShape(ft.X, funcTypes, depth+1)
	case *ast.StructType:
		for _, f := range ft.Fields.List {
			if isFuncShape(f.Type, funcTypes, depth+1) {
				return true
			}
		}
	}
	return false
}

// isNarrowFunc is the round-116 rule: a func type, a local func type or a name
// that ends like a callback.
func isNarrowFunc(e ast.Expr, funcTypes map[string]bool) bool {
	switch ft := e.(type) {
	case *ast.FuncType:
		return true
	case *ast.Ident:
		return funcTypes[ft.Name] || funcishName(ft.Name)
	}
	return false
}

// LintCollect returns the narrow (Lint) findings of dir for an empty table.
func LintCollect(t *testing.T, dir string) []string {
	t.Helper()
	return lintShapes(t, dir, Table{}, nil, true)
}
