package azure

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"reflect"
	"strings"
	"sync"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

const tsPortTranscribeURL = "https://test-resource.cognitiveservices.azure.com/speechtotext/transcriptions:transcribe?api-version=2025-10-15"

// the TS `response` constant of azure-transcription-model.test.ts
const tsPortTranscribeBody = `{"durationMilliseconds":2000,"combinedPhrases":[{"text":"Hello world."}],"phrases":[{"text":"Hello world.","offsetMilliseconds":40,"durationMilliseconds":1500,"locale":"en-US","speaker":1,"confidence":0.9,"words":[{"text":"Hello","offsetMilliseconds":40,"durationMilliseconds":400}]}]}`

// tsPortTranscribeSetup is the TS setup() of the transcription tests: the
// fake transport answers {text:'OpenAI'} for /audio/transcriptions and body
// for everything else, and records the last request including its multipart
// form.
type tsPortTranscribeRec struct {
	tsPortRecorder
	form  map[string][]string
	files map[string]tsPortUpload
	ctx   context.Context
}

type tsPortUpload struct {
	name, mime string
	data       []byte
}

func tsPortTranscribeSetup(t *testing.T, cfg Config, body string) (*Provider, *tsPortTranscribeRec) {
	t.Helper()
	if body == "" {
		body = tsPortTranscribeBody
	}
	rec := &tsPortTranscribeRec{}
	rec.respond = func() *http.Response { return azureJSONResponse(200, body, nil) }
	client := &http.Client{Transport: azureRoundTripper(func(req *http.Request) (*http.Response, error) {
		raw, _ := io.ReadAll(req.Body)
		rec.mu.Lock()
		rec.calls++
		rec.url = req.URL.String()
		rec.header = req.Header.Clone()
		rec.body = string(raw)
		rec.ctx = req.Context()
		rec.form, rec.files = tsPortParseMultipart(req.Header.Get("Content-Type"), raw)
		respond := rec.respond
		rec.mu.Unlock()
		if strings.Contains(req.URL.String(), "/audio/transcriptions") {
			return azureJSONResponse(200, `{"text":"OpenAI"}`, nil), nil
		}
		return respond(), nil
	})}
	if cfg.ResourceName == "" && cfg.SpeechBaseURL == "" && cfg.BaseURL == "" {
		cfg.ResourceName = "test-resource"
	}
	if cfg.APIKey == "" && cfg.ADTokenProvider == nil {
		cfg.APIKey = "test-key"
	}
	cfg.HTTPClient = client
	return mustNewProvider(t, cfg), rec
}

func tsPortParseMultipart(contentType string, raw []byte) (map[string][]string, map[string]tsPortUpload) {
	form, files := map[string][]string{}, map[string]tsPortUpload{}
	mt, params, err := mime.ParseMediaType(contentType)
	if err != nil || !strings.HasPrefix(mt, "multipart/") {
		return form, files
	}
	mr := multipart.NewReader(strings.NewReader(string(raw)), params["boundary"])
	for {
		part, err := mr.NextPart()
		if err != nil {
			return form, files
		}
		data, _ := io.ReadAll(part)
		if part.FileName() != "" {
			files[part.FormName()] = tsPortUpload{name: part.FileName(), mime: part.Header.Get("Content-Type"), data: data}
		} else {
			form[part.FormName()] = append(form[part.FormName()], string(data))
		}
	}
}

func (r *tsPortTranscribeRec) definition(t *testing.T) map[string]interface{} {
	t.Helper()
	r.mu.Lock()
	defer r.mu.Unlock()
	vals := r.form["definition"]
	if len(vals) != 1 {
		t.Fatalf("definition field = %v", vals)
	}
	var out map[string]interface{}
	if err := json.Unmarshal([]byte(vals[0]), &out); err != nil {
		t.Fatal(err)
	}
	return out
}

func (r *tsPortTranscribeRec) field(name string) string {
	r.mu.Lock()
	defer r.mu.Unlock()
	if v := r.form[name]; len(v) > 0 {
		return v[0]
	}
	return ""
}

func tsPortTranscribe(t *testing.T, p *Provider, id string, opts provider.TranscriptionOptions) (*types.TranscriptionResult, error) {
	t.Helper()
	m, err := p.TranscriptionModel(id)
	if err != nil {
		t.Fatal(err)
	}
	if opts.Audio == nil && opts.AudioBase64 == "" {
		opts.Audio = []byte{1, 2, 3}
	}
	if opts.MimeType == "" {
		opts.MimeType = "audio/wav"
	}
	return m.DoTranscribe(context.Background(), &opts)
}

func tsPortModelOptions(definition map[string]interface{}) map[string]interface{} {
	em, _ := definition["enhancedMode"].(map[string]interface{})
	mo, _ := em["modelOptions"].(map[string]interface{})
	return mo
}

