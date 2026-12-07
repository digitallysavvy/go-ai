package xai_test

import (
	"context"
	"math"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/providers/xai"
)

// A provider option JSON cannot hold (NaN) next to valid options is an error
// with zero requests, never a request that lost the valid options.
func TestR116verifyrevredactUnencodableOptionsFailWithoutRequest(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.WriteHeader(500)
	}))
	defer srv.Close()
	ctx := context.Background()
	xm, err := xai.New(xai.Config{APIKey: "k", BaseURL: srv.URL}).LanguageModel("grok-4")
	if err != nil {
		t.Fatal(err)
	}
	prompt := types.Prompt{Messages: []types.Message{{Role: types.RoleUser, Content: []types.ContentPart{types.TextContent{Text: "hi"}}}}}
	po := map[string]interface{}{"xai": map[string]interface{}{"x": math.NaN(), "user": "bob"}}
	if _, err := xm.DoGenerate(ctx, &provider.GenerateOptions{Prompt: prompt, ProviderOptions: po}); err == nil {
		t.Error("xai: no error")
	}
	if n := hits.Load(); n != 0 {
		t.Errorf("%d requests sent", n)
	}
}
