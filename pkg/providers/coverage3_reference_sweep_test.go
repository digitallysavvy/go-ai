package providers_test

import (
	"context"
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	bedrockanthropic "github.com/digitallysavvy/go-ai/pkg/providers/bedrock/anthropic"
	vertexanthropic "github.com/digitallysavvy/go-ai/pkg/providers/googlevertex/anthropic"
	vertexxai "github.com/digitallysavvy/go-ai/pkg/providers/googlevertex/xai"
)

// A file part whose provider file reference is empty, or names no file for the
// provider, must never be dropped or sent empty: the provider returns the
// error TS throws, before any request is built. This sweep drives every
// language model that can receive a file part through four reference shapes
// and checks the error and that no request was sent.

type c3Expect int

const (
	// c3NoSuch: *errors.NoSuchProviderReferenceError.
	c3NoSuch c3Expect = iota
	// c3Unsupported: *errors.UnsupportedFunctionalityError (the provider has
	// no file-ID API; TS rejects every reference).
	c3Unsupported
	// c3AnyError: some error and no request (the model takes no file parts).
	c3AnyError
	// c3PassThrough: the reference goes to the provider as given (gateway,
	// TS `return part`): a request is sent.
	c3PassThrough
	// c3Text: a tool result that the provider sends as the JSON text of its
	// content (TS JSON.stringify of the tool output): a request is sent and
	// its body still names the reference. Nothing is dropped or emptied.
	c3Text
	// c3Drops: TS drops this part and says so with a warning (open-responses
	// tool content, Hugging Face tool messages, Mistral tool chunks, Prodia
	// and DeepSeek non-image files): a request is sent.
	c3Drops
)

type c3Row struct {
	name  string
	dir   string // provider directory, for confBuildWith ("" = custom build)
	model string // provider method that builds the model ("" = LanguageModel)
	id    string // model id ("" = "m")
	build func(c *http.Client) (provider.LanguageModel, error)
	// key is the name the provider resolves its own file ID under.
	key  string
	user c3Expect
	tool c3Expect
	// special overrides the expectation for one input.
	special func(where, mediaType, shape string) (c3Expect, bool)
}

// c3DeepSeek: DeepSeek reads only image file parts and warns about any other
// file part (TS); an image reference with no ID is an error, in a tool result
// too.
func c3DeepSeek(where, mediaType, shape string) (c3Expect, bool) {
	if where == "user" && mediaType != "image/png" {
		return c3Drops, true
	}
	if where == "tool" && mediaType == "image/png" {
		return c3NoSuch, true
	}
	return 0, false
}

type c3Counter struct {
	n    atomic.Int64
	body atomic.Value // string: the last request body
}

func (c *c3Counter) RoundTrip(req *http.Request) (*http.Response, error) {
	c.n.Add(1)
	if req.Body != nil {
		b, _ := io.ReadAll(req.Body)
		c.body.Store(string(b))
	}
	return nil, errors.New("c3: no network in this test")
}

func c3Build(r c3Row, client *http.Client) (provider.LanguageModel, error) {
	if r.build != nil {
		return r.build(client)
	}
	p, err := confBuildWith(r.dir, "https://api.c3.test/v1", nil, func(cfg reflect.Value) {
		if f := cfg.FieldByName("HTTPClient"); f.IsValid() && f.CanSet() {
			f.Set(reflect.ValueOf(client))
		}
	})
	if err != nil {
		return nil, err
	}
	id := r.id
	if id == "" {
		id = "m"
	}
	if r.model == "" {
		return p.LanguageModel(id)
	}
	mt := reflect.ValueOf(p).MethodByName(r.model)
	if !mt.IsValid() {
		return nil, fmt.Errorf("no method %s", r.model)
	}
	out := mt.Call([]reflect.Value{reflect.ValueOf(id)})
	if !out[1].IsNil() {
		return nil, out[1].Interface().(error)
	}
	return out[0].Interface().(provider.LanguageModel), nil
}

