package google

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/cbcell"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

func r116gcbCatch(fn func() string) (out string) {
	defer func() {
		if r := recover(); r != nil {
			out = fmt.Sprint("recovered in the caller: ", r)
		}
	}()
	return fn()
}

func r116gcbServer() *httptest.Server {
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"candidates":[{"content":{"parts":[{"text":"x"}]},"finishReason":"STOP"}]}`))
	}))
}

var r116gcbTable = cbcell.Table{
	"Config": {Zero: Config{}, Run: func(_ *testing.T, plug func(interface{})) string {
		return r116gcbCatch(func() string {
			srv := r116gcbServer()
			defer srv.Close()
			cfg := Config{APIKey: "k", BaseURL: srv.URL}
			plug(&cfg)
			if cfg.APIKeyFunc != nil {
				cfg.APIKey = "" // the function is consulted only without a fixed key
			}
			p := New(cfg)
			_, err := p.ExperimentalBatch().DoStartBatch(context.Background(), provider.BatchV4StartOptions{
				Requests: []provider.BatchV4Request{googleTextBatchRequest("a", "gemini-2.5-flash", "hi")},
			})
			return fmt.Sprint("returned, err=", err)
		})
	}},
	"InteractionsConfig": {Zero: InteractionsConfig{}, Run: func(_ *testing.T, plug func(interface{})) string {
		return r116gcbCatch(func() string {
			srv := r116gcbServer()
			defer srv.Close()
			base := New(Config{APIKey: "k", BaseURL: srv.URL})
			cfg := interactionsConfigFromProvider(base)
			plug(&cfg)
			m := NewInteractionsLanguageModelWithConfig(cfg, ModelGemini25Flash)
			_ = m.Serialize()
			_, err := m.DoGenerate(context.Background(), &provider.GenerateOptions{Prompt: types.Prompt{Text: "x"}})
			return fmt.Sprint("returned, err=", err)
		})
	}},
	"SpeechModelConfig": {Zero: SpeechModelConfig{}, Run: func(_ *testing.T, plug func(interface{})) string {
		return r116gcbCatch(func() string {
			srv := r116gcbServer()
			defer srv.Close()
			base := New(Config{APIKey: "k", BaseURL: srv.URL})
			cfg := SpeechModelConfig{ProviderName: "google.speech", MetadataKey: "google", ProviderOptionsKeys: []string{"google"}, Client: base.client,
				GeneratePath:       func(id string) string { return "/models/" + id + ":generateContent" },
				SerializableConfig: func() map[string]interface{} { return map[string]interface{}{} }}
			plug(&cfg)
			m := NewSpeechModelWithConfig("gemini-2.5-flash-preview-tts", cfg)
			_ = m.Serialize()
			_, err := m.DoGenerate(context.Background(), &provider.SpeechGenerateOptions{Text: "hi"})
			return fmt.Sprint("returned, err=", err)
		})
	}},
}

func TestR116Sweep2bGoogleCallbackCellChild(t *testing.T) { cbcell.Child(t, r116gcbTable) }
func TestR116Sweep2bGoogleCallbackCells(t *testing.T) {
	cbcell.Parent(t, r116gcbTable, "TestR116Sweep2bGoogleCallbackCellChild")
}
func TestR116Sweep2bGoogleCallbackLint(t *testing.T) {
	cbcell.Lint(t, ".", r116gcbTable, map[string]string{})
}
