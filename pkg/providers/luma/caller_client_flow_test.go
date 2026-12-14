package luma

import (
	"context"
	"net/http"
	"sync/atomic"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/providers/internal/callerclient"
)

// The whole image flow (submit, a pending poll, the completed poll, the image
// download from the provider's own host) is carried by the caller's HTTPClient.
func TestCallerClientCarriesTheImageFlow(t *testing.T) {
	var polls atomic.Int32
	var kit *callerclient.Kit
	kit = callerclient.New(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost:
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"id":"g1","state":"queued"}`))
		case r.URL.Path == "/dream-machine/v1/generations/g1":
			w.Header().Set("Content-Type", "application/json")
			if polls.Add(1) == 1 {
				_, _ = w.Write([]byte(`{"id":"g1","state":"dreaming"}`))
				return
			}
			_, _ = w.Write([]byte(`{"id":"g1","state":"completed","assets":{"image":"` + kit.Server.URL + `/out.png"}}`))
		case r.URL.Path == "/out.png":
			w.Header().Set("Content-Type", "image/png")
			_, _ = w.Write([]byte{0x89, 'P', 'N', 'G'})
		default:
			http.NotFound(w, r)
		}
	}))
	prov := New(Config{APIKey: "k", BaseURL: kit.Server.URL, HTTPClient: kit.Client})
	im, err := prov.ImageModel("photon-1")
	if err != nil {
		t.Fatal(err)
	}
	res, err := im.DoGenerate(context.Background(), &provider.ImageGenerateOptions{
		Prompt:          "a cat",
		ProviderOptions: map[string]interface{}{"luma": map[string]interface{}{"pollIntervalMillis": 1}},
	})
	if err != nil || len(res.Image) == 0 {
		t.Fatalf("DoGenerate: %v %+v", err, res)
	}
	kit.Check(4)
}
