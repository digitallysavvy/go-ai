package openai

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"sync"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

var r102clscBoundary = regexp.MustCompile(`[0-9a-f]{40,}`)

type r102clscOpts struct {
	User string `json:"user,omitempty"`
}

// r102clscRun calls every provider-option entry point of the package against
// a server that answers 500 and returns, per entry point, the error text and
// the request body.
func r102clscRun(t *testing.T, key string, value interface{}, set bool) map[string]string {
	t.Helper()
	var mu sync.Mutex
	var last string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		mu.Lock()
		last = r.URL.Path + " " + string(b)
		mu.Unlock()
		w.WriteHeader(500)
		_, _ = w.Write([]byte(`{}`))
	}))
	defer srv.Close()
	p := New(Config{APIKey: "k", BaseURL: srv.URL})
	var po map[string]interface{}
	if set {
		po = map[string]interface{}{key: value}
	}
	out := map[string]string{}
	record := func(name string, err error) {
		mu.Lock()
		defer mu.Unlock()
		out[name] = r102clscBoundary.ReplaceAllString(fmt.Sprintf("%T %v | %s", err, err, last), "B")
		last = ""
	}
	ctx := context.Background()
	prompt := types.Prompt{Text: "hi"}
	chat, _ := p.ChatModel("gpt-4o")
	_, err := chat.DoGenerate(ctx, &provider.GenerateOptions{Prompt: prompt, ProviderOptions: po})
	record("chat", err)
	if s, err := chat.DoStream(ctx, &provider.GenerateOptions{Prompt: prompt, ProviderOptions: po}); err == nil {
		_ = s.Close()
	} else {
		record("chat stream", err)
	}
	resp, _ := p.ResponsesModel("gpt-5")
	_, err = resp.DoGenerate(ctx, &provider.GenerateOptions{Prompt: prompt, ProviderOptions: po})
	record("responses", err)
	if s, err := resp.DoStream(ctx, &provider.GenerateOptions{Prompt: prompt, ProviderOptions: po}); err == nil {
		_ = s.Close()
	} else {
		record("responses stream", err)
	}
	comp, _ := p.CompletionModel("gpt-3.5-turbo-instruct")
	_, err = comp.DoGenerate(ctx, &provider.GenerateOptions{Prompt: prompt, ProviderOptions: po})
	record("completion", err)
	em, _ := p.EmbeddingModel("text-embedding-3-small")
	_, err = em.DoEmbed(ctx, "x", &provider.EmbedModelOptions{ProviderOptions: po})
	record("embed", err)
	im, _ := p.ImageModel("gpt-image-1")
	_, err = im.DoGenerate(ctx, &provider.ImageGenerateOptions{Prompt: "p", ProviderOptions: po})
	record("image", err)
	_, err = im.DoGenerate(ctx, &provider.ImageGenerateOptions{Prompt: "p", ProviderOptions: po, Files: []provider.ImageFile{{Type: "file", Data: []byte{1, 2}, MediaType: "image/png"}}})
	record("image edit", err)
	sp, _ := p.SpeechModel("tts-1")
	_, err = sp.DoGenerate(ctx, &provider.SpeechGenerateOptions{Text: "x", ProviderOptions: po})
	record("speech", err)
	tr, _ := p.TranscriptionModel("whisper-1")
	_, err = tr.DoTranscribe(ctx, &provider.TranscriptionOptions{Audio: []byte{1, 2, 3}, MimeType: "audio/mpeg", ProviderOptions: po})
	record("transcription", err)
	dm, _ := p.DecisionModel("gpt-5.4")
	_, err = dm.DoDecide(ctx, provider.DecisionCallOptions{
		State:           []provider.DecisionStatePart{provider.DecisionTextPart("s")},
		Questions:       map[string]provider.DecisionQuestion{"q": {Type: "boolean", Instructions: "?"}},
		QuestionOrder:   []string{"q"},
		ProviderOptions: po,
	})
	record("decision", err)
	return out
}

// Class A: typed nil pointers, nil maps and nil slices are absent at every
// entry point.
func TestR102clscNilOptionsAreAbsent(t *testing.T) {
	absent := r102clscRun(t, "", nil, false)
	// An options object, even an empty one, is present: the TS zod schemas
	// apply their defaults (transcription).
	empty := r102clscRun(t, "openai", map[string]interface{}{}, true)
	var nilMap map[string]interface{}
	for name, c := range map[string]struct {
		v    interface{}
		want map[string]string
	}{
		"typed nil ptr":   {(*r102clscOpts)(nil), absent},
		"typed nil image": {(*OpenAIImageModelOptions)(nil), absent},
		"typed nil dec":   {(*DecisionModelOptions)(nil), absent},
		"nil map":         {nilMap, absent},
		"nil slice":       {[]interface{}(nil), absent},
		"untyped nil":     {nil, absent},
		"zero image":      {&OpenAIImageModelOptions{}, empty},
		"zero decision":   {&DecisionModelOptions{}, empty},
	} {
		got := r102clscRun(t, "openai", c.v, true)
		for k, w := range c.want {
			if got[k] != w {
				t.Errorf("%s / %s:\n got  %s\n want %s", name, k, got[k], w)
			}
		}
	}
}

