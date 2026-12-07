package providers_test

import (
	"context"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/providers/azure"
	"github.com/digitallysavvy/go-ai/pkg/providers/baseten"
	"github.com/digitallysavvy/go-ai/pkg/providers/bedrock/mantle"
	"github.com/digitallysavvy/go-ai/pkg/providers/cerebras"
	"github.com/digitallysavvy/go-ai/pkg/providers/deepinfra"
	"github.com/digitallysavvy/go-ai/pkg/providers/googlevertex"
	"github.com/digitallysavvy/go-ai/pkg/providers/openai"
	"github.com/digitallysavvy/go-ai/pkg/providers/vercel"
)

// Wrapper providers built on openai.New must never send OPENAI_API_KEY to
// their own service when they have no key of their own.
func TestWrapperProvidersDoNotSendOpenAIKey(t *testing.T) {
	t.Setenv("OPENAI_API_KEY", "sk-openai-leak")
	for _, env := range []string{
		"CEREBRAS_API_KEY",
		"DEEPINFRA_API_KEY",
		"BASETEN_API_KEY",
		"VERCEL_API_KEY",
		"GOOGLE_VERTEX_ACCESS_TOKEN",
		"AWS_BEARER_TOKEN_BEDROCK",
		"AZURE_API_KEY",
	} {
		t.Setenv(env, "")
	}

	var mu sync.Mutex
	var auth []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		auth = append(auth, r.Header.Get("Authorization"))
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"1","object":"chat.completion","model":"m","choices":[{"index":0,"message":{"role":"assistant","content":"hi"},"finish_reason":"stop"}],"usage":{"prompt_tokens":1,"completion_tokens":1,"total_tokens":2}}`))
	}))
	defer srv.Close()

	azureProv, err := azure.New(azure.Config{BaseURL: srv.URL, APIKey: "azure-test-key"})
	if err != nil {
		t.Fatalf("azure.New: %v", err)
	}
	mantleProv := mantle.CreateBedrockMantle(mantle.ProviderSettings{
		Region:          "us-east-1",
		AccessKeyID:     "akid",
		SecretAccessKey: "secret",
		BaseURL:         srv.URL,
	})

	type lm interface {
		LanguageModel(string) (provider.LanguageModel, error)
	}
	cases := map[string]lm{
		"cerebras":       cerebras.New(cerebras.Config{BaseURL: srv.URL}),
		"deepinfra":      deepinfra.New(deepinfra.Config{BaseURL: srv.URL}),
		"baseten":        baseten.New(baseten.Config{BaseURL: srv.URL}),
		"vercel":         vercel.New(vercel.Config{BaseURL: srv.URL}),
		"bedrock mantle": mantleProv,
		"vertex maas": googlevertex.NewMaaS(googlevertex.MaaSConfig{
			Project: "p", Location: "us-central1", BaseURL: srv.URL,
			AuthToken: func(context.Context) (string, error) { return "", nil },
		}),
	}
	for name, p := range cases {
		mu.Lock()
		auth = nil
		mu.Unlock()
		model, err := p.LanguageModel("m")
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		_, _ = model.DoGenerate(context.Background(), &provider.GenerateOptions{Prompt: types.Prompt{Text: "hi"}})
		mu.Lock()
		got := append([]string(nil), auth...)
		mu.Unlock()
		if len(got) == 0 {
			t.Errorf("%s: no request reached the server", name)
		}
		for _, a := range got {
			if strings.Contains(a, "sk-openai-leak") {
				t.Errorf("%s sent the OpenAI key: %q", name, a)
			}
			// In SigV4 mode, if openai.New pre-populated Authorization from
			// OPENAI_API_KEY, AWSSigner signs "authorization" into SignedHeaders
			// before overwriting the header, corrupting the SigV4 signature.
			if name == "bedrock mantle" && strings.Contains(a, "SignedHeaders=") && strings.Contains(a, "authorization") {
				t.Errorf("%s signed a pre-existing Authorization header (OPENAI_API_KEY leaked before SigV4): %q", name, a)
			}
		}
	}

	// Also verify Azure OpenAI-backed models (Completion, Responses) and
	// Bedrock Mantle Responses never inherit OPENAI_API_KEY.
	extraModels := map[string]func() (provider.LanguageModel, error){
		"bedrock mantle responses": func() (provider.LanguageModel, error) { return mantleProv.Responses("m") },
		"azure completion":         func() (provider.LanguageModel, error) { return azureProv.CompletionModel("m") },
		"azure responses":          func() (provider.LanguageModel, error) { return azureProv.ResponsesModel("m") },
	}
	for name, mk := range extraModels {
		mu.Lock()
		auth = nil
		mu.Unlock()
		model, err := mk()
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		_, _ = model.DoGenerate(context.Background(), &provider.GenerateOptions{Prompt: types.Prompt{Text: "hi"}})
		mu.Lock()
		got := append([]string(nil), auth...)
		mu.Unlock()
		if len(got) == 0 {
			t.Errorf("%s: no request reached the server", name)
		}
		for _, a := range got {
			if strings.Contains(a, "sk-openai-leak") {
				t.Errorf("%s sent the OpenAI key: %q", name, a)
			}
			if name == "bedrock mantle responses" && strings.Contains(a, "SignedHeaders=") && strings.Contains(a, "authorization") {
				t.Errorf("%s signed a pre-existing Authorization header (OPENAI_API_KEY leaked before SigV4): %q", name, a)
			}
		}
	}
}

// TestOpenAIWrapperCallsSpecifyAuthSource statically verifies that every
// non-test call to openai.New(...) outside pkg/providers/openai explicitly sets
// APIKeyEnvVar or NoAPIKey: true so no wrapper provider can silently fall back
// to OPENAI_API_KEY.
func TestOpenAIWrapperCallsSpecifyAuthSource(t *testing.T) {
	fset := token.NewFileSet()
	var violations []string

	err := filepath.WalkDir(".", func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if d.IsDir() {
			if path == "openai" || strings.HasPrefix(path, "openai"+string(filepath.Separator)) {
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
		openaiAliases := map[string]bool{}
		for _, imp := range file.Imports {
			unquoted, err := strconv.Unquote(imp.Path.Value)
			if err != nil {
				continue
			}
			if unquoted == "github.com/digitallysavvy/go-ai/pkg/providers/openai" {
				if imp.Name != nil {
					openaiAliases[imp.Name.Name] = true
				} else {
					openaiAliases["openai"] = true
				}
			}
		}
		if len(openaiAliases) == 0 {
			return nil
		}

		for _, decl := range file.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok || fn.Body == nil {
				continue
			}
			ast.Inspect(fn.Body, func(n ast.Node) bool {
				call, ok := n.(*ast.CallExpr)
				if !ok {
					return true
				}
				sel, ok := call.Fun.(*ast.SelectorExpr)
				if !ok || sel.Sel.Name != "New" {
					return true
				}
				pkgIdent, ok := sel.X.(*ast.Ident)
				if !ok || !openaiAliases[pkgIdent.Name] {
					return true
				}
				if len(call.Args) != 1 {
					return true
				}
				if !openaiConfigSpecifiesAuthSource(call.Args[0], fn.Body) {
					pos := fset.Position(call.Pos())
					violations = append(violations, pos.String()+": openai.New outside pkg/providers/openai must set APIKeyEnvVar or NoAPIKey: true on openai.Config so OPENAI_API_KEY is never forwarded to another service")
				}
				return true
			})
		}
		return nil
	})
	if err != nil {
		t.Fatalf("walk pkg/providers: %v", err)
	}
	for _, v := range violations {
		t.Error(v)
	}
}

func openaiConfigSpecifiesAuthSource(arg ast.Expr, fnBody *ast.BlockStmt) bool {
	switch e := arg.(type) {
	case *ast.CompositeLit:
		return compositeLitSpecifiesAuthSource(e)
	case *ast.Ident:
		return identAssignedAuthSource(e.Name, fnBody)
	default:
		return false
	}
}

func compositeLitSpecifiesAuthSource(lit *ast.CompositeLit) bool {
	for _, elt := range lit.Elts {
		kv, ok := elt.(*ast.KeyValueExpr)
		if !ok {
			continue
		}
		key, ok := kv.Key.(*ast.Ident)
		if !ok {
			continue
		}
		switch key.Name {
		case "APIKeyEnvVar":
			if bl, ok := kv.Value.(*ast.BasicLit); ok {
				if s, err := strconv.Unquote(bl.Value); err == nil && s != "" {
					return true
				}
			}
		case "NoAPIKey":
			if id, ok := kv.Value.(*ast.Ident); ok && id.Name == "true" {
				return true
			}
		}
	}
	return false
}

func identAssignedAuthSource(varName string, fnBody *ast.BlockStmt) bool {
	found := false
	ast.Inspect(fnBody, func(n ast.Node) bool {
		if found {
			return false
		}
		assign, ok := n.(*ast.AssignStmt)
		if !ok || len(assign.Lhs) != 1 || len(assign.Rhs) != 1 {
			return true
		}
		sel, ok := assign.Lhs[0].(*ast.SelectorExpr)
		if !ok {
			return true
		}
		recv, ok := sel.X.(*ast.Ident)
		if !ok || recv.Name != varName {
			return true
		}
		switch sel.Sel.Name {
		case "NoAPIKey":
			if id, ok := assign.Rhs[0].(*ast.Ident); ok && id.Name == "true" {
				found = true
			}
		case "APIKeyEnvVar":
			if bl, ok := assign.Rhs[0].(*ast.BasicLit); ok {
				if s, err := strconv.Unquote(bl.Value); err == nil && s != "" {
					found = true
				}
			}
		}
		return !found
	})
	return found
}

// A wrapper still reads its own environment variable.
func TestWrapperProvidersReadOwnKey(t *testing.T) {
	t.Setenv("OPENAI_API_KEY", "sk-openai-leak")
	t.Setenv("CEREBRAS_API_KEY", "csk")
	var got string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = r.Header.Get("Authorization")
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"1","object":"chat.completion","model":"m","choices":[{"index":0,"message":{"role":"assistant","content":"hi"},"finish_reason":"stop"}]}`))
	}))
	defer srv.Close()
	model, _ := cerebras.New(cerebras.Config{BaseURL: srv.URL}).LanguageModel("m")
	_, _ = model.DoGenerate(context.Background(), &provider.GenerateOptions{Prompt: types.Prompt{Text: "hi"}})
	if got != "Bearer csk" {
		t.Fatalf("Authorization = %q", got)
	}
}

// Named wrappers constructed via openai.New must never inherit OPENAI_API_KEY
// even if the caller forgot to set NoAPIKey or APIKeyEnvVar.
func TestNamedOpenAIWrapperDoesNotFallbackToOpenAIKey(t *testing.T) {
	t.Setenv("OPENAI_API_KEY", "sk-openai-leak")
	var got string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = r.Header.Get("Authorization")
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"1","object":"chat.completion","model":"m","choices":[{"index":0,"message":{"role":"assistant","content":"hi"},"finish_reason":"stop"}]}`))
	}))
	defer srv.Close()

	model, err := openai.New(openai.Config{Name: "custom-wrapper", BaseURL: srv.URL}).ChatModel("m")
	if err != nil {
		t.Fatalf("ChatModel: %v", err)
	}
	_, _ = model.DoGenerate(context.Background(), &provider.GenerateOptions{Prompt: types.Prompt{Text: "hi"}})
	if got != "" {
		t.Fatalf("Authorization = %q, want empty", got)
	}
}