// TS: packages/azure/src/azure-transcription-model.test.ts :: API routing > routes %s with api=%s to %s
func TestTSPortAzureTranscriptionRoutes(t *testing.T) {
	for _, tc := range []struct{ id, api, expected, speechModel string }{
		{"mai-transcribe-2", "", "speech", "MAI-Transcribe-2"},
		{"MAI-Transcribe-2", "", "speech", "MAI-Transcribe-2"},
		{"MaI-TrAnScRiBe-2", "", "speech", "MAI-Transcribe-2"},
		{"mai-transcribe-1.5", "", "speech", "MAI-Transcribe-1.5"},
		{"MAI-Transcribe-1.5", "", "speech", "MAI-Transcribe-1.5"},
		{"mai-transcribe-2-custom", "", "openai", ""},
		{"mai-transcribe-1.5-custom", "", "openai", ""},
		{"constructor", "", "openai", ""},
		{"whisper-1", "", "openai", ""},
		{"custom-deployment", "", "openai", ""},
		{"mai-transcribe-2", "openai", "openai", ""},
		{"mai-transcribe-1.5", "openai", "openai", ""},
		{"Future-Speech-Model", "speech", "speech", "Future-Speech-Model"},
		{"mai-transcribe-2", "speech", "speech", "MAI-Transcribe-2"},
	} {
		t.Run(tc.id+"/"+tc.api, func(t *testing.T) {
			p, rec := tsPortTranscribeSetup(t, Config{}, "")
			azure := map[string]interface{}{}
			if tc.api != "" {
				azure["api"] = tc.api
			}
			if _, err := tsPortTranscribe(t, p, tc.id, provider.TranscriptionOptions{ProviderOptions: tsPortAzureOpts(azure)}); err != nil {
				t.Fatal(err)
			}
			url, _, _ := rec.last()
			if tc.expected == "speech" {
				if !strings.Contains(url, "/speechtotext/") {
					t.Fatalf("url = %q", url)
				}
				em, _ := rec.definition(t)["enhancedMode"].(map[string]interface{})
				if em["enabled"] != true || em["model"] != tc.speechModel {
					t.Fatalf("enhancedMode = %v", em)
				}
				return
			}
			if !strings.Contains(url, "/audio/transcriptions") {
				t.Fatalf("url = %q", url)
			}
			if got := rec.field("model"); got != tc.id {
				t.Fatalf("model field = %q, want %q", got, tc.id)
			}
		})
	}
}

// TS: packages/azure/src/azure-transcription-model.test.ts :: API routing > resolves the API again for each call to the same model
func TestTSPortAzureTranscriptionResolvesAPIPerCall(t *testing.T) {
	p, rec := tsPortTranscribeSetup(t, Config{}, "")
	m, err := p.TranscriptionModel("mai-transcribe-2")
	if err != nil {
		t.Fatal(err)
	}
	call := func(azure map[string]interface{}, want string) {
		t.Helper()
		opts := &provider.TranscriptionOptions{Audio: []byte{1, 2, 3}, MimeType: "audio/wav"}
		if azure != nil {
			opts.ProviderOptions = tsPortAzureOpts(azure)
		}
		if _, err := m.DoTranscribe(context.Background(), opts); err != nil {
			t.Fatal(err)
		}
		if url, _, _ := rec.last(); !strings.Contains(url, want) {
			t.Fatalf("url = %q, want %q", url, want)
		}
	}
	call(nil, "/speechtotext/")
	call(map[string]interface{}{"api": "openai"}, "/audio/transcriptions")
	call(nil, "/speechtotext/")
}

// TS: packages/azure/src/azure-transcription-model.test.ts :: API routing > preserves OpenAI options and warns about Speech-only options
func TestTSPortAzureTranscriptionPreservesOpenAIOptionsAndWarns(t *testing.T) {
	p, rec := tsPortTranscribeSetup(t, Config{}, "")
	res, err := tsPortTranscribe(t, p, "whisper-1", provider.TranscriptionOptions{ProviderOptions: map[string]interface{}{
		"openai": map[string]interface{}{"language": "en", "prompt": "Names"},
		"azure":  map[string]interface{}{"api": "openai", "timestamps": "word"},
	}})
	if err != nil {
		t.Fatal(err)
	}
	if rec.field("language") != "en" || rec.field("prompt") != "Names" {
		t.Fatalf("form language=%q prompt=%q", rec.field("language"), rec.field("prompt"))
	}
	tsPortWarningsEqual(t, res.Warnings, []types.Warning{tsPortUnsupported("providerOptions.azure.timestamps", "This option requires the Azure Speech API.")})
}

// TS: packages/azure/src/azure-transcription-model.test.ts :: API routing > accepts OpenAI options under the azure key on the OpenAI API
func TestTSPortAzureTranscriptionAcceptsOpenAIOptionsUnderAzureKey(t *testing.T) {
	p, rec := tsPortTranscribeSetup(t, Config{}, "")
	res, err := tsPortTranscribe(t, p, "whisper-1", provider.TranscriptionOptions{ProviderOptions: tsPortAzureOpts(map[string]interface{}{"language": "en", "prompt": "Names"})})
	if err != nil {
		t.Fatal(err)
	}
	if rec.field("language") != "en" || rec.field("prompt") != "Names" {
		t.Fatalf("form language=%q prompt=%q", rec.field("language"), rec.field("prompt"))
	}
	tsPortWarningsEqual(t, res.Warnings, nil)
}

// TS: packages/azure/src/azure-transcription-model.test.ts :: API routing > prefers azure over openai for the same OpenAI option
func TestTSPortAzureTranscriptionPrefersAzureOverOpenAI(t *testing.T) {
	p, rec := tsPortTranscribeSetup(t, Config{}, "")
	if _, err := tsPortTranscribe(t, p, "whisper-1", provider.TranscriptionOptions{ProviderOptions: map[string]interface{}{
		"openai": map[string]interface{}{"language": "de", "prompt": "Names"},
		"azure":  map[string]interface{}{"language": "en"},
	}}); err != nil {
		t.Fatal(err)
	}
	if rec.field("language") != "en" || rec.field("prompt") != "Names" {
		t.Fatalf("form language=%q prompt=%q", rec.field("language"), rec.field("prompt"))
	}
}

// TS: packages/azure/src/azure-transcription-model.test.ts :: API routing > warns about OpenAI-only options on the Speech API
func TestTSPortAzureTranscriptionWarnsOpenAIOnlyOptionsOnSpeech(t *testing.T) {
	p, rec := tsPortTranscribeSetup(t, Config{}, "")
	res, err := tsPortTranscribe(t, p, "mai-transcribe-2", provider.TranscriptionOptions{ProviderOptions: tsPortAzureOpts(map[string]interface{}{"prompt": "Names"})})
	if err != nil {
		t.Fatal(err)
	}
	if url, _, _ := rec.last(); !strings.Contains(url, "/speechtotext/") {
		t.Fatalf("url = %q", url)
	}
	tsPortWarningsEqual(t, res.Warnings, []types.Warning{tsPortUnsupported("providerOptions.azure.prompt", "This option requires the OpenAI transcription API.")})
}

