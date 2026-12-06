package topaz

import (
	"context"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/providers/internal/callerclient"
)

// The video flow (express request, the input upload to the presigned URL on the
// provider's host, the status poll) is carried by the caller's HTTPClient.
func TestCallerClientCarriesTheVideoStatusPoll(t *testing.T) {
	ts := newVideoTestServer(t)
	defer ts.server.Close()
	kit := callerclient.Wrap(t, ts.server)
	prov := New(Config{APIKey: "test-key", BaseURL: ts.server.URL, HTTPClient: kit.Client})
	v, err := prov.VideoModel("topaz-video-enhance")
	if err != nil {
		t.Fatal(err)
	}
	vm := v.(*VideoModel)
	start, err := vm.DoStart(context.Background(), defaultStartOptions())
	if err != nil {
		t.Fatalf("DoStart: %v", err)
	}
	res, err := vm.DoStatus(context.Background(), &provider.VideoModelV3StatusOptions{Operation: start.Operation})
	t.Logf("status %+v err %v", res, err)
	kit.Check(3)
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
