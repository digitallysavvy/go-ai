package azure

import (
	"context"
	"errors"
	"io"
	"net/http"
	"reflect"
	"strings"
	"sync"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// tsPortRecorder is the fake transport behind the ports of the TS azure
// model tests (the TS setup() with a vi.fn fetch): it records the last request
// and answers with respond(). Nothing here can reach a real host.
type tsPortRecorder struct {
	mu      sync.Mutex
	calls   int
	url     string
	header  http.Header
	body    string
	respond func() *http.Response
}

func (r *tsPortRecorder) RoundTrip(req *http.Request) (*http.Response, error) {
	var body []byte
	if req.Body != nil {
		body, _ = io.ReadAll(req.Body)
	}
	r.mu.Lock()
	r.calls++
	r.url = req.URL.String()
	r.header = req.Header.Clone()
	r.body = string(body)
	respond := r.respond
	r.mu.Unlock()
	return respond(), nil
}

func (r *tsPortRecorder) last() (url string, header http.Header, body string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.url, r.header, r.body
}

func (r *tsPortRecorder) count() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.calls
}

var tsPortAudio = []byte{0xff, 0xf3, 0x44, 0xc4}

func tsPortAudioResponse() *http.Response {
	return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": []string{"audio/mpeg"}}, Body: io.NopCloser(strings.NewReader(string(tsPortAudio)))}
}

// tsPortSetup is the TS setup(): resourceName test-resource, apiKey test-key,
// overridden by cfg, and a recording fake transport.
func tsPortSetup(t *testing.T, cfg Config, respond func() *http.Response) (*Provider, *tsPortRecorder) {
	t.Helper()
	if respond == nil {
		respond = tsPortAudioResponse
	}
	rec := &tsPortRecorder{respond: respond}
	if cfg.ResourceName == "" && cfg.SpeechBaseURL == "" && cfg.BaseURL == "" {
		cfg.ResourceName = "test-resource"
	}
	if cfg.APIKey == "" && cfg.ADTokenProvider == nil {
		cfg.APIKey = "test-key"
	}
	cfg.HTTPClient = &http.Client{Transport: rec}
	return mustNewProvider(t, cfg), rec
}

const (
	tsPortSpeechURL = "https://test-resource.cognitiveservices.azure.com/tts/cognitiveservices/v1"
	tsPortOpenAIURL = "https://test-resource.openai.azure.com/openai/v1/audio/speech?api-version=v1"
)

func tsPortSSML(voice, content string, locale ...string) string {
	loc := "en-US"
	if len(locale) > 0 {
		loc = locale[0]
	}
	return `<speak version="1.0" xmlns="http://www.w3.org/2001/10/synthesis" xmlns:mstts="http://www.w3.org/2001/mstts" xml:lang="` + loc + `"><voice name="` + voice + `">` + content + `</voice></speak>`
}

func tsPortSpeech(t *testing.T, p *Provider, id string, opts provider.SpeechGenerateOptions) (*types.SpeechResult, error) {
	t.Helper()
	m, err := p.SpeechModel(id)
	if err != nil {
		t.Fatal(err)
	}
	return m.DoGenerate(context.Background(), &opts)
}

func tsPortAzureOpts(o map[string]interface{}) map[string]interface{} {
	return map[string]interface{}{"azure": o}
}

func tsPortUnsupported(feature, details string) types.Warning {
	return types.Warning{Type: "unsupported", Feature: feature, Details: details}
}

// tsPortHeaderMap turns a response-metadata header map into an http.Header
// (Go keeps canonical keys, the TS Headers object lowercases them).
func tsPortHeaderMap(m map[string]string) map[string][]string {
	out := map[string][]string{}
	for k, v := range m {
		out[http.CanonicalHeaderKey(k)] = []string{v}
	}
	return out
}

func tsPortF(v float64) *float64 { return &v }

func tsPortWarningsEqual(t *testing.T, got, want []types.Warning) {
	t.Helper()
	if len(got) == 0 && len(want) == 0 {
		return
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("warnings = %#v, want %#v", got, want)
	}
}