// TS: packages/azure/src/azure-transcription-model.test.ts :: API routing > rejects invalid options %j before fetching
func TestTSPortAzureTranscriptionRejectsInvalidOptions(t *testing.T) {
	for name, azure := range map[string]map[string]interface{}{
		`{"api":"invalid"}`:                                         {"api": "invalid"},
		`{"timestamps":"invalid"}`:                                  {"timestamps": "invalid"},
		`{"locales":["en","de"]}`:                                   {"locales": []interface{}{"en", "de"}},
		`{"transcribeStyle":"invalid"}`:                             {"transcribeStyle": "invalid"},
		`{"diarization":{"enabled":"yes"}}`:                         {"diarization": map[string]interface{}{"enabled": "yes"}},
		`{"diarization":{"enabled":true,"maxSpeakers":2}}`:          {"diarization": map[string]interface{}{"enabled": true, "maxSpeakers": 2.0}},
		`{"phraseList":{"phrases":["Vercel"],"biasingWeight":1.5}}`: {"phraseList": map[string]interface{}{"phrases": []interface{}{"Vercel"}, "biasingWeight": 1.5}},
		`{"profanityFilterMode":"Masked"}`:                          {"profanityFilterMode": "Masked"},
		`{"timestamp":"word"}`:                                      {"timestamp": "word"},
	} {
		t.Run(name, func(t *testing.T) {
			p, rec := tsPortTranscribeSetup(t, Config{}, "")
			_, err := tsPortTranscribe(t, p, "mai-transcribe-2", provider.TranscriptionOptions{ProviderOptions: tsPortAzureOpts(azure)})
			var invalid *providererrors.InvalidArgumentError
			if !errors.As(err, &invalid) {
				t.Fatalf("err = %v, want InvalidArgumentError", err)
			}
			if rec.count() != 0 {
				t.Fatalf("%d requests were sent", rec.count())
			}
		})
	}
}

// TS: packages/azure/src/azure-transcription-model.test.ts :: Speech requests > sends audio and the required model definition
func TestTSPortAzureTranscriptionSendsAudioAndDefinition(t *testing.T) {
	for name, opts := range map[string]provider.TranscriptionOptions{
		"bytes":  {Audio: []byte{1, 2, 3}},
		"base64": {AudioBase64: "AQID"},
	} {
		t.Run(name, func(t *testing.T) {
			p, rec := tsPortTranscribeSetup(t, Config{}, "")
			if _, err := tsPortTranscribe(t, p, "mai-transcribe-2", opts); err != nil {
				t.Fatal(err)
			}
			url, h, _ := rec.last()
			if url != tsPortTranscribeURL {
				t.Errorf("url = %q", url)
			}
			if h.Get("Ocp-Apim-Subscription-Key") != "test-key" {
				t.Errorf("subscription key = %q", h.Get("Ocp-Apim-Subscription-Key"))
			}
			if _, ok := h["Api-Key"]; ok {
				t.Errorf("api-key header sent")
			}
			if !strings.Contains(h.Get("User-Agent"), "ai-sdk-azure/") {
				t.Errorf("user-agent = %q", h.Get("User-Agent"))
			}
			want := map[string]interface{}{"enhancedMode": map[string]interface{}{"enabled": true, "model": "MAI-Transcribe-2", "modelOptions": map[string]interface{}{"timestamps": "segment"}}}
			if got := rec.definition(t); !reflect.DeepEqual(got, want) {
				t.Errorf("definition = %v, want %v", got, want)
			}
			rec.mu.Lock()
			file := rec.files["audio"]
			rec.mu.Unlock()
			if file.name != "audio.wav" || file.mime != "audio/wav" || !reflect.DeepEqual(file.data, []byte{1, 2, 3}) {
				t.Errorf("audio file = %+v", file)
			}
		})
	}
}

// TS: packages/azure/src/azure-transcription-model.test.ts :: Speech requests > maps shared timestampGranularities onto Azure timestamps
func TestTSPortAzureTranscriptionMapsSharedGranularities(t *testing.T) {
	p, rec := tsPortTranscribeSetup(t, Config{}, "")
	res, err := tsPortTranscribe(t, p, "mai-transcribe-2", provider.TranscriptionOptions{TimestampGranularities: []string{"word", "segment"}})
	if err != nil {
		t.Fatal(err)
	}
	if got := tsPortModelOptions(rec.definition(t))["timestamps"]; got != "word" {
		t.Fatalf("timestamps = %v", got)
	}
	tsPortWarningsEqual(t, res.Warnings, nil)
}

// TS: packages/azure/src/azure-transcription-model.test.ts :: Speech requests > maps segment-only shared timings onto Azure timestamps
func TestTSPortAzureTranscriptionMapsSegmentOnlyGranularity(t *testing.T) {
	p, rec := tsPortTranscribeSetup(t, Config{}, "")
	res, err := tsPortTranscribe(t, p, "mai-transcribe-2", provider.TranscriptionOptions{TimestampGranularities: []string{"segment"}})
	if err != nil {
		t.Fatal(err)
	}
	if got := tsPortModelOptions(rec.definition(t))["timestamps"]; got != "segment" {
		t.Fatalf("timestamps = %v", got)
	}
	tsPortWarningsEqual(t, res.Warnings, nil)
}

