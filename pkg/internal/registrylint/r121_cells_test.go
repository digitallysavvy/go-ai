package registrylint

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

const r121CellsTable = "r121_cells.tsv"

// These are the packages that were explicitly open when proof validation
// was introduced. Rows may move to a named proof as owners add tests.
var r121OpenPackages = strings.Fields(`
cmd/goai-docs-mcp
pkg/codemode
pkg/harness/acp
pkg/harness/bridge
pkg/harness/bridge/bridgetest
pkg/harness/bridges/internal/syncbridges
pkg/harness/codex
pkg/harness/deepagents
pkg/harness/fx
pkg/harness/fx/internal/libfx
pkg/harness/grokbuild
pkg/harness/harnessutil
pkg/harness/opencode
pkg/provider/errors
pkg/providers/alibaba
pkg/providers/anthropicaws
pkg/providers/assemblyai
pkg/providers/azure
pkg/providers/baseten
pkg/providers/bfl
pkg/providers/bytedance
pkg/providers/cartesia
pkg/providers/cerebras
pkg/providers/cohere
pkg/providers/deepgram
pkg/providers/deepinfra
pkg/providers/deepseek
pkg/providers/elevenlabs
pkg/providers/fal
pkg/providers/fireworks
pkg/providers/fishaudio
pkg/providers/gateway
pkg/providers/gemini
pkg/providers/gladia
pkg/providers/gmicloud
pkg/providers/google
pkg/providers/googlevertex
pkg/providers/googlevertex/anthropic
pkg/providers/googlevertex/xai
pkg/providers/groq
pkg/providers/heygen
pkg/providers/huggingface
pkg/providers/hume
pkg/providers/klingai
pkg/providers/liquid
pkg/providers/lmnt
pkg/providers/luma
pkg/providers/minimax
pkg/providers/mistral
pkg/providers/moonshot
pkg/providers/openai/responses
pkg/providers/openai/tool
pkg/providers/openresponses
pkg/providers/perplexity
pkg/providers/prodia
pkg/providers/quiverai
pkg/providers/replicate
pkg/providers/revai
pkg/providers/scaledown
pkg/providers/subquadratic
pkg/providers/tencent
pkg/providers/together
pkg/providers/topaz
pkg/providers/typesafeai
pkg/providers/voyage
pkg/providers/xai
pkg/providers/zai
pkg/providerutils/prompt
pkg/schema
pkg/telemetry
pkg/tui
pkg/workflow
`)

// These rows used to name a suite that did not establish the package claim.
var r121PendingPackages = []string{"pkg/harness/claudecode", "pkg/providerutils"}

var r121ProofPackages map[string][]string

func TestR121EveryDoorPackageHasADeathCellRow(t *testing.T) {
	r121All(t) // fills r121DoorCallers and r121ProofPackages
	b, err := os.ReadFile(r121CellsTable)
	if err != nil {
		t.Fatal(err)
	}
	allowed := make(map[string]string)
	for _, pkg := range r121OpenPackages {
		allowed[pkg] = "open"
	}
	for _, pkg := range r121PendingPackages {
		allowed[pkg] = "pending"
	}

	rlRequireAtLeast(t, "r121 cells", "door package", len(r121DoorCallers), 5)
	r121CheckCells(t, string(b), r121DoorCallers, allowed, r121ProofPackages)
}

