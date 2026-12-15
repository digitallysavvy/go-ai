package providers_test

import (
	"context"
	"encoding/json"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/providers/cerebras"
	"github.com/digitallysavvy/go-ai/pkg/providers/deepseek"
	"github.com/digitallysavvy/go-ai/pkg/providers/gmicloud"
	"github.com/digitallysavvy/go-ai/pkg/providers/heygen"
	"github.com/digitallysavvy/go-ai/pkg/providers/huggingface"
	"github.com/digitallysavvy/go-ai/pkg/providers/klingai"
	"github.com/digitallysavvy/go-ai/pkg/providers/minimax"
	"github.com/digitallysavvy/go-ai/pkg/providers/moonshot"
	"github.com/digitallysavvy/go-ai/pkg/providers/openresponses"
	"github.com/digitallysavvy/go-ai/pkg/providers/quiverai"
	"github.com/digitallysavvy/go-ai/pkg/providers/typesafeai"
	"github.com/digitallysavvy/go-ai/pkg/providers/zai"
	"net/url"
	"strings"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/internal/tsfixture"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/providers/alibaba"
	"github.com/digitallysavvy/go-ai/pkg/providers/assemblyai"
	"github.com/digitallysavvy/go-ai/pkg/providers/baseten"
	"github.com/digitallysavvy/go-ai/pkg/providers/bfl"
	"github.com/digitallysavvy/go-ai/pkg/providers/bytedance"
	"github.com/digitallysavvy/go-ai/pkg/providers/cartesia"
	"github.com/digitallysavvy/go-ai/pkg/providers/cohere"
	"github.com/digitallysavvy/go-ai/pkg/providers/deepgram"
	"github.com/digitallysavvy/go-ai/pkg/providers/deepinfra"
	"github.com/digitallysavvy/go-ai/pkg/providers/elevenlabs"
	"github.com/digitallysavvy/go-ai/pkg/providers/fireworks"
	"github.com/digitallysavvy/go-ai/pkg/providers/fishaudio"
	"github.com/digitallysavvy/go-ai/pkg/providers/gateway"
	"github.com/digitallysavvy/go-ai/pkg/providers/gladia"
	"github.com/digitallysavvy/go-ai/pkg/providers/groq"
	"github.com/digitallysavvy/go-ai/pkg/providers/hume"
	"github.com/digitallysavvy/go-ai/pkg/providers/liquid"
	"github.com/digitallysavvy/go-ai/pkg/providers/luma"
	"github.com/digitallysavvy/go-ai/pkg/providers/mistral"
	"github.com/digitallysavvy/go-ai/pkg/providers/openai"
	"github.com/digitallysavvy/go-ai/pkg/providers/perplexity"
	"github.com/digitallysavvy/go-ai/pkg/providers/prodia"
	"github.com/digitallysavvy/go-ai/pkg/providers/replicate"
	"github.com/digitallysavvy/go-ai/pkg/providers/revai"
	"github.com/digitallysavvy/go-ai/pkg/providers/scaledown"
	"github.com/digitallysavvy/go-ai/pkg/providers/together"
	"github.com/digitallysavvy/go-ai/pkg/providers/topaz"
	"github.com/digitallysavvy/go-ai/pkg/providers/voyage"
	"github.com/digitallysavvy/go-ai/pkg/providers/xai"
)

const wireKey = "test-api-key"

// wireAPIKey recovers the API key the TS test used from the recorded
// authorization / x-api-key style headers.
func wireAPIKey(m tsfixture.WireModel) string {
	h, _ := m.Config["headers"].(map[string]interface{})
	for k, v := range h {
		s, _ := v.(string)
		switch strings.ToLower(k) {
		case "authorization":
			if rest := strings.TrimPrefix(s, "Bearer "); rest != s {
				return rest
			}
		}
	}
	return wireKey
}

type pf = func(base string, m tsfixture.WireModel) (provider.Provider, error)

func simple(f func(base, key string, h map[string]string) provider.Provider) pf {
	return func(base string, m tsfixture.WireModel) (provider.Provider, error) {
		return f(base, wireAPIKey(m), wireHeaders(m)), nil
	}
}

// wireMillis reads a millisecond setting of the recorded TS model config as a
// duration (zero when the config does not set it).
func wireMillis(m tsfixture.WireModel, key string) time.Duration {
	ms, _ := m.Config[key].(float64)
	return time.Duration(ms * float64(time.Millisecond))
}