var c3Rows = []c3Row{
	{name: "alibaba", dir: "alibaba", key: "alibaba", user: c3Unsupported, tool: c3Text},
	{name: "anthropic", dir: "anthropic", key: "anthropic", user: c3NoSuch, tool: c3NoSuch},
	{name: "anthropicaws", dir: "anthropicaws", key: "anthropic", user: c3NoSuch, tool: c3NoSuch},
	{name: "azure.chat", dir: "azure", model: "ChatModel", key: "azure", user: c3NoSuch, tool: c3Text},
	{name: "azure.responses", dir: "azure", model: "ResponsesModel", key: "azure", user: c3NoSuch, tool: c3NoSuch},
	{name: "baseten", dir: "baseten", key: "baseten", user: c3NoSuch, tool: c3Text},
	{name: "bedrock", dir: "bedrock", key: "bedrock", user: c3Unsupported, tool: c3Unsupported},
	{name: "bedrock.anthropic", key: "anthropic", user: c3NoSuch, tool: c3NoSuch, build: func(c *http.Client) (provider.LanguageModel, error) {
		return bedrockanthropic.New(bedrockanthropic.Config{Region: "us-east-1", BearerToken: "k", BaseURL: "https://api.c3.test", HTTPClient: c}).LanguageModel("anthropic.claude-sonnet-4-5-20250929-v1:0")
	}},
	{name: "cerebras", dir: "cerebras", key: "cerebras", user: c3NoSuch, tool: c3Text},
	{name: "cohere", dir: "cohere", key: "cohere", user: c3Unsupported, tool: c3Text},
	{name: "deepinfra", dir: "deepinfra", key: "deepinfra", user: c3NoSuch, tool: c3Text},
	{name: "deepseek", dir: "deepseek", key: "deepseek", user: c3NoSuch, tool: c3Text, special: c3DeepSeek},
	{name: "fireworks", dir: "fireworks", key: "fireworks", user: c3NoSuch, tool: c3Text},
	{name: "gateway", dir: "gateway", key: "gateway", user: c3PassThrough, tool: c3PassThrough},
	{name: "gmicloud", dir: "gmicloud", key: "gmicloud", user: c3NoSuch, tool: c3Text},
	{name: "google", dir: "google", key: "google", user: c3NoSuch, tool: c3Text},
	{name: "googlevertex", dir: "googlevertex", key: "google", user: c3Unsupported, tool: c3Text},
	{name: "googlevertex.anthropic", key: "anthropic", user: c3NoSuch, tool: c3NoSuch, build: func(c *http.Client) (provider.LanguageModel, error) {
		return vertexanthropic.New(vertexanthropic.Options{Project: "p", Location: "us-east5", BaseURL: "https://api.c3.test", HTTPClient: c,
			AuthToken: func(context.Context) (string, error) { return "tok", nil }}).LanguageModel("claude-sonnet-4-5@20250929")
	}},
	{name: "googlevertex.xai", key: "googleVertex", user: c3NoSuch, tool: c3Text, build: func(c *http.Client) (provider.LanguageModel, error) {
		p, err := vertexxai.New(vertexxai.Config{Project: "p", AccessToken: confSecret(), HTTPClient: c})
		if err != nil {
			return nil, err
		}
		return p.LanguageModel(vertexxai.ModelGrok41FastReasoning)
	}},
	{name: "groq", dir: "groq", key: "groq", user: c3Unsupported, tool: c3Text},
	{name: "huggingface", dir: "huggingface", key: "huggingface", user: c3Unsupported, tool: c3Drops},
	{name: "minimax", dir: "minimax", key: "minimax", user: c3NoSuch, tool: c3NoSuch},
	{name: "mistral", dir: "mistral", key: "mistral", user: c3Unsupported, tool: c3Drops},
	{name: "moonshot", dir: "moonshot", key: "moonshotai", user: c3NoSuch, tool: c3Text, special: func(where, mediaType, shape string) (c3Expect, bool) {
		// TS: the media type is checked first (a PDF is unsupported), and a
		// "moonshotai" key with an empty value is not an ms:// URL.
		if where == "user" && (mediaType != "image/png" || shape == "emptyValue") {
			return c3Unsupported, true
		}
		return 0, false
	}},
	{name: "ollama", dir: "ollama", key: "ollama", user: c3NoSuch, tool: c3Text},
	{name: "openai.chat", dir: "openai", model: "ChatModel", key: "openai", user: c3NoSuch, tool: c3Text},
	{name: "openai.responses", dir: "openai", model: "ResponsesModel", key: "openai", user: c3NoSuch, tool: c3NoSuch},
	{name: "openresponses", dir: "openresponses", key: "openresponses", user: c3Unsupported, tool: c3Drops},
	{name: "perplexity", dir: "perplexity", key: "perplexity", user: c3Unsupported, tool: c3Unsupported},
	{name: "prodia", dir: "prodia", key: "prodia", user: c3Unsupported, tool: c3Drops, special: func(where, mediaType, shape string) (c3Expect, bool) {
		// Prodia reads only an image file part and ignores the rest (TS).
		if where == "tool" || mediaType != "image/png" {
			return c3Drops, true
		}
		return 0, false
	}},
	{name: "quiverai", dir: "quiverai", key: "quiverai", user: c3AnyError, tool: c3Drops},
	{name: "subquadratic", dir: "subquadratic", key: "subquadratic", user: c3NoSuch, tool: c3Text},
	{name: "tencent", dir: "tencent", key: "tencent", user: c3NoSuch, tool: c3Text},
	{name: "together", dir: "together", key: "togetherai", user: c3NoSuch, tool: c3Text},
	{name: "vercel", dir: "vercel", key: "vercel", user: c3NoSuch, tool: c3Text},
	{name: "xai", dir: "xai", key: "xai", user: c3NoSuch, tool: c3NoSuch},
	{name: "zai", dir: "zai", key: "zai", user: c3NoSuch, tool: c3Text},
}

