package providers_test

import (
	"context"
	"go/ast"
	"go/parser"
	"go/token"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/providers/anthropic"
	"github.com/digitallysavvy/go-ai/pkg/providers/baseten"
	"github.com/digitallysavvy/go-ai/pkg/providers/cerebras"
	"github.com/digitallysavvy/go-ai/pkg/providers/deepinfra"
	"github.com/digitallysavvy/go-ai/pkg/providers/deepseek"
	"github.com/digitallysavvy/go-ai/pkg/providers/openai"
	"github.com/digitallysavvy/go-ai/pkg/providers/vercel"
)

type slashRealtime interface {
	RealtimeModel(string, ...openai.OpenAIRealtimeModelOptions) (provider.Experimental_RealtimeModelV4, error)
}

// A BaseURL of "/" used to pass the endpoint gate (it was checked for empty
// BEFORE the trailing slash was removed), became "" and made the realtime
// server-connection paths fall back to the OpenAI host with the wrapper's own key
// in the headers; the providers that embed the OpenAI provider (vercel, cerebras,
// deepinfra, baseten) did the same without the marker. No request is made on that
// path, so the headers-function gate never fired. (Verifier finding of round 8.)
func TestV8SlashBaseURLRealtimeGoesToOpenAIWithForeignKey(t *testing.T) {
	sweepHermetic(t)
	key := "sk-" + "FAKE" + "slashbaseurlownkey" // Generated test fixture, not a credential.
	rows := []struct {
		name string
		p    slashRealtime
	}{
		{"openai{NoAPIKey,BaseURL:/}", openai.New(openai.Config{NoAPIKey: true, BaseURL: "/", Headers: map[string]string{"api-key": key}})},
		{"vercel{BaseURL:/}", vercel.New(vercel.Config{BaseURL: "/", APIKey: key})},
		{"cerebras{BaseURL:/}", cerebras.New(cerebras.Config{BaseURL: "/", APIKey: key})},
		{"deepinfra{BaseURL:/}", deepinfra.New(deepinfra.Config{BaseURL: "/", APIKey: key})},
		{"baseten{BaseURL:/}", baseten.New(baseten.Config{BaseURL: "/", APIKey: key})},
	}
	for _, r := range rows {
		for _, api := range []string{"realtime", "live"} {
			api := api
			t.Run(r.name+"/"+api, func(t *testing.T) {
				m, err := r.p.RealtimeModel("gpt-realtime", openai.OpenAIRealtimeModelOptions{API: &api})
				if err != nil {
					t.Fatal(err)
				}
				c, ok := m.(provider.RealtimeServerConnectionProvider)
				if !ok {
					t.Fatal("the realtime model has no server connection")
				}
				cfg, err := c.GetServerConnection(context.Background(), provider.RealtimeServerConnectionOptions{})
				if err == nil {
					u, _ := url.Parse(cfg.URL)
					for _, v := range cfg.Headers {
						if strings.Contains(v, key) && u != nil && u.Host == "api.openai.com" {
							t.Errorf("server connection %s carries the provider's own key to the OpenAI host", cfg.URL)
						}
					}
					t.Errorf("a base URL of \"/\" was accepted: %s", cfg.URL)
				}
			})
		}
	}
}

// A base URL without a host is rejected by every base constructor before any
// request (Go is stricter than TS, whose URL parsing turns "https:///messages"
// into the host "messages"): openai and deepseek fail every request with an
// InvalidArgumentError on baseURL, anthropic panics in New like for any other
// invalid base URL.
func TestBaseConstructorsRejectABaseURLWithoutAHost(t *testing.T) {
	env := sweepHermetic(t)
	bad := []string{"https://", "http://", "/", "//", " ", "api.example.com/v1", "localhost:8080/v1", "https://:8080/v1"}
	ctx := context.Background()
	opts := &provider.GenerateOptions{Prompt: types.Prompt{Text: "hi"}}
	for _, base := range bad {
		for _, marker := range []bool{false, true} {
			name := base + "/marker=" + map[bool]string{false: "no", true: "yes"}[marker]
			t.Run("openai/"+name, func(t *testing.T) {
				env.rec.reset()
				m, _ := openai.New(openai.Config{APIKey: "k", BaseURL: base, NoAPIKey: marker}).ChatModel("gpt-5")
				_, err := m.DoGenerate(ctx, opts)
				if !providererrors.IsInvalidArgumentError(err) {
					t.Errorf("err = %v, want an InvalidArgumentError", err)
				}
				if n := env.rec.count(); n != 0 {
					t.Errorf("%d requests sent", n)
				}
			})
			t.Run("deepseek/"+name, func(t *testing.T) {
				env.rec.reset()
				m, _ := deepseek.New(deepseek.Config{APIKey: "k", BaseURL: base, NoAPIKey: marker}).LanguageModel("deepseek-chat")
				_, err := m.DoGenerate(ctx, opts)
				if !providererrors.IsInvalidArgumentError(err) {
					t.Errorf("err = %v, want an InvalidArgumentError", err)
				}
				if n := env.rec.count(); n != 0 {
					t.Errorf("%d requests sent", n)
				}
			})
			t.Run("anthropic/"+name, func(t *testing.T) {
				env.rec.reset()
				m, _ := anthropic.New(anthropic.Config{APIKey: "k", BaseURL: base, NoAPIKey: marker}).LanguageModel("claude-sonnet-4-5")
				_, err := m.DoGenerate(ctx, opts)
				if !providererrors.IsInvalidArgumentError(err) {
					t.Errorf("err = %v, want an InvalidArgumentError", err)
				}
				if n := env.rec.count(); n != 0 {
					t.Errorf("%d requests sent", n)
				}
			})
		}
	}
}

