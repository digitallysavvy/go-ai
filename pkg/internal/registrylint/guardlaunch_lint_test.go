package registrylint

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"go/types"
	"io/fs"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

const (
	guardLaunchDir          = "pkg/internal/guardlaunch"
	guardLaunchImport       = "github.com/digitallysavvy/go-ai/" + guardLaunchDir
	guardSiteDir            = "pkg/harness/harnessutil/"
	guardSiteFile           = guardSiteDir + "write_protected_guard.go"
	guardBuildSite          = guardSiteFile + ":guardedWriteBashCommand"
	guardRunSite            = guardSiteFile + ":guardedWriteRun"
	guardDispatchSite       = guardLaunchDir + "/launch.go:Run"
	bashToolSite            = "pkg/toolbash/bash_tool.go:CreateBashTool"
	guardLocalAdapter       = "pkg/harness/sandbox/local/local.go:"
	guardDeferredAdapter    = "pkg/harness/deferred_sandbox.go:"
	guardNetworkForwardSite = guardDeferredAdapter + "withOptionalNetworkMethods"
)

type guardLaunchKey struct{ site, kind string }

// The five command producers share one deadline wrapper. Adapters and their
// forwarding calls are counted separately so a new capability cannot silently
// bypass the setup or restricted delegate.
var guardLaunchSites = map[guardLaunchKey]int{
	{guardSiteDir + "write_protected_path.go:runWriteProtectionScript", "prepared"}:      1,
	{guardSiteFile + ":GuardedWriteFileSize", "prepared"}:                                1,
	{guardSiteFile + ":GuardedWriteSupported", "prepared"}:                               1,
	{guardSiteFile + ":guardedWriteTextFile", "prepared"}:                                1,
	{guardSiteFile + ":GuardedWriteReplaceable", "prepared"}:                             1,
	{guardBuildSite, "launch prelude"}:                                                   1,
	{guardRunSite, "dispatch"}:                                                           1,
	{guardLocalAdapter + "Session.RunGuardCommand", "adapter"}:                           1,
	{guardLocalAdapter + "restricted.RunGuardCommand", "adapter"}:                        1,
	{guardLocalAdapter + "restricted.RunGuardCommand", "dispatch"}:                       1,
	{guardDeferredAdapter + "gatedSandboxSession.RunGuardCommand", "adapter"}:            1,
	{guardDeferredAdapter + "gatedSandboxSession.RunGuardCommand", "dispatch"}:           1,
	{guardDeferredAdapter + "deferredNetworkSandboxSession.RunGuardCommand", "adapter"}:  1,
	{guardDeferredAdapter + "deferredNetworkSandboxSession.RunGuardCommand", "dispatch"}: 1,
	{guardNetworkForwardSite, "promoted gated network adapter"}:                          15,
	{guardDispatchSite, "capability call"}:                                               1,
	{guardDispatchSite, "presence check"}:                                                1,
	{bashToolSite + ".DescriptionFunc", "presence check"}:                                1,
	{bashToolSite + ".DescriptionFunc", "session boundary"}:                              1,
	{bashToolSite + ".Execute", "presence check"}:                                        1,
	{bashToolSite + ".Execute", "session boundary"}:                                      1,
}

