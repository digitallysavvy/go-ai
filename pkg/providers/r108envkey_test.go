package providers_test

import (
	"context"
	"io"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/providers/anthropicaws"
	"github.com/digitallysavvy/go-ai/pkg/providers/azure"
	"github.com/digitallysavvy/go-ai/pkg/providers/baseten"
	bedrockanthropic "github.com/digitallysavvy/go-ai/pkg/providers/bedrock/anthropic"
	"github.com/digitallysavvy/go-ai/pkg/providers/bedrock/mantle"
	"github.com/digitallysavvy/go-ai/pkg/providers/cerebras"
	"github.com/digitallysavvy/go-ai/pkg/providers/deepinfra"
	"github.com/digitallysavvy/go-ai/pkg/providers/fireworks"
	"github.com/digitallysavvy/go-ai/pkg/providers/google"
	"github.com/digitallysavvy/go-ai/pkg/providers/googlevertex"
	vertexanthropic "github.com/digitallysavvy/go-ai/pkg/providers/googlevertex/anthropic"
	vertexxai "github.com/digitallysavvy/go-ai/pkg/providers/googlevertex/xai"
	"github.com/digitallysavvy/go-ai/pkg/providers/minimax"
	"github.com/digitallysavvy/go-ai/pkg/providers/quiverai"
	"github.com/digitallysavvy/go-ai/pkg/providers/subquadratic"
	"github.com/digitallysavvy/go-ai/pkg/providers/tencent"
	"github.com/digitallysavvy/go-ai/pkg/providers/together"
	"github.com/digitallysavvy/go-ai/pkg/providers/vercel"
)

// Round 108 class sweep: a provider that wraps another vendor's client (the
// OpenAI, Anthropic, Open Responses or Gemini client) must authenticate with
// its own credentials only. With only the BASE vendor's environment set, no
// request may carry a base-vendor value; with no environment at all, an
// ordinary call with the wrapper's own explicit credentials must reach the
// service and must not fail with a missing-key error.

// r108envkeyEnvVars lists the environment variables the base clients and the
// wrapper cloud SDK paths read; every one is set to a distinct fake in the
// "base environment only" phase.
var r108envkeyEnvVars = []string{
	"OPENAI_API_KEY", "ANTHROPIC_API_KEY", "GOOGLE_GENERATIVE_AI_API_KEY", "GEMINI_API_KEY",
	"AWS_ACCESS_KEY_ID", "AWS_SECRET_ACCESS_KEY", "AWS_SESSION_TOKEN", "AWS_BEARER_TOKEN_BEDROCK",
	"AZURE_API_KEY", "GOOGLE_VERTEX_ACCESS_TOKEN",
}

// r108envkeyOwnEnv names variables that are the wrapper's OWN environment
// (the AWS_* credentials of the AWS wrappers), not base-vendor
// values, so they are not planted in the "base environment only" phase.
var r108envkeyOwnEnv = map[string][]string{
	"bedrock/anthropic": r108envkeyAWSEnv,
	"bedrock/mantle":    r108envkeyAWSEnv,
	"anthropicaws":      r108envkeyAWSEnv,
}

// TS loads accessKeyId, secretAccessKey, sessionToken and the bearer token
// from these independently, so an AWS wrapper legitimately reads them.
var r108envkeyAWSEnv = []string{"AWS_ACCESS_KEY_ID", "AWS_SECRET_ACCESS_KEY", "AWS_SESSION_TOKEN", "AWS_BEARER_TOKEN_BEDROCK"}

func r108envkeyIsOwn(dir, v string) bool {
	for _, o := range r108envkeyOwnEnv[dir] {
		if o == v {
			return true
		}
	}
	return false
}

func r108envkeyFake(name string) string { return "r108leak" + "_" + name + "_" + "value9" }

// r108envkeyScrub empties every credential-like variable so a test starts with
// no environment dependency.
func r108envkeyScrub(t *testing.T) {
	t.Helper()
	for _, kv := range os.Environ() {
		k, _, _ := strings.Cut(kv, "=")
		for _, p := range []string{"OPENAI_", "ANTHROPIC_", "GOOGLE_", "GEMINI_", "AWS_", "AZURE_"} {
			if strings.HasPrefix(k, p) {
				t.Setenv(k, "")
			}
		}
		if strings.HasSuffix(k, "_API_KEY") || strings.HasSuffix(k, "_TOKEN") || strings.HasSuffix(k, "_BASE_URL") {
			t.Setenv(k, "")
		}
	}
}