// wireHeaders returns the provider-level headers the TS test configured
// (authorization and user-agent come from the API key and the SDK).
func wireHeaders(m tsfixture.WireModel) map[string]string {
	h, _ := m.Config["headers"].(map[string]interface{})
	out := map[string]string{}
	for k, v := range h {
		lk := strings.ToLower(k)
		if lk == "user-agent" {
			continue
		}
		if s, ok := v.(string); ok {
			out[k] = s
		}
	}
	return out
}

// wireSuites maps a TS package (testdata/tswire/<pkg>.jsonl.gz) to the Go
// provider replayed against it.
var wireSuites = map[string]tsfixture.WireSuite{
	"openai-compatible": {LanguageResults: true, Skip: map[string]string{
		"doGenerate > should generate distinct IDs for parallel tool calls with empty IDs": "TS generateId is random; distinct Go ids are checked in pkg/providerutils/streaming",
		"~transformRequestBody": "the transform is code in the TS test; Go has Config.TransformRequestBody",
		"doEmbed > should not emit deprecated warning when camelCase provider name key is used": "TS embedding reads only the raw provider-name key; Go also honours the camelCase key",
		"~should handle error stream parts":                                                     "TS emits stream errors as parts; Go ends the stream with the same error from Next",
		"~should preserve structured error stream parts":                                        "TS emits stream errors as parts; Go ends the stream with the same error from Next",
		"doGenerate > response format > should map top-level reasoning with mapReasoning":       "the TS test passes a mapReasoning function in the class config (TS 61a315e333); Go wrappers apply their own TS provider's mapping (fireworks: TestFireworksReasoningCoercionWarnings)",
	}, Language: func(p provider.Provider, cls, id string) (provider.LanguageModel, error) {
		op := p.(*openai.Provider)
		if strings.Contains(cls, "Completion") {
			return op.CompletionModel(id)
		}
		return op.ChatModel(id)
	}, Provider: func(b string, m tsfixture.WireModel) (provider.Provider, error) {
		name := m.Provider
		if i := indexByte(name, '.'); i > 0 {
			name = name[:i]
		}
		structured, _ := m.Config["supportsStructuredOutputs"].(bool)
		multipart, _ := m.Config["supportsMultiPartToolContent"].(bool)
		includeUsage, _ := m.Config["includeUsage"].(bool)
		return openai.New(openai.Config{APIKey: wireAPIKey(m), BaseURL: b, Name: name, OpenAICompatible: true, Headers: wireHeaders(m),
			SupportsStructuredOutputs: &structured, SupportsMultiPartToolContent: multipart, IncludeUsage: includeUsage,
			// the TS "metadata extraction" tests' testMetadataExtractor; it
			// adds nothing to a response without test_field.
			MetadataExtractor: wireTestMetadataExtractor{}}), nil
	}},
	"cohere": {RootBase: true, LanguageResults: true, SkipResults: map[string]string{
		"doStream > tool call > rejects prototype keys in streamed tool call arguments": "known difference \"JSON payloads with __proto__\": Go JSON has no prototype keys to reject",
	}, Provider: simple(func(b, k string, h map[string]string) provider.Provider {
		return cohere.New(cohere.Config{APIKey: k, BaseURL: b, Headers: h})
	})},
	"mistral": {
		LanguageResults:    true,
		ReplayNoHTTPErrors: true,
		Skip: map[string]string{
			"doGenerate > should inject JSON schema when structured outputs are disabled": "the injected schema text keeps TS object key order, which a Go map cannot",
			"~should use a custom base URL":                                               "Go mistral.Config.BaseURL is the host root and the provider adds /v1 (kept from v0.5.2); TS baseURL carries the version, so a TS /v2 base has no Go equivalent",
		},
		RootBase: true,
		Provider: simple(func(b, k string, h map[string]string) provider.Provider {
			return mistral.New(mistral.Config{APIKey: k, BaseURL: b, Headers: h})
		}),
		Language: func(p provider.Provider, cls, id string) (provider.LanguageModel, error) {
			if strings.Contains(cls, "Conversation") {
				return p.(*mistral.Provider).ConversationModel(id), nil
			}
			return p.LanguageModel(id)
		},
	},
	"voyage": {Provider: simple(func(b, k string, h map[string]string) provider.Provider {
		return voyage.New(voyage.Config{APIKey: k, BaseURL: b, Headers: h})
	})},
	"perplexity": {LanguageResults: true, Skip: map[string]string{
		"warns about unsupported options without adding fields to the request": "the warnings follow TS Object.keys(providerOptions.perplexity) insertion order; a Go map has none",
	}, Provider: simple(func(b, k string, h map[string]string) provider.Provider {
		return perplexity.New(perplexity.Config{APIKey: k, BaseURL: b, Headers: h})
	})},
	"baseten": {Provider: simple(func(b, k string, h map[string]string) provider.Provider {
		return baseten.New(baseten.Config{APIKey: k, BaseURL: b, ModelURL: b, Headers: h})
	})},
	"togetherai": {LanguageResults: true, GoAdds: "/v1", RootBase: true, Provider: simple(func(b, k string, h map[string]string) provider.Provider {
		return together.New(together.Config{APIKey: k, BaseURL: b, Headers: h})
	})},
	"deepinfra": {Skip: map[string]string{
		"~DeepInfraChatLanguageModel > usage calculation >": "the TS test builds the model with a custom url() returning the full endpoint and a mock fetch, which the provider-level replay cannot reproduce; the usage correction is covered by pkg/providers/deepinfra language_model_test.go",
	}, GoAdds: "/inference", GoPrefix: func(p string) string {
		if root, ok := strings.CutSuffix(p, "/inference"); ok {
			return root + "/openai"
		}
		return p + "/openai"
	}, Provider: simple(func(b, k string, h map[string]string) provider.Provider {
		return deepinfra.New(deepinfra.Config{APIKey: k, BaseURL: b, Headers: h})
	})},
	"fireworks": {LanguageResults: true, Skip: map[string]string{
		"FireworksImageModel > doGenerate > should handle empty response body": "the TS mock serves new Response(null) with status 200, a null body real fetch gives only a 204 / 205 (an empty 200 body is an empty stream, so TS returns an empty image); the null-body case is covered at 204 by TestR89provbEmptyImageBodyKeepsHeaders and TestR99provbSyncImageEmptyBody (review round 99)",
	}, GoAdds: "/inference/v1", GoPrefix: func(string) string { return "/inference" }, Provider: simple(func(b, k string, h map[string]string) provider.Provider {
		return fireworks.New(fireworks.Config{APIKey: k, BaseURL: b, Headers: h, ImagePollIntervalMs: 1, ImagePollTimeoutMs: 5000})
	})},
	"luma": {Provider: simple(func(b, k string, h map[string]string) provider.Provider {
		return luma.New(luma.Config{APIKey: k, BaseURL: b, Headers: h})
	})},
	"prodia": {Skip: map[string]string{
		"ProdiaVideoModel > doGenerate - img2vid > downloads a public image URL and sends it as multipart form-data": "TS downloads the image through the caller fetch; Go keeps the validated, DNS-pinned download transport (known difference: DNS protection on by default, S2), so cdn.example.com does not resolve; the img2vid multipart body is covered by the prodia video unit tests",
	}, Provider: simple(func(b, k string, h map[string]string) provider.Provider {
		return prodia.New(prodia.Config{APIKey: k, BaseURL: b, Headers: h})
	})},
	"replicate": {Skip: map[string]string{
		"doGenerate > should cancel the prediction and rethrow the abort error when the caller aborts while polling":            "the cancel request is fire-and-forget on a goroutine and arrives after the replayed call returns; covered by TestR88provcReplicateCancelPrediction",
		"doGenerate > should cancel the prediction and rethrow the timeout error when the maximum polling attempts are reached": "the cancel request is fire-and-forget on a goroutine and arrives after the replayed call returns; covered by TestR88provcReplicateCancelPrediction",
		"doGenerate > should stop when the maximum polling attempts are reached":                                                "the cancel request is fire-and-forget on a goroutine and arrives after the replayed call returns; covered by TestR88provcReplicateCancelPrediction",
	}, Provider: simple(func(b, k string, h map[string]string) provider.Provider {
		return replicate.New(replicate.Config{APIKey: k, BaseURL: b, Headers: h})
	})},
	"topaz": {Skip: map[string]string{
		"TopazImageModel > doGenerate > throws when polling exceeds the timeout": "the number of status polls before the 1ms timeout is timing dependent (TS polls twice, Go once); both then cancel the job and fail with the same message",
		// The TS test aborts its signal when the first status poll (request 2 after the
		// submit) is answered; the job is then cancelled with the third request.
	}, AbortAfter: map[string]int{"TopazImageModel > doGenerate > cancels the job when the caller aborts while polling": 2}, Provider: simple(func(b, k string, h map[string]string) provider.Provider {
		return topaz.New(topaz.Config{APIKey: k, BaseURL: b, Headers: h, VideoPollIntervalMillis: 1, VideoPollTimeoutMillis: 5000})
	})},
	"xai": {LanguageResults: true, ReplayNoHTTPErrors: true, ProviderTool: xaiProviderTool, BatchPrefix: "/v1", Skip: map[string]string{
		"XaiImageModel > doGenerate > should respect the abort signal":                "the TS test aborts its signal right after starting the call, before any request is served; the recording cannot carry the signal (ported with a cancelled context: pkg/providers/xai TestTSPortXAIImageRespectsAbortSignal)",
		"xAI batch > uploads prepared JSONL requests and creates a file-backed batch": "provider headers are not captured in the batch recording config; ported with an in-memory transport at the TS inputs (pkg/providers/xai TestTSPortXAIBatchUploadsPreparedJSONL)",
	}, Provider: simple(func(b, k string, h map[string]string) provider.Provider {
		return xai.New(xai.Config{APIKey: k, BaseURL: b, Headers: h})
	})},
	"black-forest-labs": {Provider: simple(func(b, k string, h map[string]string) provider.Provider {
		return bfl.New(bfl.Config{APIKey: k, BaseURL: b, Headers: h, PollIntervalMillis: 1, PollTimeoutMillis: 5000})
	})},
	"bytedance": {Provider: func(b string, m tsfixture.WireModel) (provider.Provider, error) {
		return bytedance.New(bytedance.Config{APIKey: wireAPIKey(m), BaseURL: b, Headers: wireHeaders(m)})
	}},
	"cartesia": {Skip: map[string]string{
		"~through streaming transcription instead of the batch endpoint": "streaming transcription uses a websocket, which the replay does not carry",
	}, Provider: simple(func(b, k string, h map[string]string) provider.Provider {
		return cartesia.New(cartesia.Config{APIKey: k, BaseURL: b, Headers: h})
	})},
	"deepgram": {Provider: simple(func(b, k string, h map[string]string) provider.Provider {
		return deepgram.New(deepgram.Config{APIKey: k, BaseURL: b, Headers: h})
	})},
	"elevenlabs": {Skip: map[string]string{
		"~should warn about and ignore streaming-only options": "warning text names ExperimentalStreamSpeech (Go) instead of experimental_streamSpeech (TS); covered by speech_stream_test.go",
		"~should warn about and ignore dialogue options":       "warning text names ExperimentalStreamSpeech (Go) instead of experimental_streamSpeech (TS); covered by speech_stream_test.go",
	}, Provider: simple(func(b, k string, h map[string]string) provider.Provider {
		return elevenlabs.New(elevenlabs.Config{APIKey: k, BaseURL: b, Headers: h})
	})},
	"fish-audio": {Provider: simple(func(b, k string, h map[string]string) provider.Provider {
		return fishaudio.New(fishaudio.Config{APIKey: k, BaseURL: b, Headers: h})
	})},
	"hume": {Provider: simple(func(b, k string, h map[string]string) provider.Provider {
		return hume.New(hume.Config{APIKey: k, BaseURL: b, Headers: h})
	})},
	"assemblyai": {GoPrefix: func(string) string { return "/v2" }, Provider: simple(func(b, k string, h map[string]string) provider.Provider {
		return assemblyai.New(assemblyai.Config{APIKey: k, BaseURL: b, SpeechBaseURL: strings.TrimSuffix(b, "/v2"), Headers: h})
	})},
	"gladia": {GoPrefix: func(string) string { return "/v2" }, Skip: map[string]string{
		"polling > stops before the first poll when the signal is already aborted": "the TS test's fetch ignores the aborted signal so the upload succeeds; a Go call with a cancelled context fails at the upload",
		// The TS test aborts its signal once the first status poll has been answered
		// (upload, create job, poll: 3 requests) while the call waits 600000 ms for the next.
	}, AbortAfter: map[string]int{"polling > cancels the wait between polls when the signal is aborted": 3},
		ExactError: map[string]bool{
			"polling > throws TranscriptionJobPollingTimedOut after the configured pollTimeoutMs": true,
			"polling > keeps polling settings through workflow serialization":                     true,
		},
		// The TS model is built with the polling settings the test sets (pollIntervalMs,
		// pollTimeoutMs in the recorded config); without them the Go provider would poll every
		// second for ten minutes in the cases that pin the timeout.
		Provider: func(base string, m tsfixture.WireModel) (provider.Provider, error) {
			return gladia.New(gladia.Config{APIKey: wireAPIKey(m), BaseURL: base, Headers: wireHeaders(m),
				PollInterval: wireMillis(m, "pollIntervalMs"), PollTimeout: wireMillis(m, "pollTimeoutMs")}), nil
		}},
	"groq": {LanguageResults: true, GoPrefix: func(string) string { return "/openai" }, Provider: simple(func(b, k string, h map[string]string) provider.Provider {
		return groq.New(groq.Config{APIKey: k, BaseURL: b, Headers: h})
	})},
	"revai": {Provider: simple(func(b, k string, h map[string]string) provider.Provider {
		return revai.New(revai.Config{APIKey: k, BaseURL: b, Headers: h})
	})},
	"alibaba": {LanguageResults: true, Skip: map[string]string{
		"~injects the schema for other models": "the injected schema text keeps TS object key order, which a Go map cannot",
	}, Provider: simple(func(b, k string, h map[string]string) provider.Provider {
		return alibaba.New(alibaba.Config{APIKey: k, BaseURL: b, VideoBaseURL: b, EmbeddingBaseURL: b, Headers: h})
	})},
	"deepseek": {LanguageResults: true, Skip: map[string]string{
		"DeepSeekChatLanguageModel > doGenerate > tool call > json response format > should send correct request body with schema": "the injected schema text keeps TS object key order, which a Go map cannot",
	}, Provider: func(b string, m tsfixture.WireModel) (provider.Provider, error) {
		cfg := deepseek.Config{APIKey: wireAPIKey(m), BaseURL: b, Headers: wireHeaders(m)}
		if name, _, _ := strings.Cut(m.Provider, "."); name != "" && name != "deepseek" {
			cfg.Name, cfg.ProviderOptionsName = name, name
		}
		if v, ok := m.Config["supportsStructuredOutputs"].(bool); ok {
			cfg.SupportsStructuredOutputs = &v
		}
		return deepseek.New(cfg), nil
	}, Language: func(p provider.Provider, cls, id string) (provider.LanguageModel, error) {
		// deepseek__responses.jsonl.gz: TS f9d43bdaa7
		// deepseek-responses-language-model.test.ts.
		if cls == "DeepSeekResponsesLanguageModel" {
			return p.(*deepseek.Provider).ResponsesModel(id)
		}
		return p.LanguageModel(id)
	}},
	"moonshotai": {LanguageResults: true, Provider: simple(func(b, k string, h map[string]string) provider.Provider {
		return moonshot.New(moonshot.Config{APIKey: k, BaseURL: b, Headers: h})
	})},
	// Open Responses takes the full endpoint URL as its base URL.
	"open-responses": {LanguageResults: true, Skip: map[string]string{
		"~losslessly replay": "the TS test registers a hosted-tool extension in code, which the recording does not carry",
		"~extension":         "the TS test registers an extension in code, which the recording does not carry",
		"~multi-turn tool conversation > should send correct request body": "tool output JSON text keeps TS object key order, which a Go map cannot",
	}, Provider: func(b string, m tsfixture.WireModel) (provider.Provider, error) {
		endpoint := b
		if len(m.RequestURLs) > 0 {
			if u, err := url.Parse(m.RequestURLs[0]); err == nil {
				endpoint = b + u.Path
			}
		}
		return openresponses.New(openresponses.Config{Name: strings.SplitN(m.Provider, ".", 2)[0], APIKey: wireAPIKey(m), BaseURL: endpoint, Headers: wireHeaders(m)}), nil
	}},
	"huggingface": {LanguageResults: true, Provider: simple(func(b, k string, h map[string]string) provider.Provider {
		return huggingface.New(huggingface.Config{APIKey: k, BaseURL: b, Headers: h})
	})},
	"cerebras": {Provider: simple(func(b, k string, h map[string]string) provider.Provider {
		return cerebras.New(cerebras.Config{APIKey: k, BaseURL: b, Headers: h})
	})},
	"gmicloud": {LanguageResults: true, Provider: simple(func(b, k string, h map[string]string) provider.Provider {
		return gmicloud.New(gmicloud.Config{APIKey: k, BaseURL: b, Headers: h})
	})},
	"zai": {LanguageResults: true, Provider: simple(func(b, k string, h map[string]string) provider.Provider {
		return zai.New(zai.Config{APIKey: k, BaseURL: b, Headers: h})
	})},
	"klingai": {Provider: func(b string, m tsfixture.WireModel) (provider.Provider, error) {
		return klingai.New(klingai.Config{APIKey: wireAPIKey(m), BaseURL: b, Headers: wireHeaders(m)})
	}},
	"minimax": {Provider: simple(func(b, k string, h map[string]string) provider.Provider {
		return minimax.New(minimax.Config{APIKey: k, BaseURL: b, VideoBaseURL: b, ImageBaseURL: b, Headers: h})
	})},
	"heygen": {Provider: simple(func(b, k string, h map[string]string) provider.Provider {
		return heygen.New(heygen.Config{APIKey: k, BaseURL: b, Headers: h, PollIntervalMillis: 1, PollTimeoutMillis: 5000})
	})},
	"typesafe-ai": {ReplayNoHTTPErrors: true, Skip: map[string]string{
		"restores authentication from the environment when no headers are serialized":                      "depends on process environment variables set by the TS test; replayed natively by typesafeai TestSerialization_RestoresAuthFromEnvironment",
		"forwards cancellation to fetch":                                                                   "the TS test aborts inside a fetch mock; replayed natively by typesafeai TestDecisionModel_ForwardsCancellationToHTTP",
		"TypeSafe provider > provides the experimental decision capability":                                "factory-only case with no HTTP; replayed natively by typesafeai TestProvider_ProvidesDecisionCapability",
		"TypeSafe provider > retains the deprecated factory alias":                                         "factory-only case with no HTTP; replayed natively by typesafeai TestProvider_RetainsDeprecatedEvaluationFactoryAlias",
		"TypeSafe provider > rejects unsupported languageModel factories":                                  "factory-only case with no HTTP; replayed natively by typesafeai TestProvider_UnsupportedFactoriesAreNoSuchModelError",
		"TypeSafe provider > rejects unsupported embeddingModel factories":                                 "factory-only case with no HTTP; replayed natively by typesafeai TestProvider_UnsupportedFactoriesAreNoSuchModelError",
		"TypeSafe provider > rejects unsupported imageModel factories":                                     "factory-only case with no HTTP; replayed natively by typesafeai TestProvider_UnsupportedFactoriesAreNoSuchModelError",
		"TypeSafe provider > configures the default provider from TYPESAFE_AI_BASE_URL at import time":     "Known difference: TS builds a module-level singleton at import time; Go has no import-time default provider (TYPESAFE_AI_BASE_URL is read by New, covered by TestNew_BaseURLFromEnvironment)",
		"lazy schema initialization > defers schema construction until first use and caches the validator": "Known difference: TS-only lazy zod construction; Go validates with static code",
	}, Provider: simple(func(b, k string, h map[string]string) provider.Provider {
		return typesafeai.New(typesafeai.Config{APIKey: k, BaseURL: b, Headers: h})
	})},
	// Liquid and ScaleDown (tools, TS cf5fe9a223 / c6db718176), recorded at
	// a457990a33.
	"liquid": {Provider: simple(func(b, k string, h map[string]string) provider.Provider {
		return liquid.New(liquid.Config{APIKey: k, BaseURL: b, Headers: h})
	})},
	"scaledown": {Skip: map[string]string{
		"passes custom settings, call headers, abort signal, and model ID":             "the TS test passes the API key as the apiKey setting (x-api-key custom-key), which the recorded model config does not carry; replayed natively by scaledown TestPassesCustomSettingsCallHeadersAndModelID",
		"restores workflow configuration and falls back to environment authentication": "depends on SCALEDOWN_API_KEY set by the TS test (known difference: Go serializes no API key, the restored model reads the environment); replayed natively by scaledown TestRestoresWorkflowConfigurationAndFallsBackToEnvironmentAuthentication",
		"passes custom configuration and warns about unsupported settings":             "the TS extraction test passes the API key as the apiKey setting (x-api-key custom-key), which the recorded model config does not carry; replayed natively by scaledown TestPort2toolsExtractionPassesCustomConfigurationAndWarnsAboutUnsupportedSettings (port wave 2)",
		"restores workflow configuration and environment authentication":               "depends on SCALEDOWN_API_KEY set by the TS test (known difference: Go serializes no API key); replayed natively by scaledown TestPort2toolsExtractionRestoresWorkflowConfigurationAndEnvironmentAuthentication (port wave 2)",
	}, Provider: simple(func(b, k string, h map[string]string) provider.Provider {
		return scaledown.New(scaledown.Config{APIKey: k, BaseURL: b, Headers: h})
	})},
	"quiverai": {Provider: simple(func(b, k string, h map[string]string) provider.Provider {
		return quiverai.New(quiverai.Config{APIKey: k, BaseURL: b, Headers: h})
	})},
	"gateway": {
		LanguageResults: true,
		SkipResults: map[string]string{
			"GatewayLanguageModel > doGenerate > should pass headers correctly":                                                                            gatewayResultsWhy,
			"GatewayLanguageModel > doGenerate > should extract text response":                                                                             gatewayResultsWhy,
			"GatewayLanguageModel > doGenerate > should extract usage information":                                                                         gatewayResultsWhy,
			"GatewayLanguageModel > doGenerate > should forward warnings returned by the gateway":                                                          gatewayResultsWhy,
			"GatewayLanguageModel > doGenerate > should default warnings to an empty array when absent":                                                    gatewayResultsWhy,
			"GatewayLanguageModel > doGenerate > should remove abortSignal from the request body":                                                          gatewayResultsWhy,
			"GatewayLanguageModel > doGenerate > should pass abortSignal to fetch when provided":                                                           gatewayResultsWhy,
			"GatewayLanguageModel > doGenerate > should not pass abortSignal to fetch when not provided":                                                   gatewayResultsWhy,
			"GatewayLanguageModel > doGenerate > Image part encoding > should not modify prompt without image parts":                                       gatewayResultsWhy,
			"GatewayLanguageModel > doGenerate > Image part encoding > should encode Uint8Array image part to inline base64 data with default mime type":   gatewayResultsWhy,
			"GatewayLanguageModel > doGenerate > Image part encoding > should encode Uint8Array image part to inline base64 data with specified mime type": gatewayResultsWhy,
			"GatewayLanguageModel > doGenerate > Image part encoding > should not modify image part with URL":                                              gatewayResultsWhy,
			"GatewayLanguageModel > doGenerate > Image part encoding > should handle mixed content types correctly":                                        gatewayResultsWhy,
			"GatewayLanguageModel > doStream > should stream text deltas":                                                                                  gatewayResultsWhy,
			"GatewayLanguageModel > doStream > should forward server stream-start warnings exactly once":                                                   gatewayResultsWhy,
			"GatewayLanguageModel > doStream > should preserve explicit mid-stream provider error metadata":                                                gatewayResultsWhy,
			"GatewayLanguageModel > raw chunks filtering > should filter raw chunks based on includeRawChunks option":                                      gatewayResultsWhy,
			"GatewayLanguageModel > raw chunks filtering > should include raw chunks when includeRawChunks is true":                                        gatewayResultsWhy,
			"GatewayLanguageModel > timestamp conversion > should convert timestamp strings to Date objects in response-metadata chunks":                   gatewayResultsWhy,
			"GatewayLanguageModel > timestamp conversion > should not modify timestamp if it is already a Date object":                                     gatewayResultsWhy,
			"GatewayLanguageModel > timestamp conversion > should not modify response-metadata chunks without timestamp":                                   gatewayResultsWhy,
			"GatewayLanguageModel > timestamp conversion > should handle null timestamp values gracefully":                                                 gatewayResultsWhy,
			"GatewayLanguageModel > timestamp conversion > should only convert timestamps for response-metadata chunks, not other chunk types":             gatewayResultsWhy,
			"GatewayLanguageModel > Provider Options > should pass provider routing order for doGenerate":                                                  gatewayResultsWhy,
			"GatewayLanguageModel > Provider Options > should pass single provider in order array":                                                         gatewayResultsWhy,
			"GatewayLanguageModel > Provider Options > should work without provider options":                                                               gatewayResultsWhy,
			"GatewayLanguageModel > Provider Options > should validate provider options against schema":                                                    gatewayResultsWhy,
			"GatewayLanguageModel > Provider Options > should pass providerTimeouts for doGenerate":                                                        gatewayResultsWhy,
			"GatewayLanguageModel > Provider Options > should pass zeroDataRetention option":                                                               gatewayResultsWhy,
			"GatewayLanguageModel > Provider Options > should pass disallowPromptTraining option":                                                          gatewayResultsWhy,
			"GatewayLanguageModel > Provider Options > should pass quotaEntityId option":                                                                   gatewayResultsWhy,
			"GatewayLanguageModel > Provider Options > should pass quotaEntityId with other options":                                                       gatewayResultsWhy,
			"GatewayLanguageModel > file data encoding > should base64-encode Uint8Array data in a reasoning-file part":                                    gatewayResultsWhy,
			"GatewayLanguageModel > file data encoding > should base64-encode Uint8Array data in tool-result file content":                                 gatewayResultsWhy,
			"GatewayLanguageModel > file data encoding > should not modify reasoning-file data that is a URL":                                              gatewayResultsWhy,
			"Gateway BYOK telemetry redaction > redacts the request body metadata of a generate call":                                                      gatewayResultsWhy,
		},
		Skip: map[string]string{
			"~o11y": "observability headers come from the Vercel environment; covered by gateway unit tests",
			"GatewayBatch > doStartBatch > should send the shared request model in the model header":    "ai-o11y-* headers come from the Vercel environment, which the replay does not set",
			"~GatewayBatch > doCancelBatch > should acknowledge cancellation without treating":          "ai-o11y-* headers come from the Vercel environment, which the replay does not set",
			"GatewayExtractionModel > doExtract > should pass headers correctly":                        "ai-o11y-* headers come from the Vercel environment, which the replay does not set; replayed natively by gateway TestPortprovgExtractionHeaders (port wave 2)",
			"GatewayLanguageModel > Provider Options > should pass provider routing order for doStream": "TS callers omit includeRawChunks here; streamText always sends it (false), which Go sends",
			"GatewayLanguageModel > Provider Options > should pass providerTimeouts for doStream":       "TS callers omit includeRawChunks here; streamText always sends it (false), which Go sends",
		},
		Provider: func(b string, m tsfixture.WireModel) (provider.Provider, error) {
			return gateway.New(gateway.Config{APIKey: wireAPIKey(m), BaseURL: b, Headers: wireHeaders(m)})
		},
		Language: func(p provider.Provider, cls, id string) (provider.LanguageModel, error) { return p.LanguageModel(id) },
		ProviderTool: func(id, name string, args map[string]interface{}) (types.Tool, bool) {
			return types.Tool{Type: types.ToolTypeProviderDefined, ProviderID: id, Name: name, ProviderArgs: args}, true
		},
	},
}