func TestGuardLaunchRegistry(t *testing.T) {
	repo := rlRepo(t)
	root := repo.root
	fset := token.NewFileSet()
	got := map[guardLaunchKey]int{}
	typed := scanGuardPromotions(root, r119hsPackagesOnce(t), got)
	for _, top := range []string{"pkg", "cmd"} {
		err := filepath.WalkDir(filepath.Join(root, top), func(path string, entry fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			name := entry.Name()
			if entry.IsDir() {
				if name == "testdata" || name == "third_party" || name == "vendor" || strings.HasPrefix(name, ".") {
					return filepath.SkipDir
				}
				return nil
			}
			if !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
				return nil
			}
			rel, err := filepath.Rel(root, path)
			if err != nil {
				return err
			}
			file, err := parser.ParseFile(fset, path, nil, parser.SkipObjectResolution)
			if err != nil {
				return err
			}
			rel = filepath.ToSlash(rel)
			scanGuardLaunch(rel, file, got)
			scanGuardEmbeddingDecls(rel, file, nil, typed, got)
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	for _, problem := range guardLaunchProblems(got, guardLaunchSites) {
		t.Error(problem)
	}
}

func guardLaunchProblems(got, want map[guardLaunchKey]int) []string {
	var problems []string
	for key, n := range got {
		if n > want[key] {
			problems = append(problems, fmt.Sprintf("%s has %d %s references, registry allows %d", key.site, n, key.kind, want[key]))
		}
	}
	for key, n := range want {
		if got[key] < n {
			problems = append(problems, fmt.Sprintf("%s has %d %s references, registry requires %d", key.site, got[key], key.kind, n))
		}
	}
	return problems
}

func scanGuardLaunch(file string, parsed *ast.File, got map[guardLaunchKey]int) {
	imports := map[string]string{}
	for _, spec := range parsed.Imports {
		path, _ := strconv.Unquote(spec.Path.Value)
		name := path[strings.LastIndex(path, "/")+1:]
		if spec.Name != nil {
			name = spec.Name.Name
		}
		imports[name] = path
	}
	for _, decl := range parsed.Decls {
		site := file + ":<package-level>"
		scope := ast.Node(decl)
		adapter := false
		allowed := map[ast.Node]bool{}
		if fn, ok := decl.(*ast.FuncDecl); ok {
			site = file + ":" + fn.Name.Name
			if fn.Recv != nil {
				site = file + ":" + rlRecvName(fn.Recv.List[0].Type) + "." + fn.Name.Name
			}
			if fn.Name.Name == "RunGuardCommand" {
				adapter = true
				got[guardLaunchKey{site, "adapter"}]++
			}
			if fn.Body == nil {
				continue
			}
			scope = fn.Body
			switch site {
			case guardDispatchSite:
				for _, stmt := range fn.Body.List {
					branch, ok := stmt.(*ast.IfStmt)
					if !ok || branch.Init != nil || branch.Else != nil || len(branch.Body.List) != 1 {
						continue
					}
					negation, ok := ast.Unparen(branch.Cond).(*ast.UnaryExpr)
					if !ok || negation.Op != token.NOT {
						continue
					}
					call, ok := ast.Unparen(negation.X).(*ast.CallExpr)
					ret, returns := branch.Body.List[0].(*ast.ReturnStmt)
					if ok && returns && len(ret.Results) == 2 && guardLaunchArgs(call, "session") {
						if id, ok := ast.Unparen(call.Fun).(*ast.Ident); ok && id.Name == "Present" {
							got[guardLaunchKey{site, "presence check"}]++
						}
					}
				}
			case bashToolSite:
				scanBashSessionBoundaries(fn.Body, imports, got)
			}
			if site == guardSiteFile+":guardedWriteTextFile" {
				for _, stmt := range fn.Body.List {
					if site := unprotectedGuardWrite(stmt); site != nil {
						allowed[site] = true
					}
				}
			}
		}
		// Track permitted selector/identifier nodes by identity. Taking a
		// method or function value is therefore visible even through aliases.
		protected := adapter || site == guardDispatchSite || site == guardRunSite ||
			site == guardSiteFile+":GuardedWriteTextFile" || guardLaunchSites[guardLaunchKey{site, "prepared"}] != 0
		hit := func(kind string) { got[guardLaunchKey{site, kind}]++ }
		ast.Inspect(scope, func(node ast.Node) bool {
			switch x := node.(type) {
			case *ast.ValueSpec:
				if file == guardSiteFile && site == file+":<package-level>" {
					for _, name := range x.Names {
						if name.Name == "guardedWriteLaunch" {
							allowed[name] = true
						}
					}
				}
			case *ast.CallExpr:
				callee := ast.Unparen(x.Fun)
				switch fn := callee.(type) {
				case *ast.Ident:
					if fn.Name == "guardedWriteRun" && len(x.Args) == 4 {
						builder, ok := ast.Unparen(x.Args[2]).(*ast.CallExpr)
						if ok {
							if name, ok := ast.Unparen(builder.Fun).(*ast.Ident); ok && name.Name == "guardedWriteBashCommand" {
								hit("prepared")
								allowed[fn], allowed[name] = true, true
							}
						}
					}
					if fn.Name == "Run" && imports["."] == guardLaunchImport {
						hit("dispatch")
						allowed[fn] = true
					}
				case *ast.SelectorExpr:
					if fn.Sel.Name == "Run" && guardLaunchQualifier(fn, imports) == guardLaunchImport {
						hit("dispatch")
						allowed[fn] = true
					}
					if fn.Sel.Name == "RunGuardCommand" && site == guardDispatchSite &&
						guardLaunchArgs(x, "ctx", "command") {
						hit("capability call")
						allowed[fn] = true
					}
				}
			case *ast.SelectorExpr:
				allowed[x.Sel] = true
				if allowed[x] {
					return true
				}
				switch {
				case x.Sel.Name == "guardedWriteRun", x.Sel.Name == "guardedWriteBashCommand":
					hit("unrouted prepared command")
				case x.Sel.Name == "guardedWriteLaunch":
					hit("launch prelude")
				case x.Sel.Name == "RunGuardCommand":
					hit("direct capability bypass")
				case x.Sel.Name == "Run" && guardLaunchQualifier(x, imports) == guardLaunchImport:
					hit("dispatch value")
				case protected && (ordinaryGuardMethod(x.Sel.Name)) &&
					guardLaunchQualifier(x, imports) != "github.com/digitallysavvy/go-ai/pkg/internal/procgroup":
					hit("ordinary sandbox bypass")
				}
			case *ast.Ident:
				if allowed[x] {
					return true
				}
				switch x.Name {
				case "guardedWriteRun", "guardedWriteBashCommand":
					hit("unrouted prepared command")
				case "guardedWriteLaunch":
					hit("launch prelude")
				case "Run":
					if imports["."] == guardLaunchImport {
						hit("dispatch value")
					}
				}
			}
			return true
		})
	}
}

// The Bash callbacks resolve and check the session per invocation.
func scanBashSessionBoundaries(body *ast.BlockStmt, imports map[string]string, got map[guardLaunchKey]int) {
	ast.Inspect(body, func(node ast.Node) bool {
		field, ok := node.(*ast.KeyValueExpr)
		if !ok {
			return true
		}
		name, ok := field.Key.(*ast.Ident)
		if !ok || (name.Name != "DescriptionFunc" && name.Name != "Execute") {
			return true
		}
		callback, ok := ast.Unparen(field.Value).(*ast.FuncLit)
		if !ok {
			return true
		}
		wantParams := 2
		if name.Name == "Execute" {
			wantParams = 3
		}
		params := callback.Type.Params
		if params.NumFields() != wantParams {
			return false
		}
		names := params.List[len(params.List)-1].Names
		if len(names) == 0 || names[len(names)-1].Name == "_" {
			return false
		}
		options := names[len(names)-1].Name
		stmts := callback.Body.List
		for i, stmt := range stmts {
			assertionBranch, _ := stmt.(*ast.IfStmt)
			if assertionBranch != nil {
				stmt = assertionBranch.Init
			}
			assign, ok := stmt.(*ast.AssignStmt)
			if !ok || assign.Tok != token.DEFINE || len(assign.Lhs) != 2 || len(assign.Rhs) != 1 {
				continue
			}
			assertion, ok := ast.Unparen(assign.Rhs[0]).(*ast.TypeAssertExpr)
			if !ok || assertion.Type == nil || !guardField(assertion.X, options, "ExperimentalSandbox") {
				continue
			}
			session, ok := ast.Unparen(assertion.Type).(*ast.SelectorExpr)
			if !ok || session.Sel.Name != "SandboxSession" ||
				guardLaunchQualifier(session, imports) != "github.com/digitallysavvy/go-ai/pkg/providerutils" {
				continue
			}
			site := bashToolSite + "." + name.Name
			got[guardLaunchKey{site, "session boundary"}]++
			if name.Name == "DescriptionFunc" {
				if assertionBranch != nil && bashPresenceCondition(assertionBranch.Cond, assign, imports, token.LAND) {
					got[guardLaunchKey{site, "presence check"}]++
				}
				continue
			}
			if assertionBranch != nil || i+1 == len(stmts) {
				continue
			}
			branch, ok := stmts[i+1].(*ast.IfStmt)
			if !ok || branch.Init != nil || branch.Else != nil || len(branch.Body.List) != 1 {
				continue
			}
			if ret, ok := branch.Body.List[0].(*ast.ReturnStmt); ok && len(ret.Results) == 2 &&
				bashPresenceCondition(branch.Cond, assign, imports, token.LOR) {
				got[guardLaunchKey{site, "presence check"}]++
			}
		}
		return false
	})
}

func bashPresenceCondition(cond ast.Expr, assign *ast.AssignStmt, imports map[string]string, op token.Token) bool {
	session, sessionOK := assign.Lhs[0].(*ast.Ident)
	success, successOK := assign.Lhs[1].(*ast.Ident)
	binary, ok := ast.Unparen(cond).(*ast.BinaryExpr)
	if !ok || binary.Op != op || !sessionOK || session.Name == "_" || !successOK || success.Name == "_" {
		return false
	}
	left, right := ast.Unparen(binary.X), ast.Unparen(binary.Y)
	if op == token.LOR {
		notSuccess, lhsOK := left.(*ast.UnaryExpr)
		notPresent, rhsOK := right.(*ast.UnaryExpr)
		if !lhsOK || notSuccess.Op != token.NOT || !rhsOK || notPresent.Op != token.NOT {
			return false
		}
		left, right = ast.Unparen(notSuccess.X), ast.Unparen(notPresent.X)
	}
	id, ok := left.(*ast.Ident)
	call, calls := right.(*ast.CallExpr)
	if !ok || id.Name != success.Name || !calls || !guardLaunchArgs(call, session.Name) {
		return false
	}
	switch fn := ast.Unparen(call.Fun).(type) {
	case *ast.SelectorExpr:
		return fn.Sel.Name == "Present" && guardLaunchQualifier(fn, imports) == guardLaunchImport
	case *ast.Ident:
		return fn.Name == "Present" && imports["."] == guardLaunchImport
	}
	return false
}

// A wrapper must opt in directly so that its ordinary method overrides
// cannot silently coexist with an inherited guard capability.
func scanGuardPromotions(root string, packages []*r119hsChecked, got map[guardLaunchKey]int) map[string]bool {
	typed := map[string]bool{}
	for _, pkg := range packages {
		for _, file := range pkg.files {
			source := pkg.fset.PositionFor(file.Pos(), false).Filename
			rel, err := filepath.Rel(root, source)
			if err != nil {
				rel = source
			}
			scanGuardEmbeddingDecls(filepath.ToSlash(rel), file, pkg.info, typed, got)
		}
	}
	return typed
}

// Walk declarations in both selected and excluded files, including named
// wrappers inside functions. For excluded files, inventory embeddings without
// guessing whether a field promotes the capability.
func scanGuardEmbeddingDecls(file string, parsed *ast.File, info *types.Info, typed map[string]bool, got map[guardLaunchKey]int) {
	if info != nil {
		// Anonymous structs use the file to distinguish typed coverage from excluded sources.
		typed[file] = true
	}
	for _, decl := range parsed.Decls {
		scope := "<package-level>"
		if fn, ok := decl.(*ast.FuncDecl); ok {
			scope = fn.Name.Name
			if fn.Recv != nil {
				scope = rlRecvName(fn.Recv.List[0].Type) + "." + scope
			}
		}
		site := file + ":" + scope
		named := map[*ast.StructType]bool{}
		ast.Inspect(decl, func(node ast.Node) bool {
			switch n := node.(type) {
			case *ast.TypeSpec:
				st, inline := ast.Unparen(n.Type).(*ast.StructType)
				if inline {
					named[st] = true
				}
				typeSite := file + ":" + n.Name.Name
				if scope != "<package-level>" {
					typeSite = site + "." + n.Name.Name
				}
				if info == nil {
					if inline && !typed[typeSite] {
						inventoryUncheckedGuardEmbedding(typeSite, st, got)
					}
					return true
				}
				obj, ok := info.Defs[n.Name].(*types.TypeName)
				if !ok {
					return true
				}
				base := types.Unalias(obj.Type())
				if _, named := base.(*types.Named); obj.IsAlias() && named {
					// The aliased named type declares its own wrapper, if any.
					return true
				}
				if _, ok := base.Underlying().(*types.Struct); !ok {
					return true
				}
				typed[typeSite] = true
				method := types.NewMethodSet(types.NewPointer(base)).Lookup(nil, "RunGuardCommand")
				if method != nil && len(method.Index()) > 1 {
					got[guardLaunchKey{typeSite, "promoted adapter"}]++
				}
			case *ast.StructType:
				if named[n] {
					return true
				}
				if info == nil {
					if !typed[file] {
						inventoryUncheckedGuardEmbedding(site, n, got)
					}
					return true
				}
				base := info.TypeOf(n)
				if base == nil {
					return true
				}
				method := types.NewMethodSet(types.NewPointer(base)).Lookup(nil, "RunGuardCommand")
				if method == nil {
					return true
				}
				kind := "promoted anonymous adapter"
				// Optional network views embed the already gated adapter.
				if site == guardNetworkForwardSite && len(method.Index()) == 2 &&
					method.Obj().(*types.Func).FullName() == "(*github.com/digitallysavvy/go-ai/pkg/harness.deferredNetworkSandboxSession).RunGuardCommand" {
					kind = "promoted gated network adapter"
				}
				got[guardLaunchKey{site, kind}]++
			}
			return true
		})
	}
}

func inventoryUncheckedGuardEmbedding(site string, st *ast.StructType, got map[guardLaunchKey]int) {
	for _, field := range st.Fields.List {
		if len(field.Names) == 0 {
			got[guardLaunchKey{site, "unchecked embedding"}]++
			return
		}
	}
}

func ordinaryGuardMethod(name string) bool {
	switch name {
	case "Run", "Spawn", "WriteTextFile", "WriteBinaryFile", "WriteFile":
		return true
	}
	return false
}

// Only the direct text write returned by the top-level empty-protection
// branch is ordinary. Its condition and sole statement are both checked.
func unprotectedGuardWrite(stmt ast.Stmt) *ast.SelectorExpr {
	branch, ok := stmt.(*ast.IfStmt)
	if !ok || branch.Init != nil || branch.Else != nil || len(branch.Body.List) != 1 {
		return nil
	}
	cond, ok := ast.Unparen(branch.Cond).(*ast.BinaryExpr)
	if !ok || cond.Op != token.EQL {
		return nil
	}
	zero, ok := ast.Unparen(cond.Y).(*ast.BasicLit)
	if !ok || zero.Kind != token.INT || zero.Value != "0" {
		return nil
	}
	length, ok := ast.Unparen(cond.X).(*ast.CallExpr)
	if !ok || len(length.Args) != 1 || length.Ellipsis.IsValid() {
		return nil
	}
	name, ok := ast.Unparen(length.Fun).(*ast.Ident)
	if !ok || name.Name != "len" || !guardField(length.Args[0], "opts", "WriteProtectedPaths") {
		return nil
	}
	ret, ok := branch.Body.List[0].(*ast.ReturnStmt)
	if !ok || len(ret.Results) != 1 {
		return nil
	}
	call, ok := ast.Unparen(ret.Results[0]).(*ast.CallExpr)
	if !ok {
		return nil
	}
	method, ok := ast.Unparen(call.Fun).(*ast.SelectorExpr)
	if !ok || method.Sel.Name != "WriteTextFile" || !guardField(method.X, "opts", "Sandbox") {
		return nil
	}
	return method
}

func guardField(expr ast.Expr, receiver, field string) bool {
	sel, ok := ast.Unparen(expr).(*ast.SelectorExpr)
	if !ok || sel.Sel.Name != field {
		return false
	}
	id, ok := ast.Unparen(sel.X).(*ast.Ident)
	return ok && id.Name == receiver
}

func guardLaunchArgs(call *ast.CallExpr, names ...string) bool {
	if len(call.Args) != len(names) {
		return false
	}
	for i, name := range names {
		arg, ok := ast.Unparen(call.Args[i]).(*ast.Ident)
		if !ok || arg.Name != name {
			return false
		}
	}
	return true
}

func guardLaunchQualifier(sel *ast.SelectorExpr, imports map[string]string) string {
	if id, ok := ast.Unparen(sel.X).(*ast.Ident); ok {
		return imports[id.Name]
	}
	return ""
}

func TestGuardLaunchRegistryPlants(t *testing.T) {
	const bashSessionAssertion = "sandbox, ok := opts.ExperimentalSandbox.(pu.SandboxSession)"
	const descriptionGuard = "if " + bashSessionAssertion + "; ok && launch.Present(sandbox) { return sandbox.Description() }; return \"\""
	const executionGuard = bashSessionAssertion + "; if !ok || !launch.Present(sandbox) { return nil, err }; return sandbox, nil"
	for _, tc := range []struct{ name, file, source, kind string }{
		{"new adapter", "pkg/new/session.go", "func (s S) RunGuardCommand(c C, text string) (R, error) { return R{}, nil }", "adapter"},
		{"adapter delegating to ordinary run", "pkg/new/session.go", "func (s S) RunGuardCommand(c C, text string) (R, error) { return s.delegate.Run(c, text) }", "ordinary sandbox bypass"},
		{"new prepared site", "pkg/new/site.go", "func f() { guardedWriteRun(ctx, s, guardedWriteBashCommand(body), limit) }", "prepared"},
		{"legacy helper bypass", guardSiteFile, "func guardedWriteRun() { sandbox.Run(ctx, providerutils.SandboxProcessOptions{Command: command}) }", "ordinary sandbox bypass"},
		{"ordinary direct bypass", guardSiteFile, "func GuardedWriteFileSize() { sandbox.Run(ctx, guardedWriteBashCommand(body)) }", "ordinary sandbox bypass"},
		{"case using builder as a value", "pkg/new/site.go", "var build = guardedWriteBashCommand", "unrouted prepared command"},
		{"case using launch prelude directly", "pkg/new/site.go", "func f() { sandbox.Spawn(ctx, guardedWriteLaunch + script) }", "launch prelude"},
		{"direct capability", "pkg/new/site.go", "func f() { (s.RunGuardCommand)(ctx, cmd) }", "direct capability bypass"},
		{"capability method value", "pkg/new/site.go", "var call = (*S).RunGuardCommand", "direct capability bypass"},
		{"renamed dispatcher", "pkg/new/site.go", "import clean \"" + guardLaunchImport + "\"; func f() { (clean.Run)(ctx, s, cmd) }", "dispatch"},
		{"dot dispatcher", "pkg/new/site.go", "import . \"" + guardLaunchImport + "\"; var call = Run", "dispatch value"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			parsed, err := parser.ParseFile(token.NewFileSet(), tc.file, "package p\n"+tc.source, parser.SkipObjectResolution)
			if err != nil {
				t.Fatal(err)
			}
			got := map[guardLaunchKey]int{}
			scanGuardLaunch(tc.file, parsed, got)
			for key, n := range got {
				if key.kind == tc.kind && n > guardLaunchSites[key] {
					return
				}
			}
			t.Errorf("no unregistered %s reference in %v", tc.kind, got)
		})
	}

	for _, tc := range []struct {
		name, field, signature, body string
		boundaries, checks           int
	}{
		{"description", "DescriptionFunc", "(_ C, opts D) string", descriptionGuard, 1, 1},
		{"execution", "Execute", "(ctx C, input I, opts E) (any, error)", executionGuard, 1, 1},
		{"grouped description", "DescriptionFunc", "(_, opts D) string", descriptionGuard, 1, 1},
		{"grouped execution leading parameters", "Execute", "(ctx, input C, opts E) (any, error)", executionGuard, 1, 1},
		{"grouped execution trailing parameters", "Execute", "(ctx C, input, opts E) (any, error)", executionGuard, 1, 1},
		{"description missing presence check", "DescriptionFunc", "(_ C, opts D) string", "if " + bashSessionAssertion + "; ok { return sandbox.Description() }; return \"\"", 1, 0},
		{"execution missing presence check", "Execute", "(ctx C, input I, opts E) (any, error)", bashSessionAssertion + "; if !ok { return nil, err }; return sandbox, nil", 1, 0},
		{"execution missing early return", "Execute", "(ctx C, input I, opts E) (any, error)", bashSessionAssertion + "; if !ok || !launch.Present(sandbox) { log(err) }; return sandbox, nil", 1, 0},
		{"execution wrong presence argument", "Execute", "(ctx C, input I, opts E) (any, error)", bashSessionAssertion + "; if !ok || !launch.Present(input) { return nil, err }; return sandbox, nil", 1, 0},
		{"execution wrong receiver", "Execute", "(ctx C, input, opts E) (any, error)", "sandbox, ok := input.ExperimentalSandbox.(pu.SandboxSession); return sandbox, nil", 0, 0},
		{"execution extra assertion", "Execute", "(ctx C, input I, opts E) (any, error)", bashSessionAssertion + "; if " + bashSessionAssertion + "; ok { return sandbox, nil }; return sandbox, nil", 2, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			file, _, _ := strings.Cut(bashToolSite, ":")
			source := fmt.Sprintf(`package toolbash
import pu "github.com/digitallysavvy/go-ai/pkg/providerutils"
import launch "%s"
func CreateBashTool() Tool {
	return Tool{%s: func%s { %s }}
}
`, guardLaunchImport, tc.field, tc.signature, tc.body)
			parsed, err := parser.ParseFile(token.NewFileSet(), file, source, parser.SkipObjectResolution)
			if err != nil {
				t.Fatal(err)
			}
			got := map[guardLaunchKey]int{}
			scanGuardLaunch(file, parsed, got)
			site := bashToolSite + "." + tc.field
			want := map[guardLaunchKey]int{
				{site, "session boundary"}: tc.boundaries,
				{site, "presence check"}:   tc.checks,
			}
			if problems := guardLaunchProblems(got, want); len(problems) != 0 {
				t.Fatal(problems)
			}
		})
	}
}

