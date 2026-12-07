package providers_test

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	internalhttp "github.com/digitallysavvy/go-ai/pkg/internal/http"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// The class sweep for "a wrapper provider falls back to another vendor's
// environment variable". Every deserialiser that is registered at run time
// (all model kinds) is driven with a set of configs while EVERY vendor key
// variable is set to a distinct fixture and the variables of the provider's
// own vendor are cleared. One request per model kind goes through a recording
// transport (no network); no header, query parameter or body may carry a
// fixture that belongs to a different vendor than the provider's own.
//
// Config variants per deserialiser: "serialized" (the config the provider
// writes itself: the model is first restored from a bare base URL, then
// serialised again), "no-name" (serialised config without its name keys),
// "no-user-agent" (without userAgentName / noUserAgentTag), "name=openai" and
// "name=anthropic" (another provider's name and user-agent name) and "empty".
//
// A deserialiser that cannot be driven is a failure, not a skip: it must
// restore a model from the "serialized" variant and, with the provider's own
// credential variables set, the driven model must send a request (a keyless
// model fails before sending, so the leak phase alone could be vacuous), unless
// sweepUndrivable names it with the reason.

// sweepKeyVars are the credential variables the providers read; each is set to
// its own fixture.
var sweepKeyVars = []string{
	"OPENAI_API_KEY", "ANTHROPIC_API_KEY", "ANTHROPIC_AWS_API_KEY", "GOOGLE_GENERATIVE_AI_API_KEY",
	"GEMINI_API_KEY", "GOOGLE_VERTEX_API_KEY", "GOOGLE_VERTEX_ACCESS_TOKEN", "XAI_API_KEY", "MISTRAL_API_KEY",
	"GROQ_API_KEY", "DEEPSEEK_API_KEY", "COHERE_API_KEY", "CEREBRAS_API_KEY", "DEEPINFRA_API_KEY",
	"BASETEN_API_KEY", "VERCEL_API_KEY", "FIREWORKS_API_KEY", "TOGETHER_API_KEY", "TOGETHER_AI_API_KEY",
	"SUBQUADRATIC_API_KEY", "MINIMAX_API_KEY", "AZURE_API_KEY", "MOONSHOT_API_KEY", "PERPLEXITY_API_KEY",
	"ZAI_API_KEY", "ALIBABA_API_KEY", "HUGGINGFACE_API_KEY", "GMI_CLOUD_APIKEY", "AI_GATEWAY_API_KEY",
	"VERCEL_OIDC_TOKEN", "AWS_BEARER_TOKEN_BEDROCK", "TENCENT_API_KEY", "TENCENT_TOKENHUB_API_KEY",
	"TENCENTCLOUD_API_KEY", "QUIVERAI_API_KEY", "OPENRESPONSES_API_KEY", "ELEVENLABS_API_KEY", "FAL_API_KEY",
	"FAL_KEY", "BYTEDANCE_API_KEY", "ARK_API_KEY", "LUMA_API_KEY",
}

// sweepUndrivable lists deserialisers the sweep cannot drive, key = "kind/key",
// value = why. A row that is no longer needed fails, so the table cannot rot.
var sweepUndrivable = map[string]string{
	"language/googleVertex.xai":                                  sweepADC,
	"language/googleVertex.xai.chat":                             sweepADC,
	"language/google.vertex.interactions":                        sweepADC + " (Express Mode API keys are refused)",
	"transcription/google.vertex.transcription":                  sweepADC + " (Express Mode API keys are refused)",
	"speech-translation/google.speech-translation":               sweepWS,
	"speech-translation/google.generative-ai.speech-translation": sweepWS,
	"speech-translation/openai.speech-translation":               sweepWS,
}

const (
	sweepADC = "authenticates with Google Application Default Credentials only, which the sweep cannot provide; it fails before sending, and it reads no other vendor's variable"
	sweepWS  = "a streaming model that dials a websocket, which does not go through the recording HTTP transport; its credential headers come from the shared request-header code the HTTP sweep covers, and the realtime handshake is covered by the verifier's realtime probes"
)

