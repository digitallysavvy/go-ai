package google

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
)

type r116sweepdropped2Rec struct {
	srv    *httptest.Server
	mu     sync.Mutex
	bodies []string
}

func r116sweepdropped2Server() *r116sweepdropped2Rec {
	r := &r116sweepdropped2Rec{}
	r.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		b, _ := io.ReadAll(req.Body)
		r.mu.Lock()
		r.bodies = append(r.bodies, string(b))
		r.mu.Unlock()
		w.WriteHeader(500)
	}))
	return r
}

func (r *r116sweepdropped2Rec) n() int { r.mu.Lock(); defer r.mu.Unlock(); return len(r.bodies) }

// Round 116, sweep-dropped2: providerOptions.google.googleSearch of an image
// model is the args object of the google_search tool (TS
// googleSearchToolArgsBaseSchema: an object, searchTypes / timeRangeFilter
// optional objects, both times required strings). A value of any other type used
// to be turned into a search tool with default args.
func TestR116sweepdropped2ImageGoogleSearchOfAnotherTypeFailsWithZeroRequests(t *testing.T) {
	bad := map[string]interface{}{
		"string": "x", "number": 7.0, "bool": true, "array": []interface{}{"a"}, "null": nil,
		"searchTypes string":     map[string]interface{}{"searchTypes": "x"},
		"webSearch array":        map[string]interface{}{"searchTypes": map[string]interface{}{"webSearch": []interface{}{}}},
		"timeRange no endTime":   map[string]interface{}{"timeRangeFilter": map[string]interface{}{"startTime": "a"}},
		"timeRange number time":  map[string]interface{}{"timeRangeFilter": map[string]interface{}{"startTime": 1.0, "endTime": "b"}},
		"timeRangeFilter string": map[string]interface{}{"timeRangeFilter": "x"},
	}
	for name, v := range bad {
		srv := r116sweepdropped2Server()
		im, err := New(Config{APIKey: "test-key", BaseURL: srv.srv.URL}).ImageModel("gemini-2.5-flash-image")
		if err != nil {
			t.Fatal(err)
		}
		_, err = im.DoGenerate(context.Background(), &provider.ImageGenerateOptions{Prompt: "a cat", ProviderOptions: map[string]interface{}{"google": map[string]interface{}{"googleSearch": v}}})
		n := srv.n()
		srv.srv.Close()
		if err == nil || n != 0 {
			t.Errorf("googleSearch %s: err=%v requests=%d, want an error and zero requests", name, err, n)
		}
	}
	// the valid forms still send the tool
	for name, v := range map[string]interface{}{
		"empty":     map[string]interface{}{},
		"web":       map[string]interface{}{"searchTypes": map[string]interface{}{"webSearch": map[string]interface{}{}}},
		"unknown":   map[string]interface{}{"zzz": 1.0},
		"timeRange": map[string]interface{}{"timeRangeFilter": map[string]interface{}{"startTime": "a", "endTime": "b"}},
	} {
		srv := r116sweepdropped2Server()
		im, _ := New(Config{APIKey: "test-key", BaseURL: srv.srv.URL}).ImageModel("gemini-2.5-flash-image")
		_, _ = im.DoGenerate(context.Background(), &provider.ImageGenerateOptions{Prompt: "a cat", ProviderOptions: map[string]interface{}{"google": map[string]interface{}{"googleSearch": v}}})
		srv.srv.Close()
		if srv.n() != 1 || !strings.Contains(srv.bodies[0], "googleSearch") {
			t.Errorf("googleSearch %s: want one request with the tool, got %d: %v", name, srv.n(), srv.bodies)
		}
	}
}

// A null member of providerOptions.google for the speech model is not "absent"
// (zod .optional() rejects null): speechMetadata, turns and the members of a
// speechMetadata.
func TestR116sweepdropped2SpeechNullMembersFailWithZeroRequests(t *testing.T) {
	for name, opts := range map[string]interface{}{
		"speechMetadata null": map[string]interface{}{"speechMetadata": nil},
		"turns null":          map[string]interface{}{"turns": nil},
		"speaker null":        map[string]interface{}{"speechMetadata": map[string]interface{}{"speaker": nil}},
		"style null":          map[string]interface{}{"speechMetadata": map[string]interface{}{"style": nil}},
		"turn speechMetadata": map[string]interface{}{"turns": []interface{}{map[string]interface{}{"text": "a", "speechMetadata": nil}}},
	} {
		srv := r116sweepdropped2Server()
		sm, err := New(Config{APIKey: "test-key", BaseURL: srv.srv.URL}).SpeechModel("gemini-2.5-flash-preview-tts")
		if err != nil {
			t.Fatal(err)
		}
		_, err = sm.DoGenerate(context.Background(), &provider.SpeechGenerateOptions{Text: "hi", Voice: "v", ProviderOptions: map[string]interface{}{"google": opts}})
		n := srv.n()
		srv.srv.Close()
		if err == nil || n != 0 {
			t.Errorf("%s: err=%v requests=%d, want an error and zero requests", name, err, n)
		}
	}
}