func TestGuardLaunchRegistryRequiresEachPath(t *testing.T) {
	for missing := range guardLaunchSites {
		got := map[guardLaunchKey]int{}
		for key, n := range guardLaunchSites {
			got[key] = n
		}
		delete(got, missing)
		problems := guardLaunchProblems(got, guardLaunchSites)
		if len(problems) != 1 || !strings.Contains(problems[0], missing.site) {
			t.Errorf("missing %v: got problems %v", missing, problems)
		}
	}
}

func TestGuardLaunchRegistryMissingPresence(t *testing.T) {
	const src = `package guardlaunch
func Run() {
	adapter, ok := session.(runner)
	if !ok { return result, ErrUnsupported }
	adapter.RunGuardCommand(ctx, command)
}
`
	const file = guardLaunchDir + "/launch.go"
	parsed, err := parser.ParseFile(token.NewFileSet(), file, src, parser.SkipObjectResolution)
	if err != nil {
		t.Fatal(err)
	}
	got := map[guardLaunchKey]int{}
	scanGuardLaunch(file, parsed, got)
	want := map[guardLaunchKey]int{
		{guardDispatchSite, "presence check"}:  1,
		{guardDispatchSite, "capability call"}: 1,
	}
	problems := guardLaunchProblems(got, want)
	if len(problems) != 1 || !strings.Contains(problems[0], "presence check") {
		t.Fatalf("missing presence check: got %v", problems)
	}
}

