package fal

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
		_, _ = w.Write([]byte(`{"status":"IN_PROGRESS"}`))
	}))
	prov := New(Config{APIKey: "k", BaseURL: kit.Server.URL, HTTPClient: kit.Client})
	v, err := prov.VideoModel("luma-dream-machine")
	if err != nil {
		t.Fatal(err)
	}
	vm := v.(*VideoModel)
	res, err := vm.DoStatus(context.Background(), &provider.VideoModelV3StatusOptions{Operation: []byte(`{"responseUrl":"` + kit.Server.URL + `/r/1","submitUrl":"` + kit.Server.URL + `/s/1"}`)})
	t.Logf("status result %+v, err %v", res, err)
	kit.Check(1)
}

// The image flow (the model request, then the image download from the same
// host) is carried by the caller's HTTPClient.
func TestCallerClientCarriesTheImageFlow(t *testing.T) {
	var kit *callerclient.Kit
	kit = callerclient.New(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"images":[{"url":"` + kit.Server.URL + `/out.png","content_type":"image/png"}]}`))
			return
		}
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write([]byte{0x89, 'P', 'N', 'G'})
	}))
	prov := New(Config{APIKey: "k", BaseURL: kit.Server.URL, HTTPClient: kit.Client})
	res, err := NewImageModel(prov, "fal-fast").DoGenerate(context.Background(), &provider.ImageGenerateOptions{Prompt: "a cat"})
	if err != nil || len(res.Image) == 0 {
		t.Fatalf("DoGenerate: %v", err)
	}
	kit.Check(2)
}

// hostMap sends the fixed fal hosts (TS hard-codes https://fal.run and
// https://queue.fal.run for speech, transcription and video) to the test server
// and then through the next (counting) transport, so the test never leaves the
// machine.
type hostMap struct {
	to   string
	next http.RoundTripper
}

func (h hostMap) RoundTrip(r *http.Request) (*http.Response, error) {
	r2 := r.Clone(r.Context())
	r2.URL.Scheme, r2.URL.Host = "http", h.to
	return h.next.RoundTrip(r2)
}

// The speech flow reaches the fixed host https://fal.run (as TS does, whatever
// the baseURL): the caller's client carries both the request and the audio
// download from that host.
func TestCallerClientCarriesTheSpeechFlowOnTheFixedHost(t *testing.T) {
	kit := callerclient.New(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"audio":{"url":"https://fal.run/audio.mp3","content_type":"audio/mpeg"}}`))
			return
		}
		w.Header().Set("Content-Type", "audio/mpeg")
		_, _ = w.Write([]byte{1, 2, 3})
	}))
	client := &http.Client{Transport: hostMap{to: kit.Server.Listener.Addr().String(), next: kit.Client.Transport}}
	prov := New(Config{APIKey: "k", HTTPClient: client})
	sm, err := prov.SpeechModel("fal-ai/kokoro")
	if err != nil {
		t.Fatal(err)
	}
	res, err := sm.DoGenerate(context.Background(), &provider.SpeechGenerateOptions{Text: "hello", Voice: "af_heart"})
	if err != nil || len(res.Audio) == 0 {
		t.Fatalf("DoGenerate: %v", err)
	}
	kit.Check(2)
}
