package openresponses

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// Round 118: the Open Responses API key is optional (local servers need none):
// an APIKeyFunc that returns "" or blanks sends the request with no
// Authorization header, as an empty APIKey does (field doc, TS
// `apiKey && {Authorization}`), and a non-empty result is sent as a bearer
// token. Round 117 turned every empty function result into a LoadAPIKeyError,
// which broke the optional key of this provider.
func TestR118providersOpenResponsesOptionalKeyFunc(t *testing.T) {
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
		name, key, want string
	}{{"empty", "", ""}, {"blank", " \t", ""}, {"key", "r118-" + "key", "Bearer r118-key"}} {
		reqs.Store(0)
		auth.Store("")
		p := New(Config{BaseURL: srv.URL, Name: "openresponses", APIKeyFunc: func(context.Context) (string, error) { return c.key, nil }})
		lm, err := p.LanguageModel("m")
		if err != nil {
			t.Fatal(err)
		}
		_, err = lm.DoGenerate(context.Background(), &provider.GenerateOptions{Prompt: types.Prompt{Text: "hi"}})
		if reqs.Load() != 1 {
			t.Errorf("%s: requests=%d err=%v, want exactly one request", c.name, reqs.Load(), err)
			continue
		}
		if got, _ := auth.Load().(string); got != c.want {
			t.Errorf("%s: Authorization %q, want %q", c.name, got, c.want)
		}
	}
}
