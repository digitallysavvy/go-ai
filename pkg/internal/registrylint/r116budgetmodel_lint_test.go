package registrylint

// Round 116 budget model lint: every budgeted walker has an adapter in the
// budget model (pkg/internal/adversarial: BudgetAdapter, RunModel), so a new
// walker cannot skip it.
//
// A walker is budgeted when walkers.tsv classes it with a budget needle
// (Budget, NewBudget, BudgetToken, JSONExceeds), or is the walk of the budget's own pre-pass (cycleguard.jsonWalk.walk), or when its source
// uses the budget (cycleguard.NewBudget / Budget / BudgetToken / JSONExceeds, a
// CountJSON or CountJSONEntered call). Each must be named in the Covers list of
// a BudgetAdapter literal in a test file; the literal's Name and Covers are
// read from the source (string literals only).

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

var r116budgetmodelNeedle = regexp.MustCompile(`(^|[:+])(cycleguard\.)?(Budget|NewBudget|BudgetToken|JSONExceeds)($|[+])`)
var r116budgetmodelIdent = regexp.MustCompile(`^cycleguard\.(NewBudget|Budget|BudgetToken|JSONExceeds)$|\.CountJSON(Entered)?$`)

// r116budgetmodelAdapters reads the BudgetAdapter literals of the module's
// test files: adapter name -> the keys it covers.
func r116budgetmodelAdapters(t *testing.T, root string) map[string][]string {
	t.Helper()
	out := map[string][]string{}
	fset := token.NewFileSet()
	err := filepath.WalkDir(filepath.Join(root, "pkg"), func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(path, "_test.go") {
			return err
		}
		if b, _ := os.ReadFile(path); !strings.Contains(string(b), "Adapter{") {
			return nil
		}
		f, perr := parser.ParseFile(fset, path, nil, 0)
		if perr != nil {
			return perr
		}
		ast.Inspect(f, func(n ast.Node) bool {
			cl, ok := n.(*ast.CompositeLit)
			if !ok {
				return true
			}
			isAdapter := func(e ast.Expr) bool {
				se, ok := e.(*ast.SelectorExpr)
				return ok && (se.Sel.Name == "BudgetAdapter" || se.Sel.Name == "CloneAdapter")
			}
			if at, ok := cl.Type.(*ast.ArrayType); ok && isAdapter(at.Elt) {
				for _, el := range cl.Elts { // []adversarial.BudgetAdapter{{...}, {...}}
					if inner, ok := el.(*ast.CompositeLit); ok && inner.Type == nil {
						r116budgetmodelReadAdapter(t, fset, inner, out)
					}
				}
				return true
			}
			if !isAdapter(cl.Type) {
				return true
			}
			r116budgetmodelReadAdapter(t, fset, cl, out)
			return true
		})
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func r116budgetmodelReadAdapter(t *testing.T, fset *token.FileSet, cl *ast.CompositeLit, out map[string][]string) {
	var name string
	var covers []string
	for _, el := range cl.Elts {
		kv, ok := el.(*ast.KeyValueExpr)
		if !ok {
			continue
		}
		switch kv.Key.(*ast.Ident).Name {
		case "Name":
			if bl, ok := kv.Value.(*ast.BasicLit); ok {
				name, _ = strconv.Unquote(bl.Value)
			}
		case "Covers":
			if lit, ok := kv.Value.(*ast.CompositeLit); ok {
				for _, e := range lit.Elts {
					if bl, ok := e.(*ast.BasicLit); ok {
						s, _ := strconv.Unquote(bl.Value)
						covers = append(covers, s)
					}
				}
			}
		}
	}
	if name == "" {
		t.Errorf("%s: a BudgetAdapter literal without a string literal Name", fset.Position(cl.Pos()))
	}
	out[name] = append(out[name], covers...)
}

func TestR116budgetmodelEveryBudgetedWalkerHasAnAdapter(t *testing.T) {
	s := walkersRepo(t)
	budgeted := map[string]string{}
	for _, r := range walkersReadTable(t) {
		if strings.HasPrefix(r.class, "skip:") || strings.HasPrefix(r.key, "pkg/internal/adversarial.") {
			continue
		}
		if r116budgetmodelNeedle.MatchString(r.class) || strings.Contains(r.key, ".CountJSON") || r.key == "pkg/internal/cycleguard.jsonWalk.walk" {
			budgeted[r.key] = "walkers.tsv class " + r.class
		}
	}
	for key, n := range s.nodes {
		if strings.HasPrefix(key, "pkg/internal/adversarial.") {
			continue
		}
		for id := range n.idents {
			if r116budgetmodelIdent.MatchString(id) {
				budgeted[key] = "source uses " + id
				break
			}
		}
	}
	covered := map[string]string{}
	for name, keys := range r116budgetmodelAdapters(t, s.root) {
		for _, k := range keys {
			covered[k] = name
		}
	}
	var missing []string
	for key, why := range budgeted {
		if covered[key] == "" {
			missing = append(missing, key+" ("+why+")")
		}
	}
	sort.Strings(missing)
	for _, m := range missing {
		t.Errorf("budgeted walker %s has no BudgetAdapter: add an adapter (pkg/internal/adversarial.BudgetAdapter, run by RunModel) whose Covers lists its key", m)
	}
	// a Covers entry must name a walker that exists (a stale one hides a removal)
	for k, name := range covered {
		if _, ok := s.nodes[k]; !ok {
			t.Errorf("adapter %s covers %s, which is not a function of the module", name, k)
		}
	}
	if len(covered) == 0 || len(budgeted) < 8 {
		t.Errorf("the lint saw %d budgeted walkers and %d covered keys: the scan is broken", len(budgeted), len(covered))
	}
}
