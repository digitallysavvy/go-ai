package quiverai

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// Round 118: the QuiverAI key is required even though the Open Responses client
// underneath treats its key as optional: an empty or blank result of the
// caller's APIKeyFunc is a LoadAPIKeyError with zero requests, never an
// unauthenticated request; a good key goes out as a bearer token.
func TestR118providersQuiverAIKeyFuncEmptyIsAnError(t *testing.T) {
	var reqs atomic.Int32
	var auth atomic.Value
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		reqs.Add(1)
		auth.Store(r.Header.Get("Authorization"))
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"r","status":"completed","output":[]}`))
	}))
	defer srv.Close()
	for _, c := range []struct {
		name, key string
		wantErr   bool
	}{{"empty", "", true}, {"blank", " \t", true}, {"key", "r118-" + "key", false}} {
		reqs.Store(0)
		auth.Store("")
		p := New(Config{BaseURL: srv.URL, APIKeyFunc: func(context.Context) (string, error) { return c.key, nil }})
		lm, err := p.LanguageModel(ModelArrow2)
		if err != nil {
			t.Fatal(err)
		}
		_, err = lm.DoGenerate(context.Background(), &provider.GenerateOptions{Prompt: types.Prompt{Text: "hi"}})
		var lerr *providererrors.LoadAPIKeyError
		if c.wantErr {
			if !errors.As(err, &lerr) || reqs.Load() != 0 {
				t.Errorf("%s: err=%v requests=%d, want a LoadAPIKeyError and zero requests", c.name, err, reqs.Load())
			}
			continue
		}
		if reqs.Load() != 1 || auth.Load().(string) != "Bearer "+c.key {
			t.Errorf("%s: requests=%d Authorization=%q (err=%v)", c.name, reqs.Load(), auth.Load(), err)
		}
	}
}
