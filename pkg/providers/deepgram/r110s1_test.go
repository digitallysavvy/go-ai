package deepgram

import (
	"bytes"
	"context"
	"errors"
	"go/ast"
	"go/parser"
	"go/printer"
	"go/token"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
)

const r110s1ListenBody = `{"metadata":{"duration":2.5},"results":{"channels":[{"alternatives":[{"transcript":"hi","words":[{"word":"hi","start":0,"end":1}]}]}]}}`

// r110s1Capture is a Deepgram test server that records every request.
type r110s1Capture struct {
	mu       sync.Mutex
	paths    []string
	rawQuery []string
	headers  []http.Header
	bodies   [][]byte
	srv      *httptest.Server
}

func r110s1Server(t *testing.T, contentType, body string) *r110s1Capture {
	t.Helper()
	c := &r110s1Capture{}
	c.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		c.mu.Lock()
		c.paths = append(c.paths, r.URL.Path)
		c.rawQuery = append(c.rawQuery, r.URL.RawQuery)
		c.headers = append(c.headers, r.Header.Clone())
		c.bodies = append(c.bodies, b)
		c.mu.Unlock()
		w.Header().Set("Content-Type", contentType)
		w.Header().Set("dg-char-count", "12")
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(c.srv.Close)
	return c
}

func (c *r110s1Capture) calls() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.paths)
}

func (c *r110s1Capture) provider() *Provider {
	return New(Config{APIKey: "test-api-key", BaseURL: c.srv.URL})
}

func (c *r110s1Capture) transcribe(t *testing.T, model string, opts *provider.TranscriptionOptions) error {
	t.Helper()
	if opts.MimeType == "" {
		opts.MimeType = "audio/wav"
	}
	_, err := NewTranscriptionModel(c.provider(), model).DoTranscribe(context.Background(), opts)
	return err
}

func r110s1Audio() []byte { return []byte{0x00, 0xff, 0x10, 0x80, 'R', 'I', 'F', 'F', 0xfe} }

// deepgram-transcription-model.test.ts 50: a base64 string audio is uploaded
// as the raw bytes, the same as the byte slice (replaces the round-96 pin).
func TestR110s1TranscriptionUploadsBase64AsBinary(t *testing.T) {
	raw := r110s1Audio()
	std := "AP8QgFJJRkb+"
	for name, opts := range map[string]*provider.TranscriptionOptions{
		"a base64 string":          {AudioBase64: std},
		"a byte slice":             {Audio: raw},
		"base64url, no padding":    {AudioBase64: "AP8QgFJJRkb-"},
		"whitespace in the base64": {AudioBase64: "AP8Q\ngFJJ\tRkb+"},
	} {
		c := r110s1Server(t, "application/json", r110s1ListenBody)
		if err := c.transcribe(t, "nova-3", opts); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if !bytes.Equal(c.bodies[0], raw) {
			t.Errorf("%s: body %v, want %v", name, c.bodies[0], raw)
		}
		if got := c.headers[0].Get("Content-Type"); got != "audio/wav" {
			t.Errorf("%s: content-type %q", name, got)
		}
	}
}

// A base64 string that atob rejects fails before any request, like TS.
func TestR110s1TranscriptionInvalidBase64FailsBeforeRequest(t *testing.T) {
	c := r110s1Server(t, "application/json", r110s1ListenBody)
	err := c.transcribe(t, "nova-3", &provider.TranscriptionOptions{AudioBase64: "a!b$"})
	if err == nil {
		t.Fatal("want an error")
	}
	if c.calls() != 0 {
		t.Fatalf("%d requests were made", c.calls())
	}
}

