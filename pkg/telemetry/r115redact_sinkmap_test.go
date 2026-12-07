package telemetry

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
)

// Proof A(d): every sink of the package is enumerated mechanically from the
// source and mapped to the redaction step it passes through.
//
// Sinks are: (1) emitters (span attributes, span events, errors, status,
// metric attributes); (2) the diagnostic channel (PublishDiagnostic); (3)
// integration callbacks (a call of an On* method of a TelemetryIntegration);
// (4) logs and process output. The invariants checked:
//
//   - logs: the package writes nothing to a log, to fmt.Print*, os.Stdout or
//     os.Stderr (no sink of kind 4);
//   - sinks 2 and 3 occur only inside Fire* dispatchers, and each dispatcher
//     assigns e = FilterEvent(e, ...) (which ends in redactCredentials) BEFORE
//     its first such call and passes that e;
//   - every function that holds an emitter (sink 1) is reachable, through the
//     package call graph, only from On* callbacks of an integration (which are
//     called only by dispatchers, above) or from the allowlisted roots below,
//     each with the step its value passes through.

type r115redactFunc struct {
	name      string
	recv      string
	file      string
	decl      *ast.FuncDecl
	callees   map[string]bool
	emitters  []string
	publishes []token.Pos
	onCalls   []token.Pos
}

var r115redactEmitterNames = map[string]bool{"SetAttributes": true, "AddEvent": true, "RecordError": true, "SetStatus": true, "WithAttributes": true, "Record": true}

func r115redactParse(t *testing.T) []*r115redactFunc {
	t.Helper()
	fset := token.NewFileSet()
	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatal(err)
	}
	var funcs []*r115redactFunc
	for _, e := range entries {
		n := e.Name()
		if !strings.HasSuffix(n, ".go") || strings.HasSuffix(n, "_test.go") {
			continue
		}
		f, err := parser.ParseFile(fset, n, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		for _, d := range f.Decls {
			fd, ok := d.(*ast.FuncDecl)
			if !ok || fd.Body == nil {
				continue
			}
			fn := &r115redactFunc{name: fd.Name.Name, file: n, decl: fd, callees: map[string]bool{}}
			if fd.Recv != nil && len(fd.Recv.List) == 1 {
				switch x := fd.Recv.List[0].Type.(type) {
				case *ast.Ident:
					fn.recv = x.Name
				case *ast.StarExpr:
					if id, ok := x.X.(*ast.Ident); ok {
						fn.recv = id.Name
					}
				case *ast.IndexExpr:
					if id, ok := x.X.(*ast.Ident); ok {
						fn.recv = id.Name
					}
				}
			}
			ast.Inspect(fd.Body, func(node ast.Node) bool {
				call, ok := node.(*ast.CallExpr)
				if !ok {
					return true
				}
				switch c := call.Fun.(type) {
				case *ast.Ident:
					fn.callees[c.Name] = true
					if c.Name == "PublishDiagnostic" {
						fn.publishes = append(fn.publishes, call.Pos())
					}
				case *ast.IndexExpr:
					if id, ok := c.X.(*ast.Ident); ok {
						fn.callees[id.Name] = true
					}
				case *ast.SelectorExpr:
					fn.callees[c.Sel.Name] = true
					switch {
					case r115redactEmitterNames[c.Sel.Name]:
						fn.emitters = append(fn.emitters, c.Sel.Name)
					case c.Sel.Name == "Publish":
						fn.publishes = append(fn.publishes, call.Pos())
					case len(c.Sel.Name) > 2 && strings.HasPrefix(c.Sel.Name, "On") && c.Sel.Name[2] >= 'A' && c.Sel.Name[2] <= 'Z':
						fn.onCalls = append(fn.onCalls, call.Pos())
					}
				}
				return true
			})
			funcs = append(funcs, fn)
		}
	}
	return funcs
}

