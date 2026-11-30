package openai

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

type zzPanic struct{ A string }

func (zzPanic) MarshalJSON() ([]byte, error) { panic("boom") }

type zzErr struct{ A string }

func (zzErr) MarshalJSON() ([]byte, error) { return nil, errors.New("nope") }

func TestZZProbe(t *testing.T) {
	var reqs int32
	var last []byte
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&reqs, 1)
		b := make([]byte, 100000)
		n, _ := r.Body.Read(b)
		last = b[:n]
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"x","choices":[{"message":{"role":"assistant","content":"hi"},"finish_reason":"stop"}],"usage":{}}`))
	}))
	defer srv.Close()
	p := New(Config{APIKey: "k" + "ey", BaseURL: srv.URL})
	m := NewLanguageModel(p, "gpt-4o")
	for name, po := range map[string]map[string]interface{}{
		"panic-other":   {"zzz": zzPanic{}},
		"panic-unread":  {"openai": map[string]interface{}{"zzz": zzPanic{}}},
		"panic-read":    {"openai": map[string]interface{}{"user": zzPanic{}}},
		"panic-meta":    {"openai": map[string]interface{}{"metadata": map[string]interface{}{"a": zzPanic{}}}},
		"err-other":     {"zzz": zzErr{}},
		"err-unread":    {"openai": map[string]interface{}{"zzz": zzErr{}}},
		"err-read":      {"openai": map[string]interface{}{"user": zzErr{}}},
	} {
		atomic.StoreInt32(&reqs, 0)
		last = nil
		func() {
			defer func() {
				if e := recover(); e != nil {
					fmt.Printf("PROBE %s: PANIC %v\n", name, e)
				}
			}()
			_, err := m.DoGenerate(context.Background(), &provider.GenerateOptions{
				Prompt:          types.Prompt{Messages: []types.Message{{Role: types.RoleUser, Content: []types.ContentPart{types.TextContent{Text: "hi"}}}}},
				ProviderOptions: po,
			})
			es := fmt.Sprint(err)
			for u := errors.Unwrap(err); u != nil; u = errors.Unwrap(u) {
				es += " <- " + u.Error()
			}
			if len(es) > 400 {
				es = es[:400]
			}
			fmt.Printf("PROBE %s: err=%s reqs=%d body=%.110s\n", name, es, reqs, last)
		}()
	}
}