func r121CheckCells(t rlT, table string, callers map[string]int, allowed map[string]string, dirs map[string][]string) {
	rows := map[string]bool{}
	refs := map[string]string{}
	cells := map[string]map[string]int{}
	open, pending := 0, 0
	for i, line := range strings.Split(table, "\n") {
		line = strings.TrimSuffix(line, "\r")
		if strings.TrimSpace(line) == "" || strings.HasPrefix(line, "#") {
			continue
		}
		cols := strings.Split(line, "\t")
		if len(cols) != 2 || cols[0] == "" || cols[0] != strings.TrimSpace(cols[0]) {
			t.Errorf("%s:%d: want package<TAB>test-package:TestName/CellName", r121CellsTable, i+1)
			continue
		}
		pkg, proof := cols[0], cols[1]
		if rows[pkg] {
			t.Errorf("%s:%d: duplicate package %s", r121CellsTable, i+1, pkg)
			continue
		}
		rows[pkg] = true
		if callers[pkg] == 0 {
			t.Errorf("%s:%d: stale package %s no longer calls the door", r121CellsTable, i+1, pkg)
		}
		kind, reason, _ := strings.Cut(proof, ": ")
		switch kind {
		case "open", "pending":
			if strings.TrimSpace(reason) == "" || allowed[pkg] != kind {
				t.Errorf("%s:%d: %s is not an approved %s row with a reason", r121CellsTable, i+1, pkg, kind)
			}
			if kind == "open" {
				open++
			} else {
				pending++
			}
			continue
		}
		dir, name, _ := strings.Cut(proof, ":")
		test, cell, _ := strings.Cut(name, "/")
		if dir == "" || dir != filepath.ToSlash(filepath.Clean(dir)) ||
			strings.ContainsAny(dir, " \t:") || cell == "" || strings.ContainsAny(cell, " \t:/") ||
			!strings.HasPrefix(test, "Test") || !rlTestName.MatchString(test) {
			t.Errorf("%s:%d: malformed proof %q, want test-package:TestName/CellName", r121CellsTable, i+1, proof)
			continue
		}
		if prev, ok := refs[proof]; ok {
			t.Errorf("%s:%d: duplicate proof %s for %s and %s", r121CellsTable, i+1, proof, prev, pkg)
			continue
		}
		refs[proof] = pkg
		if _, ok := cells[dir]; !ok {
			index, err := r121IndexCells(dirs[dir])
			if err != nil {
				t.Fatalf("indexing %s death cells: %v", dir, err)
			}
			cells[dir] = index
		}
		switch cells[dir][name] {
		case 1:
		case 0:
			t.Errorf("%s:%d: missing faultcell proof %s for %s", r121CellsTable, i+1, proof, pkg)
		default:
			t.Errorf("%s:%d: ambiguous faultcell proof %s for %s", r121CellsTable, i+1, proof, pkg)
		}
	}
	for _, pkg := range rlSortedKeys(callers) {
		if !rows[pkg] {
			t.Errorf("%s: %s calls the jsonstr door and has no row", r121CellsTable, pkg)
		}
	}
	t.Logf("%d door packages, %d open, %d pending", len(callers), open, pending)
}

// Index only literal cells supplied to a top-level faultcell.RunAll call in
// an active test file. A test name, nearby string, or ignored file is not a cell.
func r121IndexCells(files []string) (map[string]int, error) {
	index := map[string]int{}
	for _, file := range files {
		f, err := parser.ParseFile(token.NewFileSet(), file, nil, parser.SkipObjectResolution)
		if err != nil {
			return nil, err
		}
		imports := rlImports(f, strings.TrimSuffix(r121Mod, "/"))
		testingName := ""
		for _, imp := range f.Imports {
			path, _ := strconv.Unquote(imp.Path.Value)
			if path == "testing" {
				testingName = "testing"
				if imp.Name != nil {
					testingName = imp.Name.Name
				}
			}
		}
		for _, decl := range f.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok || fn.Recv != nil || fn.Body == nil || !strings.HasPrefix(fn.Name.Name, "Test") {
				continue
			}
			param := r121TestingParam(fn, testingName)
			if param == "" {
				continue
			}
			for _, stmt := range fn.Body.List {
				expr, ok := stmt.(*ast.ExprStmt)
				if !ok {
					continue
				}
				call, ok := expr.X.(*ast.CallExpr)
				if !ok || len(call.Args) != 2 {
					continue
				}
				arg, ok := call.Args[0].(*ast.Ident)
				if !ok || arg.Name != param {
					continue
				}
				sel, ok := call.Fun.(*ast.SelectorExpr)
				if !ok || sel.Sel.Name != "RunAll" {
					continue
				}
				pkg, ok := sel.X.(*ast.Ident)
				if !ok || imports[pkg.Name] != "pkg/internal/faultcell" {
					continue
				}
				literal, ok := call.Args[1].(*ast.CompositeLit)
				if ok {
					r121IndexCellLiteral(index, fn.Name.Name+"/", literal)
				}
			}
		}
	}
	return index, nil
}

func r121TestingParam(fn *ast.FuncDecl, testingName string) string {
	if testingName == "" || fn.Type.TypeParams != nil || fn.Type.Results != nil || len(fn.Type.Params.List) != 1 {
		return ""
	}
	param := fn.Type.Params.List[0]
	ptr, ok := param.Type.(*ast.StarExpr)
	if !ok || len(param.Names) != 1 {
		return ""
	}
	typ, ok := ptr.X.(*ast.SelectorExpr)
	if !ok || typ.Sel.Name != "T" {
		return ""
	}
	pkg, ok := typ.X.(*ast.Ident)
	if !ok || pkg.Name != testingName {
		return ""
	}
	return param.Names[0].Name
}

