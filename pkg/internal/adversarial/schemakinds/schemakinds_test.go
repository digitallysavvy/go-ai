package schemakinds_test

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/adversarial"
	"github.com/digitallysavvy/go-ai/pkg/internal/adversarial/schemakinds"
	"github.com/digitallysavvy/go-ai/pkg/schema"
)

func TestKindsMatchOracleAndResolve(t *testing.T) {
	ks := schemakinds.Kinds()
	if len(ks) < 40 {
		t.Fatalf("expected the full wrapper x base matrix, got %d kinds", len(ks))
	}
	for _, k := range ks {
		if k.Group != adversarial.GroupSchema || k.Note == "" || k.Build == nil {
			t.Errorf("kind %q is malformed", k.Name)
			continue
		}
		if got := adversarial.Oracle(k.Build()); got != k.JSON {
			t.Errorf("kind %q: Oracle(Build()) = %s, declared %s", k.Name, got, k.JSON)
		}
		if k.Resolved != nil {
			if got := adversarial.Oracle(k.Resolved()) == adversarial.VerdictCycle; got != k.Cyclic {
				t.Errorf("kind %q: Cyclic=%v but the resolved map says cycle=%v", k.Name, k.Cyclic, got)
			}
		} else if k.Cyclic {
			t.Errorf("kind %q is Cyclic but has no Resolved value to check it against", k.Name)
		}
	}
}

// Every wrapper kind named in the forensics verdict must exist as a cyclic
// kind: SimpleJSONSchema, JSONSchemaValidator, a Validator nested in a map, a
// user-defined Schema, through interface-typed values.
func TestCyclicWrapperKindsPresent(t *testing.T) {
	schemakinds.Register()
	schemakinds.Register() // idempotent
	for _, name := range []string{
		"schema-simple-cyclic-map", "schema-simple-cyclic-two-branch", "schema-validator-cyclic-map",
		"schema-simple-cyclic-properties", "schema-custom-cyclic-items", "schema-in-map-cyclic-anyof", "schema-validator-cyclic-defs",
		"schema-custom-cyclic-map", "schema-in-map-cyclic-map", "schema-in-map-validator-cyclic-map",
		"schema-in-slice-cyclic-map", "schema-as-schema-interface-cyclic-map", "schema-as-validator-interface-cyclic-map",
		"schema-ordered-ordinary", "schema-typed-nil-simple", "schema-zero-simple", "schema-struct-recursive-type",
		"schema-simple-ref-loop",
	} {
		k, ok := adversarial.KindByName(name)
		if !ok {
			t.Errorf("wrapper kind %q missing: add it in schemakinds.go (wrappers x bases, or the explicit list in Kinds)", name)
			continue
		}
		if strings.Contains(name, "cyclic") && !k.Cyclic {
			t.Errorf("kind %q must be cyclic", name)
		}
	}
}

// implementations lists every type in pkg/ that implements schema.Schema (has
// Validator()) or schema.Validator (has JSONSchema() map[string]any), with the
// kind name that covers it. A new implementation fails
// TestEveryImplementationIsCovered until it is added here and a kind exists.
var implementations = map[string]string{
	"schema.SimpleJSONSchema":                       "schema-simple-cyclic-map",
	"schema.JSONSchemaValidator":                    "schema-validator-cyclic-map",
	"schema.OrderedSchema":                          "schema-ordered-ordinary",
	"schema.SimpleStructSchema":                     "schema-struct-recursive-type",
	"schema.StructValidator":                        "schema-struct-recursive-type",
	"ai.enumSchemaWrapper":                          "n/a: unexported SDK type, its map is built by the SDK (covered through the custom kinds)",
	"ai.noopValidator":                              "n/a: unexported SDK type, its map is built by the SDK (covered through the custom kinds)",
	"ai.sfSchema":                                   "n/a: unexported SDK type, wraps a Validator (covered through schema-custom-*)",
	"ai.sfValidator":                                "n/a: unexported SDK type, wraps a Validator (covered through schema-custom-*)",
	"internal/adversarial/schemakinds.Custom":       "schema-custom-cyclic-map",
	"internal/adversarial/schemakinds.NilValidator": "schema-nil-validator",
}