func TestGuardLaunchRegistryEmptyProtectionWrite(t *testing.T) {
	const call = "return opts.Sandbox.WriteTextFile(ctx, options)"
	for _, tc := range []struct {
		name, body string
		bypasses   int
	}{
		{"empty", "if len(opts.WriteProtectedPaths) == 0 { " + call + " }", 0},
		{"nonempty", "if len(opts.WriteProtectedPaths) != 0 { " + call + " }", 1},
		{"alternate condition", "if len(opts.WriteProtectedPaths) == 0 || approved { " + call + " }", 1},
		{"else", "if len(opts.WriteProtectedPaths) == 0 {} else { " + call + " }", 1},
		{"both branches", "if len(opts.WriteProtectedPaths) == 0 { " + call + " } else { " + call + " }", 2},
		{"mutated options", "if len(opts.WriteProtectedPaths) == 0 { opts = other; " + call + " }", 1},
		{"wrong receiver", "if len(opts.WriteProtectedPaths) == 0 { return other.WriteTextFile(ctx, options) }", 1},
		{"function value", "write := opts.Sandbox.WriteTextFile; if len(opts.WriteProtectedPaths) == 0 { return write(ctx, options) }", 1},
		{"binary fallback", "return opts.Sandbox.WriteBinaryFile(ctx, options)", 1},
		{"write fallback", "return opts.Sandbox.WriteFile(ctx, options)", 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			src := "package p; func guardedWriteTextFile() error { " + tc.body + " }"
			parsed, err := parser.ParseFile(token.NewFileSet(), guardSiteFile, src, parser.SkipObjectResolution)
			if err != nil {
				t.Fatal(err)
			}
			got := map[guardLaunchKey]int{}
			scanGuardLaunch(guardSiteFile, parsed, got)
			if n := got[guardLaunchKey{guardSiteFile + ":guardedWriteTextFile", "ordinary sandbox bypass"}]; n != tc.bypasses {
				t.Errorf("ordinary bypasses = %d, want %d", n, tc.bypasses)
			}
		})
	}
}