// gatewayResultsWhy is the reason of every gateway SkipResults entry: the TS
// tests answer with a mocked gateway body that is not a V4 model result (raw
// content object, usage and stream parts in the gateway's own JSON), so TS's
// result is the mock passed through and Go's is the decoded model result.
// Their requests are still compared.
const gatewayResultsWhy = "the TS test answers with a mocked gateway body that is not a V4 result, so the results are not comparable; the request is compared"

// wireTestMetadataExtractor is the TS openai-compatible "metadata
// extraction" testMetadataExtractor.
type wireTestMetadataExtractor struct{}

func (wireTestMetadataExtractor) ExtractMetadata(_ context.Context, body interface{}) (map[string]interface{}, error) {
	if m, ok := body.(map[string]interface{}); ok {
		if v, ok := m["test_field"]; ok {
			return map[string]interface{}{"test-provider": map[string]interface{}{"value": v}}, nil
		}
	}
	return nil, nil
}

func (wireTestMetadataExtractor) CreateStreamExtractor() openai.StreamMetadataExtractor {
	return &wireTestStreamExtractor{}
}

type wireTestStreamExtractor struct{ value string }

func (e *wireTestStreamExtractor) ProcessChunk(chunk interface{}) {
	m, _ := chunk.(map[string]interface{})
	choices, _ := m["choices"].([]interface{})
	if len(choices) == 0 {
		return
	}
	c, _ := choices[0].(map[string]interface{})
	if v, ok := m["test_field"].(string); ok && c["finish_reason"] == "stop" {
		e.value = v
	}
}