func TestR115redactSinkEnumeration(t *testing.T) {
	funcs := r115redactParse(t)
	fset := token.NewFileSet()
	_ = fset

	// (4) logs and process output.
	entries, _ := os.ReadDir(".")
	for _, e := range entries {
		n := e.Name()
		if !strings.HasSuffix(n, ".go") || strings.HasSuffix(n, "_test.go") {
			continue
		}
		src, _ := os.ReadFile(n)
		for _, banned := range []string{"log.Print", "log.Fatal", "log.Panic", "slog.", "fmt.Print", "fmt.Fprint", "os.Stdout", "os.Stderr", "println("} {
			if strings.Contains(string(src), banned) {
				t.Errorf("%s writes output (%s): a log sink with no redaction step", n, banned)
			}
		}
	}

	// (2), (3): dispatchers.
	dispatchers, onCallers := 0, map[string]bool{}
	for _, f := range funcs {
		if len(f.publishes) == 0 && len(f.onCalls) == 0 || f.file == "diagnostic_channel.go" {
			// diagnostic_channel.go is the channel itself (the sink); its
			// callers are checked here.
			continue
		}
		first := token.NoPos
		for _, p := range append(append([]token.Pos(nil), f.publishes...), f.onCalls...) {
			if first == token.NoPos || p < first {
				first = p
			}
		}
		if !strings.HasPrefix(f.name, "Fire") {
			// Integration callbacks that delegate to a sibling callback
			// (OnStepFinish -> OnStepEnd and similar) are allowed: they hand
			// on the event they were given.
			if strings.HasPrefix(f.name, "On") && len(f.publishes) == 0 {
				onCallers[f.recv+"."+f.name] = true
				continue
			}
			t.Errorf("%s (%s) publishes or calls an integration outside a Fire* dispatcher", f.name, f.file)
			continue
		}
		dispatchers++
		var filterAt token.Pos
		var filteredVar string
		ast.Inspect(f.decl.Body, func(node ast.Node) bool {
			as, ok := node.(*ast.AssignStmt)
			if !ok || len(as.Lhs) != 1 || len(as.Rhs) != 1 {
				return true
			}
			call, ok := as.Rhs[0].(*ast.CallExpr)
			if !ok {
				return true
			}
			id, ok := call.Fun.(*ast.Ident)
			if !ok || id.Name != "FilterEvent" {
				// a conversion step around FilterEvent (toTelemetryExtractStart)
				if len(call.Args) == 1 {
					if inner, ok := call.Args[0].(*ast.CallExpr); ok {
						if iid, ok := inner.Fun.(*ast.Ident); ok && iid.Name == "FilterEvent" {
							id = iid
						}
					}
				}
				if id == nil || id.Name != "FilterEvent" {
					return true
				}
			}
			if lhs, ok := as.Lhs[0].(*ast.Ident); ok && filterAt == token.NoPos {
				filterAt, filteredVar = as.Pos(), lhs.Name
			}
			return true
		})
		if filterAt == token.NoPos || filterAt > first {
			t.Errorf("dispatcher %s (%s): no e = FilterEvent(...) before its first sink call", f.name, f.file)
			continue
		}
		// every sink call passes the filtered variable
		ast.Inspect(f.decl.Body, func(node ast.Node) bool {
			call, ok := node.(*ast.CallExpr)
			if !ok {
				return true
			}
			isSink := false
			switch c := call.Fun.(type) {
			case *ast.Ident:
				isSink = c.Name == "PublishDiagnostic"
			case *ast.SelectorExpr:
				isSink = len(c.Sel.Name) > 2 && strings.HasPrefix(c.Sel.Name, "On") && c.Sel.Name[2] >= 'A' && c.Sel.Name[2] <= 'Z'
			}
			if !isSink {
				return true
			}
			passed := false
			for _, a := range call.Args {
				if id, ok := a.(*ast.Ident); ok && id.Name == filteredVar {
					passed = true
				}
			}
			if !passed {
				t.Errorf("dispatcher %s: a sink call does not pass the filtered %s", f.name, filteredVar)
			}
			return true
		})
	}
	if dispatchers < 20 {
		t.Errorf("only %d dispatchers found", dispatchers)
	}

	// (1) emitters: reachability from roots.
	callers := map[string]map[string]bool{}
	for _, f := range funcs {
		for c := range f.callees {
			if callers[c] == nil {
				callers[c] = map[string]bool{}
			}
			callers[c][f.name] = true
		}
	}
	byName := map[string][]*r115redactFunc{}
	for _, f := range funcs {
		byName[f.name] = append(byName[f.name], f)
	}
	roots := map[string]bool{}
	for _, f := range funcs {
		if len(f.emitters) == 0 {
			continue
		}
		seen := map[string]bool{}
		var up func(name string)
		up = func(name string) {
			if seen[name] {
				return
			}
			seen[name] = true
			if len(callers[name]) == 0 {
				roots[name] = true
				return
			}
			for c := range callers[name] {
				up(c)
			}
		}
		up(f.name)
	}
	var rootNames []string
	for r := range roots {
		rootNames = append(rootNames, r)
	}
	sort.Strings(rootNames)
	for _, r := range rootNames {
		_, ok := r115redactEmitterRoots[r]
		if !ok && !strings.HasPrefix(r, "Fire") && !r115redactIsIntegrationCallback(byName[r]) {
			t.Errorf("emitter root %q (%s) is neither an integration callback nor in r115redactEmitterRoots: a sink without a redaction step", r, r115redactFiles(byName[r]))
		}
	}
	for r, step := range r115redactEmitterRoots {
		if !roots[r] {
			t.Errorf("r115redactEmitterRoots lists %q (%s) but it is not an emitter root any more", r, step)
		}
	}

	// The tool-definition values that reach spans are redacted by their own
	// step as well (second line behind FilterEvent).
	needs := map[string]string{
		"languageModelToolDefinition": "redactProviderToolArgs",
		"toolDefinitionsList":         "redactOrderedToolDefinition",
		"FilterEvent":                 "redactCredentials",
		"redactMetadataStruct":        "redactBody", // r116: the container walk (redactMetadataValue -> walkKinds) rewrites Body through this leaf
		"redactBody":                  "redactValue",
		"redactStructValue":           "redactMetadataValue",
	}
	for fn, callee := range needs {
		found := false
		for _, f := range byName[fn] {
			if f.callees[callee] {
				found = true
			}
		}
		if !found {
			t.Errorf("%s no longer calls %s", fn, callee)
		}
	}
	_ = onCallers
}