// TS: packages/azure/src/azure-speech-model.test.ts :: API routing > routes %s with api=%s to %s
func TestTSPortAzureSpeechRoutesByModelAndAPI(t *testing.T) {
	for _, tc := range []struct {
		id, api, expected, suffix string
	}{
		{"mai-voice-2-flash", "", "speech", "MAI-Voice-2-Flash"},
		{"MAI-Voice-2-Flash", "", "speech", "MAI-Voice-2-Flash"},
		{"mai-voice-2", "", "speech", "MAI-Voice-2"},
		{"MaI-vOiCe-2", "", "speech", "MAI-Voice-2"},
		{"mai-voice-2.1-flash", "", "speech", "MAI-Voice-2.1-Flash"},
		{"MAI-Voice-2.1", "", "speech", "MAI-Voice-2.1"},
		{"tts-1", "", "openai", ""},
		{"mai-voice-2-custom", "", "openai", ""},
		{"constructor", "", "openai", ""},
		{"mai-voice-2", "openai", "openai", ""},
		{"custom-voice-model", "speech", "speech", "custom-voice-model"},
	} {
		t.Run(tc.id+"/"+tc.api, func(t *testing.T) {
			p, rec := tsPortSetup(t, Config{}, nil)
			azure := map[string]interface{}{}
			if tc.api != "" {
				azure["api"] = tc.api
			}
			if _, err := tsPortSpeech(t, p, tc.id, provider.SpeechGenerateOptions{Text: "Hello", ProviderOptions: tsPortAzureOpts(azure)}); err != nil {
				t.Fatal(err)
			}
			url, _, body := rec.last()
			if tc.expected == "speech" {
				if url != tsPortSpeechURL {
					t.Fatalf("url = %q", url)
				}
				if want := tsPortSSML("en-US-Harper:"+tc.suffix, "Hello"); body != want {
					t.Fatalf("body = %q, want %q", body, want)
				}
				return
			}
			if url != tsPortOpenAIURL {
				t.Fatalf("url = %q", url)
			}
			if !strings.Contains(body, `"model":"`+tc.id+`"`) {
				t.Fatalf("body = %q, want model %q", body, tc.id)
			}
		})
	}
}

// TS: packages/azure/src/azure-speech-model.test.ts :: API routing > resolves the API again for each call to the same model
func TestTSPortAzureSpeechResolvesAPIPerCall(t *testing.T) {
	p, rec := tsPortSetup(t, Config{}, nil)
	m, err := p.SpeechModel("mai-voice-2")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.DoGenerate(context.Background(), &provider.SpeechGenerateOptions{Text: "Hi"}); err != nil {
		t.Fatal(err)
	}
	if url, _, _ := rec.last(); url != tsPortSpeechURL {
		t.Fatalf("first url = %q", url)
	}
	if _, err := m.DoGenerate(context.Background(), &provider.SpeechGenerateOptions{Text: "Hi", ProviderOptions: tsPortAzureOpts(map[string]interface{}{"api": "openai"})}); err != nil {
		t.Fatal(err)
	}
	if url, _, _ := rec.last(); !strings.Contains(url, "/audio/speech") {
		t.Fatalf("second url = %q", url)
	}
}

// TS: packages/azure/src/azure-speech-model.test.ts :: API routing > exposes speechModel as an alias of speech
func TestTSPortAzureSpeechModelAliasOfSpeech(t *testing.T) {
	p, rec := tsPortSetup(t, Config{}, nil)
	a, err := p.SpeechModel("mai-voice-2")
	if err != nil {
		t.Fatal(err)
	}
	b, err := p.Speech("mai-voice-2")
	if err != nil {
		t.Fatal(err)
	}
	if a.Provider() != b.Provider() || a.ModelID() != b.ModelID() {
		t.Fatalf("SpeechModel %s/%s differs from Speech %s/%s", a.Provider(), a.ModelID(), b.Provider(), b.ModelID())
	}
	if _, err := a.DoGenerate(context.Background(), &provider.SpeechGenerateOptions{Text: "Hello"}); err != nil {
		t.Fatal(err)
	}
	if url, _, _ := rec.last(); url != tsPortSpeechURL {
		t.Fatalf("url = %q", url)
	}
}