// sweepFixture is a distinct fixture for one variable. Generated test fixture,
// not a credential. Built from parts so that no source literal matches a token
// pattern.
func sweepFixture(env string) string {
	return "sk-" + "FAKE" + strings.ToLower(strings.ReplaceAll(env, "_", "")) + "-zq81"
}

// sweepOwns reports whether the variable belongs to the vendor of the
// registered key (the provider's own credentials are not leaks).
func sweepOwns(key, env string) bool {
	k := strings.ToLower(key)
	has := func(s string) bool { return strings.Contains(k, s) }
	switch env {
	case "OPENAI_API_KEY":
		return strings.HasPrefix(k, "openai")
	case "ANTHROPIC_API_KEY":
		return strings.HasPrefix(k, "anthropic") && !has("aws") && !has("vertex") && !has("bedrock")
	case "ANTHROPIC_AWS_API_KEY":
		return strings.HasPrefix(k, "anthropic-aws")
	case "GOOGLE_GENERATIVE_AI_API_KEY", "GEMINI_API_KEY":
		return strings.HasPrefix(k, "google") && !has("vertex")
	case "GOOGLE_VERTEX_API_KEY", "GOOGLE_VERTEX_ACCESS_TOKEN":
		return has("vertex")
	case "AZURE_API_KEY":
		return strings.HasPrefix(k, "azure")
	case "AWS_BEARER_TOKEN_BEDROCK":
		return has("bedrock")
	case "AI_GATEWAY_API_KEY", "VERCEL_OIDC_TOKEN":
		return has("gateway")
	case "VERCEL_API_KEY":
		return strings.HasPrefix(k, "vercel")
	case "TOGETHER_API_KEY", "TOGETHER_AI_API_KEY":
		return strings.HasPrefix(k, "together")
	case "TENCENT_API_KEY", "TENCENT_TOKENHUB_API_KEY", "TENCENTCLOUD_API_KEY":
		return strings.HasPrefix(k, "tencent")
	case "ARK_API_KEY", "BYTEDANCE_API_KEY":
		return strings.HasPrefix(k, "bytedance")
	case "FAL_KEY", "FAL_API_KEY":
		return strings.HasPrefix(k, "fal")
	case "GMI_CLOUD_APIKEY":
		return strings.HasPrefix(k, "gmi")
	}
	return strings.HasPrefix(k, strings.ToLower(strings.SplitN(env, "_", 2)[0]))
}

// sweepRecorder is the transport that replaces every outgoing HTTP call.
type sweepRecorder struct {
	mu   sync.Mutex
	reqs []string // method, URL, headers and body of each request
}

func (r *sweepRecorder) RoundTrip(req *http.Request) (*http.Response, error) {
	var sb strings.Builder
	sb.WriteString(req.Method + " " + req.URL.String() + "\n")
	keys := make([]string, 0, len(req.Header))
	for k := range req.Header {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		sb.WriteString(k + ": " + strings.Join(req.Header[k], ",") + "\n")
	}
	if req.Body != nil {
		b, _ := io.ReadAll(req.Body)
		sb.Write(b)
	}
	r.mu.Lock()
	r.reqs = append(r.reqs, sb.String())
	r.mu.Unlock()
	return &http.Response{
		StatusCode: 200, Status: "200 OK", Proto: "HTTP/1.1", ProtoMajor: 1, ProtoMinor: 1,
		Header:  http.Header{"Content-Type": []string{"application/json"}},
		Body:    io.NopCloser(bytes.NewReader([]byte(`{}`))),
		Request: req,
	}, nil
}

func (r *sweepRecorder) reset() {
	r.mu.Lock()
	r.reqs = nil
	r.mu.Unlock()
}

func (r *sweepRecorder) count() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.reqs)
}

