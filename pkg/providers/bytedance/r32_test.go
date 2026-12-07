package bytedance

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/provider"
)

// stampServer answers body and records the instant the request reached it.
func stampServer(t *testing.T, body string) (*httptest.Server, *atomic.Pointer[time.Time]) {
	t.Helper()
	var received atomic.Pointer[time.Time]
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		now := time.Now()
		received.Store(&now)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(server.Close)
	return server, &received
}

// TS takes currentDate before the request is sent, not after the response.
func TestResponseTimestampIsTakenBeforeTheRequest(t *testing.T) {
	// The response timestamp is taken before the request leaves, so it is not
	// after the instant the server received it (a timestamp taken after the
	// response would be later).
	early := func(ts time.Time, received *atomic.Pointer[time.Time]) bool {
		r := received.Load()
		return r != nil && !ts.After(*r)
	}

	server, rcv := stampServer(t, `{"id":"t1"}`)
	video := newVideoModel(providerForServer(t, server.URL), "seedance-1-0-pro-250528")
	start, err := video.DoStart(context.Background(), &provider.VideoModelV3StartOptions{VideoModelV3CallOptions: provider.VideoModelV3CallOptions{Prompt: "x"}})
	if err != nil || !early(start.Response.Timestamp, rcv) {
		t.Fatalf("DoStart timestamp %v, err %v", start.Response.Timestamp, err)
	}

	server, rcv = stampServer(t, `{"id":"t1","status":"running"}`)
	video = newVideoModel(providerForServer(t, server.URL), "seedance-1-0-pro-250528")
	op, _ := json.Marshal(bytedanceOperation{TaskID: "t1"})
	status, err := video.DoStatus(context.Background(), &provider.VideoModelV3StatusOptions{Operation: op})
	if err != nil || !early(status.Response.Timestamp, rcv) {
		t.Fatalf("DoStatus timestamp %v, err %v", status.Response.Timestamp, err)
	}

	server, rcv = stampServer(t, `{"data":[{"b64_json":"AA=="}]}`)
	image := newImageModel(providerForServer(t, server.URL), "seedream-4-0-250828")
	res, err := image.DoGenerate(context.Background(), &provider.ImageGenerateOptions{Prompt: "x"})
	if err != nil || !early(res.Response.Timestamp, rcv) {
		t.Fatalf("image timestamp %v, err %v", res.Response.Timestamp, err)
	}
}

// TS getFromApi lets a transport failure propagate unchanged.
func TestDoStatusTransportFailureIsNotWrapped(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	video := newVideoModel(providerForServer(t, server.URL), "seedance-1-0-pro-250528")
	server.Close()
	op, _ := json.Marshal(bytedanceOperation{TaskID: "t1"})
	_, err := video.DoStatus(context.Background(), &provider.VideoModelV3StatusOptions{Operation: op})
	if err == nil || strings.Contains(err.Error(), "failed to check status") {
		t.Fatalf("err = %v", err)
	}
}