type r108envkeyTarget struct {
	lm  func(base string) (provider.LanguageModel, error)
	emb func(base string) (provider.EmbeddingModel, error) // optional
}

const r108envkeyOwn = "own-credential-r108"

func r108envkeyTargets() map[string][]r108envkeyTarget {
	oneLM := func(f func(base string) (provider.LanguageModel, error)) []r108envkeyTarget {
		return []r108envkeyTarget{{lm: f}}
	}
	tok := func(context.Context) (string, error) { return r108envkeyOwn, nil }
	return map[string][]r108envkeyTarget{
		"subquadratic": oneLM(func(b string) (provider.LanguageModel, error) {
			return subquadratic.New(subquadratic.Config{APIKey: r108envkeyOwn, BaseURL: b}).LanguageModel("m")
		}),
		"baseten": oneLM(func(b string) (provider.LanguageModel, error) {
			return baseten.New(baseten.Config{APIKey: r108envkeyOwn, BaseURL: b}).LanguageModel("m")
		}),
		"together": {{
			lm: func(b string) (provider.LanguageModel, error) {
				return together.New(together.Config{APIKey: r108envkeyOwn, BaseURL: b}).LanguageModel("m")
			},
			emb: func(b string) (provider.EmbeddingModel, error) {
				return together.New(together.Config{APIKey: r108envkeyOwn, BaseURL: b}).EmbeddingModel("m")
			},
		}},
		"vercel": oneLM(func(b string) (provider.LanguageModel, error) {
			return vercel.New(vercel.Config{APIKey: r108envkeyOwn, BaseURL: b}).LanguageModel("m")
		}),
		"deepinfra": {{
			lm: func(b string) (provider.LanguageModel, error) {
				return deepinfra.New(deepinfra.Config{APIKey: r108envkeyOwn, BaseURL: b}).LanguageModel("m")
			},
			emb: func(b string) (provider.EmbeddingModel, error) {
				return deepinfra.New(deepinfra.Config{APIKey: r108envkeyOwn, BaseURL: b}).EmbeddingModel("m")
			},
		}},
		"fireworks": {{
			lm: func(b string) (provider.LanguageModel, error) {
				return fireworks.New(fireworks.Config{APIKey: r108envkeyOwn, BaseURL: b}).LanguageModel("m")
			},
			emb: func(b string) (provider.EmbeddingModel, error) {
				return fireworks.New(fireworks.Config{APIKey: r108envkeyOwn, BaseURL: b}).EmbeddingModel("m")
			},
		}, {
			lm: func(b string) (provider.LanguageModel, error) {
				return fireworks.New(fireworks.Config{APIKey: r108envkeyOwn, BaseURL: b}).CompletionModel("m")
			},
		}},
		"cerebras": oneLM(func(b string) (provider.LanguageModel, error) {
			return cerebras.New(cerebras.Config{APIKey: r108envkeyOwn, BaseURL: b}).LanguageModel("m")
		}),
		"tencent": {{
			lm: func(b string) (provider.LanguageModel, error) {
				return tencent.New(tencent.Config{APIKey: r108envkeyOwn, BaseURL: b}).LanguageModel("m")
			},
		}},
		"quiverai": oneLM(func(b string) (provider.LanguageModel, error) {
			return quiverai.New(quiverai.Config{APIKey: r108envkeyOwn, BaseURL: b}).LanguageModel("m")
		}),
		"minimax": oneLM(func(b string) (provider.LanguageModel, error) {
			return minimax.New(minimax.Config{APIKey: r108envkeyOwn, BaseURL: b}).LanguageModel("MiniMax-M2")
		}),
		"azure": {{
			lm: func(b string) (provider.LanguageModel, error) {
				p, err := azure.New(azure.Config{APIKey: r108envkeyOwn, BaseURL: b, ResourceName: "res"})
				if err != nil {
					return nil, err
				}
				return p.LanguageModel("m")
			},
			emb: func(b string) (provider.EmbeddingModel, error) {
				p, err := azure.New(azure.Config{APIKey: r108envkeyOwn, BaseURL: b, ResourceName: "res"})
				if err != nil {
					return nil, err
				}
				return p.EmbeddingModel("m")
			},
		}},
		"google": {{
			lm: func(b string) (provider.LanguageModel, error) {
				return google.New(google.Config{APIKey: r108envkeyOwn, BaseURL: b}).LanguageModel("gemini-2.0-flash")
			},
		}},
		"googlevertex": {{
			lm: func(b string) (provider.LanguageModel, error) {
				p, err := googlevertex.New(googlevertex.Config{Project: "p", Location: "us-central1", AuthToken: tok, BaseURL: b})
				if err != nil {
					return nil, err
				}
				return p.LanguageModel("gemini-2.0-flash")
			},
		}, {
			lm: func(b string) (provider.LanguageModel, error) {
				return googlevertex.NewMaaS(googlevertex.MaaSConfig{Project: "p", Location: "us-central1", BaseURL: b, AuthToken: tok}).LanguageModel("m")
			},
		}},
		"googlevertex/anthropic": oneLM(func(b string) (provider.LanguageModel, error) {
			return vertexanthropic.New(vertexanthropic.Options{Project: "p", Location: "us-east5", BaseURL: b, AuthToken: tok}).LanguageModel("claude-sonnet-4-5")
		}),
		"googlevertex/xai": oneLM(func(b string) (provider.LanguageModel, error) {
			p, err := vertexxai.New(vertexxai.Config{Project: "p", Location: "global", BaseURL: b, AuthToken: tok})
			if err != nil {
				return nil, err
			}
			return p.LanguageModel("xai/grok-4")
		}),
		"bedrock/anthropic": oneLM(func(b string) (provider.LanguageModel, error) {
			return bedrockanthropic.New(bedrockanthropic.Config{
				Region: "us-east-1", BaseURL: b,
				Credentials: &bedrockanthropic.AWSCredentials{AccessKeyID: "AKIDOWN", SecretAccessKey: "ownsecret"},
			}).LanguageModel("anthropic.claude-sonnet-4-5-20250929-v1:0")
		}),
		"bedrock/mantle": oneLM(func(b string) (provider.LanguageModel, error) {
			return mantle.New(mantle.ProviderSettings{Region: "us-east-1", BaseURL: b + "/v1", AccessKeyID: "AKIDOWN", SecretAccessKey: "ownsecret"}).Chat("openai.gpt-oss-120b-1:0")
		}),
		"anthropicaws": oneLM(func(b string) (provider.LanguageModel, error) {
			p, err := anthropicaws.New(anthropicaws.Config{Region: "us-east-1", WorkspaceID: "ws", APIKey: r108envkeyOwn, BaseURL: b})
			if err != nil {
				return nil, err
			}
			return p.LanguageModel("claude-sonnet-4-5")
		}),
	}
}

