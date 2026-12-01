package providers_test

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"sync"

	"github.com/digitallysavvy/go-ai/pkg/internal/tsfixture"
	"github.com/digitallysavvy/go-ai/pkg/internal/tsfixture/anthropictools"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/providers/anthropic"
	"github.com/digitallysavvy/go-ai/pkg/providers/bedrock"
	"github.com/digitallysavvy/go-ai/pkg/providers/google"
	"github.com/digitallysavvy/go-ai/pkg/providers/googlevertex"
	vertexanthropic "github.com/digitallysavvy/go-ai/pkg/providers/googlevertex/anthropic"
)

// Wire suites for the Anthropic / Google / Bedrock families live in this file
// so the shared registry stays untouched.
func init() {
	wireSuites["anthropic"] = tsfixture.WireSuite{
		RawSchemas:      true,
		BatchPrefix:     "/v1",
		LanguageResults: true,
		Skip: map[string]string{
			"splits more than 16 fields into parallel calls under the union parameter limit":  "the two extraction calls run in parallel and reach the replay server in either order, which serves the recorded responses in sequence; replayed natively by anthropic TestPort2provaSplitsMoreThan16FieldsIntoParallelCalls (port wave 2)",
			"~JSON response tool (thinking true) > should preserve allowed inline tools with": "recorded at a94c76e688 with claude-opus-4-8; TS 13b242c3de (ai@7.0.187) converts budget thinking to adaptive on that model and moved the test to claude-opus-4-6, which Go follows (r112 provport); re-record at cb13b44329 (pnpm, owner approval). Replayed natively by anthropic TestR112provportBudgetThinkingConvertedToAdaptive",
			"~should not strip temperature":                                                                                   "the TS test passes topK 0.1; Go TopK is an int",
			"AnthropicLanguageModel > doGenerate > should send the model id and settings":                                     "the TS test passes topK 0.1; Go TopK is an int",
			"~when transformRequestBody is provided":                                                                          "the transform is code in the TS test; Go has Config.TransformRequestBody",
			"~starts a batch from prepared requests and combines batch and inferred betas":                                    "provider-level headers are not captured in the batch recording config",
			"~forwards operation headers and the abort signal while retrieving results":                                       "provider-level headers are not captured in the batch recording config",
			"anthropic provider - authentication > authToken option > gets a fresh token for each stream with the same model": "the TS test never reads its empty event-stream body; the recorder's read of it ends in a JS 'Controller is already closed' TypeError. The per-stream tokens are replayed by the generate twin and by TestR85provaAnthropicAuthTokenFunc",
		},
		Provider: func(b string, m tsfixture.WireModel) (provider.Provider, error) {
			cfg := anthropic.Config{APIKey: wireAPIKey(m), BaseURL: b, Headers: wireHeaders(m)}
			// A TS authToken supplier that returns a fresh token per call
			// (the recording keeps each request's Authorization header):
			// replay the tokens in order through AuthTokenFunc.
			if tokens := wireBearerTokens(m.RequestAuth); len(tokens) > 1 {
				for k := range cfg.Headers {
					if strings.EqualFold(k, "authorization") {
						delete(cfg.Headers, k)
					}
				}
				var mu sync.Mutex
				next := 0
				cfg.APIKey = ""
				cfg.AuthTokenFunc = func(context.Context) (string, error) {
					mu.Lock()
					defer mu.Unlock()
					tok := tokens[min(next, len(tokens)-1)]
					next++
					return tok, nil
				}
			}
			if name, _, _ := strings.Cut(m.Provider, "."); name != "" && name != "anthropic" {
				cfg.Name = name
			}
			// Class settings the TS tests pass to AnthropicLanguageModel
			// (Bedrock / Vertex behave this way).
			if v, ok := m.Config["supportsNativeStructuredOutput"].(bool); ok {
				cfg.SupportsNativeStructuredOutput = &v
			}
			if v, ok := m.Config["supportsStrictTools"].(bool); ok {
				cfg.SupportsStrictTools = &v
			}
			return anthropic.New(cfg), nil
		},
		ProviderTool: anthropicWireTool,
	}
	wireSuites["google"] = tsfixture.WireSuite{
		RawSchemas: true,
		SkipModel: func(m tsfixture.WireModel) string {
			if strings.HasPrefix(m.Provider, "google.vertex") {
				return "the shared Google model with Vertex settings is replayed through googlevertex"
			}
			return ""
		},
		BatchPrefix:     "/v1beta",
		LanguageResults: true,
		Skip: map[string]string{
			"~starts a batch with inline requests when the creation body is under 20 MB": "the TS test mocks generateId (display name) and sets provider-level headers the recording does not carry",
			"~async headers handling":                                                                                                  "the TS test configures headers as (async) functions, which the recording does not carry",
			"~GoogleBatch > starts an inline image generation batch":                                                                   "the TS test mocks generateId (batch display name)",
			"~GoogleBatch > omits webhook configuration for inline input":                                                              "the TS test mocks generateId (batch display name)",
			"~GoogleBatch > omits webhook configuration for file input":                                                                "the batch display name comes from a random TS generateId",
			"~uses a resumable file upload when the creation body reaches 20 MB":                                                       "the TS test mocks generateId (batch display name) and sets provider-level headers the recording does not carry",
			"~GoogleBatch > surfaces Google HTTP errors from starting a batch":                                                         "the TS test mocks generateId (batch display name)",
			"~GoogleBatch > allows response schemas when structuredOutputs is disabled":                                                "the batch display name comes from a random TS generateId; covered by TestPortprovgGoogleBatchResponseSchema",
			"~GoogleBatch > allows JSON mode without a schema":                                                                         "the batch display name comes from a random TS generateId; covered by TestPortprovgGoogleBatchResponseSchema",
			"~tool-call + tool-result message pair through the request body (step 2)":                                                  "tool result JSON arrives as a Go map, which has no key order",
			"~warns about generation settings instead of sending them to Decisions":                                                    "the providerOptions.google warnings follow Go map key order, not TS insertion order (known difference: Go map key order)",
			"~completed function call and text stream order > google.generative-ai > preserves a completed call without a provider ID": "the TS test injects generateId () => 'generated-call-id' into the model config, which the recording does not carry (the stream order cases are replayed with that id normalized by TestR87provaStreamOrderMatchesTS in pkg/providers/google)",
		},
		Provider: func(b string, m tsfixture.WireModel) (provider.Provider, error) {
			return google.New(google.Config{APIKey: wireAPIKey(m), BaseURL: b, Headers: wireHeaders(m)}), nil
		},
		Language: func(p provider.Provider, cls, id string) (provider.LanguageModel, error) {
			if strings.Contains(cls, "Interactions") {
				if strings.HasPrefix(id, "deep-research") { // TS passes { agent: id }
					return p.(*google.Provider).InteractionsAgent(id)
				}
				return p.(*google.Provider).Interactions(id)
			}
			return p.LanguageModel(id)
		},
		// Google provider tools keep their TS args as given (the Go
		// converters read the TS-shaped ProviderArgs).
		ProviderTool: func(id, name string, args map[string]interface{}) (types.Tool, bool) {
			return types.Tool{Name: name, Type: types.ToolTypeProviderDefined, ProviderID: id, ProviderArgs: args}, true
		},
	}
	wireSuites["amazon-bedrock"] = tsfixture.WireSuite{
		RawSchemas:      true,
		RootBase:        true,
		LanguageResults: true,
		SkipStream:      "the recording keeps the Bedrock binary event-stream frames of test-server responses as text chunks; stream parsing is replayed by the case suites",
		ProviderTool:    anthropicWireTool,
		Skip: map[string]string{
			"~should combine user-provided and tool-generated betas in body":              "the TS test mocks prepareAnthropicTools and leaks anthropicBeta into the body (accepted TS bug)",
			"~should not include anthropic-beta in HTTP headers":                          "the TS test mocks prepareAnthropicTools and leaks anthropicBeta into the body (accepted TS bug)",
			"~anthropic_beta in additionalModelRequestFields when using extended context": "the TS test mocks prepareAnthropicTools and leaks anthropicBeta into the body (accepted TS bug)",
			"~should work with partial headers":                                           "the TS test signs the request with SigV4 and a signed header; Go uses the bearer token here",
			"~should stream text through the encoded Converse route":                      "the TS test file mocks the event-stream response handler and feeds it JSON lines; Go reads real frames",
			"~surfaces event stream decoding failures":                                    "the TS test fails while reading the stream (checksum); the recording carries no stream-read error",
			"~doStream fallback tool restrictions":                                        "the TS test cancels the stream of an empty fetch body unread; the recorded stream ends in a JS 'Controller is already closed' TypeError (the request bodies are compared by the doGenerate variant)",
			"~Cohere models behind application inference profile ARNs":                    "modelFamily is a per-model setting in the TS test",
			"~should properly combine headers from all sources":                           "the TS test signs the request with SigV4 and a signed header; Go uses the bearer token here",
		},
		LanguageFor: func(p provider.Provider, m tsfixture.WireModel) (provider.LanguageModel, error) {
			if family, _ := m.Config["modelFamily"].(string); family != "" { // a per-model TS setting
				return p.(*bedrock.Provider).LanguageModelWithOptions(m.ModelID, &bedrock.ModelOptions{ModelFamily: family})
			}
			return p.LanguageModel(m.ModelID)
		},
		SkipModel: func(m tsfixture.WireModel) string {
			if m.Cls != "AmazonBedrockChatLanguageModel" && m.Cls != "AmazonBedrockImageModel" && m.Cls != "AmazonBedrockEmbeddingModel" && m.Cls != "AmazonBedrockRerankingModel" {
				return "replayed through the Anthropic / Mantle sub-providers"
			}
			return ""
		},
		Provider: func(b string, m tsfixture.WireModel) (provider.Provider, error) {
			h := wireHeaders(m)
			h["x-amz-auth"] = "test-auth" // the TS tests inject it through a custom fetch
			region := "us-east-1"
			if r, ok := m.Config["region"].(string); ok && r != "" {
				region = r
			}
			return bedrock.New(bedrock.Config{APIKey: "test-api-key", Region: region, BaseURL: b, Headers: h}), nil
		},
	}
	wireSuites["google-vertex"] = tsfixture.WireSuite{
		RawSchemas:      true,
		LanguageResults: true,
		ProviderTool:    anthropicWireTool,
		Skip: map[string]string{
			"~Vertex Anthropic labels >":                                             "provider-level headers are not captured in the recording config, and the labels JSON keeps the TS object key order, which a Go map cannot",
			"~tools and thinking config for":                                         "the TS test sets Authorization as a provider-level header, which the recording does not carry",
			"~should pass headers and user agent":                                    "provider-level headers are not captured in the recording config",
			"~GoogleVertexEmbeddingModel > should pass headers correctly":            "provider-level headers are not captured in the recording config",
			"~should preserve local JSON Schema references in tool requests":         "the TS test creates the provider with apiKey (express mode), which the recording does not carry",
			"~image download transport > downloads images and redirect hops through": "TS 2ebc78b654 sends image downloads through the caller fetch; Go keeps the validated, DNS-pinned download transport (known difference: DNS protection on by default, S2), so the downloads do not reach the replay server",
			"~keeps the Express Mode API key off tool-result downloads during":       "TS 2ebc78b654 sends tool-result downloads through the caller fetch; Go keeps the validated, DNS-pinned download transport (known difference: DNS protection on by default, S2)",
		},
		Provider: func(b string, m tsfixture.WireModel) (provider.Provider, error) {
			u, err := url.Parse(b)
			if err != nil {
				return nil, err
			}
			// Speech-to-text and Cloud TTS use fixed Google hosts: send every
			// request to the replay server, keeping the path.
			client := &http.Client{Transport: hostRewriter{host: u.Host, scheme: u.Scheme}}
			if m.Cls == "AnthropicLanguageModel" && m.Provider == "anthropic.messages" {
				// The Vertex structured-output tests also run a plain
				// createAnthropic model (POST /v1/messages) for comparison.
				return wireSuites["anthropic"].Provider(b, m)
			}
			if m.Cls == "AnthropicLanguageModel" {
				opts := vertexanthropic.Options{Project: "test-project", Location: "us-east5", BaseURL: b, HTTPClient: client,
					AuthToken: func(context.Context) (string, error) { return "test-token", nil }, Headers: wireHeaders(m)}
				// TS createGoogleVertexAnthropic({ supportsNativeStructuredOutput }).
				if v, ok := m.Config["supportsNativeStructuredOutput"].(bool); ok {
					opts.SupportsNativeStructuredOutput = v
				}
				return vertexanthropic.New(opts), nil
			}
			token := "test-oauth-token"
			if strings.Contains(m.Cls, "Interactions") { // the Vertex Interactions tests' fetch token
				token = "test-token"
			}
			hdrs := wireHeaders(m)
			if auth, ok := hdrs["Authorization"]; ok { // the TS test sets the token as a provider header
				token = strings.TrimPrefix(auth, "Bearer ")
				delete(hdrs, "Authorization")
			}
			return googlevertex.New(googlevertex.Config{Project: "test-project", Location: "us-central1", AccessToken: token,
				BaseURL: b, CloudTTSBaseURL: u.Scheme + "://" + u.Host + "/v1/text:synthesize", HTTPClient: client, Headers: hdrs})
		},
		// The shared GoogleInteractionsLanguageModel with Vertex settings
		// (TS a210a29f9b labels tests) is Vertex Interactions in Go.
		Language: func(p provider.Provider, cls, id string) (provider.LanguageModel, error) {
			if vp, ok := p.(*googlevertex.Provider); ok && strings.Contains(cls, "Interactions") {
				if strings.HasPrefix(id, "deep-research") {
					return vp.InteractionsAgent(id)
				}
				return vp.Interactions(id)
			}
			return p.LanguageModel(id)
		},
	}
}

