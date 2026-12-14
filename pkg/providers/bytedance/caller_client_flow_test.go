package bytedance

import (
	"context"
	"net/http"
	"sync/atomic"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/providers/internal/callerclient"
)

// The whole video flow (start, a pending status poll, the completed poll) is
// carried by the caller's HTTPClient: the status polls are same-origin
// downloads of the provider's own host.
func TestCallerClientCarriesTheVideoFlow(t *testing.T) {
	var polls atomic.Int32
	kit := callerclient.New(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.Method == http.MethodPost {
			_, _ = w.Write([]byte(`{"id":"task-1"}`))
			return
		}
		if polls.Add(1) == 1 {
			_, _ = w.Write([]byte(`{"id":"task-1","model":"m","status":"running"}`))
			return
		}
		_, _ = w.Write([]byte(`{"id":"task-1","model":"m","status":"succeeded","content":{"video_url":"https://cdn.example.com/v.mp4"}}`))
	}))
	prov, err := New(Config{APIKey: "k", BaseURL: kit.Server.URL, HTTPClient: kit.Client})
	if err != nil {
		t.Fatal(err)
	}
	v, err := prov.VideoModel("seedance-1-0-pro-250528")
	if err != nil {
		t.Fatal(err)
	}
	vm := v.(*VideoModel)
	start, err := vm.DoStart(context.Background(), &provider.VideoModelV3StartOptions{VideoModelV3CallOptions: provider.VideoModelV3CallOptions{Prompt: "x", PromptSet: true, N: 1}})
	if err != nil {
		t.Fatal(err)
	}
	for i, want := range []string{provider.VideoOperationStatusPending, provider.VideoOperationStatusCompleted} {
		res, err := vm.DoStatus(context.Background(), &provider.VideoModelV3StatusOptions{Operation: start.Operation})
		if err != nil || res.Status != want {
			t.Fatalf("poll %d: %v %+v, want %s", i, err, res, want)
		}
	}
	kit.Check(3)
}