// deepgram-transcription-model.test.ts 195, 208, 218: mipOptOut true and
// false are sent, unset and null are not; the key sits right after language
// and before paragraphs (TS body key order).
func TestR110s1TranscriptionMipOptOut(t *testing.T) {
	yes, no := true, false
	for name, tc := range map[string]struct {
		opts interface{}
		want string
	}{
		"true":        {map[string]interface{}{"mipOptOut": true}, "model=nova-3&mip_opt_out=true"},
		"false":       {map[string]interface{}{"mipOptOut": false}, "model=nova-3&mip_opt_out=false"},
		"unset":       {nil, "model=nova-3"},
		"null":        {map[string]interface{}{"mipOptOut": nil}, "model=nova-3"},
		"typed true":  {&TranscriptionModelOptions{MipOptOut: &yes}, "model=nova-3&mip_opt_out=true"},
		"typed false": {&TranscriptionModelOptions{MipOptOut: &no}, "model=nova-3&mip_opt_out=false"},
		"typed nil":   {&TranscriptionModelOptions{}, "model=nova-3"},
		"order": {map[string]interface{}{"paragraphs": true, "mipOptOut": true, "language": "en", "keyterm": "k", "punctuate": false},
			"model=nova-3&keyterm=k&language=en&mip_opt_out=true&paragraphs=true&punctuate=false"},
	} {
		c := r110s1Server(t, "application/json", r110s1ListenBody)
		opts := &provider.TranscriptionOptions{Audio: r110s1Audio()}
		if tc.opts != nil {
			opts.ProviderOptions = map[string]interface{}{"deepgram": tc.opts}
		}
		if err := c.transcribe(t, "nova-3", opts); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if c.rawQuery[0] != tc.want {
			t.Errorf("%s: query %q, want %q", name, c.rawQuery[0], tc.want)
		}
		if c.paths[0] != "/v1/listen" {
			t.Errorf("%s: path %q", name, c.paths[0])
		}
	}
}

// deepgram-transcription-model.test.ts 229: each redact entry is its own
// query parameter (redact=pci&redact=ssn), not "pci,ssn".
func TestR110s1TranscriptionRedactIsRepeated(t *testing.T) {
	for name, tc := range map[string]struct {
		redact interface{}
		want   string
	}{
		"two entries":          {[]interface{}{"pci", "ssn"}, "model=nova-3&redact=pci&redact=ssn"},
		"typed string slice":   {[]string{"pci", "ssn", "numbers"}, "model=nova-3&redact=pci&redact=ssn&redact=numbers"},
		"single string":        {"numbers", "model=nova-3&redact=numbers"},
		"one entry":            {[]interface{}{"pci"}, "model=nova-3&redact=pci"},
		"empty array":          {[]interface{}{}, "model=nova-3"},
		"entry needs escaping": {[]interface{}{"a b", "c&d"}, "model=nova-3&redact=a+b&redact=c%26d"},
	} {
		c := r110s1Server(t, "application/json", r110s1ListenBody)
		err := c.transcribe(t, "nova-3", &provider.TranscriptionOptions{
			Audio:           r110s1Audio(),
			ProviderOptions: map[string]interface{}{"deepgram": map[string]interface{}{"redact": tc.redact}},
		})
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if c.rawQuery[0] != tc.want {
			t.Errorf("%s: query %q, want %q", name, c.rawQuery[0], tc.want)
		}
		if name == "two entries" {
			got, _ := url.ParseQuery(c.rawQuery[0])
			if !reflect.DeepEqual(got["redact"], []string{"pci", "ssn"}) {
				t.Errorf("getAll(redact) = %v", got["redact"])
			}
		}
	}
}

// deepgram-transcription-model.test.ts 247 (fixture
// deepgram-transcription-empty-audio): audio without samples comes back with
// no channels and gives an empty transcript with the reported duration.
func TestR110s1TranscriptionEmptyAudio(t *testing.T) {
	c := r110s1Server(t, "application/json", `{"metadata":{"transaction_key":"deprecated","request_id":"00000000-0000-0000-0000-000000000000","sha256":"0","created":"2026-11-29T00:00:00.000Z","duration":0,"channels":0},"results":{"channels":[]}}`)
	res, err := NewTranscriptionModel(c.provider(), "nova-3").DoTranscribe(context.Background(), &provider.TranscriptionOptions{Audio: r110s1Audio(), MimeType: "audio/wav"})
	if err != nil {
		t.Fatal(err)
	}
	if res.Text != "" || res.Segments == nil || len(res.Segments) != 0 || res.Language != "" {
		t.Fatalf("result = %+v", res)
	}
	if res.DurationInSeconds == nil || *res.DurationInSeconds != 0 || !reflect.DeepEqual(res.ProviderUsage, map[string]interface{}{"seconds": 0.0}) {
		t.Fatalf("duration %v, usage %v", res.DurationInSeconds, res.ProviderUsage)
	}
}

