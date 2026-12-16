package bedrock

import (
	"context"
	"net/http"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// Ports of the "should properly combine headers from all sources" and "should
// work with partial headers" cases (chat generate and stream, embedding, image).
//
// TS injectFetchHeaders({...}) is a custom fetch that adds headers after the
// model has built its request (standing in for request signing). The Go
// counterpart is a custom http.RoundTripper in Config.HTTPClient that sets the
// same headers on the outgoing request (tsInjectHeaders). The TS assertions
// on signed-header and authorization therefore check that a transport owned by
// the caller gets the last word on the wire; the product decisions asserted
// are the merge of provider headers and per-call headers (per-call wins) and
// that both reach the transport. The wrapper also records the headers it
// received, so the shared-header precedence is asserted before injection too.

type tsInjectHeaders struct {
	next   http.RoundTripper
	inject map[string]string
	seen   http.Header
}

func (w *tsInjectHeaders) RoundTrip(req *http.Request) (*http.Response, error) {
	w.seen = req.Header.Clone()
	for k, v := range w.inject {
		req.Header.Set(k, v)
	}
	return w.next.RoundTrip(req)
}

const tsConverseJSON = `{"output":{"message":{"role":"assistant","content":[{"text":"Testing"}]}},"usage":{"inputTokens":4,"outputTokens":34,"totalTokens":38},"stopReason":"stop_sequence"}`

// tsHeaderRun builds a provider whose HTTP client injects the given headers, runs
// the call, and returns the headers on the wire and those seen before injection.
func tsHeaderRun(t *testing.T, cfgHeaders, inject map[string]string, run func(p *Provider)) (wire, before http.Header) {
	t.Helper()
	t.Setenv("AWS_BEARER_TOKEN_BEDROCK", "")
	fake := &tsStreamFake{header: http.Header{"Content-Type": {"application/json"}}, body: []byte(tsConverseJSON)}
	var captured http.Header
	rec := &tsRecordHeaders{next: fake, out: &captured}
	w := &tsInjectHeaders{next: rec, inject: inject}
	cfg := tsfSigV4Config()
	cfg.Headers = cfgHeaders
	cfg.HTTPClient = &http.Client{Transport: w}
	run(New(cfg))
	return captured, w.seen
}

type tsRecordHeaders struct {
	next http.RoundTripper
	out  *http.Header
}

func (r *tsRecordHeaders) RoundTrip(req *http.Request) (*http.Response, error) {
	*r.out = req.Header.Clone()
	return r.next.RoundTrip(req)
}

func tsAssertCombined(t *testing.T, wire, before http.Header) {
	t.Helper()
	for k, want := range map[string]string{
		"options-header": "options-value", "model-header": "model-value", "signed-header": "signed-value",
		"authorization": "AWS4-HMAC-SHA256...", "shared-header": "options-shared",
	} {
		if got := wire.Get(k); got != want {
			t.Errorf("wire %s = %q, want %q", k, got, want)
		}
	}
	// before injection: per-call wins over the provider header, both reach the transport
	if before.Get("shared-header") != "options-shared" || before.Get("model-header") != "model-value" || before.Get("options-header") != "options-value" {
		t.Errorf("headers entering the transport = %v", before)
	}
}

func tsAssertPartial(t *testing.T, wire, before http.Header) {
	t.Helper()
	for k, want := range map[string]string{"model-header": "model-value", "signed-header": "signed-value", "authorization": "AWS4-HMAC-SHA256..."} {
		if got := wire.Get(k); got != want {
			t.Errorf("wire %s = %q, want %q", k, got, want)
		}
	}
	if before.Get("model-header") != "model-value" {
		t.Errorf("headers entering the transport = %v", before)
	}
}

var (
	tsCombineCfg    = map[string]string{"model-header": "model-value", "shared-header": "model-shared"}
	tsCombineCall   = map[string]string{"options-header": "options-value", "shared-header": "options-shared"}
	tsCombineInject = map[string]string{"options-header": "options-value", "model-header": "model-value", "shared-header": "options-shared", "signed-header": "signed-value", "authorization": "AWS4-HMAC-SHA256..."}
	tsPartialInject = map[string]string{"model-header": "model-value", "signed-header": "signed-value", "authorization": "AWS4-HMAC-SHA256..."}
	tsPartialCfg    = map[string]string{"model-header": "model-value"}
	tsEmbedInject   = map[string]string{"signed-header": "signed-value", "authorization": "AWS4-HMAC-SHA256..."}
)

func tsChatModel(t *testing.T, p *Provider) *LanguageModel {
	t.Helper()
	m, err := p.LanguageModel(tsClaudeHaiku)
	if err != nil {
		t.Fatal(err)
	}
	return m.(*LanguageModel)
}

func TestTSPortChatHeaders(t *testing.T) {
	// TS: packages/amazon-bedrock/src/amazon-bedrock-chat-language-model.test.ts :: doGenerate > should properly combine headers from all sources
	t.Run("generate combine", func(t *testing.T) {
		wire, before := tsHeaderRun(t, tsCombineCfg, tsCombineInject, func(p *Provider) {
			_, _ = tsChatModel(t, p).DoGenerate(context.Background(), &provider.GenerateOptions{Prompt: types.Prompt{Text: "Hello"}, Headers: tsCombineCall})
		})
		tsAssertCombined(t, wire, before)
	})
	// TS: packages/amazon-bedrock/src/amazon-bedrock-chat-language-model.test.ts :: doGenerate > should work with partial headers
	t.Run("generate partial", func(t *testing.T) {
		wire, before := tsHeaderRun(t, tsPartialCfg, tsPartialInject, func(p *Provider) {
			_, _ = tsChatModel(t, p).DoGenerate(context.Background(), &provider.GenerateOptions{Prompt: types.Prompt{Text: "Hello"}})
		})
		tsAssertPartial(t, wire, before)
	})
	// TS: packages/amazon-bedrock/src/amazon-bedrock-chat-language-model.test.ts :: doStream > should properly combine headers from all sources
	t.Run("stream combine", func(t *testing.T) {
		wire, before := tsHeaderRun(t, tsCombineCfg, tsCombineInject, func(p *Provider) {
			_, _ = tsChatModel(t, p).DoStream(context.Background(), &provider.GenerateOptions{Prompt: types.Prompt{Text: "Hello"}, Headers: tsCombineCall})
		})
		tsAssertCombined(t, wire, before)
	})
	// TS: packages/amazon-bedrock/src/amazon-bedrock-chat-language-model.test.ts :: doStream > should work with partial headers
	t.Run("stream partial", func(t *testing.T) {
		wire, before := tsHeaderRun(t, tsPartialCfg, tsPartialInject, func(p *Provider) {
			_, _ = tsChatModel(t, p).DoStream(context.Background(), &provider.GenerateOptions{Prompt: types.Prompt{Text: "Hello"}})
		})
		tsAssertPartial(t, wire, before)
	})
}

func TestTSPortEmbeddingHeaders(t *testing.T) {
	embed := func(headers map[string]string) func(p *Provider) {
		return func(p *Provider) {
			m, err := p.EmbeddingModel("amazon.titan-embed-text-v2:0")
			if err != nil {
				t.Fatal(err)
			}
			_, _ = m.DoEmbed(context.Background(), "sunny day at the beach", &provider.EmbedModelOptions{Headers: headers})
		}
	}
	// TS: packages/amazon-bedrock/src/amazon-bedrock-embedding-model.test.ts :: doEmbed > should properly combine headers from all sources
	t.Run("combine", func(t *testing.T) {
		wire, before := tsHeaderRun(t, tsCombineCfg, tsEmbedInject, embed(tsCombineCall))
		for k, want := range map[string]string{"options-header": "options-value", "model-header": "model-value", "signed-header": "signed-value", "authorization": "AWS4-HMAC-SHA256...", "shared-header": "options-shared"} {
			if got := wire.Get(k); got != want {
				t.Errorf("wire %s = %q, want %q", k, got, want)
			}
		}
		if before.Get("shared-header") != "options-shared" {
			t.Errorf("headers entering the transport = %v", before)
		}
	})
	// TS: packages/amazon-bedrock/src/amazon-bedrock-embedding-model.test.ts :: doEmbed > should work with partial headers
	t.Run("partial", func(t *testing.T) {
		wire, _ := tsHeaderRun(t, tsPartialCfg, tsEmbedInject, embed(nil))
		for k, want := range map[string]string{"model-header": "model-value", "signed-header": "signed-value", "authorization": "AWS4-HMAC-SHA256..."} {
			if got := wire.Get(k); got != want {
				t.Errorf("wire %s = %q, want %q", k, got, want)
			}
		}
	})
}

// TS: packages/amazon-bedrock/src/amazon-bedrock-image-model.test.ts :: doGenerate > should properly combine headers from all sources
func TestTSPortImageHeadersCombine(t *testing.T) {
	wire, before := tsHeaderRun(t, tsCombineCfg, tsEmbedInject, func(p *Provider) {
		m, err := p.ImageModel("amazon.nova-canvas-v1:0")
		if err != nil {
			t.Fatal(err)
		}
		n := 1
		_, _ = m.DoGenerate(context.Background(), &provider.ImageGenerateOptions{Prompt: "A cute baby sea otter", N: &n, Headers: tsCombineCall})
	})
	for k, want := range map[string]string{"options-header": "options-value", "model-header": "model-value", "signed-header": "signed-value", "authorization": "AWS4-HMAC-SHA256...", "shared-header": "options-shared"} {
		if got := wire.Get(k); got != want {
			t.Errorf("wire %s = %q, want %q", k, got, want)
		}
	}
	if before.Get("shared-header") != "options-shared" {
		t.Errorf("headers entering the transport = %v", before)
	}
}
