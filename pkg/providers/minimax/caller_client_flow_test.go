package minimax

import (
	"context"
	"net/http"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/providers/internal/callerclient"
)

// The status poll of the video flow is a same-origin request to the provider's
// own host: the caller's HTTPClient carries it (and the process defaults refuse
// any request that bypasses it). The canned body is minimal; what is asserted is
// the transport the poll went through.
func TestCallerClientCarriesTheVideoStatusPoll(t *testing.T) {
	kit := callerclient.New(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"task":{"id":"t1","status":"processing"}}`))
	}))
	prov := New(Config{APIKey: "k", VideoBaseURL: kit.Server.URL, HTTPClient: kit.Client})
	v, err := prov.VideoModel("MiniMax-Hailuo-2.3")
	if err != nil {
		t.Fatal(err)
	}
	vm := v.(*VideoModel)
	res, err := vm.DoStatus(context.Background(), &provider.VideoModelV3StatusOptions{Operation: []byte(`{"taskId":"t1","resolvedInputs":{}}`)})
	t.Logf("status result %+v, err %v", res, err)
	kit.Check(1)
}

// The image flow (generation request, then the image download from the image
// host) is carried by the caller's HTTPClient.
func TestCallerClientCarriesTheImageFlow(t *testing.T) {
	var kit *callerclient.Kit
	kit = callerclient.New(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"data":[{"url":"` + kit.Server.URL + `/out.png"}]}`))
			return
		}
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write([]byte{0x89, 'P', 'N', 'G'})
	}))
	prov := New(Config{APIKey: "k", ImageBaseURL: kit.Server.URL, HTTPClient: kit.Client})
	im, err := prov.ImageModel("image-01")
	if err != nil {
		t.Fatal(err)
	}
	res, err := im.DoGenerate(context.Background(), &provider.ImageGenerateOptions{Prompt: "a cat"})
	if err != nil || len(res.Image) == 0 {
		t.Fatalf("DoGenerate: %v", err)
	}
	kit.Check(2)
}