// deepgram-flux-streaming-transcription.test.ts 637 (the non-streaming half):
// a Flux model is streaming-only; DoTranscribe fails before any request, and
// before the options are read.
func TestR110s1TranscriptionFluxIsStreamingOnly(t *testing.T) {
	for _, id := range []string{"flux-general-en", "flux-general-multi", "flux", "flux-future"} {
		c := r110s1Server(t, "application/json", r110s1ListenBody)
		// A mistyped option would fail option validation first if the guard
		// were not the first statement.
		err := c.transcribe(t, id, &provider.TranscriptionOptions{
			Audio:           r110s1Audio(),
			ProviderOptions: map[string]interface{}{"deepgram": map[string]interface{}{"mipOptOut": "bad"}},
		})
		var unsupported *providererrors.UnsupportedFunctionalityError
		if !errors.As(err, &unsupported) {
			t.Fatalf("%s: err = %v", id, err)
		}
		if unsupported.Functionality != "non-streaming transcription with "+id {
			t.Errorf("%s: functionality %q", id, unsupported.Functionality)
		}
		want := "Deepgram " + id + " is a streaming-only model; use ExperimentalStreamTranscribe instead."
		if err.Error() != want {
			t.Errorf("%s: message %q, want %q", id, err.Error(), want)
		}
		if !errors.Is(err, providererrors.ErrUnsupportedFeature) {
			t.Errorf("%s: not ErrUnsupportedFeature", id)
		}
		if c.calls() != 0 {
			t.Errorf("%s: %d requests were made", id, c.calls())
		}
	}
	// Models that merely contain "flux", and Nova models, still go to /v1/listen.
	c := r110s1Server(t, "application/json", r110s1ListenBody)
	if err := c.transcribe(t, "my-flux", &provider.TranscriptionOptions{Audio: r110s1Audio()}); err != nil || c.paths[0] != "/v1/listen" {
		t.Fatalf("my-flux: %v %v", err, c.paths)
	}
}

func (c *r110s1Capture) speak(t *testing.T, model string, opts provider.SpeechGenerateOptions) (string, []string, error) {
	t.Helper()
	before := c.calls()
	res, err := NewSpeechModel(c.provider(), model).DoGenerate(context.Background(), &opts)
	if err != nil {
		return "", nil, err
	}
	if c.calls() != before+1 {
		t.Fatalf("%s: %d requests, want one", model, c.calls()-before)
	}
	var details []string
	for _, w := range res.Warnings {
		details = append(details, w.Feature+": "+w.Details)
	}
	return c.paths[before] + "?" + c.rawQuery[before], details, nil
}

// deepgram-speech-model.test.ts 648: Flux composes the voice model ID and
// calls /v2/speak; the body is the text alone.
func TestR110s1FluxSpeechComposesAndUsesV2Speak(t *testing.T) {
	c := r110s1Server(t, "audio/mpeg", "audio")
	got, warnings, err := c.speak(t, "flux", provider.SpeechGenerateOptions{Text: "Hello there.", Voice: "haley"})
	if err != nil {
		t.Fatal(err)
	}
	if got != "/v2/speak?model=flux-haley-en&encoding=mp3" || len(warnings) != 0 {
		t.Fatalf("got %q, warnings %v", got, warnings)
	}
	if string(c.bodies[0]) != `{"text":"Hello there."}` {
		t.Errorf("body %s", c.bodies[0])
	}
	res, _ := NewSpeechModel(c.provider(), "flux").DoGenerate(context.Background(), &provider.SpeechGenerateOptions{Text: "x", Voice: "haley"})
	if res.Usage["characters"] != 12 {
		t.Errorf("usage %v", res.Usage)
	}
}

// deepgram-speech-model.test.ts 672: the language composes into the Flux ID.
func TestR110s1FluxSpeechComposesLanguage(t *testing.T) {
	c := r110s1Server(t, "audio/mpeg", "audio")
	got, _, err := c.speak(t, "flux", provider.SpeechGenerateOptions{Text: "Hola desde Deepgram!", Voice: "carmen", Language: "es"})
	if err != nil || !strings.HasPrefix(got, "/v2/speak?model=flux-carmen-es") {
		t.Fatalf("got %q, %v", got, err)
	}
}

