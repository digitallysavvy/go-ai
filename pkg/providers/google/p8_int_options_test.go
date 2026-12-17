package google

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// p8FakeKey builds a mock API key.
// Generated test fixture, not a credential. Built from parts so that no source literal matches a token pattern.
func p8FakeKey(prefix, body string) string { return prefix + body }

func p8NumberKinds(n int) map[string]interface{} {
	return map[string]interface{}{
		"int":         n,
		"int64":       int64(n),
		"float64":     float64(n),
		"json.Number": json.Number(strconv.Itoa(n)),
	}
}

// p8FilesServer answers the Files upload; the status poll reports ACTIVE
// from poll number activeAt on (0: never).
func p8FilesServer(polls *atomic.Int32, activeAt int32) *httptest.Server {
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/upload/v1beta/files":
			w.Header().Set("x-goog-upload-url", srv.URL+"/upload-session")
		case "/upload-session":
			_ = json.NewEncoder(w).Encode(map[string]interface{}{"file": map[string]interface{}{"name": "files/abc", "state": "PROCESSING"}})
		case "/v1beta/files/abc", "/files/abc":
			state := "PROCESSING"
			if n := polls.Add(1); activeAt > 0 && n >= activeAt {
				state = "ACTIVE"
			}
			_ = json.NewEncoder(w).Encode(map[string]interface{}{"name": "files/abc", "state": state, "uri": "https://example.invalid/files/abc", "mimeType": "application/pdf"})
		}
	}))
	return srv
}

// Go integer literals are numeric provider options: files pollIntervalMs and
// pollTimeoutMs are honoured for int, int64, float64 and json.Number.
func TestP8IntegerProviderOptionsAreHonoured(t *testing.T) {
	for kind, v := range p8NumberKinds(40) {
		t.Run("pollTimeoutMs/"+kind, func(t *testing.T) {
			var polls atomic.Int32
			srv := p8FilesServer(&polls, 0)
			defer srv.Close()
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second) // watchdog
			defer cancel()
			p := New(Config{APIKey: p8FakeKey("test-", "FAKEkey"), BaseURL: srv.URL})
			_, err := p.Files().UploadFile(ctx, types.UploadFileOptions{
				Data: types.FileData{Type: types.FileDataTypeData, Data: []byte{1}}, MediaType: "application/pdf",
				ProviderOptions: map[string]interface{}{"google": map[string]interface{}{"pollIntervalMs": float64(1), "pollTimeoutMs": v}},
			})
			if err == nil || !strings.Contains(err.Error(), "File processing timed out after 40ms") {
				t.Fatalf("err = %v, want the 40ms timeout", err)
			}
		})
	}
	for kind, v := range p8NumberKinds(1) {
		t.Run("pollIntervalMs/"+kind, func(t *testing.T) {
			var polls atomic.Int32
			srv := p8FilesServer(&polls, 3)
			defer srv.Close()
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second) // watchdog
			defer cancel()
			p := New(Config{APIKey: p8FakeKey("test-", "FAKEkey"), BaseURL: srv.URL})
			start := time.Now()
			_, err := p.Files().UploadFile(ctx, types.UploadFileOptions{
				Data: types.FileData{Type: types.FileDataTypeData, Data: []byte{1}}, MediaType: "application/pdf",
				ProviderOptions: map[string]interface{}{"google": map[string]interface{}{"pollIntervalMs": v, "pollTimeoutMs": float64(60000)}},
			})
			if err != nil {
				t.Fatalf("UploadFile: %v", err)
			}
			// the 2000 ms default interval would take at least 6 s for three polls
			if polls.Load() != 3 || time.Since(start) > 3*time.Second {
				t.Fatalf("polls = %d after %v; pollIntervalMs %v ignored", polls.Load(), time.Since(start), v)
			}
		})
	}
}