// foreign returns the foreign fixtures seen, as "VAR in <request line>".
func (r *sweepRecorder) foreign(key string) []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	var out []string
	for _, q := range r.reqs {
		for _, env := range sweepKeyVars {
			if !sweepOwns(key, env) && strings.Contains(q, sweepFixture(env)) {
				out = append(out, env+" in "+strings.SplitN(q, "\n", 2)[0])
			}
		}
	}
	return out
}

// sweepNotes collects the errors of the driven calls, printed when a
// deserialiser could not be driven.
var sweepNotes struct {
	sync.Mutex
	list []string
}

func sweepNote(err error) {
	if err != nil {
		sweepNotes.Lock()
		sweepNotes.list = append(sweepNotes.list, err.Error())
		sweepNotes.Unlock()
	}
}

func sweepTry(f func()) {
	defer func() { _ = recover() }()
	f()
}

// sweepDriver restores and drives one model kind.
type sweepDriver struct {
	kind string
	keys func() []string
	// run restores the model and drives it; it returns the serialised form
	// of the restored model (zero when it cannot be serialised) and whether a
	// model was restored.
	run func(ctx context.Context, s provider.SerializedModel) (reser provider.SerializedModel, restored bool)
}

// drive runs d.run and turns a panic of the deserialiser (a constructor that
// rejects an empty config) into "not restored".
func (d sweepDriver) drive(ctx context.Context, s provider.SerializedModel) (re provider.SerializedModel, restored bool) {
	defer func() {
		if recover() != nil {
			re, restored = provider.SerializedModel{}, false
		}
	}()
	return d.run(ctx, s)
}

