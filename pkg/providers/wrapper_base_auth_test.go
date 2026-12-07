package providers_test

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"testing"
)

const providersImportPrefix = "github.com/digitallysavvy/go-ai/pkg/providers/"

// baseAuthRule is what a wrapper must state when it builds a provider or model
// of a base provider from that provider's Config.
type baseAuthRule struct {
	// fields are the Config fields of which the wrapper must set one: the
	// field NoAPIKey to the constant true, or APIKeyEnvVar to a non-empty
	// string that is not the base vendor's own variable. An empty list means
	// the base Config has no field that refuses the environment fallback, so
	// no wrapper may call it until one exists.
	fields []string
	// envVars are the base vendor's variables (APIKeyEnvVar must not name one).
	envVars []string
	// readsNoEnv: the base package reads no credential variable at all, so a
	// wrapper call needs no statement (checked on the base's source).
	readsNoEnv bool
}

// baseAuthRules classifies every provider package whose exported constructor
// (a function with a parameter of the type Config) a wrapper package calls.
// A call into a package that is not listed fails: classify it here first.
var baseAuthRules = map[string]baseAuthRule{
	"openai":        {fields: []string{"NoAPIKey", "APIKeyEnvVar"}, envVars: []string{"OPENAI_API_KEY"}},
	"anthropic":     {fields: []string{"NoAPIKey"}, envVars: []string{"ANTHROPIC_API_KEY"}},
	"deepseek":      {fields: []string{"NoAPIKey"}, envVars: []string{"DEEPSEEK_API_KEY"}},
	"google":        {fields: nil, envVars: []string{"GOOGLE_GENERATIVE_AI_API_KEY"}},
	"xai":           {fields: nil, envVars: []string{"XAI_API_KEY"}},
	"gemini":        {readsNoEnv: true},
	"openresponses": {readsNoEnv: true},
}

// wrapperCallAllowed lists calls whose config the static check cannot resolve,
// key = "<file>:<function>", each with the reason and the behaviour test that
// proves the base vendor's variable is not forwarded (none today: the Azure
// deserialisers decode into a variable and set NoAPIKey after decoding). A row
// that matches nothing fails.
var wrapperCallAllowed = map[string]string{}

type baseInfo struct {
	pkg     string          // directory below pkg/providers, "openai"
	ctors   map[string]int  // exported function -> index of its Config parameter
	methods map[string]int  // exported method name -> index of its Config parameter
	fields  map[string]bool // fields of the Config struct
	dirPath string
}