// c3Shapes are the four inputs: a nil map, an empty map, a map without the
// provider's key, and the provider's key with an empty value.
func c3Shapes(key string) map[string]types.ProviderReference {
	return map[string]types.ProviderReference{
		"nil":          nil,
		"empty":        {},
		"otherKey":     {"zz-other-provider": "file-1"},
		"emptyValue":   {key: ""},
		"emptyDefault": {"": ""},
	}
}

func c3Prompts(ref types.ProviderReference, mediaType string) map[string]types.Prompt {
	file := types.FileData{Type: types.FileDataTypeReference, Reference: ref}
	user := types.Prompt{Messages: []types.Message{{Role: types.RoleUser, Content: []types.ContentPart{
		types.TextContent{Text: "hi"},
		types.FileContent{MediaType: mediaType, FileData: file},
	}}}}
	tool := types.Prompt{Messages: []types.Message{
		{Role: types.RoleUser, Content: []types.ContentPart{types.TextContent{Text: "hi"}}},
		{Role: types.RoleAssistant, Content: []types.ContentPart{types.ToolCallContent{ToolCallID: "c1", ToolName: "t", Input: "{}"}}},
		{Role: types.RoleTool, Content: []types.ContentPart{types.ToolResultContent{ToolCallID: "c1", ToolName: "t", Output: &types.ToolResultOutput{
			Type:    types.ToolResultOutputContent,
			Content: []types.ToolResultContentBlock{types.FileContentBlock{MediaType: mediaType, FileData: file}},
		}}}},
	}}
	return map[string]types.Prompt{"user": user, "tool": tool}
}