func TestEveryImplementationIsCovered(t *testing.T) {
	schemakinds.Register()
	root := filepath.Join("..", "..", "..") // pkg/
	found := map[string]bool{}
	fset := token.NewFileSet()
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if d.Name() == "testdata" || d.Name() == "node_modules" {
				return fs.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		src, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		if !strings.Contains(string(src), "Validator()") && !strings.Contains(string(src), "JSONSchema()") {
			return nil
		}
		f, err := parser.ParseFile(fset, path, src, parser.SkipObjectResolution)
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(root, filepath.Dir(path))
		pkg := filepath.ToSlash(rel)
		for _, decl := range f.Decls {
			fd, ok := decl.(*ast.FuncDecl)
			if !ok || fd.Recv == nil || len(fd.Recv.List) == 0 || fd.Type.Results == nil || len(fd.Type.Results.List) != 1 {
				continue
			}
			isSchema := fd.Name.Name == "Validator" && fd.Type.Params.NumFields() == 0 && endsWithIdent(fd.Type.Results.List[0].Type, "Validator")
			isValidator := fd.Name.Name == "JSONSchema" && fd.Type.Params.NumFields() == 0 && isStringAnyMap(fd.Type.Results.List[0].Type)
			if !isSchema && !isValidator {
				continue
			}
			found[pkg+"."+recvName(fd.Recv.List[0].Type)] = true
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for n := range found {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, n := range names {
		cover, ok := implementations[n]
		if !ok {
			t.Errorf("new schema.Schema / schema.Validator implementation %s: add it to `implementations` in pkg/internal/adversarial/schemakinds/schemakinds_test.go with the kind name that covers it (add a wrapper kind in schemakinds.go first if none does), or \"n/a: <reason>\"", n)
			continue
		}
		if strings.HasPrefix(cover, "n/a: ") {
			continue
		}
		if _, ok := adversarial.KindByName(cover); !ok {
			t.Errorf("implementation %s names kind %q, which does not exist", n, cover)
		}
	}
	for n := range implementations {
		if !found[n] {
			t.Errorf("`implementations` lists %s, but no such implementation was found under pkg/ (removed or renamed: update the table)", n)
		}
	}
}

func endsWithIdent(e ast.Expr, name string) bool {
	switch x := e.(type) {
	case *ast.Ident:
		return x.Name == name
	case *ast.SelectorExpr:
		return x.Sel.Name == name
	}
	return false
}

func isStringAnyMap(e ast.Expr) bool {
	m, ok := e.(*ast.MapType)
	if !ok {
		return false
	}
	k, ok := m.Key.(*ast.Ident)
	return ok && k.Name == "string"
}

func recvName(e ast.Expr) string {
	switch x := e.(type) {
	case *ast.StarExpr:
		return recvName(x.X)
	case *ast.Ident:
		return x.Name
	case *ast.IndexExpr:
		return recvName(x.X)
	}
	return "?"
}

// The wrappers behave as schemas: a cyclic map behind them is what
// JSONSchema() returns (the thing a sanitizer walks).
func TestWrapperResolvesToTheSameMap(t *testing.T) {
	for _, k := range schemakinds.Kinds() {
		if !strings.HasPrefix(k.Name, "schema-simple-") && !strings.HasPrefix(k.Name, "schema-validator-") {
			continue
		}
		var v schema.Validator
		switch x := k.Build().(type) {
		case schema.Schema:
			v = x.Validator()
		case schema.Validator:
			v = x
		default:
			t.Fatalf("kind %q builds %T, neither Schema nor Validator", k.Name, x)
		}
		if got := adversarial.Oracle(v.JSONSchema()) == adversarial.VerdictCycle; got != k.Cyclic {
			t.Errorf("kind %q: JSONSchema() cycle=%v, kind says %v", k.Name, got, k.Cyclic)
		}
	}
}
