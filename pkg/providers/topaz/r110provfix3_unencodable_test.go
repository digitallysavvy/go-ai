package topaz_test

import (
	"context"
	"math"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/providers/topaz"
)

// r110provfix3: an option value JSON cannot hold (a channel, a function, NaN)
// next to valid options used to make the whole topaz options object read as
// absent; the call now fails with an error and sends no request.
func TestR110provfix3UnencodableOption(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer srv.Close()
	p := topaz.New(topaz.Config{APIKey: "k", BaseURL: srv.URL})
	img, err := p.ImageModel("m")
	if err != nil {
		t.Fatal(err)
	}
	vp, ok := interface{}(p).(interface {
		VideoModel(string) (provider.VideoModelV3, error)
	})
	if !ok {
		t.Fatal("no VideoModel")
	}
	vid, err := vp.VideoModel("m")
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	for name, v := range map[string]interface{}{"nan": math.NaN(), "inf": math.Inf(1)} {
		po := map[string]interface{}{"topaz": map[string]interface{}{"enhancementStrength": "low", "extra": v}}
		calls := map[string]func() error{
			"image": func() error {
				_, err := img.DoGenerate(ctx, &provider.ImageGenerateOptions{Prompt: "a cat", ProviderOptions: po})
				return err
			},
			"video": func() error {
				_, err := vid.DoGenerate(ctx, &provider.VideoModelV3CallOptions{Prompt: "a cat", PromptSet: true, N: 1, ProviderOptions: po})
				return err
			},
		}
		for kind, call := range calls {
			err := call()
			if err == nil || !strings.Contains(err.Error(), "invalid topaz provider options") {
				t.Fatalf("%s/%s: want the invalid options error, got %v", kind, name, err)
			}
		}
	}
	if n := hits.Load(); n != 0 {
		t.Fatalf("%d request(s) sent", n)
	}
	// R112: a func or chan member is omitted (as JSON.stringify omits it), so
	// the options are valid; whatever the call fails on next is not them.
	for name, v := range map[string]interface{}{"chan": make(chan int), "func": func() {}} {
		po := map[string]interface{}{"topaz": map[string]interface{}{"enhancementStrength": "low", "extra": v}}
		if _, err := img.DoGenerate(ctx, &provider.ImageGenerateOptions{Prompt: "a cat", ProviderOptions: po}); err != nil && strings.Contains(err.Error(), "invalid topaz provider options") {
			t.Fatalf("image/%s: %v", name, err)
		}
		if _, err := vid.DoGenerate(ctx, &provider.VideoModelV3CallOptions{Prompt: "a cat", PromptSet: true, N: 1, ProviderOptions: po}); err != nil && strings.Contains(err.Error(), "invalid topaz provider options") {
			t.Fatalf("video/%s: %v", name, err)
		}
	}
}
