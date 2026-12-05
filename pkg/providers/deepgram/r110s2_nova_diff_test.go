package deepgram

import (
	"context"
	"encoding/json"
	"os"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/provider"
)

// The Nova /v1/listen stream must not change for any option the v0.5.2 / round
// 109 tests use: the dial URL, the handshake headers and subprotocols, the
// warnings and every event are byte-identical to 8486637f4 (before the Flux
// port). r110s2NovaGolden was produced by running r110s2NovaScenarios on an
// export of that commit (TestR110s2NovaGoldenGenerate with
// R110S2_GOLDEN_OUT=<file>). Only this file's own helpers and the r88provc
// helpers are used, so the same file compiles at 8486637f4.

type r110s2NovaScenario struct {
	name      string
	model     string
	format    provider.AudioFormat
	cfg       Config
	headers   map[string]string
	options   map[string]interface{}
	rawChunks bool
}

type r110s2NovaObservation struct {
	Path      string
	Query     string
	Headers   map[string]string
	Protocols []string
	Body      string
	Parts     []string
	Err       string
}

func r110s2NovaScenarios() []r110s2NovaScenario {
	dg := func(m map[string]interface{}) map[string]interface{} { return map[string]interface{}{"deepgram": m} }
	i := func(v ...interface{}) []interface{} { return v }
	all := map[string]interface{}{"interimResults": true, "endpointing": false, "channels": 2, "multichannel": true, "vadEvents": true, "utteranceEndMs": 1000}
	return []r110s2NovaScenario{
		{name: "no options"},
		{name: "live endpoint options", options: dg(map[string]interface{}{"language": "fr", "redact": i("numbers", "names"), "streaming": all})},
		{name: "redact string", options: dg(map[string]interface{}{"redact": "pci"})},
		{name: "mapped options", options: dg(map[string]interface{}{"smartFormat": true, "punctuate": false, "replace": "x:y", "search": "hello", "keyterm": "AI SDK", "diarize": true, "fillerWords": true})},
		{name: "batch-only options warn", options: dg(map[string]interface{}{"detectLanguage": true, "paragraphs": true, "summarize": "v2", "topics": true, "intents": true, "sentiment": true, "detectEntities": true, "utterances": true, "uttSplit": 0.8})},
		{name: "batch-only options disabled", options: dg(map[string]interface{}{"detectLanguage": false, "paragraphs": false, "summarize": false, "topics": false, "utterances": false})},
		{name: "null options", options: dg(map[string]interface{}{"language": nil, "redact": nil, "streaming": nil})},
		{name: "endpointing number", options: dg(map[string]interface{}{"streaming": map[string]interface{}{"endpointing": 300}})},
		{name: "interim only", options: dg(map[string]interface{}{"streaming": map[string]interface{}{"interimResults": false}})},
		{name: "channels", options: dg(map[string]interface{}{"streaming": map[string]interface{}{"channels": 2, "multichannel": false}})},
		{name: "vad and utterance end", options: dg(map[string]interface{}{"streaming": map[string]interface{}{"vadEvents": true, "utteranceEndMs": 2500}})},
		{name: "typed-like mixed", options: dg(map[string]interface{}{"language": "en-US", "smartFormat": true, "diarize": false, "summarize": "v2", "streaming": map[string]interface{}{"interimResults": true, "utteranceEndMs": 1000}})},
		{name: "mulaw", format: provider.AudioFormat{Type: "audio/pcmu", Rate: r88provcRate(8000)}},
		{name: "alaw", format: provider.AudioFormat{Type: "audio/pcma", Rate: r88provcRate(8000)}},
		{name: "model nova-2", model: "nova-2", options: dg(map[string]interface{}{"language": "es"})},
		{name: "model with special characters", model: "future model&x=1", options: dg(map[string]interface{}{"keyterm": "a&b=c d"})},
		{name: "provider and call headers", cfg: Config{APIKey: "resolved-key", Headers: map[string]string{"X-Provider": "provider"}}, headers: map[string]string{"X-Request": "request"}},
		{name: "bearer", headers: map[string]string{"Authorization": "bearer temporary-jwt"}},
		{name: "raw chunks", rawChunks: true, options: dg(map[string]interface{}{"language": "de"})},
	}
}