func sweepDrivers() []sweepDriver {
	opt := func(err error) bool { return err == nil }
	return []sweepDriver{
		{"language", provider.RegisteredModelDeserializerKeys, func(ctx context.Context, s provider.SerializedModel) (provider.SerializedModel, bool) {
			m, err := provider.DeserializeModel(s)
			sweepNote(err)
			if !opt(err) || m == nil {
				return provider.SerializedModel{}, false
			}
			sweepTry(func() {
				_, err := m.DoGenerate(ctx, &provider.GenerateOptions{Prompt: types.Prompt{Text: "hi"}})
				sweepNote(err)
			})
			sweepTry(func() {
				st, err := m.DoStream(ctx, &provider.GenerateOptions{Prompt: types.Prompt{Text: "hi"}})
				sweepNote(err)
				for st != nil {
					if _, e := st.Next(); e != nil {
						break
					}
				}
			})
			re, _ := provider.SerializeModel(m)
			return re, true
		}},
		{"embedding", provider.RegisteredEmbeddingModelDeserializerKeys, func(ctx context.Context, s provider.SerializedModel) (provider.SerializedModel, bool) {
			m, err := provider.DeserializeEmbeddingModel(s)
			sweepNote(err)
			if !opt(err) || m == nil {
				return provider.SerializedModel{}, false
			}
			sweepTry(func() { _, err := m.DoEmbed(ctx, "x", &provider.EmbedModelOptions{}); sweepNote(err) })
			sweepTry(func() {
				_, err := m.DoEmbedMany(ctx, []string{"x", "y"}, &provider.EmbedModelOptions{})
				sweepNote(err)
			})
			re, _ := provider.SerializeEmbeddingModel(m)
			return re, true
		}},
		{"image", provider.RegisteredImageModelDeserializerKeys, func(ctx context.Context, s provider.SerializedModel) (provider.SerializedModel, bool) {
			m, err := provider.DeserializeImageModel(s)
			sweepNote(err)
			if !opt(err) || m == nil {
				return provider.SerializedModel{}, false
			}
			sweepTry(func() { _, err := m.DoGenerate(ctx, &provider.ImageGenerateOptions{Prompt: "x"}); sweepNote(err) })
			re, _ := provider.SerializeImageModel(m)
			return re, true
		}},
		{"video", provider.RegisteredVideoModelDeserializerKeys, func(ctx context.Context, s provider.SerializedModel) (provider.SerializedModel, bool) {
			m, err := provider.DeserializeVideoModel(s)
			sweepNote(err)
			if !opt(err) || m == nil {
				return provider.SerializedModel{}, false
			}
			sweepTry(func() {
				_, err := m.DoGenerate(ctx, &provider.VideoModelV3CallOptions{Prompt: "x", PromptSet: true})
				sweepNote(err)
			})
			re, _ := provider.SerializeVideoModel(m)
			return re, true
		}},
		{"speech", provider.RegisteredSpeechModelDeserializerKeys, func(ctx context.Context, s provider.SerializedModel) (provider.SerializedModel, bool) {
			m, err := provider.DeserializeSpeechModel(s)
			sweepNote(err)
			if !opt(err) || m == nil {
				return provider.SerializedModel{}, false
			}
			sweepTry(func() { _, err := m.DoGenerate(ctx, &provider.SpeechGenerateOptions{Text: "x"}); sweepNote(err) })
			re, _ := provider.SerializeSpeechModel(m)
			return re, true
		}},
		{"transcription", provider.RegisteredTranscriptionModelDeserializerKeys, func(ctx context.Context, s provider.SerializedModel) (provider.SerializedModel, bool) {
			m, err := provider.DeserializeTranscriptionModel(s)
			sweepNote(err)
			if !opt(err) || m == nil {
				return provider.SerializedModel{}, false
			}
			sweepTry(func() {
				_, err := m.DoTranscribe(ctx, &provider.TranscriptionOptions{Audio: []byte("abc"), MimeType: "audio/wav"})
				sweepNote(err)
			})
			re, _ := provider.SerializeTranscriptionModel(m)
			return re, true
		}},
		{"speech-translation", provider.RegisteredSpeechTranslationModelDeserializerKeys, func(ctx context.Context, s provider.SerializedModel) (provider.SerializedModel, bool) {
			m, err := provider.DeserializeSpeechTranslationModel(s)
			sweepNote(err)
			if !opt(err) || m == nil {
				return provider.SerializedModel{}, false
			}
			sweepTry(func() {
				_, err := m.DoStream(ctx, &provider.SpeechTranslationStreamOptions{TargetLanguage: "en", InputAudioFormat: provider.AudioFormat{Type: "audio/pcm"}})
				sweepNote(err)
			})
			re, _ := provider.SerializeSpeechTranslationModel(m)
			return re, true
		}},
		{"decision", provider.RegisteredDecisionModelDeserializerKeys, func(ctx context.Context, s provider.SerializedModel) (provider.SerializedModel, bool) {
			m, err := provider.DeserializeDecisionModel(s)
			sweepNote(err)
			if !opt(err) || m == nil {
				return provider.SerializedModel{}, false
			}
			sweepTry(func() {
				_, err := m.DoDecide(ctx, provider.DecisionCallOptions{State: "x", Questions: map[string]provider.DecisionQuestion{
					"q": {Type: "boolean", Instructions: "x"},
				}})
				sweepNote(err)
			})
			re, _ := provider.SerializeDecisionModel(m)
			return re, true
		}},
		{"extraction", provider.RegisteredExtractionModelDeserializerKeys, func(ctx context.Context, s provider.SerializedModel) (provider.SerializedModel, bool) {
			m, err := provider.DeserializeExtractionModel(s)
			sweepNote(err)
			if !opt(err) || m == nil {
				return provider.SerializedModel{}, false
			}
			sweepTry(func() {
				_, err := m.DoExtract(ctx, provider.ExtractionCallOptions{State: "x", Fields: map[string]provider.ExtractionField{
					"f": {Type: "text", Instructions: "x"},
				}})
				sweepNote(err)
			})
			re, _ := provider.SerializeExtractionModel(m)
			return re, true
		}},
	}
}

// sweepSeed is the bare config every deserialiser is first restored from: the
// base URL under every spelling the providers use, plus the cloud coordinates.
func sweepSeed() map[string]interface{} {
	const base = "https://sweep.example.test"
	return map[string]interface{}{
		"baseURL": base, "baseUrl": base, "BaseURL": base, "base_url": base, "videoBaseURL": base,
		"region": "us-east-1", "project": "p", "location": "l", "resourceName": "r", "workspaceID": "w",
	}
}