// TS: packages/azure/src/azure-transcription-model.test.ts :: Speech requests > warns when Azure timestamps override requested %s timings with %s
func TestTSPortAzureTranscriptionWarnsWhenTimestampsOverrideGranularity(t *testing.T) {
	for _, tc := range [][2]string{{"word", "none"}, {"word", "segment"}, {"segment", "none"}} {
		t.Run(tc[0]+"/"+tc[1], func(t *testing.T) {
			p, rec := tsPortTranscribeSetup(t, Config{}, "")
			res, err := tsPortTranscribe(t, p, "mai-transcribe-2", provider.TranscriptionOptions{
				TimestampGranularities: []string{tc[0]},
				ProviderOptions:        tsPortAzureOpts(map[string]interface{}{"timestamps": tc[1]}),
			})
			if err != nil {
				t.Fatal(err)
			}
			if got := tsPortModelOptions(rec.definition(t))["timestamps"]; got != tc[1] {
				t.Fatalf("timestamps = %v", got)
			}
			tsPortWarningsEqual(t, res.Warnings, []types.Warning{tsPortUnsupported("timestampGranularities",
				`providerOptions.azure.timestamps is "`+tc[1]+`" and overrides the requested timestamp granularities.`)})
		})
	}
}

// TS: packages/azure/src/azure-transcription-model.test.ts :: Speech requests > warns about unsupported shared timings with Azure timestamps=%s
func TestTSPortAzureTranscriptionWarnsUnsupportedSharedTimingsOnV15(t *testing.T) {
	for _, ts := range []string{"", "word", "segment", "none"} {
		t.Run("timestamps="+ts, func(t *testing.T) {
			p, rec := tsPortTranscribeSetup(t, Config{}, "")
			azure := map[string]interface{}{}
			if ts != "" {
				azure["timestamps"] = ts
			}
			res, err := tsPortTranscribe(t, p, "mai-transcribe-1.5", provider.TranscriptionOptions{
				TimestampGranularities: []string{"word", "segment"}, ProviderOptions: tsPortAzureOpts(azure),
			})
			if err != nil {
				t.Fatal(err)
			}
			got, present := tsPortModelOptions(rec.definition(t))["timestamps"]
			if ts == "" && present || ts != "" && got != ts {
				t.Fatalf("timestamps = %v (present %v), want %q", got, present, ts)
			}
			tsPortWarningsEqual(t, res.Warnings, []types.Warning{tsPortUnsupported("timestampGranularities", "MAI-Transcribe-1.5 cannot return word or segment timings.")})
		})
	}
}

// TS: packages/azure/src/azure-transcription-model.test.ts :: Speech requests > serializes all options with %s timestamps
func TestTSPortAzureTranscriptionSerializesAllOptions(t *testing.T) {
	for _, ts := range []string{"word", "segment", "none"} {
		t.Run(ts, func(t *testing.T) {
			p, rec := tsPortTranscribeSetup(t, Config{}, "")
			res, err := tsPortTranscribe(t, p, "mai-transcribe-2", provider.TranscriptionOptions{ProviderOptions: tsPortAzureOpts(map[string]interface{}{
				"timestamps": ts, "transcribeStyle": "clean", "locales": []interface{}{"en"},
				"diarization": map[string]interface{}{"enabled": true}, "phraseList": map[string]interface{}{"phrases": []interface{}{"Vercel"}},
			})})
			if err != nil {
				t.Fatal(err)
			}
			tsPortWarningsEqual(t, res.Warnings, nil)
			want := map[string]interface{}{
				"enhancedMode": map[string]interface{}{"enabled": true, "model": "MAI-Transcribe-2", "modelOptions": map[string]interface{}{"timestamps": ts, "transcribeStyle": "clean"}},
				"locales":      []interface{}{"en"},
				"diarization":  map[string]interface{}{"enabled": true},
				"phraseList":   map[string]interface{}{"phrases": []interface{}{"Vercel"}},
			}
			if got := rec.definition(t); !reflect.DeepEqual(got, want) {
				t.Fatalf("definition = %v, want %v", got, want)
			}
		})
	}
}

// TS: packages/azure/src/azure-transcription-model.test.ts :: Speech requests > rejects a resourceName that would rewrite the Speech host
func TestTSPortAzureTranscriptionRejectsHostRewritingResourceName(t *testing.T) {
	rec := &tsPortRecorder{respond: tsPortAudioResponse}
	client := &http.Client{Transport: rec}
	p, err := New(Config{ResourceName: "user@internal:8080/#", APIKey: "test-key", HTTPClient: client})
	var invalid *providererrors.InvalidArgumentError
	if !errors.As(err, &invalid) || invalid.Field != "resourceName" {
		// Go validates the resource name in New, before any model exists; TS
		// validates it when the Speech request is built. Either way nothing is sent.
		if err == nil {
			_, err = tsPortTranscribe(t, p, "mai-transcribe-2", provider.TranscriptionOptions{})
		}
		if !errors.As(err, &invalid) || invalid.Field != "resourceName" {
			t.Fatalf("err = %v, want InvalidArgumentError for resourceName", err)
		}
	}
	if rec.count() != 0 {
		t.Fatalf("%d requests were sent", rec.count())
	}
}

// TS: packages/azure/src/azure-transcription-model.test.ts :: Speech requests > loads resource and key from the existing environment variables
func TestTSPortAzureTranscriptionLoadsResourceAndKeyFromEnv(t *testing.T) {
	t.Setenv("AZURE_RESOURCE_NAME", "environment-resource")
	t.Setenv("AZURE_API_KEY", "environment-key")
	// the setup helper defaults a key, so the env-driven provider is built here
	rec2 := &tsPortTranscribeRec{}
	client := &http.Client{Transport: azureRoundTripper(func(req *http.Request) (*http.Response, error) {
		rec2.mu.Lock()
		rec2.url = req.URL.String()
		rec2.header = req.Header.Clone()
		rec2.mu.Unlock()
		return azureJSONResponse(200, tsPortTranscribeBody, nil), nil
	})}
	p2 := mustNewProvider(t, Config{HTTPClient: client})
	if _, err := tsPortTranscribe(t, p2, "mai-transcribe-2", provider.TranscriptionOptions{}); err != nil {
		t.Fatal(err)
	}
	url, h, _ := rec2.last()
	if !strings.Contains(url, "https://environment-resource.cognitiveservices.azure.com/") {
		t.Fatalf("url = %q", url)
	}
	if h.Get("Ocp-Apim-Subscription-Key") != "environment-key" {
		t.Fatalf("subscription key = %q", h.Get("Ocp-Apim-Subscription-Key"))
	}
}

