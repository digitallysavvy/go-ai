package providers_test

import (
	"context"
	"go/ast"
	"go/parser"
	"go/token"
	"net/url"
	"os"
	"path/filepath"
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
				defer func() {
					if r := recover(); r == nil {
						t.Errorf("anthropic.New accepted the base URL")
					}
					if n := env.rec.count(); n != 0 {
						t.Errorf("%d requests sent", n)
					}
				}()
				anthropic.New(anthropic.Config{APIKey: "k", BaseURL: base, NoAPIKey: marker})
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
func TestBaseProvidersUseTheirDefaultHostInOnePlace(t *testing.T) {
	type use struct{ file, fn string }
	cases := []struct {
		dir      string
		idents   []string
		literals []string
		allowed  map[use]string
	}{
		{"openai", []string{"DefaultBaseURL"}, []string{"api.openai.com"}, map[use]string{
			{"provider.go", "<decl>"}:      "the constant",
			{"provider.go", "New"}:         "the constructor: the one fallback",
			{"model_catalog.go", "<decl>"}: "the model catalogue maintainer tool's own endpoint constant (not tied to a Config)",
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
		seen := map[use]bool{}
		{
			for path, file := range files {
				for _, decl := range file.Decls {
					fn := "<decl>"
					if fd, ok := decl.(*ast.FuncDecl); ok {
						fn = fd.Name.Name
					}
					ast.Inspect(decl, func(n ast.Node) bool {
						hit := false
						switch x := n.(type) {
						case *ast.Ident:
							for _, id := range c.idents {
								hit = hit || x.Name == id
							}
						case *ast.BasicLit:
							if x.Kind == token.STRING {
								for _, l := range c.literals {
									hit = hit || strings.Contains(x.Value, l)
								}
							}
						}
						if hit {
							u := use{filepath.Base(path), fn}
							if _, ok := c.allowed[u]; !ok {
								t.Errorf("%s/%s: %s uses the vendor's default host outside the constructor: use the provider's resolved base URL", c.dir, u.file, u.fn)
							}
							seen[u] = true
						}
						return true
					})
				}
			}
		}
		for u := range c.allowed {
			if !seen[u] {
				t.Errorf("%s: allowed use %v matches nothing: remove it", c.dir, u)
			}
		}
	}
}
