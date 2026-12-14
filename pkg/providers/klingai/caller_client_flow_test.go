package klingai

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
		_, _ = w.Write([]byte(`{"code":0,"message":"ok","data":{"task_id":"t1","task_status":"processing"}}`))
	}))
	prov, err := New(Config{AccessKey: "k", SecretKey: "s", BaseURL: kit.Server.URL, HTTPClient: kit.Client})
	if err != nil {
		t.Fatal(err)
	}
	v, err := prov.VideoModel("kling-v2.6-t2v")
	if err != nil {
		t.Fatal(err)
	}
	vm := v.(*VideoModel)
	res, err := vm.DoStatus(context.Background(), &provider.VideoModelV3StatusOptions{Operation: []byte(`{"taskId":"t1","endpointPath":"/v1/videos/text2video"}`)})
	t.Logf("status result %+v, err %v", res, err)
	kit.Check(1)
}