// TS: packages/azure/src/azure-speech-model.test.ts :: API routing > warns about Speech-only options on the OpenAI API
func TestTSPortAzureSpeechWarnsSpeechOnlyOptionsOnOpenAI(t *testing.T) {
	p, _ := tsPortSetup(t, Config{}, nil)
	res, err := tsPortSpeech(t, p, "tts-1", provider.SpeechGenerateOptions{Text: "Hello", ProviderOptions: tsPortAzureOpts(map[string]interface{}{"style": "excited", "styleDegree": 1.5})})
	if err != nil {
		t.Fatal(err)
	}
	tsPortWarningsEqual(t, res.Warnings, []types.Warning{
		tsPortUnsupported("providerOptions.azure.style", "This option requires the Azure Speech API."),
		tsPortUnsupported("providerOptions.azure.styleDegree", "This option requires the Azure Speech API."),
	})
}

// TS: packages/azure/src/azure-speech-model.test.ts :: API routing > accepts OpenAI options under the azure key on the OpenAI API
func TestTSPortAzureSpeechAcceptsOpenAIOptionsUnderAzureKey(t *testing.T) {
	p, rec := tsPortSetup(t, Config{}, nil)
	res, err := tsPortSpeech(t, p, "tts-1", provider.SpeechGenerateOptions{Text: "Hello", ProviderOptions: map[string]interface{}{
		"openai": map[string]interface{}{"speed": 2.0},
		"azure":  map[string]interface{}{"instructions": "Speak calmly", "speed": 1.5},
	}})
	if err != nil {
		t.Fatal(err)
	}
	_, _, body := rec.last()
	if !strings.Contains(body, `"instructions":"Speak calmly"`) || !strings.Contains(body, `"speed":1.5`) {
		t.Fatalf("body = %s, want instructions Speak calmly and speed 1.5 (azure over openai)", body)
	}
	tsPortWarningsEqual(t, res.Warnings, nil)
}

// TS: packages/azure/src/azure-speech-model.test.ts :: API routing > warns about OpenAI-only options on the Speech API
func TestTSPortAzureSpeechWarnsOpenAIOnlyOptionsOnSpeech(t *testing.T) {
	p, rec := tsPortSetup(t, Config{}, nil)
	res, err := tsPortSpeech(t, p, "mai-voice-2", provider.SpeechGenerateOptions{Text: "Hello", ProviderOptions: tsPortAzureOpts(map[string]interface{}{"speed": 1.5})})
	if err != nil {
		t.Fatal(err)
	}
	if url, _, _ := rec.last(); url != tsPortSpeechURL {
		t.Fatalf("url = %q", url)
	}
	want := tsPortUnsupported("providerOptions.azure.speed", "This option requires the OpenAI speech API.")
	for _, w := range res.Warnings {
		if w == want {
			return
		}
	}
	t.Fatalf("warnings = %#v, want to contain %#v", res.Warnings, want)
}

