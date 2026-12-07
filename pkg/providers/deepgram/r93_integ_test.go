package deepgram

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
)

// TestR93integEmptyChannelsGiveAnEmptyResult: round 93 mirrored the TypeError
// TS threw for `results.channels: []` (a failed call). TS 29dc37561d removed
// it: audio without samples gives text "", segments [], no language, the
// reported duration and usage {seconds: 0}. Round 110 reversed the Go ruling
// (migration #deepgram-empty-channels-error is removed: the net behavior
// against v0.5.2 is unchanged).
func TestR93integEmptyChannelsGiveAnEmptyResult(t *testing.T) {
	for _, tc := range []struct {
		name, body string
		wantSecs   *float64
	}{
		{"empty channels", `{"results":{"channels":[]}}`, nil},
		{"empty alternatives", `{"results":{"channels":[{"alternatives":[]}]}}`, nil},
		{"bom empty channels", "\xEF\xBB\xBF" + `{"results":{"channels":[]}}`, nil},
		{"null results", `{"results":null}`, nil},
		{"no results", `{}`, nil},
		{"no words", `{"results":{"channels":[{"alternatives":[{"transcript":"","words":[]}]}]}}`, nil},
		// deepgram-transcription-empty-audio.json (TS 29dc37561d).
		{"empty audio fixture", `{"metadata":{"transaction_key":"deprecated","request_id":"0","sha256":"0","created":"2026-11-29T00:00:00.000Z","duration":0,"channels":0},"results":{"channels":[]}}`, f64(0)},
	} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(tc.body))
		}))
		m, _ := New(Config{APIKey: "k", BaseURL: srv.URL}).TranscriptionModel("nova-2")
		res, err := m.DoTranscribe(context.Background(), &provider.TranscriptionOptions{Audio: []byte("a"), MimeType: "audio/wav"})
		srv.Close()
		if err != nil || res == nil {
			t.Errorf("%s: err = %v", tc.name, err)
			continue
		}
		if res.Text != "" || res.Segments == nil || len(res.Segments) != 0 || res.Language != "" {
			t.Errorf("%s: result = %+v", tc.name, res)
		}
		if tc.wantSecs != nil {
			if res.DurationInSeconds == nil || *res.DurationInSeconds != *tc.wantSecs || res.ProviderUsage["seconds"] != *tc.wantSecs || res.Usage.DurationSeconds != *tc.wantSecs {
				t.Errorf("%s: duration %v usage %v / %v", tc.name, res.DurationInSeconds, res.ProviderUsage, res.Usage)
			}
		} else if res.ProviderUsage != nil {
			t.Errorf("%s: usage = %v, want none without a duration", tc.name, res.ProviderUsage)
		}
	}
}

func f64(v float64) *float64 { return &v }
