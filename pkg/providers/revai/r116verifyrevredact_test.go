package revai_test

import (
	"context"
	"math"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"

	"github.com/digitallysavvy/go-ai/pkg/providers/revai"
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
	rm, err := revai.New(revai.Config{APIKey: "k", BaseURL: srv.URL}).TranscriptionModel("m")
	if err != nil {
		t.Fatal(err)
	}
	po := map[string]interface{}{"revai": map[string]interface{}{"x": math.NaN(), "language": "fr"}}
	if _, err := rm.DoTranscribe(ctx, &provider.TranscriptionOptions{Audio: []byte("a"), MimeType: "audio/mpeg", ProviderOptions: po}); err == nil {
		t.Error("revai: no error")
	}
	if n := hits.Load(); n != 0 {
		t.Errorf("%d requests sent", n)
	}
}