func TestCoverage3EmptyFileReferenceFailsInEveryProvider(t *testing.T) {
	for _, row := range c3Rows {
		for _, mediaType := range []string{"application/pdf", "image/png"} {
			for shape, ref := range c3Shapes(row.key) {
				for where, prompt := range c3Prompts(ref, mediaType) {
					want := row.user
					if where == "tool" {
						want = row.tool
					}
					if sp, ok := row.special, row.special != nil; ok {
						if w, hit := sp(where, mediaType, shape); hit {
							want = w
						}
					}
					for _, stream := range []bool{false, true} {
						name := fmt.Sprintf("%s/%s/%s/%s/stream=%v", row.name, mediaType, shape, where, stream)
						t.Run(name, func(t *testing.T) {
							counter := &c3Counter{}
							model, err := c3Build(row, &http.Client{Transport: counter})
							if err != nil {
								t.Fatalf("build: %v", err)
							}
							opts := &provider.GenerateOptions{Prompt: prompt, Tools: []types.Tool{{Name: "t", Description: "d", Parameters: map[string]interface{}{"type": "object"}}}}
							if stream {
								var s provider.TextStream
								s, err = model.DoStream(context.Background(), opts)
								if s != nil {
									_ = s.Close()
								}
							} else {
								_, err = model.DoGenerate(context.Background(), opts)
							}
							sent := counter.n.Load()
							if os.Getenv("C3_DUMP") != "" && sent > 0 {
								t.Logf("BODY %s %s", t.Name(), counter.body.Load())
							}
							var noSuch *providererrors.NoSuchProviderReferenceError
							var unsupported *providererrors.UnsupportedFunctionalityError
							switch want {
							case c3NoSuch:
								if !errors.As(err, &noSuch) {
									t.Errorf("err = %v (%T), want NoSuchProviderReferenceError", err, err)
								}
								if sent != 0 {
									t.Errorf("%d request(s) sent", sent)
								}
							case c3Unsupported:
								if !errors.As(err, &unsupported) {
									t.Errorf("err = %v (%T), want UnsupportedFunctionalityError", err, err)
								}
								if sent != 0 {
									t.Errorf("%d request(s) sent", sent)
								}
							case c3AnyError:
								if err == nil {
									t.Errorf("no error")
								}
								if sent != 0 {
									t.Errorf("%d request(s) sent", sent)
								}
							case c3Text:
								if sent == 0 {
									t.Errorf("no request was sent (err %v)", err)
								} else if body, _ := counter.body.Load().(string); !strings.Contains(body, "reference") {
									t.Errorf("the request does not carry the reference part: %s", body)
								}
							case c3Drops:
								if sent == 0 {
									t.Errorf("TS drops this part with a warning, but no request was sent (err %v)", err)
								}
							case c3PassThrough:
								if sent == 0 {
									t.Errorf("gateway passes the reference through, but no request was sent (err %v)", err)
								}
							}
						})
					}
				}
			}
		}
	}
}

// Every language model of every provider is either in c3Rows or listed here
// with the reason it never receives a file part.
var c3NoFileParts = map[string]string{
	"assemblyai": "transcription only", "bfl": "image only", "bytedance": "video only",
	"cartesia": "speech only", "deepgram": "speech and transcription only", "elevenlabs": "speech and transcription only",
	"fal": "image, video and transcription only", "fishaudio": "speech only", "gemini": "no constructor of its own; the google row covers it",
	"gladia": "transcription only", "heygen": "video decision model, covered by the decision-model check",
	"hume": "speech only", "klingai": "video only", "liquid": "no file parts", "lmnt": "speech only", "luma": "image and video only",
	"parallel": "search only", "replicate": "no file parts", "revai": "transcription only", "scaledown": "no language model",
	"stability": "image only", "topaz": "image and video only", "typesafeai": "no language model", "voyage": "embeddings only",
	"youcom": "search only",
}

// TestCoverage3EveryFileReferenceSiteHasARow fails when a provider or shared
// converter source file that reads a file part's provider reference is not
// named in c3Sites, and when a language-model provider has neither a row in
// c3Rows nor a reason in c3NoFileParts.
func TestCoverage3EveryFileReferenceSiteHasARow(t *testing.T) {
	covered := map[string]bool{}
	for _, row := range c3Rows {
		if row.dir != "" {
			covered[row.dir] = true
		}
	}
	for dir := range confProviderCtors {
		p, err := confBuild(dir, "https://api.c3.test/v1", nil)
		if err != nil {
			continue
		}
		if confModel(p, dir, "language") == nil {
			continue
		}
		if !covered[dir] && c3NoFileParts[dir] == "" {
			t.Errorf("provider %s has a language model but no row in c3Rows and no reason in c3NoFileParts", dir)
		}
	}
	for dir := range c3NoFileParts {
		if covered[dir] {
			t.Errorf("provider %s is in both c3Rows and c3NoFileParts", dir)
		}
	}

	var files []string
	for _, base := range []string{"providers", "providerutils"} {
		_ = filepath.WalkDir(filepath.Join("..", base), func(path string, d os.DirEntry, err error) error {
			if err == nil && !d.IsDir() && strings.HasSuffix(path, ".go") && !strings.HasSuffix(path, "_test.go") {
				files = append(files, filepath.ToSlash(path))
			}
			return nil
		})
	}
	sort.Strings(files)
	fset := token.NewFileSet()
	found := map[string]bool{}
	for _, path := range files {
		f, err := parser.ParseFile(fset, path, nil, 0)
		if err != nil {
			t.Fatalf("parse %s: %v", path, err)
		}
		hit := false
		ast.Inspect(f, func(n ast.Node) bool {
			switch x := n.(type) {
			case *ast.SelectorExpr:
				if x.Sel.Name == "FileDataTypeReference" || x.Sel.Name == "ResolveProviderReference" {
					hit = true
				}
				if x.Sel.Name == "Reference" {
					if inner, ok := x.X.(*ast.SelectorExpr); ok && inner.Sel.Name == "FileData" {
						hit = true
					}
				}
			case *ast.Ident:
				if x.Name == "FileDataTypeReference" || x.Name == "ResolveProviderReference" {
					hit = true
				}
			}
			return true
		})
		if hit {
			found[strings.TrimPrefix(path, "../")] = true
		}
	}
	for path := range found {
		if _, ok := c3Sites[path]; !ok {
			t.Errorf("%s reads a file part's provider reference but is not in c3Sites: add a row (and a c3Rows row or a decision-model test for its provider)", path)
		}
	}
	for path := range c3Sites {
		if !found[path] {
			t.Errorf("c3Sites names %s, which no longer reads a provider reference: remove the row", path)
		}
	}
}