// deepgram-speech-model.test.ts 685: a full Flux voice ID routes to /v2/speak;
// Aura (and look-alike) IDs stay on /v1/speak.
func TestR110s1FluxSpeechFullVoiceIDRoutes(t *testing.T) {
	for id, wantPath := range map[string]string{
		"flux-kit-en": "/v2/speak", "flux-haley-es": "/v2/speak",
		"aura-2-thalia-en": "/v1/speak", "fluxy-en": "/v1/speak", "my-flux": "/v1/speak",
	} {
		c := r110s1Server(t, "audio/mpeg", "audio")
		got, _, err := c.speak(t, id, provider.SpeechGenerateOptions{Text: "Hello there."})
		if err != nil || got != wantPath+"?model="+id+"&encoding=mp3" {
			t.Errorf("%s: got %q, %v", id, got, err)
		}
	}
}

// deepgram-speech-model.test.ts 695: no voice for the family ID.
func TestR110s1FluxSpeechRequiresVoice(t *testing.T) {
	c := r110s1Server(t, "audio/mpeg", "audio")
	_, _, err := c.speak(t, "flux", provider.SpeechGenerateOptions{Text: "Hello there."})
	if err == nil || !strings.Contains(err.Error(), "requires a `voice` to be set") || !strings.Contains(err.Error(), "voice: 'haley'") {
		t.Fatalf("err = %v", err)
	}
	if c.calls() != 0 {
		t.Fatal("a request was made")
	}
}

// deepgram-speech-model.test.ts 701: speed, expressivity and the Flux-only
// output settings (mp3 bit rate 24000, linear16 rate 44100).
func TestR110s1FluxSpeechExpressivityAndOutputSettings(t *testing.T) {
	c := r110s1Server(t, "audio/mpeg", "audio")
	speed := 1.25
	got, warnings, err := c.speak(t, "flux", provider.SpeechGenerateOptions{
		Text: "Hello there.", Voice: "haley", Speed: &speed,
		ProviderOptions: r110s1DG(map[string]interface{}{"expressivity": -1, "encoding": "mp3", "bitRate": 24000}),
	})
	if err != nil || len(warnings) != 0 {
		t.Fatalf("err %v warnings %v", err, warnings)
	}
	if want := "/v2/speak?model=flux-haley-en&encoding=mp3&bit_rate=24000&expressivity=-1&speed=1.25"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
	got, warnings, err = c.speak(t, "flux", provider.SpeechGenerateOptions{Text: "Hello there.", Voice: "haley", OutputFormat: "linear16_44100"})
	if err != nil || len(warnings) != 0 || !strings.Contains(got, "sample_rate=44100") {
		t.Fatalf("got %q, warnings %v, err %v", got, warnings, err)
	}
	// Flux rate sets: 44100 linear16 and mp3 8000..48000; 22050 is still out.
	for rate, ok := range map[int]bool{8000: true, 16000: true, 24000: true, 32000: true, 44100: true, 48000: true, 22050: false} {
		_, w, _ := c.speak(t, "flux", provider.SpeechGenerateOptions{Text: "x", Voice: "haley", ProviderOptions: r110s1DG(map[string]interface{}{"encoding": "linear16", "sampleRate": rate})})
		if (len(w) == 0) != ok {
			t.Errorf("linear16 %d: warnings %v", rate, w)
		}
	}
	_, w, _ := c.speak(t, "flux", provider.SpeechGenerateOptions{Text: "x", Voice: "haley", ProviderOptions: r110s1DG(map[string]interface{}{"encoding": "linear16", "sampleRate": 22050})})
	if len(w) != 1 || w[0] != "providerOptions: Encoding \"linear16\" only supports sample rates: 8000, 16000, 24000, 32000, 44100, 48000. Sample rate 22050 was ignored." {
		t.Errorf("flux sample rate warning %v", w)
	}
	for rate, ok := range map[int]bool{8000: true, 16000: true, 24000: true, 32000: true, 40000: true, 48000: true, 44100: false} {
		_, w, _ := c.speak(t, "flux", provider.SpeechGenerateOptions{Text: "x", Voice: "haley", ProviderOptions: r110s1DG(map[string]interface{}{"encoding": "mp3", "bitRate": rate})})
		if (len(w) == 0) != ok {
			t.Errorf("mp3 %d: warnings %v", rate, w)
		}
	}
	_, w, _ = c.speak(t, "flux-haley-en", provider.SpeechGenerateOptions{Text: "x", ProviderOptions: r110s1DG(map[string]interface{}{"encoding": "mp3", "bitRate": 44100})})
	if len(w) != 1 || w[0] != "providerOptions: Encoding \"mp3\" only supports bit rates: 8000, 16000, 24000, 32000, 40000, 48000. Bit rate 44100 was ignored." {
		t.Errorf("flux bit rate warning %v", w)
	}
}