// Directories that are not wrappers of another vendor's client, with the reason.
var r108envkeyNotWrappers = map[string]string{
	".": "package doc only",
	// Base clients themselves.
	"openai": "the OpenAI base client", "openai/responses": "OpenAI base helper", "openai/tool": "OpenAI base helper",
	"anthropic": "the Anthropic base client", "anthropic/tools": "Anthropic base helper",
	"openresponses": "the Open Responses base client", "gemini": "the shared Gemini base",
	"deepseek": "DeepSeek's own client (also reused by azure, covered there)",
	// Helper packages without a provider client.
	"internal/callerclient": "test kit of the HTTPClient flow tests, no provider client",
	"internal/toolshapes":   "test support of the provider-tool decision tests, no provider client",
	"bedrock/eventstream":   "decoder only", "bedrock/internal/modelcatalog": "data only",
	"gateway/errors": "error types", "gateway/internal/gen": "generated data", "gateway/tools": "tool definitions",
	"googlevertex/internal": "internal helpers",
	// Providers with their own HTTP client and no other vendor's client.
	"alibaba": "own client", "assemblyai": "own client", "bedrock": "own Converse client (SigV4/bearer built in)",
	"bfl": "own client", "bytedance": "own client", "cartesia": "own client", "cohere": "own client",
	"deepgram": "own client", "elevenlabs": "own client", "fal": "own client", "fishaudio": "own client",
	"gateway": "own client", "gladia": "own client", "gmicloud": "own client", "groq": "own client",
	"heygen": "own client", "huggingface": "own client", "hume": "own client", "klingai": "own client",
	"liquid": "own client", "lmnt": "own client", "luma": "own client", "mistral": "own client",
	"moonshot": "own client", "ollama": "own client", "parallel": "own client", "perplexity": "own client",
	"prodia": "own client", "replicate": "own client", "revai": "own client", "scaledown": "own client",
	"stability": "own client", "topaz": "own client", "typesafeai": "own client", "voyage": "own client",
	"xai": "own client", "youcom": "own client", "zai": "own client",
}