// TS: packages/azure/src/azure-speech-model.test.ts :: API routing > rejects invalid options %j before fetching
func TestTSPortAzureSpeechRejectsInvalidOptionsBeforeFetching(t *testing.T) {
	for name, azure := range map[string]map[string]interface{}{
		`{"emotion":"happy"}`: {"emotion": "happy"},
		`{"api":"invalid"}`:   {"api": "invalid"},
		`{"style":""}`:        {"style": ""},
		`{"styleDegree":0}`:   {"styleDegree": 0.0},
		`{"styleDegree":2.5}`: {"styleDegree": 2.5},
	} {
		t.Run(name, func(t *testing.T) {
			p, rec := tsPortSetup(t, Config{}, nil)
			_, err := tsPortSpeech(t, p, "mai-voice-2", provider.SpeechGenerateOptions{Text: "Hello", ProviderOptions: tsPortAzureOpts(azure)})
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

// TS: packages/azure/src/azure-speech-model.test.ts :: API routing > restores request-time routing after a workflow serialization round trip
func TestTSPortAzureSpeechWorkflowRoundTripRestoresRouting(t *testing.T) {
	p, _ := tsPortSetup(t, Config{BaseURL: "https://proxy.example", SpeechBaseURL: "https://eastus.api.cognitive.microsoft.com/"}, nil)
	m, err := p.SpeechModel("mai-voice-2")
	if err != nil {
		t.Fatal(err)
	}
	serialized := m.(provider.SerializableModel).Serialize()
	if _, ok := serialized.Config["HTTPClient"]; ok {
		t.Fatalf("the serialized config carries the HTTP client: %v", serialized.Config)
	}
	// deserializeSpeechModel builds a client of its own, so the restored
	// provider is rebuilt the same way with the fake transport put back (the
	// TS test passes its fetch into the restored config).
	restoredAny, err := deserializeSpeechModel(serialized)
	if err != nil {
		t.Fatal(err)
	}
	cfg := restoredAny.(*azureSpeechDispatchModel).config
	if cfg.SpeechBaseURL != "https://eastus.api.cognitive.microsoft.com/" || cfg.BaseURL != "https://proxy.example" {
		t.Fatalf("restored config = %#v", cfg)
	}
	// Go's workflow serialization drops credentials (the TS config keeps
	// apiKey), so the key is supplied again with the client.
	if cfg.APIKey != "" {
		t.Fatalf("the restored config carries the API key %q", cfg.APIKey)
	}
	cfg.APIKey = "test-key"
	rec := &tsPortRecorder{respond: tsPortAudioResponse}
	cfg.HTTPClient = &http.Client{Transport: rec}
	restored, err := mustNewProvider(t, cfg).SpeechModel(serialized.ModelID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := restored.DoGenerate(context.Background(), &provider.SpeechGenerateOptions{Text: "Hello"}); err != nil {
		t.Fatal(err)
	}
	if url, _, _ := rec.last(); url != "https://eastus.api.cognitive.microsoft.com/tts/cognitiveservices/v1" {
		t.Fatalf("speech url = %q", url)
	}
	if _, err := restored.DoGenerate(context.Background(), &provider.SpeechGenerateOptions{Text: "Hello", ProviderOptions: tsPortAzureOpts(map[string]interface{}{"api": "openai"})}); err != nil {
		t.Fatal(err)
	}
	if url, _, _ := rec.last(); url != "https://proxy.example/audio/speech" {
		t.Fatalf("openai url = %q", url)
	}
}

// TS: packages/azure/src/azure-speech-model.test.ts :: Speech requests > sends SSML with the default voice, mp3 format, and subscription key
func TestTSPortAzureSpeechSendsSSMLWithDefaults(t *testing.T) {
	p, rec := tsPortSetup(t, Config{}, nil)
	res, err := tsPortSpeech(t, p, "mai-voice-2-flash", provider.SpeechGenerateOptions{Text: "Hello world."})
	if err != nil {
		t.Fatal(err)
	}
	_, h, body := rec.last()
	want := tsPortSSML("en-US-Harper:MAI-Voice-2-Flash", "Hello world.")
	if body != want {
		t.Fatalf("body = %q, want %q", body, want)
	}
	if got := h.Get("Content-Type"); got != "application/ssml+xml" {
		t.Errorf("content-type = %q", got)
	}
	if got := h.Get("X-Microsoft-OutputFormat"); got != "audio-24khz-160kbitrate-mono-mp3" {
		t.Errorf("output format = %q", got)
	}
	if got := h.Get("Ocp-Apim-Subscription-Key"); got != "test-key" {
		t.Errorf("subscription key = %q", got)
	}
	if _, ok := h["Api-Key"]; ok {
		t.Errorf("api-key header sent: %v", h["Api-Key"])
	}
	if !strings.Contains(h.Get("User-Agent"), "ai-sdk-azure/") {
		// TS pins the version to 0.0.0-test; Go reports its own version.
		t.Errorf("user-agent = %q, want ai-sdk-azure/<version>", h.Get("User-Agent"))
	}
	if !reflect.DeepEqual(res.Audio, tsPortAudio) {
		t.Errorf("audio = %v", res.Audio)
	}
	tsPortWarningsEqual(t, res.Warnings, nil)
	if res.Request == nil || res.Request.Body != body {
		t.Errorf("request body = %#v, want %q", res.Request, body)
	}
	if res.Response == nil || res.Response.ModelID != "mai-voice-2-flash" || http.Header(tsPortHeaderMap(res.Response.Headers)).Get("content-type") != "audio/mpeg" || res.Response.Timestamp.IsZero() {
		t.Errorf("response = %#v", res.Response)
	}
}

// TS: packages/azure/src/azure-speech-model.test.ts :: Speech requests > appends the model to the voice and uses its locale
func TestTSPortAzureSpeechAppendsModelToVoice(t *testing.T) {
	p, rec := tsPortSetup(t, Config{}, nil)
	if _, err := tsPortSpeech(t, p, "mai-voice-2", provider.SpeechGenerateOptions{Text: "Hallo.", Voice: "de-DE-Mia"}); err != nil {
		t.Fatal(err)
	}
	if _, _, body := rec.last(); body != tsPortSSML("de-DE-Mia:MAI-Voice-2", "Hallo.", "de-DE") {
		t.Fatalf("body = %q", body)
	}
}

// TS: packages/azure/src/azure-speech-model.test.ts :: Speech requests > passes a full voice name through unchanged
func TestTSPortAzureSpeechPassesFullVoiceName(t *testing.T) {
	p, rec := tsPortSetup(t, Config{}, nil)
	if _, err := tsPortSpeech(t, p, "mai-voice-2", provider.SpeechGenerateOptions{Text: "Hi", Voice: "es-MX-Valeria:MAI-Voice-2-Flash"}); err != nil {
		t.Fatal(err)
	}
	if _, _, body := rec.last(); body != tsPortSSML("es-MX-Valeria:MAI-Voice-2-Flash", "Hi", "es-MX") {
		t.Fatalf("body = %q", body)
	}
}

// TS: packages/azure/src/azure-speech-model.test.ts :: Speech requests > escapes text and attribute values
func TestTSPortAzureSpeechEscapesTextAndAttributes(t *testing.T) {
	p, rec := tsPortSetup(t, Config{}, nil)
	if _, err := tsPortSpeech(t, p, "mai-voice-2", provider.SpeechGenerateOptions{
		Text:            `Tom & Jerry <3 "quotes" 'apos'`,
		Voice:           `en-US-Harper"><evil`,
		ProviderOptions: tsPortAzureOpts(map[string]interface{}{"style": `a"b`}),
	}); err != nil {
		t.Fatal(err)
	}
	want := tsPortSSML("en-US-Harper&quot;&gt;&lt;evil:MAI-Voice-2",
		`<mstts:express-as style="a&quot;b">Tom &amp; Jerry &lt;3 &quot;quotes&quot; &apos;apos&apos;</mstts:express-as>`)
	if _, _, body := rec.last(); body != want {
		t.Fatalf("body = %q, want %q", body, want)
	}
}

// TS: packages/azure/src/azure-speech-model.test.ts :: Speech requests > maps style, styleDegree, and speed to express-as and prosody
func TestTSPortAzureSpeechMapsStyleDegreeAndSpeed(t *testing.T) {
	p, rec := tsPortSetup(t, Config{}, nil)
	res, err := tsPortSpeech(t, p, "mai-voice-2", provider.SpeechGenerateOptions{
		Text:            "We won!",
		Speed:           tsPortF(1.25),
		ProviderOptions: tsPortAzureOpts(map[string]interface{}{"style": "excited", "styleDegree": 1.5}),
	})
	if err != nil {
		t.Fatal(err)
	}
	want := tsPortSSML("en-US-Harper:MAI-Voice-2",
		`<mstts:express-as style="excited" styledegree="1.5"><prosody rate="1.25">We won!</prosody></mstts:express-as>`)
	if _, _, body := rec.last(); body != want {
		t.Fatalf("body = %q, want %q", body, want)
	}
	tsPortWarningsEqual(t, res.Warnings, nil)
}

// TS: packages/azure/src/azure-speech-model.test.ts :: Speech requests > warns and ignores styleDegree without style
func TestTSPortAzureSpeechStyleDegreeWithoutStyle(t *testing.T) {
	p, rec := tsPortSetup(t, Config{}, nil)
	res, err := tsPortSpeech(t, p, "mai-voice-2", provider.SpeechGenerateOptions{Text: "Hi", ProviderOptions: tsPortAzureOpts(map[string]interface{}{"styleDegree": 1.5})})
	if err != nil {
		t.Fatal(err)
	}
	if _, _, body := rec.last(); body != tsPortSSML("en-US-Harper:MAI-Voice-2", "Hi") {
		t.Fatalf("body = %q", body)
	}
	tsPortWarningsEqual(t, res.Warnings, []types.Warning{tsPortUnsupported("providerOptions.azure.styleDegree", "styleDegree requires style.")})
}

// TS: packages/azure/src/azure-speech-model.test.ts :: Speech requests > maps output format %s to %s
func TestTSPortAzureSpeechMapsOutputFormats(t *testing.T) {
	for _, tc := range [][2]string{
		{"mp3", "audio-24khz-160kbitrate-mono-mp3"},
		{"wav", "riff-24khz-16bit-mono-pcm"},
		{"pcm", "raw-24khz-16bit-mono-pcm"},
		{"opus", "ogg-24khz-16bit-mono-opus"},
		{"WAV", "riff-24khz-16bit-mono-pcm"},
		{"audio-48khz-192kbitrate-mono-mp3", "audio-48khz-192kbitrate-mono-mp3"},
		{"raw-8khz-8bit-mono-mulaw", "raw-8khz-8bit-mono-mulaw"},
	} {
		t.Run(tc[0], func(t *testing.T) {
			p, rec := tsPortSetup(t, Config{}, nil)
			res, err := tsPortSpeech(t, p, "mai-voice-2", provider.SpeechGenerateOptions{Text: "Hi", OutputFormat: tc[0]})
			if err != nil {
				t.Fatal(err)
			}
			if _, h, _ := rec.last(); h.Get("X-Microsoft-OutputFormat") != tc[1] {
				t.Fatalf("output format = %q, want %q", h.Get("X-Microsoft-OutputFormat"), tc[1])
			}
			tsPortWarningsEqual(t, res.Warnings, nil)
		})
	}
}

// TS: packages/azure/src/azure-speech-model.test.ts :: Speech requests > falls back to mp3 with a warning for unsupported formats
func TestTSPortAzureSpeechUnsupportedFormatFallsBackToMP3(t *testing.T) {
	p, rec := tsPortSetup(t, Config{}, nil)
	res, err := tsPortSpeech(t, p, "mai-voice-2", provider.SpeechGenerateOptions{Text: "Hi", OutputFormat: "flac"})
	if err != nil {
		t.Fatal(err)
	}
	if _, h, _ := rec.last(); h.Get("X-Microsoft-OutputFormat") != "audio-24khz-160kbitrate-mono-mp3" {
		t.Fatalf("output format = %q", h.Get("X-Microsoft-OutputFormat"))
	}
	tsPortWarningsEqual(t, res.Warnings, []types.Warning{tsPortUnsupported("outputFormat", "Unsupported output format: flac. Using mp3 instead.")})
}

// TS: packages/azure/src/azure-speech-model.test.ts :: Speech requests > warns about unsupported instructions
func TestTSPortAzureSpeechWarnsInstructions(t *testing.T) {
	p, _ := tsPortSetup(t, Config{}, nil)
	res, err := tsPortSpeech(t, p, "mai-voice-2", provider.SpeechGenerateOptions{Text: "Hi", Instructions: "Speak slowly"})
	if err != nil {
		t.Fatal(err)
	}
	tsPortWarningsEqual(t, res.Warnings, []types.Warning{tsPortUnsupported("instructions", "Use providerOptions.azure.style to control speaking style.")})
}

// TS: packages/azure/src/azure-speech-model.test.ts :: Speech requests > does not apply Azure OpenAI URL settings to Speech requests
func TestTSPortAzureSpeechIgnoresOpenAIURLSettings(t *testing.T) {
	p, rec := tsPortSetup(t, Config{ResourceName: "test-resource", BaseURL: "https://proxy.example/openai", APIVersion: "2025-01-01", UseDeploymentBasedURLs: true}, nil)
	if _, err := tsPortSpeech(t, p, "mai-voice-2", provider.SpeechGenerateOptions{Text: "Hi"}); err != nil {
		t.Fatal(err)
	}
	if url, _, _ := rec.last(); url != tsPortSpeechURL {
		t.Fatalf("url = %q", url)
	}
}

// TS: packages/azure/src/azure-speech-model.test.ts :: Speech requests > honors speechBaseURL and per-request headers
func TestTSPortAzureSpeechHonorsSpeechBaseURLAndHeaders(t *testing.T) {
	t.Setenv("AZURE_RESOURCE_NAME", "")
	p, rec := tsPortSetup(t, Config{SpeechBaseURL: "https://eastus.api.cognitive.microsoft.com/", Headers: map[string]string{"x-custom": "provider"}}, nil)
	m, err := p.SpeechModel("mai-voice-2")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.DoGenerate(context.Background(), &provider.SpeechGenerateOptions{Text: "Hi", Headers: map[string]string{"x-custom": "call"}}); err != nil {
		t.Fatal(err)
	}
	url, h, _ := rec.last()
	if url != "https://eastus.api.cognitive.microsoft.com/tts/cognitiveservices/v1" {
		t.Fatalf("url = %q", url)
	}
	if got := h.Get("X-Custom"); got != "call" {
		t.Fatalf("x-custom = %q, want call", got)
	}
}

// TS: packages/azure/src/azure-speech-model.test.ts :: language > uses the %s default voice for language %s
func TestTSPortAzureSpeechLanguageDefaultVoices(t *testing.T) {
	for _, tc := range [][4]string{
		{"mai-voice-2", "de", "de-DE-Mia:MAI-Voice-2", "de-DE"},
		{"mai-voice-2-flash", "es", "es-MX-Valeria:MAI-Voice-2-Flash", "es-MX"},
		{"mai-voice-2", "pt", "pt-BR-Luana:MAI-Voice-2", "pt-BR"},
		{"mai-voice-2", "zh", "zh-CN-Mei:MAI-Voice-2", "zh-CN"},
		{"mai-voice-2", "en", "en-US-Harper:MAI-Voice-2", "en-US"},
		{"mai-voice-2", "FR", "fr-FR-Soleil:MAI-Voice-2", "fr-FR"},
		{"mai-voice-2", "ko-KR", "ko-KR-Haena:MAI-Voice-2", "ko-KR"},
	} {
		t.Run(tc[0]+"/"+tc[1], func(t *testing.T) {
			p, rec := tsPortSetup(t, Config{}, nil)
			res, err := tsPortSpeech(t, p, tc[0], provider.SpeechGenerateOptions{Text: "Hi", Language: tc[1]})
			if err != nil {
				t.Fatal(err)
			}
			if _, _, body := rec.last(); body != tsPortSSML(tc[2], "Hi", tc[3]) {
				t.Fatalf("body = %q", body)
			}
			tsPortWarningsEqual(t, res.Warnings, nil)
		})
	}
}

// TS: packages/azure/src/azure-speech-model.test.ts :: language > falls back to en-US-Harper with a warning for %s
func TestTSPortAzureSpeechLanguageFallbackWarns(t *testing.T) {
	for _, tc := range [][2]string{
		{"ja", `No default MAI voice for language "ja". en-US-Harper was used.`},
		{"constructor", `No default MAI voice for language "constructor". en-US-Harper was used.`},
		{"auto", "Automatic language detection is not supported. en-US-Harper was used."},
	} {
		t.Run(tc[0], func(t *testing.T) {
			p, rec := tsPortSetup(t, Config{}, nil)
			res, err := tsPortSpeech(t, p, "mai-voice-2", provider.SpeechGenerateOptions{Text: "Hi", Language: tc[0]})
			if err != nil {
				t.Fatal(err)
			}
			if _, _, body := rec.last(); body != tsPortSSML("en-US-Harper:MAI-Voice-2", "Hi") {
				t.Fatalf("body = %q", body)
			}
			tsPortWarningsEqual(t, res.Warnings, []types.Warning{tsPortUnsupported("language", tc[1])})
		})
	}
}

// TS: packages/azure/src/azure-speech-model.test.ts :: language > keeps an explicit voice without a warning for language %s
func TestTSPortAzureSpeechExplicitVoiceKeepsWithoutWarning(t *testing.T) {
	for _, language := range []string{"de", "de-AT", "auto"} {
		t.Run(language, func(t *testing.T) {
			p, rec := tsPortSetup(t, Config{}, nil)
			res, err := tsPortSpeech(t, p, "mai-voice-2", provider.SpeechGenerateOptions{Text: "Hallo", Voice: "de-DE-Klaus", Language: language})
			if err != nil {
				t.Fatal(err)
			}
			if _, _, body := rec.last(); body != tsPortSSML("de-DE-Klaus:MAI-Voice-2", "Hallo", "de-DE") {
				t.Fatalf("body = %q", body)
			}
			tsPortWarningsEqual(t, res.Warnings, nil)
		})
	}
}

// TS: packages/azure/src/azure-speech-model.test.ts :: language > keeps an explicit voice and warns when the language conflicts
func TestTSPortAzureSpeechExplicitVoiceWarnsOnConflictingLanguage(t *testing.T) {
	p, rec := tsPortSetup(t, Config{}, nil)
	res, err := tsPortSpeech(t, p, "mai-voice-2", provider.SpeechGenerateOptions{Text: "Hi", Voice: "en-US-Ethan", Language: "de"})
	if err != nil {
		t.Fatal(err)
	}
	if _, _, body := rec.last(); body != tsPortSSML("en-US-Ethan:MAI-Voice-2", "Hi") {
		t.Fatalf("body = %q", body)
	}
	tsPortWarningsEqual(t, res.Warnings, []types.Warning{tsPortUnsupported("language", `The voice en-US-Ethan selects the language. Language "de" was ignored.`)})
}

func tsPortSpeechError(t *testing.T, status int, body string, header http.Header) *providererrors.ProviderError {
	t.Helper()
	p, _ := tsPortSetup(t, Config{}, func() *http.Response {
		h := http.Header{}
		for k, v := range header {
			h[k] = v
		}
		return &http.Response{StatusCode: status, Header: h, Body: io.NopCloser(strings.NewReader(body))}
	})
	_, err := tsPortSpeech(t, p, "mai-voice-2", provider.SpeechGenerateOptions{Text: "Hi"})
	var perr *providererrors.ProviderError
	if !errors.As(err, &perr) {
		t.Fatalf("err = %v (%T), want ProviderError", err, err)
	}
	return perr
}

// TS: packages/azure/src/azure-speech-model.test.ts :: Speech errors > explains empty 400 responses
func TestTSPortAzureSpeechEmptyBad400(t *testing.T) {
	perr := tsPortSpeechError(t, 400, "", nil)
	if perr.StatusCode != 400 || perr.IsRetryable() || perr.Message != "Azure Speech request failed with status 400. Check the voice name, style, and output format." {
		t.Fatalf("status %d retryable %v message %q", perr.StatusCode, perr.IsRetryable(), perr.Message)
	}
}

// TS: packages/azure/src/azure-speech-model.test.ts :: Speech errors > uses JSON error messages
func TestTSPortAzureSpeechJSONErrorMessage(t *testing.T) {
	perr := tsPortSpeechError(t, 401, `{"error":{"code":"401","message":"Access denied"}}`, http.Header{"Content-Type": []string{"application/json"}})
	if perr.StatusCode != 401 || perr.Message != "Access denied" {
		t.Fatalf("status %d message %q", perr.StatusCode, perr.Message)
	}
}

// TS: packages/azure/src/azure-speech-model.test.ts :: Speech errors > keeps 502 responses retryable (%s)
func TestTSPortAzureSpeech502Retryable(t *testing.T) {
	for _, body := range []string{
		"upstream connect error or disconnect/reset before headers. reset reason: protocol error",
		"upstream connect error or disconnect/reset before headers. reset reason: connection termination",
		"unavailable",
	} {
		t.Run(body, func(t *testing.T) {
			perr := tsPortSpeechError(t, 502, body, nil)
			if perr.StatusCode != 502 || !perr.IsRetryable() || perr.Message != "Azure Speech request failed with status 502." || perr.ResponseBody != body {
				t.Fatalf("status %d retryable %v message %q body %q", perr.StatusCode, perr.IsRetryable(), perr.Message, perr.ResponseBody)
			}
		})
	}
}

// TS: packages/azure/src/azure-speech-model.test.ts :: Speech errors > keeps HTTP %s retryable
func TestTSPortAzureSpeechHTTPStatusRetryable(t *testing.T) {
	for _, status := range []int{429, 503} {
		perr := tsPortSpeechError(t, status, "unavailable", nil)
		if perr.StatusCode != status || !perr.IsRetryable() {
			t.Fatalf("status %d retryable %v", perr.StatusCode, perr.IsRetryable())
		}
	}
}