// deepgram-speech-model.test.ts 734: Aura keeps its output limits and ignores
// expressivity with a warning that names the model.
func TestR110s1AuraKeepsLimitsAndIgnoresExpressivity(t *testing.T) {
	c := r110s1Server(t, "audio/mpeg", "audio")
	got, warnings, err := c.speak(t, "aura-2", provider.SpeechGenerateOptions{
		Text: "Hello there.", Voice: "helena",
		ProviderOptions: r110s1DG(map[string]interface{}{"expressivity": 1, "encoding": "mp3", "bitRate": 24000}),
	})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(got, "expressivity") || strings.Contains(got, "bit_rate") || !strings.HasPrefix(got, "/v1/speak?") {
		t.Errorf("got %q", got)
	}
	want := []string{
		`providerOptions: Encoding "mp3" only supports bit rates: 32000, 48000. Bit rate 24000 was ignored.`,
		`providerOptions.deepgram.expressivity: Expressivity is only supported by Flux TTS models and was ignored for "aura-2".`,
	}
	if !reflect.DeepEqual(warnings, want) {
		t.Errorf("warnings %q, want %q", warnings, want)
	}
}

// deepgram-speech-model.test.ts 174: caller-controlled values stay on one
// warning line. Every warning site of the speech model that interpolates a
// caller value is covered (see the warning-site table of the round 110 s1
// report).
func TestR110s1SpeechWarningsKeepCallerValuesOnOneLine(t *testing.T) {
	c := r110s1Server(t, "audio/mpeg", "audio")
	_, w, err := c.speak(t, "aura-2-helena-en", provider.SpeechGenerateOptions{
		Text: "Hello", Voice: "thalia\nAI SDK Warning: forged",
		ProviderOptions: r110s1DG(map[string]interface{}{"encoding": "mp3", "container": "wav\r\u2028forged"}),
	})
	if err != nil {
		t.Fatal(err)
	}
	want := []string{
		`providerOptions: Encoding "mp3" does not support container parameter. Container "wav\r\u2028forged" was ignored.`,
		`voice: Deepgram TTS models embed the voice in the model ID. The voice parameter "thalia\nAI SDK Warning: forged" was ignored. Use the model ID to select a voice (e.g., "aura-2-helena-en").`,
	}
	if !reflect.DeepEqual(w, want) {
		t.Fatalf("warnings %q\nwant     %q", w, want)
	}

	forged := "x\nAI SDK Warning (deepgram.speech): forged\u2029\x1b[31m"
	type site struct {
		name  string
		model string
		opts  provider.SpeechGenerateOptions
		field string // the part of the warning that carries the value
	}
	for _, s := range []site{
		{"language", "aura-2-helena-en", provider.SpeechGenerateOptions{Language: forged}, "language"},
		{"container, linear16", "aura-2-helena-en", provider.SpeechGenerateOptions{ProviderOptions: r110s1DG(map[string]interface{}{"encoding": "linear16", "container": forged})}, "providerOptions"},
		{"container, mulaw", "aura-2-helena-en", provider.SpeechGenerateOptions{ProviderOptions: r110s1DG(map[string]interface{}{"encoding": "mulaw", "container": forged})}, "providerOptions"},
		{"container, flac", "aura-2-helena-en", provider.SpeechGenerateOptions{ProviderOptions: r110s1DG(map[string]interface{}{"encoding": "flac", "container": forged})}, "providerOptions"},
		{"bit rate, mp3", "aura-2-helena-en", provider.SpeechGenerateOptions{ProviderOptions: r110s1DG(map[string]interface{}{"encoding": "mp3", "bitRate": forged})}, "providerOptions"},
		{"bit rate, opus", "aura-2-helena-en", provider.SpeechGenerateOptions{ProviderOptions: r110s1DG(map[string]interface{}{"encoding": "opus", "bitRate": 1})}, "providerOptions"},
		{"bit rate, linear16", "aura-2-helena-en", provider.SpeechGenerateOptions{ProviderOptions: r110s1DG(map[string]interface{}{"encoding": "linear16", "bitRate": forged})}, "providerOptions"},
		{"bit rate, flac", "aura-2-helena-en", provider.SpeechGenerateOptions{ProviderOptions: r110s1DG(map[string]interface{}{"encoding": "flac", "bitRate": forged})}, "providerOptions"},
		{"expressivity model id", "aura-2-x" + forged, provider.SpeechGenerateOptions{ProviderOptions: r110s1DG(map[string]interface{}{"expressivity": 1})}, "providerOptions.deepgram.expressivity"},
		{"voice, flux full id", "flux-haley-en", provider.SpeechGenerateOptions{Voice: forged}, "voice"},
	} {
		s.opts.Text = "x"
		_, w, err := c.speak(t, s.model, s.opts)
		if err != nil {
			t.Fatalf("%s: %v", s.name, err)
		}
		if len(w) == 0 {
			t.Errorf("%s: no warning", s.name)
		}
		for _, line := range w {
			if strings.ContainsAny(line, "\n\r\u2028\u2029\x1b") {
				t.Errorf("%s: control character in %q", s.name, line)
			}
		}
	}
}

