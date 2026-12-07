package providers_test

import (
	"context"
	"encoding/json"
	"go/ast"
	"go/parser"
	"go/token"
	"io"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/providers/azure"
	"github.com/digitallysavvy/go-ai/pkg/providers/baseten"
	"github.com/digitallysavvy/go-ai/pkg/providers/bedrock/mantle"
	"github.com/digitallysavvy/go-ai/pkg/providers/cerebras"
	"github.com/digitallysavvy/go-ai/pkg/providers/deepinfra"
	"github.com/digitallysavvy/go-ai/pkg/providers/googlevertex"
	"github.com/digitallysavvy/go-ai/pkg/providers/subquadratic"
	"github.com/digitallysavvy/go-ai/pkg/providers/vercel"
)

// Wrapper providers built on openai.New must never send OPENAI_API_KEY to
// their own service when they have no key of their own.
func TestWrapperProvidersDoNotSendOpenAIKey(t *testing.T) {
	t.Setenv("OPENAI_API_KEY", "sk-openai-leak")
	for _, env := range []string{"CEREBRAS_API_KEY", "DEEPINFRA_API_KEY", "BASETEN_API_KEY", "VERCEL_API_KEY", "GOOGLE_VERTEX_ACCESS_TOKEN"} {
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

	type lm interface {
		LanguageModel(string) (provider.LanguageModel, error)
	}
	cases := map[string]lm{
		"cerebras":     cerebras.New(cerebras.Config{BaseURL: srv.URL}),
		"deepinfra":    deepinfra.New(deepinfra.Config{BaseURL: srv.URL}),
		"baseten":      baseten.New(baseten.Config{BaseURL: srv.URL}),
		"subquadratic": subquadratic.New(subquadratic.Config{BaseURL: srv.URL}),
		"vercel":       vercel.New(vercel.Config{BaseURL: srv.URL}),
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
		_, genErr := model.DoGenerate(context.Background(), &provider.GenerateOptions{Prompt: types.Prompt{Text: "hi"}})
		mu.Lock()
		got := append([]string(nil), auth...)
		mu.Unlock()
		// v0.6.0 fails a keyless call with a LoadAPIKeyError before sending
		// anything (TS loadApiKey); v0.5.3 sent it without a key.
		if len(got) == 0 && !providererrors.IsLoadAPIKeyError(genErr) {
			t.Errorf("%s: no request and no LoadAPIKeyError: %v", name, genErr)
		}
		for _, a := range got {
			if strings.Contains(a, "sk-openai-leak") {
				t.Errorf("%s sent the OpenAI key: %q", name, a)
			}
		}
	}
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

// openaiWrapperAllowed lists openai.New(cfg) calls whose config the static check
// cannot resolve, each with the reason and the behaviour test that proves
// OPENAI_API_KEY is not forwarded (none today: the Azure deserialisers set
// NoAPIKey after decoding). A row that
// matches nothing fails.
var openaiWrapperAllowed = map[string]string{}

// TestOpenAIWrapperCallsSpecifyAuthSource (the static check of PR #92): every
// non-test call to openai.New outside pkg/providers/openai states where its
// credential comes from: the openai.Config it passes sets APIKeyEnvVar (non-empty)
// or NoAPIKey: true. An APIKey / APIKeyFunc alone is not enough: an empty key
// would fall back to OPENAI_API_KEY and send it to another service. It handles
// openai.New(openai.Config{...}) and openai.New(cfg) with a variable resolved
// in the same function (its composite literal and later cfg.Field = ... assignments).
func TestOpenAIWrapperCallsSpecifyAuthSource(t *testing.T) {
	violations, allowedUsed := scanOpenAIWrapperCalls(t, ".")
	for _, v := range violations {
		t.Error(v)
	}
	for key := range openaiWrapperAllowed {
		if !allowedUsed[key] {
			t.Errorf("allow row %s matches no unresolvable openai.New call: remove it", key)
		}
	}
}

func scanOpenAIWrapperCalls(t *testing.T, root string) ([]string, map[string]bool) {
	t.Helper()
	fset := token.NewFileSet()
	var violations []string
	used := map[string]bool{}
	scanned := 0
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if d.IsDir() {
			if path == filepath.Join(root, "openai") {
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
		aliases := map[string]bool{}
		for _, imp := range file.Imports {
			if unq, _ := strconv.Unquote(imp.Path.Value); unq == "github.com/digitallysavvy/go-ai/pkg/providers/openai" {
				name := "openai"
				if imp.Name != nil {
					name = imp.Name.Name
				}
				aliases[name] = true
			}
		}
		if len(aliases) == 0 {
			return nil
		}
		scanned++
		rel, _ := filepath.Rel(root, path)
		rel = filepath.ToSlash(rel)
		for _, decl := range file.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok || fn.Body == nil {
				continue
			}
			ast.Inspect(fn.Body, func(n ast.Node) bool {
				call, ok := n.(*ast.CallExpr)
				if !ok || len(call.Args) != 1 {
					return true
				}
				sel, ok := call.Fun.(*ast.SelectorExpr)
				if !ok || sel.Sel.Name != "New" {
					return true
				}
				if id, ok := sel.X.(*ast.Ident); !ok || !aliases[id.Name] {
					return true
				}
				ok, resolved := openaiConfigStatesAuthSource(call.Args[0], fn.Body)
				if ok {
					return true
				}
				pos := fset.Position(call.Pos())
				key := rel + ":" + fn.Name.Name
				if !resolved {
					if _, allowed := openaiWrapperAllowed[key]; allowed {
						used[key] = true
						return true
					}
				}
				violations = append(violations, pos.String()+": openai.New must be given an openai.Config that sets APIKeyEnvVar (non-empty) or NoAPIKey: true, so OPENAI_API_KEY is never sent to another service; set one of them (an APIKey alone is not enough)")
				return true
			})
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if root == "." && scanned < 10 {
		t.Fatalf("only %d files import the openai provider", scanned)
	}
	return violations, used
}

// openaiConfigStatesAuthSource reports whether the config argument sets
// APIKeyEnvVar or NoAPIKey; resolved is false when it is a variable the function
// does not build (its fields cannot be known).
func openaiConfigStatesAuthSource(arg ast.Expr, body *ast.BlockStmt) (ok, resolved bool) {
	switch e := arg.(type) {
	case *ast.CompositeLit:
		return litSetsAuthSource(e), true
	case *ast.Ident:
		ok, found := false, false
		ast.Inspect(body, func(n ast.Node) bool {
			switch x := n.(type) {
			case *ast.AssignStmt:
				for i, lhs := range x.Lhs {
					switch l := lhs.(type) {
					case *ast.Ident: // cfg := openai.Config{...} / cfg = ...
						if l.Name == e.Name && i < len(x.Rhs) {
							if lit, isLit := x.Rhs[i].(*ast.CompositeLit); isLit {
								found = true
								ok = ok || litSetsAuthSource(lit)
							}
						}
					case *ast.SelectorExpr: // cfg.APIKeyEnvVar = "X" / cfg.NoAPIKey = true
						if id, isID := l.X.(*ast.Ident); isID && id.Name == e.Name && i < len(x.Rhs) {
							found = true
							ok = ok || fieldSetsAuthSource(l.Sel.Name, x.Rhs[i])
						}
					}
				}
			case *ast.ValueSpec: // var cfg = openai.Config{...}
				for i, nm := range x.Names {
					if nm.Name == e.Name && i < len(x.Values) {
						if lit, isLit := x.Values[i].(*ast.CompositeLit); isLit {
							found = true
							ok = ok || litSetsAuthSource(lit)
						}
					}
				}
			}
			return true
		})
		return ok, found && !varDeclaredWithoutLiteral(e.Name, body)
	}
	return false, true
}

// varDeclaredWithoutLiteral: `var cfg openai.Config` filled by other means
// (json.Unmarshal): the fields are not statically known.
func varDeclaredWithoutLiteral(name string, body *ast.BlockStmt) bool {
	decl := false
	ast.Inspect(body, func(n ast.Node) bool {
		if vs, ok := n.(*ast.ValueSpec); ok {
			for i, nm := range vs.Names {
				if nm.Name == name && i >= len(vs.Values) {
					decl = true
				}
			}
		}
		return true
	})
	return decl
}

func litSetsAuthSource(lit *ast.CompositeLit) bool {
	for _, elt := range lit.Elts {
		if kv, ok := elt.(*ast.KeyValueExpr); ok {
			if key, ok := kv.Key.(*ast.Ident); ok && fieldSetsAuthSource(key.Name, kv.Value) {
				return true
			}
		}
	}
	return false
}

func fieldSetsAuthSource(field string, value ast.Expr) bool {
	switch field {
	case "APIKeyEnvVar":
		if bl, ok := value.(*ast.BasicLit); ok && bl.Kind == token.STRING {
			s, _ := strconv.Unquote(bl.Value)
			return s != ""
		}
		return true // a non-literal expression (a constant or variable): not empty by construction here
	case "NoAPIKey":
		id, ok := value.(*ast.Ident)
		return ok && id.Name == "true"
	}
	return false
}

// Plants: the scanner fails a wrapper with neither field, accepts NoAPIKey: true
// and APIKeyEnvVar, and fails a variable config lacking both.
func TestOpenAIWrapperCallsSpecifyAuthSourcePlants(t *testing.T) {
	scan := func(body string) int {
		dir := t.TempDir()
		src := "package w\n\nimport \"github.com/digitallysavvy/go-ai/pkg/providers/openai\"\n\nfunc f(k string) {\n" + body + "\n}\n"
		if err := os.WriteFile(filepath.Join(dir, "w.go"), []byte(src), 0o600); err != nil {
			t.Fatal(err)
		}
		v, _ := scanOpenAIWrapperCalls(t, dir)
		return len(v)
	}
	for _, c := range []struct {
		name, body string
		want       int
	}{
		{"neither", `_ = openai.New(openai.Config{APIKey: k})`, 1},
		{"no key at all", `_ = openai.New(openai.Config{})`, 1},
		{"NoAPIKey", `_ = openai.New(openai.Config{NoAPIKey: true})`, 0},
		{"NoAPIKey false", `_ = openai.New(openai.Config{NoAPIKey: false})`, 1},
		{"env var", `_ = openai.New(openai.Config{APIKeyEnvVar: "X_API_KEY"})`, 0},
		{"empty env var", `_ = openai.New(openai.Config{APIKeyEnvVar: ""})`, 1},
		{"variable lacking both", "cfg := openai.Config{APIKey: k}\n_ = openai.New(cfg)", 1},
		{"variable with NoAPIKey literal", "cfg := openai.Config{NoAPIKey: true}\n_ = openai.New(cfg)", 0},
		{"variable assigned later", "cfg := openai.Config{APIKey: k}\ncfg.APIKeyEnvVar = \"X\"\n_ = openai.New(cfg)", 0},
		{"unresolvable variable", "var cfg openai.Config\n_ = openai.New(cfg)", 1},
	} {
		if got := scan(c.body); got != c.want {
			t.Errorf("%s: %d violations, want %d", c.name, got, c.want)
		}
	}
}

// leakFixtureKey is a fixture standing in for OPENAI_API_KEY. Generated test
// fixture, not a credential. Built from parts so that no source literal matches
// a token pattern.
func leakFixtureKey() string { return "sk-" + "FAKEopenaiLeakFixture0123456789" }

type headerCapture struct {
	mu   sync.Mutex
	seen []http.Header
}

func (c *headerCapture) add(h http.Header) {
	c.mu.Lock()
	c.seen = append(c.seen, h.Clone())
	c.mu.Unlock()
}

type roundTripFn func(*http.Request) (*http.Response, error)

func (f roundTripFn) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

const leakChatBody = `{"id":"1","object":"chat.completion","model":"m","choices":[{"index":0,"message":{"role":"assistant","content":"hi"},"finish_reason":"stop"}],"usage":{"prompt_tokens":1,"completion_tokens":1,"total_tokens":2}}`
const leakResponsesBody = `{"id":"r","object":"response","created_at":1,"status":"completed","model":"m","output":[],"usage":{"input_tokens":1,"output_tokens":1,"total_tokens":2}}`
const leakCompletionBody = `{"id":"1","object":"text_completion","model":"m","choices":[{"index":0,"text":"hi","finish_reason":"stop"}],"usage":{"prompt_tokens":1,"completion_tokens":1,"total_tokens":2}}`

func leakCall(t *testing.T, model provider.LanguageModel) {
	t.Helper()
	if _, err := model.DoGenerate(context.Background(), &provider.GenerateOptions{Prompt: types.Prompt{Text: "hi"}}); err != nil {
		t.Logf("DoGenerate: %v", err) // the canned body may not satisfy every model; the request is what counts
	}
}

func assertNoLeak(t *testing.T, name string, headers []http.Header) {
	t.Helper()
	if len(headers) == 0 {
		t.Fatalf("%s: no request reached the server", name)
	}
	for _, h := range headers {
		for k, vs := range h {
			for _, v := range vs {
				if strings.Contains(v, leakFixtureKey()) {
					t.Errorf("%s sent the OpenAI key in %s: %q", name, k, v)
				}
			}
		}
	}
}

// Bedrock Mantle in SigV4 mode, Chat and Responses: no Authorization: Bearer
// from the wrapped OpenAI client reaches the signer (the request is signed, its
// SignedHeaders do not list authorization) and OPENAI_API_KEY is never sent.
func TestMantleSigV4DoesNotSendOpenAIKey(t *testing.T) {
	t.Setenv("OPENAI_API_KEY", leakFixtureKey())
	t.Setenv("AWS_BEARER_TOKEN_BEDROCK", "")
	for _, kind := range []string{"chat", "responses"} {
		t.Run(kind, func(t *testing.T) {
			var c headerCapture
			base := roundTripFn(func(r *http.Request) (*http.Response, error) {
				c.add(r.Header)
				body := leakChatBody
				if kind == "responses" {
					body = leakResponsesBody
				}
				return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": []string{"application/json"}}, Body: io.NopCloser(strings.NewReader(body)), Request: r}, nil
			})
			p := mantle.New(mantle.ProviderSettings{Region: "us-east-1", AccessKeyID: "AKIDEXAMPLE", SecretAccessKey: "secretexample", HTTPClient: &http.Client{Transport: base}})
			var model provider.LanguageModel
			var err error
			if kind == "chat" {
				model, err = p.Chat("openai.gpt-oss-20b-1:0")
			} else {
				model, err = p.Responses("openai.gpt-oss-20b-1:0")
			}
			if err != nil {
				t.Fatal(err)
			}
			leakCall(t, model)
			assertNoLeak(t, "mantle "+kind, c.seen)
			for _, h := range c.seen {
				auth := h.Get("Authorization")
				if !strings.HasPrefix(auth, "AWS4-HMAC-SHA256") {
					t.Errorf("Authorization = %q, want a SigV4 signature", auth)
				}
				signed := strings.SplitN(strings.SplitN(auth, "SignedHeaders=", 2)[1], ",", 2)[0]
				if strings.Contains(";"+signed+";", ";authorization;") {
					t.Errorf("SignedHeaders %q contains authorization", signed)
				}
			}
		})
	}
}

func leakAzureServer(t *testing.T, c *headerCapture, body string) *httptest.Server {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c.add(r.Header)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)
	return srv
}

// Azure Completion and Responses models (built from the provider, and restored
// from a serialized model) never send OPENAI_API_KEY: they carry Azure's own key
// header, or none.
func TestAzureModelsDoNotSendOpenAIKey(t *testing.T) {
	t.Setenv("OPENAI_API_KEY", leakFixtureKey())
	t.Setenv("AZURE_API_KEY", "")
	for _, kind := range []string{"completion", "responses"} {
		t.Run(kind, func(t *testing.T) {
			var c headerCapture
			body := leakCompletionBody
			if kind == "responses" {
				body = leakResponsesBody
			}
			srv := leakAzureServer(t, &c, body)
			p, err := azure.New(azure.Config{APIKey: "azure-fixture-key", BaseURL: srv.URL})
			if err != nil {
				t.Fatal(err)
			}
			var model provider.LanguageModel
			if kind == "completion" {
				model, err = p.CompletionModel("dep")
			} else {
				model, err = p.ResponsesModel("dep")
			}
			if err != nil {
				t.Fatal(err)
			}
			leakCall(t, model)
			assertNoLeak(t, "azure "+kind, c.seen)
		})
	}
}

// The deserialisation paths of Azure (completion and responses) build their
// openai.Config from the serialized config: OPENAI_API_KEY is not sent either,
// with or without a key in the serialized config. (A config restored without
// Azure's name fell back to OPENAI_API_KEY before the deserialisers set
// NoAPIKey.)
func TestAzureDeserializedModelsDoNotSendOpenAIKey(t *testing.T) {
	t.Setenv("OPENAI_API_KEY", leakFixtureKey())
	t.Setenv("AZURE_API_KEY", "")
	for _, kind := range []string{"completion", "responses"} {
		t.Run(kind, func(t *testing.T) {
			var c headerCapture
			body := leakCompletionBody
			if kind == "responses" {
				body = leakResponsesBody
			}
			srv := leakAzureServer(t, &c, body)
			p, err := azure.New(azure.Config{APIKey: "azure-fixture-key", BaseURL: srv.URL})
			if err != nil {
				t.Fatal(err)
			}
			var model provider.LanguageModel
			if kind == "completion" {
				model, err = p.CompletionModel("dep")
			} else {
				model, err = p.ResponsesModel("dep")
			}
			if err != nil {
				t.Fatal(err)
			}
			sm, ok := model.(provider.SerializableModel)
			if !ok {
				t.Skipf("%T is not serializable", model)
			}
			serialized := sm.Serialize()
			// the serialized config as a workflow boundary would carry it, and a
			// stripped variant without any credential-looking field
			var asSerialized map[string]interface{}
			raw, _ := json.Marshal(serialized.Config)
			_ = json.Unmarshal(raw, &asSerialized)
			for name, cfg := range map[string]map[string]interface{}{"as serialized": asSerialized, "no key": {"baseURL": srv.URL}} {
				c.seen = nil
				restored, err := provider.DeserializeModel(provider.SerializedModel{Provider: serialized.Provider, ModelID: serialized.ModelID, Config: cfg})
				if err != nil {
					t.Fatalf("%s: %v", name, err)
				}
				leakCall(t, restored)
				if len(c.seen) == 0 {
					t.Logf("%s: no request (keyless restore fails before sending)", name)
					continue
				}
				assertNoLeak(t, "azure restored "+kind+" "+name, c.seen)
			}
		})
	}
}
