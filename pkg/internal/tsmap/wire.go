package tsmap

import (
	"fmt"
	"go/ast"
	gotoken "go/token"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

// WireInfo says what the Go replay suite of a TS package skips, read from the
// tsfixture.WireSuite literals in pkg/providers.
type WireInfo struct {
	SkipLanguage bool            // language-model calls are covered elsewhere
	SkipStream   bool            // tests that stream are skipped
	Skip         map[string]bool // Skip keys: a test name, or "~" + a substring
	// LanguageResults: the suite compares what language models return; without
	// it a language call is replayed for its request only.
	LanguageResults bool
	// SkipResults keys: tests whose results are not compared.
	SkipResults map[string]bool
	// SkipModel is the static reading of the suite's SkipModel function (nil
	// when it has none): it reports whether a model's calls are skipped.
	SkipModel func(WireCall) bool
	// ExactError: tests whose recorded error is compared by its wording; any
	// other test that expects an error only needs Go to fail.
	ExactError map[string]bool
	// Driver is the Go test that replays the registry suites; Drivers names the
	// test that replays one recording where it differs (RunWire call sites).
	Driver  string
	Drivers map[string]string
}

// ReasonErrorNotCompared is the NotReplayed reason of a test that expects an
// error whose wording the suite does not compare (only ExactError tests do).
const ReasonErrorNotCompared = "error-not-compared: the recorded error is not compared, Go only has to fail"

// WireKind is the kind of a recorded call, as tsfixture.WireKind names it:
// "" is a call the replay cannot run.
func WireKind(c WireCall) string {
	cls := c.Cls
	switch {
	case c.Method == "doEmbed":
		return "embed"
	case c.Method == "doRerank":
		return "rerank"
	case c.Method == "doDecide":
		return "decide"
	case c.Method == "doExtract":
		return "extract"
	case c.Method == "doStartBatch" || c.Method == "doGetBatchStatus" || c.Method == "doGetBatchResults" || c.Method == "doCancelBatch":
		return "batch"
	case (c.Method == "doStart" || c.Method == "doStatus") && strings.Contains(cls, "Video"):
		return "video"
	case c.Method == "doGenerate" || c.Method == "doStream":
		switch {
		case strings.Contains(cls, "Image"):
			return "image"
		case strings.Contains(cls, "Speech") && !strings.Contains(cls, "Translation"):
			return "speech"
		case strings.Contains(cls, "Transcription") && c.Method == "doGenerate":
			return "transcription"
		case strings.Contains(cls, "Video"):
			return "video"
		case strings.Contains(cls, "Language") || strings.Contains(cls, "Chat") || strings.Contains(cls, "Responses"):
			return "language"
		}
	}
	return ""
}

// NotReplayed says why the Go suite does not fully replay a recorded test
// ("" when it does): the recording has no model call or HTTP exchange, is a
// controlled stream, is in the suite's Skip list, has a call the replay does
// not support, a model the suite's SkipModel skips, a language-only test of a
// suite that skips language models or does not compare language results, a
// streaming test the suite skips, or is in SkipResults (request only).
func (w WireInfo) NotReplayed(e WireEntry) string {
	if !e.Replayable {
		return "no replayable call or HTTP exchange"
	}
	if e.Controlled {
		return "controlled stream"
	}
	for k := range w.Skip {
		if k == e.Test || (strings.HasSuffix(k, "*") && strings.HasPrefix(e.Test, strings.TrimSuffix(k, "*"))) ||
			(strings.HasPrefix(k, "~") && strings.Contains(e.Test, k[1:])) {
			return "in the suite's Skip list"
		}
	}
	anyStream, allLang := false, true
	for _, c := range e.Calls {
		if WireKind(c) == "" {
			return "unsupported call " + c.Method + " on " + c.Cls
		}
		if w.SkipModel != nil && w.SkipModel(c) {
			return "model skipped by the suite's SkipModel"
		}
		if c.Method == "doStream" {
			anyStream = true
		}
		if WireKind(c) != "language" {
			allLang = false
		}
	}
	if w.SkipLanguage && allLang {
		return "the suite skips language models"
	}
	if w.SkipStream && anyStream {
		return "the suite skips streaming tests"
	}
	if e.HasError && !w.ExactError[e.Test] {
		return ReasonErrorNotCompared
	}
	if w.SkipResults[e.Test] {
		return "request only: the suite does not compare this test's results"
	}
	if !w.LanguageResults && allLang && len(e.Calls) > 0 {
		return "request only: the suite does not compare language results"
	}
	return ""
}

// Replays reports whether the Go suite fully replays the recorded test.
func (w WireInfo) Replays(e WireEntry) bool { return w.NotReplayed(e) == "" }

func isWireSuiteType(e ast.Expr) bool {
	sel, ok := e.(*ast.SelectorExpr)
	return ok && sel.Sel.Name == "WireSuite"
}

func strLit(e ast.Expr) (string, bool) {
	b, ok := e.(*ast.BasicLit)
	if !ok || b.Kind != gotoken.STRING {
		return "", false
	}
	s, err := strconv.Unquote(b.Value)
	return s, err == nil
}

func suiteInfo(c *ast.CompositeLit) WireInfo {
	w := WireInfo{Skip: map[string]bool{}}
	for _, el := range c.Elts {
		kv, ok := el.(*ast.KeyValueExpr)
		if !ok {
			continue
		}
		key, _ := kv.Key.(*ast.Ident)
		if key == nil {
			continue
		}
		switch key.Name {
		case "SkipLanguage":
			if id, ok := kv.Value.(*ast.Ident); ok && id.Name == "true" {
				w.SkipLanguage = true
			}
		case "LanguageResults":
			if id, ok := kv.Value.(*ast.Ident); ok && id.Name == "true" {
				w.LanguageResults = true
			}
		case "SkipResults":
			if m, ok := kv.Value.(*ast.CompositeLit); ok {
				for _, e := range m.Elts {
					if kv2, ok := e.(*ast.KeyValueExpr); ok {
						if s, ok := strLit(kv2.Key); ok {
							if w.SkipResults == nil {
								w.SkipResults = map[string]bool{}
							}
							w.SkipResults[s] = true
						}
					}
				}
			}
		case "ExactError":
			if m, ok := kv.Value.(*ast.CompositeLit); ok {
				for _, e := range m.Elts {
					if kv2, ok := e.(*ast.KeyValueExpr); ok {
						if s, ok := strLit(kv2.Key); ok {
							if w.ExactError == nil {
								w.ExactError = map[string]bool{}
							}
							w.ExactError[s] = true
						}
					}
				}
			}
		case "SkipModel":
			if fl, ok := kv.Value.(*ast.FuncLit); ok {
				w.SkipModel = evalSkipModel(fl)
			}
		case "SkipStream":
			if s, ok := strLit(kv.Value); ok && s != "" {
				w.SkipStream = true
			}
		case "Skip":
			if m, ok := kv.Value.(*ast.CompositeLit); ok {
				for _, e := range m.Elts {
					if kv2, ok := e.(*ast.KeyValueExpr); ok {
						if s, ok := strLit(kv2.Key); ok {
							w.Skip[s] = true
						}
					}
				}
			}
		}
	}
	return w
}

func (w *WireInfo) merge(o WireInfo) {
	w.SkipLanguage = w.SkipLanguage || o.SkipLanguage
	w.SkipStream = w.SkipStream || o.SkipStream
	w.LanguageResults = w.LanguageResults || o.LanguageResults
	if o.SkipModel != nil {
		prev := w.SkipModel
		w.SkipModel = func(c WireCall) bool { return o.SkipModel(c) || (prev != nil && prev(c)) }
	}
	for k := range o.ExactError {
		if w.ExactError == nil {
			w.ExactError = map[string]bool{}
		}
		w.ExactError[k] = true
	}
	for k := range o.SkipResults {
		if w.SkipResults == nil {
			w.SkipResults = map[string]bool{}
		}
		w.SkipResults[k] = true
	}
	if w.Skip == nil {
		w.Skip = map[string]bool{}
	}
	for k := range o.Skip {
		w.Skip[k] = true
	}
}

// WireSuites reads the replay suites of pkg/providers: the wireSuites
// registry (map literal and assignments) and every tsfixture.RunWire call
// that names a testdata/tswire recording (see wire_resolve.go for the call
// shapes that are followed). Files that a default Linux run does not build are
// ignored: their suites do not run. A RunWire call the reader cannot follow is
// an error, so a new call shape cannot silently lose credit.
func WireSuites(goRoot string) (map[string]WireInfo, error) {
	out, unresolved, err := WireSuitesChecked(goRoot)
	if err != nil {
		return nil, err
	}
	if len(unresolved) > 0 {
		return nil, fmt.Errorf("%d RunWire call site(s) the reader cannot follow (their recordings would get no credit):\n  %s", len(unresolved), strings.Join(unresolved, "\n  "))
	}
	return out, nil
}

// WireSuitesChecked is WireSuites that returns the call sites it cannot
// follow ("file:line: why") instead of failing; such a call credits nothing.
func WireSuitesChecked(goRoot string) (map[string]WireInfo, []string, error) {
	out := map[string]WireInfo{}
	put := func(pkg string, w WireInfo, recording, driver string) {
		cur := out[pkg]
		if _, seen := out[pkg]; !seen {
			cur = WireInfo{Skip: map[string]bool{}, Drivers: map[string]string{}}
		}
		cur.merge(w)
		if recording != "" {
			cur.Drivers[recording] = driver
		} else if cur.Driver == "" {
			cur.Driver = driver
		}
		out[pkg] = cur
	}
	var files []string
	for _, pat := range []string{"pkg/providers/*wire*_test.go", "pkg/providers/*/*wire*_test.go", "pkg/providers/*/*/*wire*_test.go"} {
		m, err := filepath.Glob(filepath.Join(goRoot, pat))
		if err != nil {
			return nil, nil, err
		}
		files = append(files, m...)
	}
	var built []string
	for _, p := range files {
		if ok, _ := linuxContext.MatchFile(filepath.Dir(p), filepath.Base(p)); ok {
			built = append(built, p)
		}
	}
	groups, names, fset, err := parseWireGroups(goRoot, built)
	if err != nil {
		return nil, nil, err
	}
	var keys []string
	for k := range groups {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var unresolved []string
	for _, k := range keys {
		fs := groups[k]
		sort.Slice(fs, func(i, j int) bool { return names[fs[i]] < names[fs[j]] })
		g := newWireGroup(fset, fs)
		for _, f := range fs {
			p := names[f]
			rel, _ := filepath.Rel(goRoot, p)
			rel = filepath.ToSlash(rel)
			// the generic driver of the registry suites
			generic := ""
			for _, d := range f.Decls {
				if fd, ok := d.(*ast.FuncDecl); ok && fd.Recv == nil && fd.Name.Name == "TestTSWire" {
					generic = rel + ":TestTSWire"
				}
			}
			if generic == "" {
				generic = "pkg/providers/ts_wire_test.go:TestTSWire"
			}
			// the registry: "pkg": {...} inside the wireSuites map literal, and
			// wireSuites["pkg"] = tsfixture.WireSuite{...}
			ast.Inspect(f, func(n ast.Node) bool {
				switch x := n.(type) {
				case *ast.KeyValueExpr:
					if c, ok := x.Value.(*ast.CompositeLit); ok && (c.Type == nil || isWireSuiteType(c.Type)) {
						if pkg, ok := strLit(x.Key); ok && len(c.Elts) > 0 && looksLikeSuite(c) {
							put(pkg, suiteInfo(c), "", "pkg/providers/ts_wire_test.go:TestTSWire")
						}
					}
				case *ast.AssignStmt:
					if len(x.Lhs) == 1 && len(x.Rhs) == 1 {
						if ix, ok := x.Lhs[0].(*ast.IndexExpr); ok {
							if id, ok := ix.X.(*ast.Ident); ok && id.Name == "wireSuites" {
								if c, ok := x.Rhs[0].(*ast.CompositeLit); ok {
									if pkg, ok := strLit(ix.Index); ok {
										put(pkg, suiteInfo(c), "", "pkg/providers/ts_wire_test.go:TestTSWire")
									}
								}
							}
						}
					}
				}
				return true
			})
			// tsfixture.RunWire(t, <recording>, <suite>)
			runWireCalls(f, func(call *ast.CallExpr, ranges []*ast.RangeStmt, fn string) {
				driver := rel + ":" + fn
				if fn == "" {
					driver = generic
				}
				calls, why := g.resolveRunWire(call, ranges, filepath.Dir(p))
				if why != "" {
					unresolved = append(unresolved, unresolvedText(rel, fset, call.Pos(), why))
					return
				}
				for _, c := range calls {
					if c.suite.registry {
						continue // credited through the wireSuites entries
					}
					pkg, _, _ := strings.Cut(strings.TrimSuffix(c.recording, ".jsonl.gz"), "__")
					put(pkg, suiteInfo(c.suite.lit), c.recording, driver)
				}
			})
		}
	}
	return out, unresolved, nil
}

// looksLikeSuite tells a wireSuites map entry from other keyed composite
// literals: it has at least one WireSuite field name as a key.
func looksLikeSuite(c *ast.CompositeLit) bool {
	for _, el := range c.Elts {
		if kv, ok := el.(*ast.KeyValueExpr); ok {
			if id, ok := kv.Key.(*ast.Ident); ok {
				switch id.Name {
				case "Provider", "Language", "LanguageResults", "RootBase", "Skip", "SkipResults", "SkipLanguage", "SkipStream", "ProviderTool", "RawSchemas", "ReplayNoHTTPErrors", "SkipModel":
					return true
				}
			}
		}
	}
	return false
}

// evalSkipModel reads a suite's SkipModel function literal: a sequence of
// `if <cond> { return "reason" }` statements whose conditions are built from
// ==, !=, &&, ||, ! over m.Cls / m.Provider / m.ModelID and string literals,
// and strings.HasPrefix / HasSuffix / Contains of those fields. A function
// of any other shape is read as skipping every model (the safe direction:
// the rows are not counted as replayed).
func evalSkipModel(fl *ast.FuncLit) func(WireCall) bool {
	type rule struct {
		cond ast.Expr
	}
	var rules []rule
	ok := true
	for _, st := range fl.Body.List {
		switch x := st.(type) {
		case *ast.IfStmt:
			if x.Else != nil || x.Init != nil || len(x.Body.List) != 1 || !returnsNonEmpty(x.Body.List[0]) {
				ok = false
				continue
			}
			rules = append(rules, rule{x.Cond})
		case *ast.ReturnStmt: // the final `return ""`
			if !returnsEmpty(x) {
				ok = false
			}
		default:
			ok = false
		}
	}
	if !ok {
		return func(WireCall) bool { return true }
	}
	return func(c WireCall) bool {
		for _, r := range rules {
			v, good := evalCond(r.cond, c)
			if !good {
				return true
			}
			if v {
				return true
			}
		}
		return false
	}
}

func returnsNonEmpty(st ast.Stmt) bool {
	r, ok := st.(*ast.ReturnStmt)
	if !ok || len(r.Results) != 1 {
		return false
	}
	s, ok := strLit(r.Results[0])
	return ok && s != ""
}

func returnsEmpty(r *ast.ReturnStmt) bool {
	if len(r.Results) != 1 {
		return false
	}
	s, ok := strLit(r.Results[0])
	return ok && s == ""
}

func fieldOf(e ast.Expr, c WireCall) (string, bool) {
	sel, ok := e.(*ast.SelectorExpr)
	if !ok {
		return "", false
	}
	switch sel.Sel.Name {
	case "Cls":
		return c.Cls, true
	case "Provider":
		return c.Provider, true
	case "ModelID":
		return c.ModelID, true
	}
	return "", false
}

// evalCond evaluates the condition of a SkipModel rule; ok is false for a
// construct it does not read.
func evalCond(e ast.Expr, c WireCall) (v, ok bool) {
	switch x := e.(type) {
	case *ast.ParenExpr:
		return evalCond(x.X, c)
	case *ast.UnaryExpr:
		if x.Op != gotoken.NOT {
			return false, false
		}
		v, ok := evalCond(x.X, c)
		return !v, ok
	case *ast.BinaryExpr:
		switch x.Op {
		case gotoken.LAND, gotoken.LOR:
			l, ok1 := evalCond(x.X, c)
			r, ok2 := evalCond(x.Y, c)
			if !ok1 || !ok2 {
				return false, false
			}
			if x.Op == gotoken.LAND {
				return l && r, true
			}
			return l || r, true
		case gotoken.EQL, gotoken.NEQ:
			f, ok1 := fieldOf(x.X, c)
			lit, ok2 := strLit(x.Y)
			if !ok1 || !ok2 {
				return false, false
			}
			return (f == lit) == (x.Op == gotoken.EQL), true
		}
	case *ast.CallExpr:
		sel, ok := x.Fun.(*ast.SelectorExpr)
		if !ok || len(x.Args) != 2 {
			return false, false
		}
		if id, ok := sel.X.(*ast.Ident); !ok || id.Name != "strings" {
			return false, false
		}
		f, ok1 := fieldOf(x.Args[0], c)
		lit, ok2 := strLit(x.Args[1])
		if !ok1 || !ok2 {
			return false, false
		}
		switch sel.Sel.Name {
		case "HasPrefix":
			return strings.HasPrefix(f, lit), true
		case "HasSuffix":
			return strings.HasSuffix(f, lit), true
		case "Contains":
			return strings.Contains(f, lit), true
		}
	}
	return false, false
}