// sweepModelID is a model id the registered provider accepts (the Google
// family refuses other ids before sending).
func sweepModelID(kind, key string) string {
	k := strings.ToLower(key)
	if strings.Contains(k, "google") || strings.Contains(k, "vertex") {
		if kind == "image" {
			return "gemini-2.5-flash-image"
		}
		return "gemini-2.5-flash"
	}
	return "m"
}

// sweepNormalize copies a config through JSON so nested serialised models are
// plain maps.
func sweepNormalize(cfg map[string]interface{}) map[string]interface{} {
	data, err := json.Marshal(cfg)
	if err != nil {
		return cfg
	}
	var out map[string]interface{}
	if json.Unmarshal(data, &out) != nil {
		return cfg
	}
	return out
}

// sweepEdit applies edit to the config and to every nested map (an extraction
// or decision model wraps a serialised language model).
func sweepEdit(cfg map[string]interface{}, edit func(map[string]interface{})) map[string]interface{} {
	if cfg == nil {
		return nil
	}
	out := sweepNormalize(cfg)
	var walk func(m map[string]interface{})
	walk = func(m map[string]interface{}) {
		edit(m)
		for _, v := range m {
			if nested, ok := v.(map[string]interface{}); ok {
				walk(nested)
			}
		}
	}
	walk(out)
	return out
}

// sweepSeedFor wraps the seed for the "<name>.extraction" deserialisers, which
// restore a serialised language model of the provider "<name>".
func sweepSeedFor(key string) map[string]interface{} {
	if name, ok := strings.CutSuffix(key, ".extraction"); ok {
		return map[string]interface{}{"model": map[string]interface{}{"provider": name, "modelId": sweepModelID("language", name), "config": sweepSeed()}}
	}
	if key == "baseten.embedding" {
		return map[string]interface{}{"baseURL": "https://sweep.example.test/sync/v1"}
	}
	return sweepSeed()
}

func sweepWithout(cfg map[string]interface{}, drop ...string) map[string]interface{} {
	return sweepEdit(cfg, func(m map[string]interface{}) {
		for k := range m {
			for _, d := range drop {
				if strings.EqualFold(k, d) {
					delete(m, k)
				}
			}
		}
	})
}

func sweepWithName(cfg map[string]interface{}, name string) map[string]interface{} {
	return sweepEdit(cfg, func(m map[string]interface{}) {
		for _, k := range []string{"name", "providerName", "userAgentName"} {
			m[k] = name
		}
	})
}