func r110s2NovaRun(t *testing.T, sc r110s2NovaScenario) r110s2NovaObservation {
	t.Helper()
	s := r88provcNewWS(t)
	cfg := sc.cfg
	if cfg.APIKey == "" {
		cfg.APIKey = "test-key"
	}
	cfg.BaseURL = s.ts.URL
	model := sc.model
	if model == "" {
		model = "nova-3"
	}
	format := sc.format
	if format.Type == "" {
		format = r88provcPCM
	}
	res, err := NewTranscriptionModel(New(cfg), model).DoStream(context.Background(), &provider.TranscriptionStreamOptions{
		Audio: r88provcDefaultAudio(), InputAudioFormat: format, Headers: sc.headers, ProviderOptions: sc.options, IncludeRawChunks: sc.rawChunks,
	})
	obs := r110s2NovaObservation{}
	if err != nil {
		obs.Err = err.Error()
		return obs
	}
	s.waitFrames(t, r88provcSentCloseStream)
	results := func(text string, final bool, channel int) map[string]interface{} {
		m := r88provcResults(text, final, channel)
		return m
	}
	s.message(t, results("hel", false, 0))
	s.message(t, results("hello world", true, 0))
	s.message(t, results("", true, 1))
	s.message(t, map[string]interface{}{"type": "UtteranceEnd", "last_word_end": 1.5})
	s.message(t, map[string]interface{}{"type": "Metadata", "duration": 2})
	parts, err := r88provcDrain(res.Stream)
	if err != nil {
		obs.Err = err.Error()
	}
	for _, p := range parts {
		c := *p
		c.Timestamp = time.Time{} // the stream stamps time.Now()
		b, _ := json.Marshal(c)
		obs.Parts = append(obs.Parts, string(b))
	}
	req, protocols := func() (*struct {
		path, query string
		headers     map[string]string
	}, []string) {
		s.mu.Lock()
		defer s.mu.Unlock()
		r := s.requests[0]
		h := map[string]string{}
		for k, v := range r.Header {
			if k == "Sec-Websocket-Key" {
				continue
			}
			h[k] = strings.Join(v, ",")
			if k == "Origin" {
				h[k] = "ORIGIN" // the random test-server port
			}
		}
		return &struct {
			path, query string
			headers     map[string]string
		}{r.URL.Path, r.URL.RawQuery, h}, s.protocols
	}()
	obs.Path, obs.Query, obs.Headers, obs.Protocols = req.path, req.query, req.headers, protocols
	if body, ok := res.RequestBody.(string); ok {
		obs.Body = strings.Replace(body, strings.TrimPrefix(s.ts.URL, "http://"), "HOST", 1)
	}
	return obs
}

func r110s2NovaObserve(t *testing.T) map[string]r110s2NovaObservation {
	out := map[string]r110s2NovaObservation{}
	for _, sc := range r110s2NovaScenarios() {
		out[sc.name] = r110s2NovaRun(t, sc)
	}
	return out
}

// TestR110s2NovaGoldenGenerate writes the observations to R110S2_GOLDEN_OUT
// (run on an export of 8486637f4 to produce r110s2NovaGolden).
func TestR110s2NovaGoldenGenerate(t *testing.T) {
	path := os.Getenv("R110S2_GOLDEN_OUT")
	if path == "" {
		t.Skip("R110S2_GOLDEN_OUT not set")
	}
	b, err := json.MarshalIndent(r110s2NovaObserve(t), "", " ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, b, 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestR110s2NovaStreamUnchangedFrom8486637f4(t *testing.T) {
	var golden map[string]r110s2NovaObservation
	if err := json.Unmarshal([]byte(r110s2NovaGolden), &golden); err != nil {
		t.Fatal(err)
	}
	got := r110s2NovaObserve(t)
	names := make([]string, 0, len(golden))
	for name := range golden {
		names = append(names, name)
	}
	sort.Strings(names)
	if len(names) != len(r110s2NovaScenarios()) {
		t.Fatalf("golden has %d scenarios, want %d", len(names), len(r110s2NovaScenarios()))
	}
	for _, name := range names {
		g, _ := json.Marshal(golden[name])
		o, _ := json.Marshal(got[name])
		if string(g) != string(o) {
			t.Errorf("%s:\n golden %s\n got    %s", name, g, o)
		}
	}
}