// Class B: exact keys (image options decode into a struct).
func TestR102clscOptionKeysAreCaseExact(t *testing.T) {
	want := r102clscRun(t, "openai", map[string]interface{}{}, true)
	folded := r102clscRun(t, "openai", map[string]interface{}{"Quality": "high", "SIZE": "1024x1024", "Background": "opaque", "OutputFormat": "webp", "Style": "vivid", "User": "u", "Dimensions": 8}, true)
	for k, w := range want {
		if folded[k] != w {
			t.Errorf("%s: case-folded key applied:\n got  %s\n want %s", k, folded[k], w)
		}
	}
	exact := r102clscRun(t, "openai", map[string]interface{}{"quality": "high", "background": "opaque"}, true)
	if exact["image"] == want["image"] || !strings.Contains(exact["image"], `"quality":"high"`) {
		t.Errorf("exact keys not applied: %s", exact["image"])
	}
}

// Class C: typed structs and equal maps produce the same request.
func TestR102clscTypedMatchesMap(t *testing.T) {
	comp := 50
	typed := r102clscRun(t, "openai", &OpenAIImageModelOptions{Quality: "high", Background: "opaque", OutputFormat: "webp", OutputCompression: &comp, User: "u"}, true)
	asMap := r102clscRun(t, "openai", map[string]interface{}{"quality": "high", "background": "opaque", "outputFormat": "webp", "outputCompression": 50, "user": "u"}, true)
	for _, k := range []string{"image", "image edit"} {
		if typed[k] != asMap[k] {
			t.Errorf("%s: typed %s\nmap %s", k, typed[k], asMap[k])
		}
	}
	bad := 150
	for _, k := range []string{"image", "image edit"} {
		a := r102clscRun(t, "openai", &OpenAIImageModelOptions{OutputCompression: &bad}, true)[k]
		b := r102clscRun(t, "openai", map[string]interface{}{"outputCompression": 150}, true)[k]
		if a != b || !strings.Contains(a, "InvalidArgumentError") {
			t.Errorf("%s invalid: typed %s\nmap %s", k, a, b)
		}
	}
	safety, cache := "s", "c"
	a := r102clscRun(t, "openai", &DecisionModelOptions{SafetyIdentifier: &safety, PromptCacheKey: &cache}, true)["decision"]
	b := r102clscRun(t, "openai", map[string]interface{}{"safetyIdentifier": "s", "promptCacheKey": "c"}, true)["decision"]
	if a != b || !strings.Contains(a, "prompt_cache_key") {
		t.Errorf("decision typed %s\nmap %s", a, b)
	}
}

// Class A: a typed nil under an OpenAI-compatible provider key is absent: no
// deprecation warning (compat image, compat completion) and no invalid-option
// error (Live realtime options and context-append).
func TestR102clscCompatAndRealtimeNilOptions(t *testing.T) {
	var nilMap map[string]interface{}
	nils := map[string]interface{}{"typed nil": (*r102clscOpts)(nil), "nil map": nilMap, "nil slice": []interface{}(nil)}

	prov := New(Config{APIKey: "k", OpenAICompatible: true, Name: "my_host"})
	im := &ImageModel{provider: prov, modelID: "m"}
	cm := &CompletionModel{provider: prov, modelID: "m"}
	for name, v := range nils {
		args, warnings := im.compatImageArgs(map[string]interface{}{"my_host": v})
		if len(args) != 0 || len(warnings) != 0 {
			t.Errorf("image %s: args %v warnings %v", name, args, warnings)
		}
		_, cwarn, err := cm.buildCompletionRequest(&provider.GenerateOptions{Prompt: types.Prompt{Text: "hi"}, ProviderOptions: map[string]interface{}{"my_host": v}}, false)
		for _, w := range cwarn {
			if w.Type == "deprecated" {
				t.Errorf("completion %s: warning %+v", name, w)
			}
		}
		if err != nil {
			t.Errorf("completion %s: %v", name, err)
		}
		if _, err := parseOpenAILiveOptions(map[string]interface{}{"openai": v}); err != nil {
			t.Errorf("live options %s: %v", name, err)
		}
		if _, err := serializeOpenAILiveClientEvent(provider.RealtimeClientEvent{Type: "context-append", Content: "x",
			ProviderOptions: map[string]interface{}{"openai": v}}, "gpt-live-1"); err != nil {
			t.Errorf("context-append %s: %v", name, err)
		}
	}
}