func r121IndexCellLiteral(index map[string]int, prefix string, literal *ast.CompositeLit) {
	for _, elem := range literal.Elts {
		cell, ok := elem.(*ast.CompositeLit)
		if !ok {
			continue
		}
		var name string
		hasRun := false
		for _, field := range cell.Elts {
			kv, ok := field.(*ast.KeyValueExpr)
			if !ok {
				continue
			}
			key, ok := kv.Key.(*ast.Ident)
			if !ok {
				continue
			}
			switch key.Name {
			case "Name":
				if value, ok := kv.Value.(*ast.BasicLit); ok && value.Kind == token.STRING {
					name, _ = strconv.Unquote(value.Value)
				}
			case "Run":
				_, hasRun = kv.Value.(*ast.FuncLit)
			}
		}
		if name != "" && hasRun {
			index[prefix+name]++
		}
	}
}

func TestR121DeathCellRowsRejectInvalidProof(t *testing.T) {
	root := t.TempDir()
	rlWriteFiles(t, root, map[string]string{"proof_test.go": `package fixture
import (
    "testing"
    fc "github.com/digitallysavvy/go-ai/pkg/internal/faultcell"
)
func TestEmpty(t *testing.T) {}
func TestWrongSignature(t *testing.T, extra int) {
    fc.RunAll(t, []fc.Cell{{Name: "one", Run: func(t *testing.T) {}}})
}
func TestProof(t *testing.T) {
    fc.RunAll(t, []fc.Cell{
        {Name: "one", Run: func(t *testing.T) {}},
        {Name: "two", Run: func(t *testing.T) {}},
        {Name: "ambiguous", Run: func(t *testing.T) {}},
        {Name: "ambiguous", Run: func(t *testing.T) {}},
        {Name: "no-run"},
    })
}
`})
	dirs := map[string][]string{"pkg/fixture": {filepath.Join(root, "proof_test.go")}}
	callers := map[string]int{"pkg/a": 1, "pkg/b": 1}
	allowed := map[string]string{"pkg/b": "open"}
	const ref = "pkg/fixture:TestProof/"
	const covered = "pkg/a\t" + ref + "one\n"
	const open = "pkg/b\topen: awaiting owner proof\n"
	for _, tc := range []struct{ name, table, want string }{
		{"valid", covered + "pkg/b\t" + ref + "two\n", ""},
		{"allowed open", covered + open, ""},
		{"duplicate package", covered + covered + open, "duplicate package pkg/a"},
		{"duplicate proof", covered + "pkg/b\t" + ref + "one\n", "duplicate proof"},
		{"ambiguous cell", covered + "pkg/b\t" + ref + "ambiguous\n", "ambiguous faultcell proof"},
		{"removed cell", covered + "pkg/b\t" + ref + "deleted\n", "missing faultcell proof"},
		{"missing runner", covered + "pkg/b\t" + ref + "no-run\n", "missing faultcell proof"},
		{"wrong test signature", covered + "pkg/b\tpkg/fixture:TestWrongSignature/one\n", "missing faultcell proof"},
		{"ordinary test", covered + "pkg/b\tpkg/fixture:TestEmpty/one\n", "missing faultcell proof"},
		{"wrong package", covered + "pkg/b\tpkg/other:TestProof/two\n", "missing faultcell proof"},
		{"malformed reference", covered + "pkg/b\tpkg/fixture:TestProof\n", "malformed proof"},
		{"extra column", covered + "pkg/b\t" + ref + "two\tcomment\n", "want package<TAB>"},
		{"no open reason", covered + "pkg/b\topen: \n", "approved open row with a reason"},
		{"new open", "pkg/a\topen: not approved\n" + open, "approved open row with a reason"},
		{"new pending", "pkg/a\tpending: not approved\n" + open, "approved pending row with a reason"},
		{"missing row", covered, "no row"},
		{"stale row", covered + open + "pkg/gone\t" + ref + "two\n", "stale package pkg/gone"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rec := &rlRecorder{}
			r121CheckCells(rec, tc.table, callers, allowed, dirs)
			got := rec.joined()
			if (tc.want == "" && got != "") || !strings.Contains(got, tc.want) {
				t.Fatalf("diagnostics = %q, want %q", got, tc.want)
			}
		})
	}
}
