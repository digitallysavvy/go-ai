package mistral

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

type r102clscOpts struct {
	Metadata map[string]interface{} `json:"metadata,omitempty"`
}

// r102clscRun calls every provider-option entry point of the package against
// a server that answers 500 and returns, per entry point, the request body
// (empty for multipart) and the error text.
func r102clscRun(t *testing.T, mistral interface{}, set bool) map[string]string {
	t.Helper()
	var mu sync.Mutex
	var last string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		mu.Lock()
		last = string(b)
		mu.Unlock()
		w.WriteHeader(500)
		_, _ = w.Write([]byte(`{}`))
	}))
	defer srv.Close()
	p := New(Config{APIKey: "k", BaseURL: srv.URL})
	var po map[string]interface{}
	if set {
		po = map[string]interface{}{"mistral": mistral}
	}
	prompt := types.Prompt{Text: "hi"}
	out := map[string]string{}
	record := func(name string, err error) {
		mu.Lock()
		defer mu.Unlock()
		out[name] = fmt.Sprintf("%T %v | %s", err, err, last)
		last = ""
	}
	ctx := context.Background()
	lm, _ := p.LanguageModel("mistral-small-latest")
	_, err := lm.DoGenerate(ctx, &provider.GenerateOptions{Prompt: prompt, ProviderOptions: po})
	record("chat generate", err)
	if s, err := lm.DoStream(ctx, &provider.GenerateOptions{Prompt: prompt, ProviderOptions: po}); err == nil {
		_ = s.Close()
	} else {
		record("chat stream", err)
	}
	conv := p.ConversationModel("mistral-small-latest")
	_, err = conv.DoGenerate(ctx, &provider.GenerateOptions{Prompt: prompt, ProviderOptions: po})
	record("conversation generate", err)
	em, _ := p.EmbeddingModel("mistral-embed")
	_, err = em.DoEmbed(ctx, "x", &provider.EmbedModelOptions{ProviderOptions: po})
	record("embed", err)
	sm, _ := p.SpeechModel("voxtral-mini-tts-2603")
	_, err = sm.DoGenerate(ctx, &provider.SpeechGenerateOptions{Text: "x", ProviderOptions: po})
	record("speech", err)
	tm, _ := p.TranscriptionModel("voxtral-mini-latest")
	_, err = tm.DoTranscribe(ctx, &provider.TranscriptionOptions{Audio: []byte{1, 2, 3}, MimeType: "audio/mpeg", ProviderOptions: po})
	if err != nil {
		out["transcribe"] = fmt.Sprintf("%T %v", err, err)
	}
	return out
}

// Class A: typed nil pointers, nil maps and nil slices are absent at every
// entry point (no panic, same error and same request as no option).
func TestR102clscNilOptionsAreAbsent(t *testing.T) {
	want := r102clscRun(t, nil, false)
	var nilMap map[string]interface{}
	var nilSlice []interface{}
	for name, v := range map[string]interface{}{
		"typed nil ptr": (*r102clscOpts)(nil),
		"nil map":       nilMap,
		"nil slice":     nilSlice,
		"untyped nil":   nil,
		"ptr to zero":   &r102clscOpts{},
	} {
		got := r102clscRun(t, v, true)
		for k, w := range want {
			if got[k] != w {
				t.Errorf("%s / %s:\n got  %s\n want %s", name, k, got[k], w)
			}
		}
	}
}

// Class B: option maps are read with exact keys ("SafePrompt" is an unknown,
// stripped key; "safePrompt" reaches the body), so the probe above is
// sensitive to a real option.
func TestR102clscOptionKeysAreCaseExact(t *testing.T) {
	absent := r102clscRun(t, nil, false)
	folded := r102clscRun(t, map[string]interface{}{"SafePrompt": true, "ParallelToolCalls": false, "OutputDimension": 8}, true)
	exact := r102clscRun(t, map[string]interface{}{"safePrompt": true}, true)
	if folded["chat generate"] != absent["chat generate"] || folded["embed"] != absent["embed"] {
		t.Errorf("case-folded key applied: %q", folded["chat generate"])
	}
	if exact["chat generate"] == absent["chat generate"] {
		t.Errorf("exact key not applied: %q", exact["chat generate"])
	}
}

// Class A: realtime session config with nil provider option values.
func TestR102clscRealtimeNilOptionsAreAbsent(t *testing.T) {
	want, err := BuildRealtimeSessionConfig(provider.RealtimeSessionConfig{}, "m", false)
	if err != nil {
		t.Fatal(err)
	}
	var nilMap map[string]interface{}
	for name, v := range map[string]interface{}{"typed nil ptr": (*r102clscOpts)(nil), "nil map": nilMap, "nil slice": []interface{}(nil)} {
		got, err := BuildRealtimeSessionConfig(provider.RealtimeSessionConfig{ProviderOptions: map[string]interface{}{"mistral": v}}, "m", false)
		if err != nil || fmt.Sprint(got) != fmt.Sprint(want) {
			t.Errorf("%s: %v err %v, want %v", name, got, err, want)
		}
	}
}