type tsPortCtxKey struct{}

// TS: packages/azure/src/azure-transcription-model.test.ts :: Speech requests > honors speechBaseURL, headers, and abort overrides
func TestTSPortAzureTranscriptionHonorsSpeechBaseURLHeadersAndAbort(t *testing.T) {
	p, rec := tsPortTranscribeSetup(t, Config{SpeechBaseURL: "https://eastus.api.cognitive.microsoft.com/", Headers: map[string]string{"x-custom": "provider"}}, "")
	// The TS abortSignal is a context here: the request must carry the
	// caller's context (a value stands in for signal identity).
	ctx, cancel := context.WithCancel(context.WithValue(context.Background(), tsPortCtxKey{}, "caller"))
	defer cancel()
	m, err := p.TranscriptionModel("mai-transcribe-2")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.DoTranscribe(ctx, &provider.TranscriptionOptions{Audio: []byte{1, 2, 3}, MimeType: "audio/wav", Headers: map[string]string{"x-custom": "call"}}); err != nil {
		t.Fatal(err)
	}
	url, h, _ := rec.last()
	if url != "https://eastus.api.cognitive.microsoft.com/speechtotext/transcriptions:transcribe?api-version=2025-10-15" {
		t.Errorf("url = %q", url)
	}
	if h.Get("X-Custom") != "call" {
		t.Errorf("x-custom = %q", h.Get("X-Custom"))
	}
	rec.mu.Lock()
	got := rec.ctx
	rec.mu.Unlock()
	if got == nil || got.Value(tsPortCtxKey{}) != "caller" {
		t.Errorf("the request context does not derive from the caller's context")
	}
	cancel()
	select {
	case <-got.Done():
	default:
		t.Errorf("cancelling the caller's context did not cancel the request context")
	}
}

// TS: packages/azure/src/azure-transcription-model.test.ts :: Speech requests > does not require resourceName when speechBaseURL is set
func TestTSPortAzureTranscriptionNoResourceNameWithSpeechBaseURL(t *testing.T) {
	t.Setenv("AZURE_RESOURCE_NAME", "")
	p, rec := tsPortTranscribeSetup(t, Config{SpeechBaseURL: "https://eastus.api.cognitive.microsoft.com"}, "")
	if _, err := tsPortTranscribe(t, p, "mai-transcribe-2", provider.TranscriptionOptions{}); err != nil {
		t.Fatal(err)
	}
	if url, _, _ := rec.last(); !strings.Contains(url, "https://eastus.api.cognitive.microsoft.com/speechtotext/") {
		t.Fatalf("url = %q", url)
	}
}

// TS: packages/azure/src/azure-transcription-model.test.ts :: Speech requests > does not apply Azure OpenAI baseURL or apiVersion to Speech requests
func TestTSPortAzureTranscriptionIgnoresOpenAIBaseURLAndAPIVersion(t *testing.T) {
	p, rec := tsPortTranscribeSetup(t, Config{ResourceName: "test-resource", BaseURL: "https://test-resource.openai.azure.com/openai", APIVersion: "2025-04-01-preview", UseDeploymentBasedURLs: true}, "")
	if _, err := tsPortTranscribe(t, p, "mai-transcribe-2", provider.TranscriptionOptions{}); err != nil {
		t.Fatal(err)
	}
	if url, _, _ := rec.last(); url != tsPortTranscribeURL {
		t.Fatalf("url = %q", url)
	}
}