// wireBearerTokens returns the bearer tokens of the recorded requests, in
// order, when they are not all the same (a TS token supplier called once per
// request); otherwise nil.
func wireBearerTokens(auth []string) []string {
	var tokens []string
	distinct := map[string]bool{}
	for _, a := range auth {
		tok, ok := strings.CutPrefix(a, "Bearer ")
		if !ok {
			return nil
		}
		tokens = append(tokens, tok)
		distinct[tok] = true
	}
	if len(distinct) < 2 {
		return nil
	}
	return tokens
}

// hostRewriter sends every request to one host, keeping the path and query.
type hostRewriter struct{ host, scheme string }

func (h hostRewriter) RoundTrip(r *http.Request) (*http.Response, error) {
	r2 := r.Clone(r.Context())
	r2.URL.Host, r2.URL.Scheme, r2.Host = h.host, h.scheme, h.host
	return http.DefaultTransport.RoundTrip(r2)
}

// anthropicWireTool maps a TS Anthropic provider tool and keeps its SDK
// name (the TS tool's `name`, which tool choice and the tool name mapping
// use; round 88: the inline-tool fallback tests name a provider tool after
// the selected tool).
func anthropicWireTool(id, name string, args map[string]interface{}) (types.Tool, bool) {
	t, ok := anthropictools.ProviderTool(id, args)
	if ok && name != "" {
		t.Name = name
	}
	return t, ok
}
