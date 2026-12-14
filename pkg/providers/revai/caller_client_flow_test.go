package revai

import (
	"context"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/providers/internal/callerclient"
)

// The whole job flow (submit, a pending status poll, the transcribed poll, the
// transcript fetch) is carried by the caller's HTTPClient.
func TestCallerClientCarriesTheJobFlow(t *testing.T) {
	oldInterval := pollInterval
	pollInterval = time.Millisecond
	defer func() { pollInterval = oldInterval }()
	var polls atomic.Int32
	kit := callerclient.New(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodPost:
			_, _ = w.Write([]byte(`{"id":"j1","status":"in_progress","language":"en"}`))
		case strings.HasSuffix(r.URL.Path, "/transcript"):
			_, _ = w.Write([]byte(`{"monologues":[{"elements":[{"type":"text","value":"hi","ts":0,"end_ts":1}]}]}`))
		default:
			if polls.Add(1) == 1 {
				_, _ = w.Write([]byte(`{"id":"j1","status":"in_progress"}`))
				return
			}
			_, _ = w.Write([]byte(`{"id":"j1","status":"transcribed","language":"en"}`))
		}
	}))
	m, _ := New(Config{APIKey: "k", BaseURL: kit.Server.URL, HTTPClient: kit.Client}).TranscriptionModel("machine")
	if _, err := m.DoTranscribe(context.Background(), &provider.TranscriptionOptions{Audio: []byte("a"), MimeType: "audio/mpeg"}); err != nil {
		t.Fatal(err)
	}
	kit.Check(4)
}