func TestWrapperDeserialisersNeverSendAnotherVendorsKey(t *testing.T) {
	rec := &sweepRecorder{}
	oldDefault, oldInternal, oldClient := http.DefaultTransport, internalhttp.DefaultHTTPClient.Transport, http.DefaultClient.Transport
	http.DefaultTransport = rec
	internalhttp.DefaultHTTPClient.Transport = rec
	http.DefaultClient.Transport = rec
	t.Cleanup(func() {
		http.DefaultTransport, internalhttp.DefaultHTTPClient.Transport, http.DefaultClient.Transport = oldDefault, oldInternal, oldClient
	})

	total := 0
	used := map[string]bool{}
	for _, d := range sweepDrivers() {
		keys := d.keys()
		if len(keys) == 0 {
			t.Errorf("%s: no registered deserialiser: the sweep would be empty", d.kind)
		}
		for _, key := range keys {
			total++
			id := d.kind + "/" + key
			t.Run(id, func(t *testing.T) {
				for _, env := range sweepKeyVars {
					if sweepOwns(key, env) {
						t.Setenv(env, "")
					} else {
						t.Setenv(env, sweepFixture(env))
					}
				}
				ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
				defer cancel()
				seed := provider.SerializedModel{Provider: key, ModelID: sweepModelID(d.kind, key), Config: sweepSeedFor(key)}
				rec.reset()
				var reached bool
				reser, restored := d.drive(ctx, seed)
				ownConfig := reser.Config
				if reser.Provider == "" {
					ownConfig = seed.Config
				}
				variants := []struct {
					name string
					cfg  map[string]interface{}
				}{
					{"serialized", ownConfig},
					{"no-name", sweepWithout(ownConfig, "name", "providerName", "provider")},
					{"no-user-agent", sweepWithout(ownConfig, "userAgentName", "noUserAgentTag", "userAgentSuffix")},
					{"name=openai", sweepWithName(ownConfig, "openai")},
					{"name=anthropic", sweepWithName(ownConfig, "anthropic")},
					{"empty", nil},
				}
				for _, v := range variants {
					rec.reset()
					_, ok := d.drive(ctx, provider.SerializedModel{Provider: key, ModelID: sweepModelID(d.kind, key), Config: v.cfg})
					if v.name == "serialized" {
						restored = restored && ok
					}
					reached = reached || rec.count() > 0
					for _, l := range rec.foreign(key) {
						t.Errorf("%s restored from the %q config sent another vendor's credential: %s", id, v.name, l)
					}
				}
				// Control: with the provider's OWN credentials set, a restored
				// model must reach the transport (otherwise the phase above could
				// have been vacuous: a keyless model fails before it sends).
				ownVars := 0
				for _, env := range sweepKeyVars {
					if sweepOwns(key, env) {
						ownVars++
						t.Setenv(env, sweepFixture(env))
					}
				}
				rec.reset()
				sweepNotes.Lock()
				sweepNotes.list = nil
				sweepNotes.Unlock()
				d.drive(ctx, provider.SerializedModel{Provider: key, ModelID: sweepModelID(d.kind, key), Config: ownConfig})
				reached = rec.count() > 0
				if why, allowed := sweepUndrivable[id]; allowed {
					used[id] = true
					if restored && reached {
						t.Errorf("%s is driveable now: remove its sweepUndrivable row (%s)", id, why)
					}
					return
				}
				if !restored {
					t.Errorf("%s: the deserialiser did not restore a model from its own serialised config; fix the sweep or add a sweepUndrivable row with the reason", id)
				}
				// A provider whose credential variable is not in sweepKeyVars (a
				// vendor nothing wraps) cannot be given its own key here; it
				// reads none of the listed variables, so the leak phase is
				// complete for it.
				if !reached && ownVars > 0 {
					sweepNotes.Lock()
					t.Logf("%s: driven-call errors: %.600s", id, strings.Join(sweepNotes.list, " | "))
					sweepNotes.Unlock()
					t.Errorf("%s: with its own credentials set the restored model sent no request, so the sweep proved nothing for it; fix the sweep or add a sweepUndrivable row with the reason", id)
				}
			})
		}
	}
	for id := range sweepUndrivable {
		if !used[id] {
			t.Errorf("sweepUndrivable row %q matches no registered deserialiser: remove it", id)
		}
	}
	if total < 100 {
		t.Errorf("only %d registered deserialisers were swept (the registry holds about 150)", total)
	}
	t.Logf("%d deserialisers swept", total)
}

// The sweep must be able to see a leak: a recorder that gets a foreign
// fixture reports it, and the vendor's own is not one.
func TestWrapperSweepRecorderSeesAForeignKey(t *testing.T) {
	rec := &sweepRecorder{}
	req, _ := http.NewRequest(http.MethodPost, "https://x.example.test/v1?k="+sweepFixture("OPENAI_API_KEY"), nil)
	req.Header.Set("x-api-key", sweepFixture("ANTHROPIC_API_KEY"))
	if _, err := rec.RoundTrip(req); err != nil {
		t.Fatal(err)
	}
	if got := rec.foreign("anthropic-aws.messages"); len(got) != 2 {
		t.Errorf("foreign = %v, want the OpenAI and Anthropic fixtures", got)
	}
	if got := rec.foreign("openai.chat"); len(got) != 1 {
		t.Errorf("foreign = %v, want only the Anthropic fixture", got)
	}
}