func TestGuardLaunchRegistryPromotedAdapter(t *testing.T) {
	root := t.TempDir()
	fset := token.NewFileSet()
	imp := &r119hsImporter{checked: map[string]*types.Package{}}
	var packages []*r119hsChecked
	for _, fixture := range []struct{ pkg, file, src string }{
		{"fixture/pkg/adapter", "pkg/adapter/session.go", `package adapter
type Session struct{}
func (*Session) Run() {}
func (*Session) RunGuardCommand() {}
`},
		{"fixture/pkg/aliases", "pkg/aliases/session.go", `package aliases
import base "fixture/pkg/adapter"
type One = base.Session
type Two = One
type Uncapable struct{}
type Ordinary = Uncapable
`},
		{"fixture/pkg/wrapper", "pkg/wrapper/session.go", `package wrapper
import base "fixture/pkg/adapter"
import alias "fixture/pkg/aliases"
type Gated struct { *base.Session }
func (*Gated) Run() {}
var _ = struct { *base.Session }{}

type Local = (alias.Two)
type ThroughAlias struct { *Local }
func (*ThroughAlias) Run() {}

type S struct{}
type Alias = S
func (*Alias) RunGuardCommand() {}
type ThroughReceiverAlias struct { *S }
func (*ThroughReceiverAlias) Run() {}

type OrdinaryAlias struct { *alias.Ordinary }
func (*OrdinaryAlias) Run() {}

type Explicit struct { *base.Session }
func (*Explicit) Run() {}
func (*Explicit) RunGuardCommand() {}

func exercise() {
	type LocalWrapper struct { *base.Session }
	type LocalAlias = LocalWrapper
	type WithoutCapability struct { *alias.Ordinary }
	_, _ = LocalAlias{}, WithoutCapability{}
}
`},
	} {
		file := filepath.Join(root, fixture.file)
		parsed, err := parser.ParseFile(fset, file, fixture.src, parser.SkipObjectResolution)
		if err != nil {
			t.Fatal(err)
		}
		pkg := &r119hsChecked{path: fixture.pkg, fset: fset, files: []*ast.File{parsed}}
		if err := r119hsCheck(pkg, imp); err != nil {
			t.Fatal(err)
		}
		packages = append(packages, pkg)
	}
	got := map[guardLaunchKey]int{}
	typed := scanGuardPromotions(root, packages, got)
	for _, pkg := range packages {
		for _, file := range pkg.files {
			rel, err := filepath.Rel(root, fset.Position(file.Pos()).Filename)
			if err != nil {
				t.Fatal(err)
			}
			scanGuardEmbeddingDecls(filepath.ToSlash(rel), file, nil, typed, got)
		}
	}

	const excluded = "pkg/wrapper/wrapper_windows.go"
	windowsFile, err := parser.ParseFile(fset, filepath.Join(root, excluded), `package wrapper
import base "fixture/pkg/adapter"

type Gated struct { *base.Session }
func (*Gated) Run() {}
type OrdinaryField struct { delegate *base.Session }
func exerciseWindows() {
	type LocalWrapper struct { *base.Session }
	_ = LocalWrapper{}
	_ = struct { *base.Session }{}
}
`, parser.SkipObjectResolution)
	if err != nil {
		t.Fatal(err)
	}
	scanGuardEmbeddingDecls(excluded, windowsFile, nil, typed, got)

	want := map[guardLaunchKey]int{
		{"pkg/wrapper/session.go:<package-level>", "promoted anonymous adapter"}: 1,
		{excluded + ":exerciseWindows", "unchecked embedding"}:                   1,
		{excluded + ":exerciseWindows.LocalWrapper", "unchecked embedding"}:      1,
		{"pkg/wrapper/session.go:exercise.LocalWrapper", "promoted adapter"}:     1,
		{excluded + ":Gated", "unchecked embedding"}:                             1,
		{"pkg/wrapper/session.go:Gated", "promoted adapter"}:                     1,
		{"pkg/wrapper/session.go:ThroughAlias", "promoted adapter"}:              1,
		{"pkg/wrapper/session.go:ThroughReceiverAlias", "promoted adapter"}:      1,
	}
	for _, problem := range guardLaunchProblems(got, want) {
		t.Error(problem)
	}
}
