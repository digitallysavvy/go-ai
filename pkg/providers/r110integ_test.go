package providers_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/providers/assemblyai"
	"github.com/digitallysavvy/go-ai/pkg/providers/deepgram"
)

// TestR110integAssemblyAIStreamingBaseURLRoundTrip: the Go-only
// assemblyai.Config.StreamingBaseURL (round 110 s4) survives a serialize /
// JSON / registry deserialize / serialize round trip, and a credential in it
// (user info, api_key query) is never serialized.
func TestR110integAssemblyAIStreamingBaseURLRoundTrip(t *testing.T) {
	key := "FAKE" + "asmIntegKey0123456789"
	p := assemblyai.New(assemblyai.Config{APIKey: key, StreamingBaseURL: "wss://eu.example.com"})
	m, err := p.TranscriptionModel(assemblyai.ModelAssemblyAISTT37Realtime)
	if err != nil {
		t.Fatal(err)
	}
	ser, ok := m.(interface {
		Serialize() provider.SerializedModel
	})
	if !ok {
		t.Fatalf("%T has no Serialize", m)
	}
	first := ser.Serialize()
	b, err := json.Marshal(first)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), "wss://eu.example.com") || strings.Contains(string(b), key) {
		t.Fatalf("serialized form: %s", b)
	}
	var back provider.SerializedModel
	if err := json.Unmarshal(b, &back); err != nil {
		t.Fatal(err)
	}
	restored, err := provider.DeserializeTranscriptionModel(back)
	if err != nil {
		t.Fatalf("DeserializeTranscriptionModel(%q): %v", back.Provider, err)
	}
	again, ok := restored.(interface {
		Serialize() provider.SerializedModel
	})
	if !ok {
		t.Fatalf("restored %T has no Serialize", restored)
	}
	b2, _ := json.Marshal(again.Serialize())
	if string(b2) != string(b) {
		t.Fatalf("round trip changed the serialized form:\n first: %s\n again: %s", b, b2)
	}
	for _, in := range []string{"wss://user:" + key + "@eu.example.com", "wss://eu.example.com/?api_key=" + key} {
		lm, err := assemblyai.New(assemblyai.Config{APIKey: "x", StreamingBaseURL: in}).TranscriptionModel(assemblyai.ModelAssemblyAISTT37Realtime)
		if err != nil {
			t.Fatal(err)
		}
		lb, _ := json.Marshal(lm.(interface {
			Serialize() provider.SerializedModel
		}).Serialize())
		if strings.Contains(string(lb), key) {
			t.Fatalf("%q: the credential was serialized: %s", in, lb)
		}
	}
}

// TestR110integStreamingCallsReadTheKeyFromTheEnvironment: the three
// streaming calls added in round 110 (Deepgram Flux transcription, Deepgram
// Flux speech stream, AssemblyAI streaming transcription) resolve the
// provider's own environment key per dial when the Config has none, send it
// in the handshake headers / subprotocols only (never the URL), and no other
// vendor's environment is read.
func TestR110integStreamingCallsReadTheKeyFromTheEnvironment(t *testing.T) {
	for _, env := range r108envkeyEnvVars {
		t.Setenv(env, "FAKE-other-vendor-"+env)
	}
	type seen struct{ url, auth, proto string }
	newServer := func(t *testing.T) (*httptest.Server, func() []seen) {
		var mu sync.Mutex
		var got []seen
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			mu.Lock()
			got = append(got, seen{r.URL.String(), r.Header.Get("Authorization"), r.Header.Get("Sec-WebSocket-Protocol")})
			mu.Unlock()
			http.Error(w, "refused", http.StatusForbidden)
		}))
		t.Cleanup(srv.Close)
		return srv, func() []seen { mu.Lock(); defer mu.Unlock(); return append([]seen(nil), got...) }
	}
	drain := func(next func() error) {
		for i := 0; i < 1000; i++ {
			if next() != nil {
				return
			}
		}
	}
	rate := 16000
	cases := []struct {
		name, envVar string
		run          func(t *testing.T, base string)
	}{
		{"deepgram flux transcription", "DEEPGRAM_API_KEY", func(t *testing.T, base string) {
			m, err := deepgram.New(deepgram.Config{BaseURL: base}).TranscriptionModel("flux-general-en")
			if err != nil {
				t.Fatal(err)
			}
			res, err := m.(provider.TranscriptionStreamer).DoStream(context.Background(), &provider.TranscriptionStreamOptions{
				Audio: &optAudioStream{chunks: [][]byte{[]byte("a")}}, InputAudioFormat: provider.AudioFormat{Type: "audio/pcm", Rate: &rate}})
			if err == nil {
				defer func() { _ = res.Stream.Close() }()
				drain(func() error { _, err := res.Stream.Next(); return err })
			}
		}},
		{"deepgram flux speech stream", "DEEPGRAM_API_KEY", func(t *testing.T, base string) {
			m, err := deepgram.New(deepgram.Config{BaseURL: base}).SpeechModel("flux-haley-en")
			if err != nil {
				t.Fatal(err)
			}
			res, err := m.(provider.SpeechStreamer).DoStreamSpeech(context.Background(), &provider.SpeechStreamOptions{
				Text: &optTextStream{parts: []string{"hi"}}, Voice: "haley"})
			if err == nil {
				defer func() { _ = res.Stream.Close() }()
				drain(func() error { _, err := res.Stream.Next(); return err })
			}
		}},
		{"assemblyai streaming transcription", "ASSEMBLYAI_API_KEY", func(t *testing.T, base string) {
			m, err := assemblyai.New(assemblyai.Config{StreamingBaseURL: base}).TranscriptionModel(assemblyai.ModelAssemblyAISTT37Realtime)
			if err != nil {
				t.Fatal(err)
			}
			res, err := m.(provider.TranscriptionStreamer).DoStream(context.Background(), &provider.TranscriptionStreamOptions{
				Audio: &optAudioStream{chunks: [][]byte{[]byte("a")}}, InputAudioFormat: provider.AudioFormat{Type: "audio/pcm", Rate: &rate}})
			if err == nil {
				defer func() { _ = res.Stream.Close() }()
				drain(func() error { _, err := res.Stream.Next(); return err })
			}
		}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			own := "FAKE" + "ownEnvKey0123456789"
			t.Setenv(c.envVar, own)
			srv, got := newServer(t)
			c.run(t, srv.URL)
			reqs := got()
			if len(reqs) == 0 {
				t.Fatal("no handshake reached the server")
			}
			for _, r := range reqs {
				if !strings.Contains(r.auth+" "+r.proto, own) {
					t.Errorf("handshake carries no %s value: auth %q, subprotocols %q", c.envVar, r.auth, r.proto)
				}
				if strings.Contains(r.url, own) || strings.Contains(r.url, "FAKE-other-vendor") {
					t.Errorf("credential in the URL: %s", r.url)
				}
				if strings.Contains(r.auth+r.proto, "FAKE-other-vendor") {
					t.Errorf("another vendor's environment value was sent: auth %q, subprotocols %q", r.auth, r.proto)
				}
			}
		})
	}
}

