package deepgram

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
)

// TS createTranscriptionModel has no default model: an empty ID is sent as
// given (`model=`), not replaced by nova-2.
func TestR102integEmptyTranscriptionModelIDHasNoDefault(t *testing.T) {
	var seen []string
	var present bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen, present = r.URL.Query()["model"]
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"metadata":{"duration":1},"results":{"channels":[{"alternatives":[{"transcript":"x","words":[]}]}]}}`))
	}))
	defer srv.Close()

	mAny, err := New(Config{APIKey: "k", BaseURL: srv.URL}).TranscriptionModel("")
	if err != nil {
		t.Fatal(err)
	}
	if id := mAny.ModelID(); id != "" {
		t.Fatalf("ModelID = %q, want empty (no default)", id)
	}
	if _, err := mAny.DoTranscribe(context.Background(), &provider.TranscriptionOptions{Audio: []byte("a"), MimeType: "audio/wav"}); err != nil {
		t.Fatal(err)
	}
	if !present || len(seen) != 1 || seen[0] != "" {
		t.Fatalf("model query = %v (present %v), want one empty value", seen, present)
	}
}