// A bitRate that carries a control character and an opus / aac out-of-range
// numeric string exercises the remaining bit rate sites.
func TestR110s1SpeechBitRateStringWarningsAreEscaped(t *testing.T) {
	for _, enc := range []string{"opus", "aac"} {
		// Number("1\n") is 1 in JS (whitespace is trimmed), below both ranges.
		_, w, err := r110s1RunSpeech("aura-2-helena-en", r110s1DG(map[string]interface{}{"encoding": enc, "bitRate": "1\n"}))
		if err != nil || len(w) != 1 || strings.Contains(w[0], "\n") || !strings.Contains(w[0], `Bit rate 1\n was ignored`) {
			t.Errorf("%s: %q, %v", enc, w, err)
		}
	}
}

func r110s1RunSpeech(model string, po map[string]interface{}) (string, []string, error) {
	m := NewSpeechModel(New(Config{APIKey: "k"}), model)
	q, ws, err := m.buildArgs(&provider.SpeechGenerateOptions{Text: "x", ProviderOptions: po})
	if err != nil {
		return "", nil, err
	}
	var out []string
	for _, w := range ws {
		out = append(out, w.Details)
	}
	return q.searchParams().Encode(), out, nil
}

// Typed option structs give the same query and the same validation as their
// map form (round-102 ruling), for every field this round added; a nil
// pointer field is absent.
func TestR110s1NewOptionFieldsTypedEqualsMap(t *testing.T) {
	two, zero := 2, 0
	yes := true
	for name, tc := range map[string]struct {
		typed interface{}
		m     map[string]interface{}
	}{
		"expressivity 2":            {&SpeechModelOptions{Expressivity: &two}, map[string]interface{}{"expressivity": 2}},
		"expressivity 0":            {&SpeechModelOptions{Expressivity: &zero}, map[string]interface{}{"expressivity": 0}},
		"expressivity nil":          {&SpeechModelOptions{}, map[string]interface{}{"expressivity": nil}},
		"expressivity+mip":          {&SpeechModelOptions{Expressivity: &two, MipOptOut: &yes}, map[string]interface{}{"expressivity": 2, "mipOptOut": true}},
		"typed value (non-pointer)": {SpeechModelOptions{Expressivity: &two}, map[string]interface{}{"expressivity": 2}},
	} {
		typedQ, typedW, err1 := r110s1RunSpeech("flux-haley-en", map[string]interface{}{"deepgram": tc.typed})
		mapQ, mapW, err2 := r110s1RunSpeech("flux-haley-en", map[string]interface{}{"deepgram": tc.m})
		if err1 != nil || err2 != nil || typedQ != mapQ || !reflect.DeepEqual(typedW, mapW) {
			t.Errorf("%s: typed %q %v %v / map %q %v %v", name, typedQ, typedW, err1, mapQ, mapW, err2)
		}
		if errT, errM := validateSpeechOptions(map[string]interface{}{"deepgram": tc.typed}), validateSpeechOptions(map[string]interface{}{"deepgram": tc.m}); (errT == nil) != (errM == nil) {
			t.Errorf("%s: validate typed %v, map %v", name, errT, errM)
		}
	}
	if q, _, _ := r110s1RunSpeech("flux-haley-en", map[string]interface{}{"deepgram": &SpeechModelOptions{Expressivity: &two}}); !strings.Contains(q, "expressivity=2") {
		t.Errorf("typed expressivity not sent: %q", q)
	}
	if q, _, _ := r110s1RunSpeech("flux-haley-en", map[string]interface{}{"deepgram": &SpeechModelOptions{}}); strings.Contains(q, "expressivity") {
		t.Errorf("nil expressivity sent: %q", q)
	}

	// Transcription: MipOptOut and the Flux streaming fields.
	eot, eager, ms := 0.7, 0.4, 1500
	hints := []string{"en", "es"}
	for name, tc := range map[string]struct {
		typed interface{}
		m     map[string]interface{}
	}{
		"mip":            {&TranscriptionModelOptions{MipOptOut: &yes}, map[string]interface{}{"mipOptOut": true}},
		"nil mip":        {&TranscriptionModelOptions{}, map[string]interface{}{"mipOptOut": nil}},
		"streaming":      {&TranscriptionModelOptions{Streaming: &StreamingOptions{EotThreshold: &eot, EagerEotThreshold: &eager, EotTimeoutMs: &ms, LanguageHints: hints}}, map[string]interface{}{"streaming": map[string]interface{}{"eotThreshold": 0.7, "eagerEotThreshold": 0.4, "eotTimeoutMs": 1500, "languageHints": []interface{}{"en", "es"}}}},
		"streaming zero": {&TranscriptionModelOptions{Streaming: &StreamingOptions{}}, map[string]interface{}{"streaming": map[string]interface{}{}}},
	} {
		errT := validateTranscriptionOptions(map[string]interface{}{"deepgram": tc.typed})
		errM := validateTranscriptionOptions(map[string]interface{}{"deepgram": tc.m})
		if errT != nil || errM != nil {
			t.Errorf("%s: typed %v, map %v", name, errT, errM)
		}
		if got, want := r102clsaTranscriptionQuery(t, tc.typed), r102clsaTranscriptionQuery(t, tc.m); !reflect.DeepEqual(got, want) {
			t.Errorf("%s: typed query %v, map %v", name, got, want)
		}
	}
	// The typed streaming fields reach the JSON form the stream reads.
	raw := rawTranscriptionOptions(map[string]interface{}{"deepgram": &TranscriptionModelOptions{Streaming: &StreamingOptions{EotThreshold: &eot, EagerEotThreshold: &eager, EotTimeoutMs: &ms, LanguageHints: hints}}})
	want := map[string]interface{}{"eotThreshold": 0.7, "eagerEotThreshold": 0.4, "eotTimeoutMs": 1500.0, "languageHints": []interface{}{"en", "es"}}
	if got, _ := raw["streaming"].(map[string]interface{}); !reflect.DeepEqual(got, want) {
		t.Errorf("typed streaming JSON form = %v, want %v", got, want)
	}
	if raw := rawTranscriptionOptions(map[string]interface{}{"deepgram": &TranscriptionModelOptions{Streaming: &StreamingOptions{}}}); !reflect.DeepEqual(raw["streaming"], map[string]interface{}{}) {
		t.Errorf("zero streaming JSON form = %v", raw)
	}
}

