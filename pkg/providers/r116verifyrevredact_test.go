package providers_test

import (
	"context"
	"math"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/providers/openai"
	"github.com/digitallysavvy/go-ai/pkg/providers/revai"
	"github.com/digitallysavvy/go-ai/pkg/providers/xai"
)

// Provider options JSON cannot hold (NaN) next to valid options are an error
// with zero requests in every reader that used to drop the whole options value.
func TestR116verifyrevredactUnencodableOptionsFailWithoutRequest(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.WriteHeader(500)
	}))
	defer srv.Close()
	ctx := context.Background()
	bad := func(key string, extra map[string]interface{}) map[string]interface{} {
		m := map[string]interface{}{"x": math.NaN()}
		for k, v := range extra {
			m[k] = v
		}
		return map[string]interface{}{key: m}
	}
	rm, err := revai.New(revai.Config{APIKey: "k", BaseURL: srv.URL}).TranscriptionModel("m")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := rm.DoTranscribe(ctx, &provider.TranscriptionOptions{Audio: []byte("a"), MimeType: "audio/mpeg", ProviderOptions: bad("revai", map[string]interface{}{"language": "fr"})}); err == nil {
		t.Error("revai: no error")
	}
	xm, err := xai.New(xai.Config{APIKey: "k", BaseURL: srv.URL}).LanguageModel("grok-4")
	if err != nil {
		t.Fatal(err)
	}
	prompt := types.Prompt{Messages: []types.Message{{Role: types.RoleUser, Content: []types.ContentPart{types.TextContent{Text: "hi"}}}}}
	if _, err := xm.DoGenerate(ctx, &provider.GenerateOptions{Prompt: prompt, ProviderOptions: bad("xai", map[string]interface{}{"user": "bob"})}); err == nil {
		t.Error("xai: no error")
	}
	im, err := openai.New(openai.Config{APIKey: "k", BaseURL: srv.URL}).ImageModel("gpt-image-1")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := im.DoGenerate(ctx, &provider.ImageGenerateOptions{Prompt: "p", ProviderOptions: bad("openai", map[string]interface{}{"quality": "low"})}); err == nil {
		t.Error("openai image: no error")
	}
	if n := hits.Load(); n != 0 {
		t.Errorf("%d requests sent", n)
	}
}