func (e *wireTestStreamExtractor) BuildMetadata() map[string]interface{} {
	if e.value == "" {
		return nil
	}
	return map[string]interface{}{"test-provider": map[string]interface{}{"value": e.value}}
}

func indexByte(s string, c byte) int {
	for i := 0; i < len(s); i++ {
		if s[i] == c {
			return i
		}
	}
	return -1
}

// xaiProviderTool maps a TS xai provider tool to the typed Go tool.
func xaiProviderTool(id, name string, args map[string]interface{}) (types.Tool, bool) {
	raw, _ := json.Marshal(args)
	decode := func(v interface{}) bool { return len(args) == 0 || json.Unmarshal(raw, v) == nil }
	var t types.Tool
	switch id {
	case "xai.web_search":
		var c xai.WebSearchConfig
		if !decode(&c) {
			return t, false
		}
		t = xai.WebSearch(c)
	case "xai.x_search":
		var c xai.XSearchConfig
		if !decode(&c) {
			return t, false
		}
		t = xai.XSearch(c)
	case "xai.file_search":
		var c xai.FileSearchConfig
		if !decode(&c) {
			return t, false
		}
		t = xai.FileSearch(c)
	case "xai.mcp":
		var c xai.MCPServerConfig
		if !decode(&c) {
			return t, false
		}
		t = xai.MCPServer(c)
	case "xai.code_execution":
		t = xai.CodeExecution()
	case "xai.image_generation":
		var c xai.ImageGenerationConfig
		if !decode(&c) {
			return t, false
		}
		t = xai.ImageGeneration(c)
	case "xai.view_image":
		t = xai.ViewImage()
	case "xai.view_x_video":
		t = xai.ViewXVideo()
	default:
		return t, false
	}
	// The tool name the TS test registered: Go xai sends the tool by its
	// provider id and reports results under the declared name, as TS does.
	t.Name = name
	return t, true
}
