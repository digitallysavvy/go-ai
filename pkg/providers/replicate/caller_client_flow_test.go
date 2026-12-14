package replicate

import (
	"context"
	"net/http"
	"sync/atomic"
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
		_, _ = w.Write([]byte(`{"id":"p1","status":"processing"}`))
	}))
	prov := New(Config{APIKey: "k", BaseURL: kit.Server.URL, HTTPClient: kit.Client})
	v, err := prov.VideoModel("owner/model")
	if err != nil {
		t.Fatal(err)
	}
	vm := v.(*VideoModel)
	res, err := vm.DoStatus(context.Background(), &provider.VideoModelV3StatusOptions{Operation: []byte(`{"getUrl":"` + kit.Server.URL + `/predictions/p1"}`)})
	t.Logf("status result %+v, err %v", res, err)
	kit.Check(1)
}

// The whole image flow (create, a pending poll, the succeeded poll, the image
// download from the provider's own host) is carried by the caller's HTTPClient.
func TestCallerClientCarriesTheImageFlow(t *testing.T) {
	var polls atomic.Int32
	var kit *callerclient.Kit
	kit = callerclient.New(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		get := kit.Server.URL + "/predictions/p1"
		switch {
		case r.Method == http.MethodPost:
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"id":"p1","status":"starting","urls":{"get":"` + get + `"}}`))
		case r.URL.Path == "/predictions/p1":
			w.Header().Set("Content-Type", "application/json")
			if polls.Add(1) == 1 {
				_, _ = w.Write([]byte(`{"id":"p1","status":"processing","urls":{"get":"` + get + `"}}`))
				return
			}
			_, _ = w.Write([]byte(`{"id":"p1","status":"succeeded","output":["` + kit.Server.URL + `/out.png"],"urls":{"get":"` + get + `"}}`))
		case r.URL.Path == "/out.png":
			w.Header().Set("Content-Type", "image/png")
			_, _ = w.Write([]byte{0x89, 'P', 'N', 'G'})
		default:
			http.NotFound(w, r)
		}
	}))
	prov := New(Config{APIKey: "k", BaseURL: kit.Server.URL, HTTPClient: kit.Client})
	res, err := NewImageModel(prov, "owner/model").DoGenerate(context.Background(), &provider.ImageGenerateOptions{Prompt: "a cat", ProviderOptions: map[string]interface{}{"replicate": map[string]interface{}{"pollIntervalMillis": 1}}})
	if err != nil || len(res.Image) == 0 {
		t.Fatalf("DoGenerate: %v", err)
	}
	kit.Check(4)
}