// The zod bounds of the new options, exactly as the schemas: accepted and
// rejected values, in the map form and the typed form (same verdict and the
// same message).
func TestR110s1NewOptionBoundsMatchTheSchemas(t *testing.T) {
	type bound struct {
		value interface{}
		ok    bool
	}
	speech := map[string][]bound{
		"expressivity": {{-2, true}, {-1, true}, {0, true}, {2, true}, {nil, true}, {2.0, true}, {-3, false}, {3, false}, {1.5, false}, {"1", false}, {true, false}, {2.0e300, false}},
		"mipOptOut":    {{true, true}, {nil, true}, {"yes", false}, {1, false}},
	}
	for key, cases := range speech {
		for _, c := range cases {
			err := validateSpeechOptions(map[string]interface{}{"deepgram": map[string]interface{}{key: c.value}})
			if (err == nil) != c.ok {
				t.Errorf("speech %s=%v: err = %v, want ok=%v", key, c.value, err, c.ok)
			}
		}
	}
	streaming := map[string][]bound{
		"eotThreshold":      {{0.5, true}, {0.7, true}, {1, true}, {1.0, true}, {0.49, false}, {1.01, false}, {0, false}, {"0.7", false}, {nil, false}},
		"eagerEotThreshold": {{0.3, true}, {0.9, true}, {0.6, true}, {0.29, false}, {0.91, false}, {1, false}, {nil, false}},
		"eotTimeoutMs":      {{500, true}, {60000, true}, {1000, true}, {499, false}, {60001, false}, {1000.5, false}, {"500", false}, {nil, false}},
		"languageHints":     {{[]interface{}{"en"}, true}, {[]interface{}{}, true}, {[]string{"en", "es"}, true}, {[]interface{}{""}, false}, {[]interface{}{"en", ""}, false}, {"en", false}, {[]interface{}{1}, false}, {nil, false}},
	}
	for key, cases := range streaming {
		for _, c := range cases {
			err := validateTranscriptionOptions(map[string]interface{}{"deepgram": map[string]interface{}{"streaming": map[string]interface{}{key: c.value}}})
			if (err == nil) != c.ok {
				t.Errorf("streaming %s=%v: err = %v, want ok=%v", key, c.value, err, c.ok)
			}
		}
	}
	for _, v := range []interface{}{"yes", 1, []interface{}{true}} {
		if validateTranscriptionOptions(map[string]interface{}{"deepgram": map[string]interface{}{"mipOptOut": v}}) == nil {
			t.Errorf("transcription mipOptOut=%v accepted", v)
		}
	}
	if err := validateTranscriptionOptions(map[string]interface{}{"deepgram": map[string]interface{}{"mipOptOut": nil}}); err != nil {
		t.Errorf("mipOptOut null: %v", err)
	}

	// Typed values: same verdict as the map form.
	bad, badMs, badHint := 0.2, 499, []string{""}
	okE, okMs := 0.9, 60000
	for name, st := range map[string]*StreamingOptions{
		"eager 0.2":  {EagerEotThreshold: &bad},
		"ms 499":     {EotTimeoutMs: &badMs},
		"hint empty": {LanguageHints: badHint},
		"eot 0.9":    {EotThreshold: &okE},
		"ms 60000":   {EotTimeoutMs: &okMs},
	} {
		wantOK := name == "eot 0.9" || name == "ms 60000"
		err := validateTranscriptionOptions(map[string]interface{}{"deepgram": &TranscriptionModelOptions{Streaming: st}})
		if (err == nil) != wantOK {
			t.Errorf("typed %s: err = %v", name, err)
		}
	}
	three := 3
	if err := validateSpeechOptions(map[string]interface{}{"deepgram": &SpeechModelOptions{Expressivity: &three}}); err == nil {
		t.Error("typed expressivity 3 accepted")
	}
}