// TestR110integUnreadOptionKeyStillIgnored: provfix3 checks for cycles under
// option keys named after the provider directory that no reader consumes
// (bfl reads blackForestLabs, together reads togetherai, fishaudio reads
// fishAudio, moonshot reads moonshotai, googlevertex reads vertex /
// googleVertex). An ORDINARY value under such a key must still be ignored
// exactly as before: the same requests (method, URI, body) and the same
// error outcome as no options at all.
func TestR110integUnreadOptionKeyStillIgnored(t *testing.T) {
	cases := []struct{ dir, kind, method string }{
		{"bfl", "image", "generate"},
		{"together", "language", "generate"},
		{"together", "embedding", "embed"},
		{"fishaudio", "speech", "generate"},
		{"moonshot", "language", "generate"},
		{"googlevertex", "language", "generate"},
	}
	dump := func(o confOut) string {
		var b strings.Builder
		for _, r := range o.reqs {
			b.WriteString(r.Method + " " + r.URI + " " + string(r.Body) + "\n")
		}
		return b.String()
	}
	for _, c := range cases {
		t.Run(c.dir+"/"+c.kind, func(t *testing.T) {
			cell := confCell{Kind: c.kind, Method: c.method}
			base := confExecute(c.dir, cell, confCall{kind: c.kind, method: c.method})
			if base.pnc != "" || base.hang != "" || len(base.reqs) == 0 {
				t.Fatalf("baseline: panic %q hang %q requests %d err %v", base.pnc, base.hang, len(base.reqs), base.err)
			}
			for _, v := range []interface{}{
				map[string]interface{}{"foo": "x", "n": 1.5, "list": []interface{}{"a", map[string]interface{}{"b": true}}},
				map[string]interface{}{},
			} {
				got := confExecute(c.dir, cell, confCall{kind: c.kind, method: c.method, po: map[string]interface{}{c.dir: v}})
				if (got.err == nil) != (base.err == nil) {
					t.Errorf("%v: err = %v, without options %v", v, got.err, base.err)
				}
				if a, b := dump(base), dump(got); a != b {
					t.Errorf("%v: requests differ from no options\n without: %s\n with:    %s", v, a, b)
				}
			}
			// The unread key is still checked for a cycle (provfix3 rule).
			m := map[string]interface{}{"x": 1}
			m["self"] = m
			cyc := confExecute(c.dir, cell, confCall{kind: c.kind, method: c.method, po: map[string]interface{}{c.dir: m}})
			if cyc.err == nil || !strings.Contains(cyc.err.Error(), "reference cycle") || len(cyc.reqs) != 0 {
				t.Errorf("cyclic value under %q: err %v, %d requests", c.dir, cyc.err, len(cyc.reqs))
			}
		})
	}
}