// The default host of a base provider is used in exactly ONE place per package
// (the constructor, plain provider only; anthropic's NormalizeBaseURL also maps
// the bare host to the /v1 form): every other read of the base (realtime, live,
// uploads, polling, websocket URL builders) uses the provider's resolved base and
// never the default, so a wrapper without a base URL of its own cannot reach the
// vendor's host through a path that makes no request first. A use outside this
// list fails: read it, then either route it through the resolved base or add it
// here with the reason.
type defaultHostUse struct{ file, fn string }

// defaultHostUses lists every place of the parsed files that names the vendor's
// default host, as (file, label): the label is the function ("New", "Provider.New"
// for a method: a method named New is NOT the constructor), "<decl>" for a
// constant that is itself one of the idents (the declaration of the default),
// "<const-other>" for any other constant that uses the default (an alias or a
// second constant with the host), "<var>" for a package-level variable
// initialised from the default (a copy that every later read can use). A string
// built by concatenating literals is folded first, so "https://api." +
// "openai.com" is seen. Test files are not read.
func defaultHostUses(files map[string]*ast.File, idents, literals []string) map[defaultHostUse]bool {
	isIdent := func(name string) bool {
		for _, id := range idents {
			if id == name {
				return true
			}
		}
		return false
	}
	hasLiteral := func(v string) bool {
		for _, l := range literals {
			if strings.Contains(v, l) {
				return true
			}
		}
		return false
	}
	var fold func(e ast.Expr) (string, bool)
	fold = func(e ast.Expr) (string, bool) {
		switch x := e.(type) {
		case *ast.BasicLit:
			if x.Kind == token.STRING {
				if v, err := strconv.Unquote(x.Value); err == nil {
					return v, true
				}
			}
		case *ast.ParenExpr:
			return fold(x.X)
		case *ast.BinaryExpr:
			if x.Op == token.ADD {
				l, ok1 := fold(x.X)
				r, ok2 := fold(x.Y)
				return l + r, ok1 && ok2
			}
		}
		return "", false
	}
	out := map[defaultHostUse]bool{}
	for path, file := range files {
		base := filepath.Base(path)
		inspect := func(label string, root ast.Node) {
			ast.Inspect(root, func(n ast.Node) bool {
				hit := false
				switch x := n.(type) {
				case *ast.Ident:
					hit = isIdent(x.Name)
				case *ast.BasicLit:
					hit = x.Kind == token.STRING && hasLiteral(x.Value)
				case *ast.BinaryExpr:
					if v, ok := fold(x); ok && hasLiteral(v) {
						hit = true
					}
				}
				if hit {
					out[defaultHostUse{base, label}] = true
				}
				return true
			})
		}
		for _, decl := range file.Decls {
			switch d := decl.(type) {
			case *ast.FuncDecl:
				label := d.Name.Name
				if d.Recv != nil && len(d.Recv.List) == 1 {
					t := d.Recv.List[0].Type
					if st, ok := t.(*ast.StarExpr); ok {
						t = st.X
					}
					if id, ok := t.(*ast.Ident); ok {
						label = id.Name + "." + label
					}
				}
				inspect(label, d)
			case *ast.GenDecl:
				for _, spec := range d.Specs {
					vs, ok := spec.(*ast.ValueSpec)
					label := "<decl>"
					if ok {
						switch d.Tok {
						case token.CONST:
							for _, name := range vs.Names {
								if !isIdent(name.Name) {
									label = "<const-other>"
								}
							}
						case token.VAR:
							label = "<var>"
						}
					}
					inspect(label, spec)
				}
			}
		}
	}
	return out
}

func parseSources(t *testing.T, srcs map[string]string) map[string]*ast.File {
	t.Helper()
	fset := token.NewFileSet()
	files := map[string]*ast.File{}
	for name, src := range srcs {
		f, err := parser.ParseFile(fset, name, src, 0)
		if err != nil {
			t.Fatal(err)
		}
		files[name] = f
	}
	return files
}