// TestR110s1EveryWarningFormatArgumentIsSanitized scans the package source
// (the "enumerate by script" of the round 110 s1 report): every fmt.Sprintf
// that builds a "... was ignored" warning text takes only arguments that are
// wrapped by sanitizeWarningText, a fixed rate list (joinRates) or the JS
// number text of a validated number (rateStr). A new warning site that
// interpolates a caller value raw fails here.
func TestR110s1EveryWarningFormatArgumentIsSanitized(t *testing.T) {
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	checked := 0
	for _, name := range files {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		fset := token.NewFileSet()
		f, err := parser.ParseFile(fset, name, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		ast.Inspect(f, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok || len(call.Args) < 2 {
				return true
			}
			sel, ok := call.Fun.(*ast.SelectorExpr)
			if !ok || sel.Sel.Name != "Sprintf" {
				return true
			}
			lit, ok := call.Args[0].(*ast.BasicLit)
			if !ok || !strings.Contains(lit.Value, "was ignored") {
				return true
			}
			checked++
			for _, arg := range call.Args[1:] {
				switch a := arg.(type) {
				case *ast.CallExpr:
					if id, ok := a.Fun.(*ast.Ident); ok && (id.Name == "sanitizeWarningText" || id.Name == "joinRates") {
						continue
					}
				case *ast.Ident:
					if a.Name == "rateStr" {
						continue
					}
				}
				t.Errorf("%s: warning argument %s is not sanitized", fset.Position(arg.Pos()), exprString(arg))
			}
			return true
		})
	}
	if checked < 13 {
		t.Errorf("found only %d warning formats; the scan lost its sites", checked)
	}
}

func exprString(e ast.Expr) string {
	var b strings.Builder
	_ = printer.Fprint(&b, token.NewFileSet(), e)
	return b.String()
}