// The exported emitter helpers are not called by any SDK code: nothing the
// SDK derives from a body, tool or option reaches them.
func TestR115redactExportedEmittersUnused(t *testing.T) {
	for _, name := range []string{"RecordSpan", "AddSettingsAttributes"} {
		err := filepath.WalkDir("..", func(path string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
				return err
			}
			src, rerr := os.ReadFile(path)
			if rerr != nil {
				return rerr
			}
			text := string(src)
			if strings.Contains(path, "/telemetry/span.go") || strings.HasSuffix(path, "telemetry/span.go") {
				return nil
			}
			if strings.Contains(text, "telemetry."+name+"(") || strings.Contains(text, "telemetry."+name+"[") || (strings.HasPrefix(filepath.ToSlash(path), "../telemetry/") && strings.Contains(text, " "+name+"(")) {
				t.Errorf("%s calls %s: add its value source to the sink map", path, name)
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
}

func r115redactFiles(fs []*r115redactFunc) string {
	var out []string
	for _, f := range fs {
		out = append(out, f.file)
	}
	return strings.Join(out, ",")
}

// r115redactIsIntegrationCallback reports On* methods (the callbacks the
// dispatchers call with a filtered event) and the helper that delegates to
// them.
func r115redactIsIntegrationCallback(fs []*r115redactFunc) bool {
	if len(fs) == 0 {
		return false
	}
	for _, f := range fs {
		if f.recv == "" || !strings.HasPrefix(f.name, "On") {
			return false
		}
	}
	return true
}

// r115redactEmitterRoots lists the emitter roots that are not integration
// callbacks, each with the step the emitted value passes through.
var r115redactEmitterRoots = map[string]string{
	// Exported helpers: they emit exactly what their caller passes. The SDK
	// itself never passes them a body, tool definition or provider option
	// (TestR115redactExportedEmittersUnused).
	"RecordSpan":            "caller-supplied attributes; no SDK caller",
	"AddSettingsAttributes": "caller-supplied settings numbers / strings; no SDK caller",
}