// Plants for the check: each one must add a use that is not allowed.
func TestDefaultHostUsesSeesTheSpellings(t *testing.T) {
	idents, lits := []string{"DefaultBaseURL"}, []string{"api.openai.com"}
	base := "package p\nconst DefaultBaseURL = \"https://api.openai.com/v1\"\nfunc New() {}\n"
	cases := map[string]struct {
		src  string
		want defaultHostUse
	}{
		"concatenated literal":      {"package p\nfunc Other() string { return \"https://api.\" + \"openai.com/v1\" }\n", defaultHostUse{"provider.go", "Other"}},
		"var from the constant":     {"package p\nvar fallback = DefaultBaseURL\n", defaultHostUse{"provider.go", "<var>"}},
		"var from a host literal":   {"package p\nvar fallback = \"https://api.openai.com/v1\"\n", defaultHostUse{"provider.go", "<var>"}},
		"constant alias":            {"package p\nconst alias = DefaultBaseURL\n", defaultHostUse{"provider.go", "<const-other>"}},
		"method named New":          {"package p\ntype Provider struct{}\nfunc (p *Provider) New() string { return DefaultBaseURL }\n", defaultHostUse{"provider.go", "Provider.New"}},
		"second function":           {"package p\nfunc Other() string { return DefaultBaseURL }\n", defaultHostUse{"provider.go", "Other"}},
		"literal in another file":   {"package p\nfunc Other() string { return \"https://api.openai.com\" }\n", defaultHostUse{"other.go", "Other"}},
		"parenthesised concatenate": {"package p\nfunc Other() string { return (\"api.\" + \"openai\") + \".com\" }\n", defaultHostUse{"provider.go", "Other"}},
	}
	for name, c := range cases {
		file := "provider.go"
		if c.want.file == "other.go" {
			file = "other.go"
		}
		srcs := map[string]string{"provider.go": base}
		srcs[file] = c.src
		if file == "provider.go" {
			srcs[file] = base + strings.TrimPrefix(c.src, "package p\n")
		}
		got := defaultHostUses(parseSources(t, srcs), idents, lits)
		if !got[c.want] {
			t.Errorf("%s: use %v not found in %v", name, c.want, got)
		}
	}
	// The allowed shapes stay allowed.
	got := defaultHostUses(parseSources(t, map[string]string{"provider.go": base + "func Foo() { _ = DefaultBaseURL }\n"}), idents, lits)
	if !got[defaultHostUse{"provider.go", "<decl>"}] || len(got) != 2 {
		t.Errorf("the declaration of the constant must be <decl>: %v", got)
	}
}

func TestBaseProvidersUseTheirDefaultHostInOnePlace(t *testing.T) {
	type use = defaultHostUse
	cases := []struct {
		dir      string
		idents   []string
		literals []string
		allowed  map[use]string
	}{
		{"openai", []string{"DefaultBaseURL"}, []string{"api.openai.com"}, map[use]string{
			{"provider.go", "<decl>"}:             "the constant",
			{"provider.go", "New"}:                "the constructor: the one fallback",
			{"model_catalog.go", "<const-other>"}: "the model catalogue maintainer tool's own endpoint constant (not tied to a Config)",
		}},
		{"anthropic", []string{"DefaultBaseURL", "anthropicAPIURL"}, []string{"api.anthropic.com"}, map[use]string{
			{"provider.go", "<decl>"}:           "the constants",
			{"provider.go", "New"}:              "the constructor: the one fallback",
			{"provider.go", "NormalizeBaseURL"}: "maps the bare API host to its /v1 form (not a fallback)",
		}},
		{"deepseek", nil, []string{"api.deepseek.com"}, map[use]string{
			{"provider.go", "New"}: "the constructor: the one fallback",
		}},
	}
	for _, c := range cases {
		fset := token.NewFileSet()
		entries, err := os.ReadDir(c.dir)
		if err != nil {
			t.Fatal(err)
		}
		files := map[string]*ast.File{}
		for _, e := range entries {
			if e.IsDir() || !strings.HasSuffix(e.Name(), ".go") || strings.HasSuffix(e.Name(), "_test.go") {
				continue
			}
			f, err := parser.ParseFile(fset, filepath.Join(c.dir, e.Name()), nil, 0)
			if err != nil {
				t.Fatal(err)
			}
			files[filepath.Join(c.dir, e.Name())] = f
		}
		seen := defaultHostUses(files, c.idents, c.literals)
		for u := range seen {
			if _, ok := c.allowed[u]; !ok {
				t.Errorf("%s/%s: %s uses the vendor's default host outside the constructor (or as a second constant, a variable, a concatenation): use the provider's resolved base URL", c.dir, u.file, u.fn)
			}
		}
		for u := range c.allowed {
			if !seen[u] {
				t.Errorf("%s: allowed use %v matches nothing: remove it", c.dir, u)
			}
		}
	}
}
