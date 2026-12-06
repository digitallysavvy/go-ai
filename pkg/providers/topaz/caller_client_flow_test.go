package topaz

import (
	"context"
	"net/http"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/providers/callerclient"
)

// The status poll of the video flow is a same-origin request to the provider's
// own host: the caller's HTTPClient carries it (and the process defaults refuse
// any request that bypasses it). The canned body is minimal; what is asserted is
// the transport the poll went through.
func TestCallerClientCarriesTheVideoStatusPoll(t *testing.T) {
	kit := callerclient.New(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"status":"processing"}`))
	}))
	prov := New(Config{APIKey: "k", BaseURL: kit.Server.URL, HTTPClient: kit.Client})
	v, err := prov.VideoModel("topaz-video-enhance")
	if err != nil {
		t.Fatal(err)
	}
	vm := v.(*VideoModel)
	res, err := vm.DoStatus(context.Background(), &provider.VideoModelV3StatusOptions{Operation: []byte(`{"requestId":"r1","outputContainer":"mp4"}`)})
	t.Logf("status result %+v, err %v", res, err)
	kit.Check(1)
}

// The whole image flow (upload submit, status poll, download-URL request, the
// image download from the provider's own host) is carried by the caller's
// HTTPClient.
func TestCallerClientCarriesTheImageFlow(t *testing.T) {
	ts := newImageTestServer(t)
	defer ts.server.Close()
	kit := callerclient.Wrap(t, ts.server)
	prov := New(Config{APIKey: "test-key", BaseURL: ts.server.URL, HTTPClient: kit.Client})
	result, err := NewImageModel(prov, ImageModelWonder35).DoGenerate(context.Background(), defaultImageOptions(ts))
	if err != nil || len(result.Images) != 1 {
		t.Fatalf("DoGenerate: %v", err)
	}
	kit.Check(4)
}