// TS: packages/azure/src/azure-transcription-model.test.ts :: Speech responses > normalizes results and preserves speaker, word, locale, and confidence metadata
func TestTSPortAzureTranscriptionNormalizesResults(t *testing.T) {
	p, _ := tsPortTranscribeSetup(t, Config{}, "")
	res, err := tsPortTranscribe(t, p, "mai-transcribe-2", provider.TranscriptionOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if res.Text != "Hello world." || res.DurationInSeconds == nil || *res.DurationInSeconds != 2 || res.Language != "en" {
		t.Fatalf("text %q duration %v language %q", res.Text, res.DurationInSeconds, res.Language)
	}
	if want := []types.TranscriptionTimestamp{{Text: "Hello world.", Start: 0.04, End: 1.54}}; !reflect.DeepEqual(res.Segments, want) {
		t.Errorf("segments = %v, want %v", res.Segments, want)
	}
	var body map[string]interface{}
	_ = json.Unmarshal([]byte(tsPortTranscribeBody), &body)
	raw, _ := json.Marshal(res.ProviderMetadata)
	var meta map[string]interface{}
	_ = json.Unmarshal(raw, &meta)
	azure, _ := meta["azure"].(map[string]interface{})
	if !reflect.DeepEqual(azure["phrases"], body["phrases"]) {
		t.Errorf("providerMetadata.azure.phrases = %v, want %v", azure["phrases"], body["phrases"])
	}
	tsPortWarningsEqual(t, res.Warnings, nil)
	if res.Response == nil || res.Response.ModelID != "mai-transcribe-2" || res.Response.Timestamp.IsZero() {
		t.Fatalf("response = %#v", res.Response)
	}
	rb, _ := json.Marshal(res.Response.Body)
	var rbody map[string]interface{}
	_ = json.Unmarshal(rb, &rbody)
	if !reflect.DeepEqual(rbody, body) {
		t.Errorf("response body = %s", rb)
	}
}

// TS: packages/azure/src/azure-transcription-model.test.ts :: Speech responses > accepts missing or null timestamps (%s)
func TestTSPortAzureTranscriptionAcceptsMissingOrNullTimestamps(t *testing.T) {
	for name, body := range map[string]string{
		"undefined": `{"combinedPhrases":[{"text":"Hello world."}],"phrases":[{"text":"Hello world.","locale":"en-US"}]}`,
		"null":      `{"combinedPhrases":[{"text":"Hello world."}],"durationMilliseconds":null,"phrases":[{"text":"Hello world.","locale":"en-US","offsetMilliseconds":null,"durationMilliseconds":null,"words":null,"speaker":null}]}`,
	} {
		t.Run(name, func(t *testing.T) {
			p, _ := tsPortTranscribeSetup(t, Config{}, body)
			res, err := tsPortTranscribe(t, p, "mai-transcribe-2", provider.TranscriptionOptions{ProviderOptions: tsPortAzureOpts(map[string]interface{}{"timestamps": "none"})})
			if err != nil {
				t.Fatal(err)
			}
			if res.Text != "Hello world." || len(res.Segments) != 0 || res.DurationInSeconds != nil {
				t.Fatalf("text %q segments %v duration %v", res.Text, res.Segments, res.DurationInSeconds)
			}
		})
	}
}

// TS: packages/azure/src/azure-transcription-model.test.ts :: Speech responses > accepts empty transcripts and absent phrases
func TestTSPortAzureTranscriptionAcceptsEmptyTranscripts(t *testing.T) {
	p, _ := tsPortTranscribeSetup(t, Config{}, `{"combinedPhrases":[],"phrases":null}`)
	res, err := tsPortTranscribe(t, p, "mai-transcribe-2", provider.TranscriptionOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if res.Text != "" || len(res.Segments) != 0 || res.Language != "" {
		t.Fatalf("text %q segments %v language %q", res.Text, res.Segments, res.Language)
	}
}

// TS: packages/azure/src/azure-transcription-model.test.ts :: Speech responses > handles phrase locales %j
func TestTSPortAzureTranscriptionPhraseLocales(t *testing.T) {
	for _, tc := range []struct {
		locales  []string
		expected string
	}{
		{[]string{"en-US", "en-GB"}, "en"},
		{[]string{"en-US", "de-DE"}, ""},
		{[]string{"fil"}, ""},
		{[]string{"en", "fil"}, ""},
		{[]string{"en-US", "yue"}, ""},
	} {
		t.Run(strings.Join(tc.locales, ","), func(t *testing.T) {
			phrases := []map[string]interface{}{}
			for _, l := range tc.locales {
				phrases = append(phrases, map[string]interface{}{"text": "text", "locale": l})
			}
			body := map[string]interface{}{"durationMilliseconds": 2000, "combinedPhrases": []interface{}{map[string]interface{}{"text": "Hello world."}}, "phrases": phrases}
			raw, _ := json.Marshal(body)
			p, _ := tsPortTranscribeSetup(t, Config{}, string(raw))
			res, err := tsPortTranscribe(t, p, "mai-transcribe-2", provider.TranscriptionOptions{})
			if err != nil {
				t.Fatal(err)
			}
			if res.Language != tc.expected {
				t.Fatalf("language = %q, want %q", res.Language, tc.expected)
			}
		})
	}
}

func tsPortTranscribeErr(t *testing.T, id string, status int, body string, header map[string]string) *providererrors.ProviderError {
	t.Helper()
	p, rec := tsPortTranscribeSetup(t, Config{}, "")
	rec.respond = func() *http.Response { return azureJSONResponse(status, body, header) }
	_, err := tsPortTranscribe(t, p, id, provider.TranscriptionOptions{})
	var perr *providererrors.ProviderError
	if !errors.As(err, &perr) {
		t.Fatalf("err = %v (%T), want ProviderError", err, err)
	}
	return perr
}

// TS: packages/azure/src/azure-transcription-model.test.ts :: Speech responses > returns structured API errors for HTTP %s
func TestTSPortAzureTranscriptionStructuredAPIErrors(t *testing.T) {
	for _, status := range []int{400, 429, 500} {
		perr := tsPortTranscribeErr(t, "mai-transcribe-2", status, `{"error":{"code":"InvalidRequest","message":"Bad audio"}}`, map[string]string{"x-request-id": "request-1"})
		id := ""
		for k, v := range perr.ResponseHeaders {
			if strings.EqualFold(k, "x-request-id") {
				id = v
			}
		}
		if perr.Message != "Bad audio" || perr.StatusCode != status || perr.IsRetryable() != (status != 400) || id != "request-1" {
			t.Errorf("status %d: message %q status %d retryable %v request id %q", status, perr.Message, perr.StatusCode, perr.IsRetryable(), id)
		}
	}
}

// TS: packages/azure/src/azure-transcription-model.test.ts :: Speech responses > preserves non-JSON error bodies
func TestTSPortAzureTranscriptionPreservesNonJSONErrorBody(t *testing.T) {
	perr := tsPortTranscribeErr(t, "mai-transcribe-2", 503, "Unavailable", nil)
	if perr.ResponseBody != "Unavailable" || perr.StatusCode != 503 {
		t.Fatalf("body %q status %d", perr.ResponseBody, perr.StatusCode)
	}
}

// TS: packages/azure/src/azure-transcription-model.test.ts :: Speech responses > reads the top-level error message documented by the Speech REST API
func TestTSPortAzureTranscriptionReadsTopLevelErrorMessage(t *testing.T) {
	perr := tsPortTranscribeErr(t, "mai-transcribe-2", 400, `{"code":"InvalidRequest","message":"Bad audio"}`, nil)
	if perr.Message != "Bad audio" || perr.StatusCode != 400 {
		t.Fatalf("message %q status %d", perr.Message, perr.StatusCode)
	}
}

// TS: packages/azure/src/azure-transcription-model.test.ts :: Speech responses > rejects malformed success responses
func TestTSPortAzureTranscriptionRejectsMalformedSuccess(t *testing.T) {
	p, _ := tsPortTranscribeSetup(t, Config{}, `{"unrelated":true}`)
	_, err := tsPortTranscribe(t, p, "mai-transcribe-2", provider.TranscriptionOptions{})
	var perr *providererrors.ProviderError
	if !errors.As(err, &perr) {
		t.Fatalf("err = %v (%T), want ProviderError (TS APICallError)", err, err)
	}
}

// TS: packages/azure/src/azure-transcription-model.test.ts :: Speech responses > preserves abort errors
func TestTSPortAzureTranscriptionPreservesAbortError(t *testing.T) {
	aborted := errors.New("AbortError: Aborted")
	client := &http.Client{Transport: azureRoundTripper(func(*http.Request) (*http.Response, error) { return nil, aborted })}
	p := mustNewProvider(t, Config{ResourceName: "test-resource", APIKey: "test-key", HTTPClient: client})
	_, err := tsPortTranscribe(t, p, "mai-transcribe-2", provider.TranscriptionOptions{})
	if !errors.Is(err, aborted) {
		t.Fatalf("err = %v, want it to wrap the transport's abort error", err)
	}
}

// tsPortStreamStub stands in for the OpenAI transcription model of the
// dispatcher (the TS test spies on OpenAITranscriptionModel.prototype.doStream).
type tsPortStreamStub struct {
	mu     sync.Mutex
	got    *provider.TranscriptionStreamOptions
	result *provider.TranscriptionStreamResult
}

func (s *tsPortStreamStub) SpecificationVersion() string { return "v4" }
func (s *tsPortStreamStub) Provider() string             { return "azure.transcription" }
func (s *tsPortStreamStub) ModelID() string              { return "mai-transcribe-2" }
func (s *tsPortStreamStub) DoTranscribe(context.Context, *provider.TranscriptionOptions) (*types.TranscriptionResult, error) {
	return nil, errors.New("not used")
}
func (s *tsPortStreamStub) DoStream(_ context.Context, o *provider.TranscriptionStreamOptions) (*provider.TranscriptionStreamResult, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	cp := *o
	s.got = &cp
	return s.result, nil
}

// TS: packages/azure/src/azure-transcription-model.test.ts :: streaming and serialization > delegates OpenAI streaming without changing call options
func TestTSPortAzureTranscriptionDelegatesOpenAIStreaming(t *testing.T) {
	p, _ := tsPortTranscribeSetup(t, Config{}, "")
	m, err := p.TranscriptionModel("mai-transcribe-2")
	if err != nil {
		t.Fatal(err)
	}
	dispatch := m.(*azureTranscriptionDispatchModel)
	stub := &tsPortStreamStub{result: &provider.TranscriptionStreamResult{}}
	dispatch.openai = stub
	rate := 24000
	options := &provider.TranscriptionStreamOptions{
		Audio:            newChanAudioStream(),
		InputAudioFormat: provider.AudioFormat{Type: "audio/pcm", Rate: &rate},
		ProviderOptions:  map[string]interface{}{"azure": map[string]interface{}{"api": "openai"}, "openai": map[string]interface{}{"language": "en"}},
	}
	wantProviderOptions := map[string]interface{}{"azure": map[string]interface{}{"api": "openai"}, "openai": map[string]interface{}{"language": "en"}}
	got, err := dispatch.DoStream(context.Background(), options)
	if err != nil {
		t.Fatal(err)
	}
	if got != stub.result {
		t.Fatalf("result = %p, want the delegate's result %p", got, stub.result)
	}
	if stub.got == nil || stub.got.Audio != options.Audio || stub.got.InputAudioFormat.Type != "audio/pcm" || *stub.got.InputAudioFormat.Rate != 24000 {
		t.Fatalf("delegate options = %#v", stub.got)
	}
	if !reflect.DeepEqual(stub.got.ProviderOptions, wantProviderOptions) {
		t.Errorf("delegate providerOptions = %v, want them unchanged: %v", stub.got.ProviderOptions, wantProviderOptions)
	}
}

// TS: packages/azure/src/azure-transcription-model.test.ts :: streaming and serialization > rejects Speech streaming before sending audio
func TestTSPortAzureTranscriptionRejectsSpeechStreaming(t *testing.T) {
	p, rec := tsPortTranscribeSetup(t, Config{}, "")
	m, err := p.TranscriptionModel("mai-transcribe-2")
	if err != nil {
		t.Fatal(err)
	}
	rate := 24000
	_, err = m.(provider.TranscriptionStreamer).DoStream(context.Background(), &provider.TranscriptionStreamOptions{
		Audio: newChanAudioStream(), InputAudioFormat: provider.AudioFormat{Type: "audio/pcm", Rate: &rate},
	})
	if !providererrors.IsUnsupportedFunctionalityError(err) {
		t.Fatalf("err = %v, want UnsupportedFunctionalityError", err)
	}
	if rec.count() != 0 {
		t.Fatalf("%d requests were sent", rec.count())
	}
}

// TS: packages/azure/src/azure-transcription-model.test.ts :: streaming and serialization > restores request-time routing after a workflow serialization round trip
func TestTSPortAzureTranscriptionWorkflowRoundTripRestoresRouting(t *testing.T) {
	p, _ := tsPortTranscribeSetup(t, Config{BaseURL: "https://proxy.example", SpeechBaseURL: "https://speech.example"}, "")
	m, err := p.TranscriptionModel("mai-transcribe-2")
	if err != nil {
		t.Fatal(err)
	}
	serialized := m.(provider.SerializableModel).Serialize()
	restoredAny, err := deserializeTranscriptionModel(serialized)
	if err != nil {
		t.Fatal(err)
	}
	cfg := restoredAny.(*azureTranscriptionDispatchModel).config
	if cfg.SpeechBaseURL != "https://speech.example" || cfg.BaseURL != "https://proxy.example" {
		t.Fatalf("restored config = %#v", cfg)
	}
	// Go's workflow serialization drops credentials and the HTTP client (the
	// TS config keeps apiKey and gets fetch put back), and deserialize builds
	// a client of its own: the provider is rebuilt from the restored config
	// with the key and the fake client supplied again.
	if cfg.APIKey != "" {
		t.Fatalf("the restored config carries the API key %q", cfg.APIKey)
	}
	rec := &tsPortRecorder{respond: func() *http.Response { return azureJSONResponse(200, tsPortTranscribeBody, nil) }}
	cfg.APIKey = "test-key"
	cfg.HTTPClient = &http.Client{Transport: azureRoundTripper(func(req *http.Request) (*http.Response, error) {
		if strings.Contains(req.URL.String(), "/audio/transcriptions") {
			rec.mu.Lock()
			rec.url = req.URL.String()
			rec.mu.Unlock()
			return azureJSONResponse(200, `{"text":"OpenAI"}`, nil), nil
		}
		return rec.RoundTrip(req)
	})}
	restored, err := mustNewProvider(t, cfg).TranscriptionModel(serialized.ModelID)
	if err != nil {
		t.Fatal(err)
	}
	in := provider.TranscriptionOptions{Audio: []byte{1, 2, 3}, MimeType: "audio/wav"}
	if _, err := restored.DoTranscribe(context.Background(), &in); err != nil {
		t.Fatal(err)
	}
	if url, _, _ := rec.last(); url != "https://speech.example/speechtotext/transcriptions:transcribe?api-version=2025-10-15" {
		t.Fatalf("speech url = %q", url)
	}
	in2 := provider.TranscriptionOptions{Audio: []byte{1, 2, 3}, MimeType: "audio/wav", ProviderOptions: tsPortAzureOpts(map[string]interface{}{"api": "openai"})}
	if _, err := restored.DoTranscribe(context.Background(), &in2); err != nil {
		t.Fatal(err)
	}
	if url, _, _ := rec.last(); url != "https://proxy.example/audio/transcriptions" {
		t.Fatalf("openai url = %q", url)
	}
}

// TS: packages/azure/src/azure-transcription-model.test.ts :: MAI-Transcribe-1.5 > omits the segment timestamps default
func TestTSPortAzureTranscriptionV15OmitsTimestampsDefault(t *testing.T) {
	p, rec := tsPortTranscribeSetup(t, Config{}, "")
	if _, err := tsPortTranscribe(t, p, "mai-transcribe-1.5", provider.TranscriptionOptions{}); err != nil {
		t.Fatal(err)
	}
	want := map[string]interface{}{"enhancedMode": map[string]interface{}{"enabled": true, "model": "MAI-Transcribe-1.5", "modelOptions": map[string]interface{}{}}}
	if got := rec.definition(t); !reflect.DeepEqual(got, want) {
		t.Fatalf("definition = %v, want %v", got, want)
	}
}

// TS: packages/azure/src/azure-transcription-model.test.ts :: MAI-Transcribe-1.5 > sends explicit options unchanged
func TestTSPortAzureTranscriptionV15SendsExplicitOptions(t *testing.T) {
	p, rec := tsPortTranscribeSetup(t, Config{}, "")
	if _, err := tsPortTranscribe(t, p, "mai-transcribe-1.5", provider.TranscriptionOptions{ProviderOptions: tsPortAzureOpts(map[string]interface{}{
		"timestamps": "word", "transcribeStyle": "verbatim", "locales": []interface{}{"en"}, "phraseList": map[string]interface{}{"phrases": []interface{}{"STS-34"}},
	})}); err != nil {
		t.Fatal(err)
	}
	want := map[string]interface{}{
		"enhancedMode": map[string]interface{}{"enabled": true, "model": "MAI-Transcribe-1.5", "modelOptions": map[string]interface{}{"timestamps": "word", "transcribeStyle": "verbatim"}},
		"locales":      []interface{}{"en"},
		"phraseList":   map[string]interface{}{"phrases": []interface{}{"STS-34"}},
	}
	if got := rec.definition(t); !reflect.DeepEqual(got, want) {
		t.Fatalf("definition = %v, want %v", got, want)
	}
}

// TS: packages/azure/src/azure-transcription-model.test.ts :: MAI-Transcribe-1.5 > surfaces Azure rejections of unsupported options
func TestTSPortAzureTranscriptionV15SurfacesAzureRejection(t *testing.T) {
	const message = "timestamps='word' is not supported by MAI transcription model 'MAI-Transcribe-1.5'."
	body, _ := json.Marshal(map[string]interface{}{"code": "InvalidRequest", "message": message})
	p, rec := tsPortTranscribeSetup(t, Config{}, "")
	rec.respond = func() *http.Response { return azureJSONResponse(400, string(body), nil) }
	_, err := tsPortTranscribe(t, p, "mai-transcribe-1.5", provider.TranscriptionOptions{ProviderOptions: tsPortAzureOpts(map[string]interface{}{"timestamps": "word"})})
	var perr *providererrors.ProviderError
	if !errors.As(err, &perr) || perr.Message != message || perr.StatusCode != 400 || perr.IsRetryable() {
		t.Fatalf("err = %v, want a non-retryable 400 ProviderError with the Azure message", err)
	}
}

// TS: packages/azure/src/azure-transcription-model.test.ts :: provider > exposes transcriptionModel as an alias of transcription
func TestTSPortAzureTranscriptionModelAlias(t *testing.T) {
	p, rec := tsPortTranscribeSetup(t, Config{}, "")
	a, err := p.TranscriptionModel("mai-transcribe-2")
	if err != nil {
		t.Fatal(err)
	}
	b, err := p.Transcription("mai-transcribe-2")
	if err != nil {
		t.Fatal(err)
	}
	if a.Provider() != b.Provider() || a.ModelID() != b.ModelID() {
		t.Fatalf("TranscriptionModel %s/%s differs from Transcription %s/%s", a.Provider(), a.ModelID(), b.Provider(), b.ModelID())
	}
	if _, err := a.DoTranscribe(context.Background(), &provider.TranscriptionOptions{Audio: []byte{1, 2, 3}, MimeType: "audio/wav"}); err != nil {
		t.Fatal(err)
	}
	if url, _, _ := rec.last(); !strings.Contains(url, "/speechtotext/") {
		t.Fatalf("url = %q", url)
	}
}