var r108envkeyBaseCtor = regexp.MustCompile(`\b(openai|anthropic|openresponses|gemini|deepseek|vertexanthropic)\.(New[A-Za-z]*|Create[A-Za-z]*)\(`)

// Every provider directory is classified: driven here (a wrapper) or named as
// not a wrapper. A directory that constructs a base client without a driver
// fails, so a new wrapper cannot be skipped.
func TestR108envkeyEveryProviderDirIsClassified(t *testing.T) {
	targets := r108envkeyTargets()
	dirs := map[string]bool{}
	constructs := map[string]string{}
	err := filepath.WalkDir(".", func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if d.Name() == "testdata" {
				return fs.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") || d.Name() == "doc.go" {
			return nil
		}
		dir := filepath.ToSlash(filepath.Dir(path))
		dirs[dir] = true
		src, rerr := os.ReadFile(path)
		if rerr != nil {
			return rerr
		}
		if m := r108envkeyBaseCtor.Find(src); m != nil {
			constructs[dir] = string(m)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for d := range dirs {
		names = append(names, d)
	}
	sort.Strings(names)
	for _, d := range names {
		_, driven := targets[d]
		reason, skipped := r108envkeyNotWrappers[d]
		switch {
		case driven:
			// ok
		case skipped:
			if c, ok := constructs[d]; ok && d != "openai" && d != "anthropic" && d != "openresponses" && d != "gemini" && d != "deepseek" {
				t.Errorf("%s is listed as %q but constructs %s: drive it", d, reason, c)
			}
		default:
			t.Errorf("provider directory %s is neither driven nor listed in r108envkeyNotWrappers: classify it", d)
		}
	}
	for d := range targets {
		if !dirs[d] {
			t.Errorf("driver for %s but no such provider directory", d)
		}
	}
}

func TestR108envkeyWrapperEnvironmentIsolation(t *testing.T) {
	names := make([]string, 0)
	targets := r108envkeyTargets()
	for n := range targets {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, name := range names {
		for i, tg := range targets[name] {
			for _, kind := range []string{"language", "embedding"} {
				if kind == "embedding" && tg.emb == nil {
					continue
				}
				for _, phase := range []string{"baseEnvOnly", "noEnv"} {
					t.Run(name+"/"+string(rune('0'+i))+"/"+kind+"/"+phase, func(t *testing.T) {
						r108envkeyScrub(t)
						if phase == "baseEnvOnly" {
							for _, v := range r108envkeyEnvVars {
								if !r108envkeyIsOwn(name, v) {
									t.Setenv(v, r108envkeyFake(v))
								}
							}
						}
						var mu sync.Mutex
						var wire []string
						srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
							b, _ := io.ReadAll(r.Body)
							var sb strings.Builder
							sb.WriteString(r.URL.String() + "\n")
							for k, vs := range r.Header {
								sb.WriteString(k + ": " + strings.Join(vs, ",") + "\n")
							}
							sb.Write(b)
							mu.Lock()
							wire = append(wire, sb.String())
							mu.Unlock()
							w.Header().Set("Content-Type", "application/json")
							w.WriteHeader(http.StatusInternalServerError)
							_, _ = w.Write([]byte(`{"error":{"message":"stop"}}`))
						}))
						defer srv.Close()

						var callErr error
						if kind == "language" {
							m, err := tg.lm(srv.URL)
							if err != nil {
								t.Fatalf("construct: %v", err)
							}
							_, callErr = m.DoGenerate(context.Background(), &provider.GenerateOptions{Prompt: types.Prompt{Text: "hi"}})
						} else {
							m, err := tg.emb(srv.URL)
							if err != nil {
								t.Fatalf("construct: %v", err)
							}
							_, callErr = m.DoEmbed(context.Background(), "hi", nil)
						}
						mu.Lock()
						defer mu.Unlock()
						if phase == "noEnv" {
							if providererrors.IsLoadAPIKeyError(callErr) || (callErr != nil && strings.Contains(callErr.Error(), "API key is missing")) {
								t.Errorf("missing-key error with the wrapper's own credentials set: %v", callErr)
							}
							if len(wire) == 0 {
								t.Errorf("no request reached the service: %v", callErr)
							}
						}
						for _, d := range wire {
							for _, v := range r108envkeyEnvVars {
								if strings.Contains(d, r108envkeyFake(v)) {
									t.Errorf("request carries %s (a base-vendor value):\n%s", v, strings.ReplaceAll(d, r108envkeyFake(v), "<FAKE "+v+">"))
								}
							}
						}
					})
				}
			}
		}
	}
}