// c3Sites names every non-test source file in pkg/providers and
// pkg/providerutils that reads a file part's provider reference, with the
// c3Rows rows (or test) that drive it. A new site must be added here.
var c3Sites = map[string]string{
	"providers/alibaba/message_converter_ts.go":        "c3Rows alibaba",
	"providers/anthropic/request.go":                   "c3Rows anthropic, anthropicaws, bedrock.anthropic, googlevertex.anthropic; container skill references call providerutils.ResolveProviderReference (TestCoverage3SharedResolver)",
	"providers/bedrock/converse_convert.go":            "c3Rows bedrock",
	"providers/cohere/language_model.go":               "c3Rows cohere",
	"providers/deepseek/message_converter.go":          "c3Rows deepseek",
	"providers/deepseek/responses_convert.go":          "deepseek.TestCoverage3DeepSeekResponsesImageReference",
	"providers/gateway/decision_model.go":              "passes the reference through as given (TS return part); c3Rows gateway covers the language model",
	"providers/gateway/language_model.go":              "c3Rows gateway",
	"providers/google/interactions_convert.go":         "google.TestCoverage3InteractionsFileReference",
	"providers/heygen/decision_model.go":               "heygen.TestCoverage3HeyGenDecisionAssetReference",
	"providers/huggingface/messages.go":                "c3Rows huggingface",
	"providers/minimax/media.go":                       "minimax.TestCoverage3MiniMaxVideoReference",
	"providers/mistral/message_converter.go":           "c3Rows mistral",
	"providers/moonshot/messages.go":                   "c3Rows moonshot",
	"providers/openai/responses/convert.go":            "c3Rows openai.responses, azure.responses, xai",
	"providers/openai/responses/provider_tool_args.go": "skill references call providerutils.ResolveProviderReference (TestCoverage3SharedResolver)",
	"providers/openai/responses/xai_input.go":          "c3Rows xai",
	"providers/openresponses/convert.go":               "c3Rows openresponses",
	"providers/perplexity/convert_input.go":            "c3Rows perplexity",
	"providers/perplexity/decision_state.go":           "decision input accepts inline image data only: every reference is UnsupportedFunctionalityError",
	"providers/prodia/language_model.go":               "c3Rows prodia",
	"providers/subquadratic/decision_model.go":         "decision input accepts inline image data only: every reference is UnsupportedFunctionalityError; c3Rows subquadratic covers the language model",
	"providerutils/prompt/anthropic.go":                "c3Rows anthropic",
	"providerutils/prompt/converter.go":                "c3Rows (every OpenAI-compatible chat provider)",
	"providerutils/prompt/file_data.go":                "providerutils/prompt TestCoverage2NormalizeFileData: a reference passes through core conversion",
	"providerutils/prompt/google.go":                   "c3Rows google, googlevertex",
	"providerutils/prompt/openai_strict_file_part.go":  "c3Rows (every OpenAI-compatible chat provider)",
	"providerutils/resolve_provider_reference.go":      "TestCoverage3SharedResolver",
}