// loadBases parses every provider package below root and records, per package,
// the exported functions with a parameter of the type Config (the
// constructors of a provider or model from a Config, found with go/ast so a
// new one is picked up) and the fields of its Config struct.
func loadBases(t *testing.T, root string) map[string]*baseInfo {
	t.Helper()
	out := map[string]*baseInfo{}
	fset := token.NewFileSet()
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if d.IsDir() {
			if d.Name() == "testdata" || d.Name() == ".scratch" {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		file, err := parser.ParseFile(fset, path, nil, 0)
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(root, filepath.Dir(path))
		rel = filepath.ToSlash(rel)
		bi := out[rel]
		if bi == nil {
			bi = &baseInfo{pkg: rel, ctors: map[string]int{}, methods: map[string]int{}, fields: map[string]bool{}, dirPath: filepath.Dir(path)}
			out[rel] = bi
		}
		for _, decl := range file.Decls { // type aliases of Config first
			if gd, ok := decl.(*ast.GenDecl); ok {
				for _, sp := range gd.Specs {
					if ts, ok := sp.(*ast.TypeSpec); ok && ts.Assign.IsValid() && isConfigType(ts.Type) {
						configAliases[rel+"."+ts.Name.Name] = true
					}
				}
			}
		}
		for _, decl := range file.Decls {
			switch dd := decl.(type) {
			case *ast.FuncDecl:
				if !dd.Name.IsExported() || dd.Type.Params == nil {
					continue
				}
				idx := 0
				for _, f := range dd.Type.Params.List {
					n := len(f.Names)
					if n == 0 {
						n = 1
					}
					if isConfigTypeIn(f.Type, rel) {
						if dd.Recv != nil {
							bi.methods[dd.Name.Name] = idx
						} else {
							bi.ctors[dd.Name.Name] = idx
						}
					}
					idx += n
				}
			case *ast.GenDecl:
				for _, sp := range dd.Specs {
					ts, ok := sp.(*ast.TypeSpec)
					if !ok || ts.Name.Name != "Config" {
						continue
					}
					if st, ok := ts.Type.(*ast.StructType); ok {
						for _, f := range st.Fields.List {
							for _, n := range f.Names {
								bi.fields[n.Name] = true
							}
						}
					}
				}
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	for k, bi := range out {
		if len(bi.ctors) == 0 && len(bi.methods) == 0 {
			delete(out, k)
		}
	}
	return out
}

// configAliases holds "<dir>.<Name>" of every `type Name = Config`.
var configAliases = map[string]bool{}

// isConfigTypeIn is isConfigType that also accepts an alias of Config declared
// in the same package (aliases are read before the functions of the file; one
// declared in a later file is seen on the next load).
func isConfigTypeIn(e ast.Expr, dir string) bool {
	if star, ok := e.(*ast.StarExpr); ok {
		e = star.X
	}
	id, ok := e.(*ast.Ident)
	return ok && (id.Name == "Config" || configAliases[dir+"."+id.Name])
}

func isConfigType(e ast.Expr) bool {
	if star, ok := e.(*ast.StarExpr); ok {
		e = star.X
	}
	id, ok := e.(*ast.Ident)
	return ok && id.Name == "Config"
}

// wrapperScan is the result of one scan.
type wrapperScan struct {
	violations []string
	allowUsed  map[string]bool
	calls      map[string]int // base package -> calls seen
}

// scanWrapperCalls checks every non-test file below root: a call of an
// exported constructor of another provider package (see loadBases) must state
// where the credential comes from, as the base's baseAuthRule says.
func scanWrapperCalls(t *testing.T, root string, bases map[string]*baseInfo) wrapperScan {
	t.Helper()
	res := wrapperScan{allowUsed: map[string]bool{}, calls: map[string]int{}}
	fset := token.NewFileSet()
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if d.IsDir() {
			if d.Name() == "testdata" || d.Name() == ".scratch" {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		file, err := parser.ParseFile(fset, path, nil, 0)
		if err != nil {
			return err
		}
		ownDir, _ := filepath.Rel(root, filepath.Dir(path))
		ownDir = filepath.ToSlash(ownDir)
		rel, _ := filepath.Rel(root, path)
		rel = filepath.ToSlash(rel)

		aliases := map[string]*baseInfo{}
		for _, imp := range file.Imports {
			unq, _ := strconv.Unquote(imp.Path.Value)
			dir, ok := strings.CutPrefix(unq, providersImportPrefix)
			if !ok || dir == ownDir {
				continue
			}
			bi := bases[dir]
			if bi == nil {
				continue
			}
			name := filepath.Base(dir)
			if imp.Name != nil {
				name = imp.Name.Name
			}
			if name == "." {
				res.violations = append(res.violations, fset.Position(imp.Pos()).String()+": dot import of "+dir+" hides its constructors from this check; import it by name")
				continue
			}
			if name == "_" {
				continue
			}
			aliases[name] = bi
		}
		if len(aliases) == 0 {
			return nil
		}
		for _, decl := range file.Decls {
			var body ast.Node = decl
			fnName := "<package level>"
			var fnBody *ast.BlockStmt
			if fn, ok := decl.(*ast.FuncDecl); ok {
				if fn.Body == nil {
					continue
				}
				fnName, fnBody, body = fn.Name.Name, fn.Body, fn.Body
			}
			res.scanNode(fset, body, fnBody, rel, fnName, aliases)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return res
}

func (res *wrapperScan) scanNode(fset *token.FileSet, node ast.Node, fnBody *ast.BlockStmt, rel, fnName string, aliases map[string]*baseInfo) {
	calleeSels := map[*ast.SelectorExpr]*ast.CallExpr{}
	ast.Inspect(node, func(n ast.Node) bool {
		if call, ok := n.(*ast.CallExpr); ok {
			if sel, ok := call.Fun.(*ast.SelectorExpr); ok {
				calleeSels[sel] = call
			}
		}
		return true
	})
	ast.Inspect(node, func(n ast.Node) bool {
		sel, ok := n.(*ast.SelectorExpr)
		if !ok {
			return true
		}
		var bi *baseInfo
		if id, ok := sel.X.(*ast.Ident); ok {
			bi = aliases[id.Name]
		}
		argIdx, isCtor := 0, false
		if bi != nil {
			argIdx, isCtor = bi.ctors[sel.Sel.Name]
		}
		if !isCtor {
			// A method of a base provider that takes a Config (the receiver type is
			// not resolved: any method of that name in a file importing the base).
			for _, b := range aliases {
				if i, ok := b.methods[sel.Sel.Name]; ok && bi == nil {
					bi, argIdx, isCtor = b, i, true
				}
			}
		}
		if !isCtor {
			return true
		}
		pos := fset.Position(sel.Pos()).String()
		call := calleeSels[sel]
		if call == nil {
			res.violations = append(res.violations, pos+": "+bi.pkg+"."+sel.Sel.Name+" is used as a function value; call it directly so its Config can be checked")
			return true
		}
		res.calls[bi.pkg]++
		rule, classified := baseAuthRules[bi.pkg]
		if !classified {
			res.violations = append(res.violations, pos+": "+bi.pkg+"."+sel.Sel.Name+" builds a provider from a Config but "+bi.pkg+" has no row in baseAuthRules; classify the base first")
			return true
		}
		if rule.readsNoEnv {
			return true
		}
		if len(rule.fields) == 0 {
			res.violations = append(res.violations, pos+": "+bi.pkg+"."+sel.Sel.Name+": the "+bi.pkg+" Config has no NoAPIKey / APIKeyEnvVar field, so a wrapper cannot refuse the "+strings.Join(rule.envVars, "/")+" fallback; add NoAPIKey to it first")
			return true
		}
		for _, f := range rule.fields {
			if !bi.fields[f] {
				res.violations = append(res.violations, pos+": baseAuthRules says "+bi.pkg+".Config has the field "+f+" but it does not")
			}
		}
		if argIdx >= len(call.Args) {
			res.violations = append(res.violations, pos+": cannot find the Config argument of "+bi.pkg+"."+sel.Sel.Name)
			return true
		}
		ok2, resolved := configStatesAuthSource(call.Args[argIdx], fnBody, rule)
		if ok2 {
			return true
		}
		key := rel + ":" + fnName
		if !resolved {
			if _, allowed := wrapperCallAllowed[key]; allowed {
				res.allowUsed[key] = true
				return true
			}
		}
		res.violations = append(res.violations, pos+": "+bi.pkg+"."+sel.Sel.Name+" must be given a Config that sets "+strings.Join(rule.fields, " or ")+
			" (NoAPIKey: true, or APIKeyEnvVar naming the wrapper's own variable), so "+strings.Join(rule.envVars, "/")+" is never sent to another service, on every path including a restore from stored data; an APIKey / APIKeyFunc alone is not enough")
		return true
	})
}

// authState is the statically known state of a Config.
type authState struct {
	noAPIKey bool
	envVar   string // APIKeyEnvVar literal ("" unknown or empty)
	envVarEx bool   // APIKeyEnvVar set to a non-literal expression
	known    bool   // some literal or assignment was seen
}

func (a *authState) setField(field string, v ast.Expr) {
	switch field {
	case "NoAPIKey":
		id, ok := v.(*ast.Ident)
		a.noAPIKey = ok && id.Name == "true"
		a.known = true
	case "APIKeyEnvVar":
		if bl, ok := v.(*ast.BasicLit); ok && bl.Kind == token.STRING {
			a.envVar, _ = strconv.Unquote(bl.Value)
			a.envVarEx = false
		} else {
			a.envVar, a.envVarEx = "", true
		}
		a.known = true
	}
}

func (a *authState) setLit(lit *ast.CompositeLit) {
	*a = authState{known: true}
	for _, elt := range lit.Elts {
		if kv, ok := elt.(*ast.KeyValueExpr); ok {
			if key, ok := kv.Key.(*ast.Ident); ok {
				a.setField(key.Name, kv.Value)
			}
		}
	}
}

func (a authState) satisfies(rule baseAuthRule) bool {
	// APIKeyEnvVar naming the base vendor's own variable sends the base key
	// whatever else is set (the base constructors reject it at run time too).
	for _, e := range rule.envVars {
		if a.envVar == e {
			return false
		}
	}
	for _, f := range rule.fields {
		switch f {
		case "NoAPIKey":
			if a.noAPIKey {
				return true
			}
		case "APIKeyEnvVar":
			if a.envVarEx {
				return true
			}
			if a.envVar != "" {
				own := false
				for _, e := range rule.envVars {
					own = own || a.envVar == e
				}
				if !own {
					return true
				}
			}
		}
	}
	return false
}

// configStatesAuthSource reports whether the Config argument ends up with a
// stated credential source. A composite literal is read directly. A variable
// is followed through its literal and the assignments to its fields in source
// order; an assignment inside a branch or loop does not count as stating the
// source (a later unconditional assignment of false does undo it). resolved is
// false for a variable the function does not build (a parameter, a var filled
// by json.Unmarshal without any field assignment).
func configStatesAuthSource(arg ast.Expr, body *ast.BlockStmt, rule baseAuthRule) (ok, resolved bool) {
	switch e := arg.(type) {
	case *ast.CompositeLit:
		var st authState
		st.setLit(e)
		return st.satisfies(rule), true
	case *ast.Ident:
		if body == nil {
			return false, false
		}
		var st authState
		found := false
		var visit func(n ast.Node, conditional bool)
		visit = func(n ast.Node, conditional bool) {
			ast.Inspect(n, func(m ast.Node) bool {
				if m == nil || m == n {
					return true
				}
				switch x := m.(type) {
				case *ast.IfStmt, *ast.ForStmt, *ast.RangeStmt, *ast.SwitchStmt, *ast.TypeSwitchStmt, *ast.SelectStmt, *ast.FuncLit:
					visit(m, true)
					return false
				case *ast.AssignStmt:
					assignInto(x, e.Name, &st, &found, conditional)
				case *ast.ValueSpec:
					specInto(x, e.Name, &st, &found)
				}
				return true
			})
		}
		visit(body, false)
		return st.satisfies(rule), found
	}
	return false, false
}

func assignInto(x *ast.AssignStmt, name string, st *authState, found *bool, conditional bool) {
	if len(x.Rhs) == 1 && len(x.Lhs) > 1 { // cfg, err := f()
		for _, lhs := range x.Lhs {
			if l, ok := lhs.(*ast.Ident); ok && l.Name == name {
				*found = true
				*st = authState{}
			}
		}
		return
	}
	for i, lhs := range x.Lhs {
		if i >= len(x.Rhs) {
			continue
		}
		switch l := lhs.(type) {
		case *ast.Ident: // cfg := openai.Config{...} / cfg = ...
			if l.Name == name {
				*found = true
				// A whole-config assignment replaces the state: a literal is read
				// when unconditional; a conditional one, or any non-literal
				// right-hand side (another variable, a call), leaves the state
				// unknown (nothing is stated).
				if lit, ok := x.Rhs[i].(*ast.CompositeLit); ok && !conditional {
					st.setLit(lit)
				} else {
					*st = authState{}
				}
			}
		case *ast.SelectorExpr: // cfg.NoAPIKey = true
			if id, ok := l.X.(*ast.Ident); ok && id.Name == name {
				*found = true
				if !conditional {
					st.setField(l.Sel.Name, x.Rhs[i])
				} else if l.Sel.Name == "NoAPIKey" {
					// A conditional write can only make it weaker.
					if id2, ok := x.Rhs[i].(*ast.Ident); ok && id2.Name == "false" {
						st.noAPIKey = false
					}
				}
			}
		}
	}
}

func specInto(x *ast.ValueSpec, name string, st *authState, found *bool) {
	for i, nm := range x.Names {
		if nm.Name == name && i < len(x.Values) {
			if lit, ok := x.Values[i].(*ast.CompositeLit); ok {
				*found = true
				st.setLit(lit)
			}
		}
	}
}

// TestWrapperCallsOfBaseConstructorsSpecifyAuthSource (the static check of PR
// #92, extended to the class): a provider package that builds a provider or
// model from another provider package's Config (a wrapper) states where the
// credential comes from, so the base vendor's environment variable is never
// sent to another service.
//
// The constructors are not listed by hand: every exported function of a
// provider package with a parameter of the type Config is one (found with
// go/ast, so openai.New, openai.CreateOpenAI, anthropic.New,
// anthropic.CreateAnthropic, google.New, ... and any future one). Each base is
// classified in baseAuthRules: a wrapper's Config must set NoAPIKey: true (or,
// for the bases that allow it, APIKeyEnvVar with the wrapper's own variable
// name); a base whose Config has no such field accepts no wrapper call; a base
// that reads no variable (checked below on its source) needs no statement.
// Every wrapper construction path counts, including a deserialiser that
// decodes stored data into the Config: the field must be set after decoding.
//
// What it catches: inline literals; a variable built in the same function
// (literal, var, later cfg.Field = ... in source order; an assignment inside a
// branch, loop or func literal does not count, and a conditional "= false" undoes
// it; a whole-config reassignment from another variable or a call, or inside a
// branch or func literal, leaves nothing stated); a later unconditional
// cfg.NoAPIKey = false; APIKeyEnvVar naming the base vendor's own variable, also
// next to NoAPIKey: true (the base constructors reject that at run time too); a
// constructor used as a function value; a dot import; a constructor whose
// parameter is `type X = Config` (an alias declared in the base package); a
// method of the base provider that takes a Config (any method of that name, the
// receiver type is not resolved); a call of a base that has no baseAuthRules row.
//
// Also unseen (the run-time checks are the backstop: the base constructors
// reject APIKeyEnvVar equal to their own variable, compared case-INSENSITIVELY
// because Windows environment lookups are, and fail every request of a wrapper
// without a baseURL): APIKeyEnvVar built by concatenation or from a constant
// next to NoAPIKey (a non-literal counts as stated); APIKeyEnvVar in another
// case ("openai_api_key"); the marker set AFTER the constructor call (assignments
// are read in source order over the whole body, not relative to the call); a
// shadowing `cfg := Config{NoAPIKey: true}` in a nested block (names, not
// scopes); a shadowed identifier `true`.
//
// What it cannot see: a Config built by a helper in another function or file
// (flagged as unresolved and needs an allow row, even when the helper is safe), a
// Config passed in as a parameter, a struct that embeds the Config, an option
// function applied later, reflection, a constructor wrapped in a package-level
// func variable, anything that sets the field through a pointer alias, a defined
// type (`type X Config`) or a differently named config type of a base (only the
// name Config and aliases of it are constructors), and the endpoint rule (a
// wrapper must give the base its own BaseURL: the base constructors fail every
// request without one, and the run-time sweep checks the endpoint of every
// registered deserialiser). It reads names, not types, so a local type called
// Config in a base package counts. The run-time sweep
// (TestWrapperDeserialisersNeverSendAnotherVendorsKey and the behaviour tests
// next to TestWrapperProvidersDoNotSendOpenAIKey) is the real check; this one
// stops the cheap spellings early.
func TestWrapperCallsOfBaseConstructorsSpecifyAuthSource(t *testing.T) {
	bases := loadBases(t, ".")
	res := scanWrapperCalls(t, ".", bases)
	for _, v := range res.violations {
		t.Error(v)
	}
	for key := range wrapperCallAllowed {
		if !res.allowUsed[key] {
			t.Errorf("allow row %s matches no unresolvable base constructor call: remove it", key)
		}
	}
	// The scan must have found what it is built to find.
	for pkg, ctors := range map[string][]string{
		"openai":    {"New", "CreateOpenAI"},
		"anthropic": {"New", "CreateAnthropic"},
		"deepseek":  {"New", "CreateDeepSeek"},
		"google":    {"New", "CreateGoogle"},
		"xai":       {"New", "CreateXai"},
	} {
		for _, c := range ctors {
			if _, ok := bases[pkg].ctors[c]; !ok {
				t.Errorf("%s.%s was not found as a constructor taking a Config: the scan is wrong", pkg, c)
			}
		}
	}
	for pkg, min := range map[string]int{"openai": 10, "anthropic": 4, "deepseek": 1} {
		if res.calls[pkg] < min {
			t.Errorf("only %d wrapper calls of %s found, want at least %d: the scan is wrong", res.calls[pkg], pkg, min)
		}
	}
	// Every classified base with a rule must exist, and a base declared to
	// read no variable must read none.
	var names []string
	for pkg := range baseAuthRules {
		names = append(names, pkg)
	}
	sort.Strings(names)
	for _, pkg := range names {
		bi := bases[pkg]
		if bi == nil {
			t.Errorf("baseAuthRules lists %q, which has no constructor taking a Config", pkg)
			continue
		}
		if baseAuthRules[pkg].readsNoEnv && packageReadsEnv(t, bi.dirPath) {
			t.Errorf("baseAuthRules says %s reads no environment variable, but its source reads one: give it a rule with fields", pkg)
		}
	}
}

// packageReadsEnv reports whether a non-test file of the directory calls
// os.Getenv / os.LookupEnv or a providerutils environment key loader.
func packageReadsEnv(t *testing.T, dir string) bool {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	fset := token.NewFileSet()
	reads := false
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".go") || strings.HasSuffix(e.Name(), "_test.go") {
			continue
		}
		file, err := parser.ParseFile(fset, filepath.Join(dir, e.Name()), nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		ast.Inspect(file, func(n ast.Node) bool {
			if sel, ok := n.(*ast.SelectorExpr); ok {
				switch sel.Sel.Name {
				case "Getenv", "LookupEnv", "APIKeyOrEnv", "LoadAPIKey", "LoadOptionalSetting":
					reads = true
				}
			}
			return true
		})
	}
	return reads
}

// Plants: the scan flags each cheap spelling and accepts the stated ones.
func TestWrapperCallsOfBaseConstructorsSpecifyAuthSourcePlants(t *testing.T) {
	bases := loadBases(t, ".")
	scan := func(imports, body string) int {
		dir := t.TempDir()
		src := "package w\n\nimport (\n" + imports + ")\n\nfunc f(k string) {\n" + body + "\n}\n"
		if err := os.WriteFile(filepath.Join(dir, "w.go"), []byte(src), 0o600); err != nil {
			t.Fatal(err)
		}
		return len(scanWrapperCalls(t, dir, bases).violations)
	}
	const oai = "\t\"" + providersImportPrefix + "openai\"\n"
	const ant = "\t\"" + providersImportPrefix + "anthropic\"\n"
	for _, c := range []struct {
		name, imports, body string
		want                int
	}{
		{"openai neither", oai, `_ = openai.New(openai.Config{APIKey: k})`, 1},
		{"openai empty config", oai, `_ = openai.New(openai.Config{})`, 1},
		{"openai NoAPIKey", oai, `_ = openai.New(openai.Config{NoAPIKey: true})`, 0},
		{"openai NoAPIKey false", oai, `_ = openai.New(openai.Config{NoAPIKey: false})`, 1},
		{"openai own env var", oai, `_ = openai.New(openai.Config{APIKeyEnvVar: "X_API_KEY"})`, 0},
		{"openai empty env var", oai, `_ = openai.New(openai.Config{APIKeyEnvVar: ""})`, 1},
		{"openai env var is the base's", oai, `_ = openai.New(openai.Config{APIKeyEnvVar: "OPENAI_API_KEY"})`, 1},
		{"CreateOpenAI neither", oai, `_ = openai.CreateOpenAI(openai.Config{APIKey: k})`, 1},
		{"CreateOpenAI NoAPIKey", oai, `_ = openai.CreateOpenAI(openai.Config{NoAPIKey: true})`, 0},
		{"alias import", "\toa \"" + providersImportPrefix + "openai\"\n", `_ = oa.New(oa.Config{APIKey: k})`, 1},
		{"dot import", "\t. \"" + providersImportPrefix + "openai\"\n", `_ = New(Config{APIKey: k})`, 1},
		{"function value", oai, "g := openai.New\n_ = g(openai.Config{NoAPIKey: true})", 1},
		{"variable lacking both", oai, "cfg := openai.Config{APIKey: k}\n_ = openai.New(cfg)", 1},
		{"variable with NoAPIKey literal", oai, "cfg := openai.Config{NoAPIKey: true}\n_ = openai.New(cfg)", 0},
		{"variable assigned later", oai, "cfg := openai.Config{APIKey: k}\ncfg.NoAPIKey = true\n_ = openai.New(cfg)", 0},
		{"true literal then later false", oai, "cfg := openai.Config{NoAPIKey: true}\ncfg.NoAPIKey = false\n_ = openai.New(cfg)", 1},
		{"true only in a branch", oai, "cfg := openai.Config{APIKey: k}\nif k != \"\" {\n\tcfg.NoAPIKey = true\n}\n_ = openai.New(cfg)", 1},
		{"false in a branch undoes it", oai, "cfg := openai.Config{NoAPIKey: true}\nif k != \"\" {\n\tcfg.NoAPIKey = false\n}\n_ = openai.New(cfg)", 1},
		{"decoded then set", oai, "var cfg openai.Config\ncfg.NoAPIKey = true\n_ = openai.New(cfg)", 0},
		{"decoded and not set", oai, "var cfg openai.Config\n_ = openai.New(cfg)", 1},
		{"anthropic neither", ant, `_ = anthropic.New(anthropic.Config{APIKey: k})`, 1},
		{"anthropic user agent only", ant, `_ = anthropic.New(anthropic.Config{UserAgentName: "x"})`, 1},
		{"anthropic NoAPIKey", ant, `_ = anthropic.New(anthropic.Config{NoAPIKey: true})`, 0},
		{"anthropic env var only", ant, `_ = anthropic.New(anthropic.Config{APIKeyEnvVar: "X_API_KEY"})`, 1},
		{"CreateAnthropic neither", ant, `_ = anthropic.CreateAnthropic(anthropic.Config{APIKey: k})`, 1},
		{"google has no field", "\t\"" + providersImportPrefix + "google\"\n", `_ = google.New(google.Config{APIKey: k})`, 1},
		{"xai has no field", "\t\"" + providersImportPrefix + "xai\"\n", `_ = xai.New(xai.Config{APIKey: k})`, 1},
	} {
		if got := scan(c.imports, c.body); got != c.want {
			t.Errorf("%s: %d violations, want %d", c.name, got, c.want)
		}
	}
}

// Plants on a synthetic base package (a Config alias, a method that takes a
// Config) and on whole-config reassignments.
func TestWrapperCallsOfBaseConstructorsSpecifyAuthSourcePlantsOnASyntheticBase(t *testing.T) {
	baseAuthRules["fakebase"] = baseAuthRule{fields: []string{"NoAPIKey"}, envVars: []string{"FAKEBASE_API_KEY"}}
	t.Cleanup(func() { delete(baseAuthRules, "fakebase") })
	baseSrc := `package fakebase

type Config struct {
	APIKey       string
	NoAPIKey     bool
	APIKeyEnvVar string
}

type Options = Config

type Provider struct{}

func New(cfg Config) *Provider             { return &Provider{} }
func NewFromOptions(o Options) *Provider   { return &Provider{} }
func (p *Provider) WithConfig(c Config) *Provider { return p }
`
	scan := func(body string) int {
		root := t.TempDir()
		for path, src := range map[string]string{
			"fakebase/b.go": baseSrc,
			"wrapper/w.go":  "package w\n\nimport \"" + providersImportPrefix + "fakebase\"\n\nfunc f(k string, other fakebase.Config) {\n" + body + "\n}\n",
		} {
			full := filepath.Join(root, path)
			if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(full, []byte(src), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		return len(scanWrapperCalls(t, root, loadBases(t, root)).violations)
	}
	for _, c := range []struct {
		name, body string
		want       int
	}{
		{"New neither", `_ = fakebase.New(fakebase.Config{APIKey: k})`, 1},
		{"New NoAPIKey", `_ = fakebase.New(fakebase.Config{NoAPIKey: true})`, 0},
		{"alias constructor neither", `_ = fakebase.NewFromOptions(fakebase.Config{APIKey: k})`, 1},
		{"alias constructor NoAPIKey", `_ = fakebase.NewFromOptions(fakebase.Config{NoAPIKey: true})`, 0},
		{"method neither", `p := fakebase.New(fakebase.Config{NoAPIKey: true})` + "\n" + `_ = p.WithConfig(fakebase.Config{APIKey: k})`, 1},
		{"method NoAPIKey", `p := fakebase.New(fakebase.Config{NoAPIKey: true})` + "\n" + `_ = p.WithConfig(fakebase.Config{NoAPIKey: true})`, 0},
		{"base env var with NoAPIKey", `_ = fakebase.New(fakebase.Config{NoAPIKey: true, APIKeyEnvVar: "FAKEBASE_API_KEY"})`, 1},
		{"reassigned from a variable", "cfg := fakebase.Config{NoAPIKey: true}\ncfg = other\n_ = fakebase.New(cfg)", 1},
		{"reassigned from a call", "cfg := fakebase.Config{NoAPIKey: true}\ncfg, _ = load()\n_ = fakebase.New(cfg)", 1},
		{"reassigned inside a func literal", "cfg := fakebase.Config{NoAPIKey: true}\nfunc() { cfg = fakebase.Config{APIKey: k} }()\n_ = fakebase.New(cfg)", 1},
		{"reassigned to a stated literal", "cfg := fakebase.Config{APIKey: k}\ncfg = fakebase.Config{NoAPIKey: true}\n_ = fakebase.New(cfg)", 0},
	} {
		if got := scan(c.body); got != c.want {
			t.Errorf("%s: %d violations, want %d", c.name, got, c.want)
		}
	}
}
