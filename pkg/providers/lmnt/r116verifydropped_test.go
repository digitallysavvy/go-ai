package lmnt

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
)

// Round 116 verify (sweep-dropped), class "a check reads another form of the
// option than the reader": the option reader takes the JSON form of
// providerOptions.lmnt (a pointer, a json.Number or a named number is a
// number), and the new type check read the raw Go value, so `Seed: &n` or a
// json.Number from a decoded config was an error where v0.5.3 ignored it and
// the reader would have honoured it.
func TestR116verifydroppedLmntOptionSpellingsTheReaderHonoursAreNotRejected(t *testing.T) {
	i5, f5, bt := 5, 0.5, true
	type namedInt int
	for name, c := range map[string]struct {
		opts interface{}
		want string
	}{
		"ptr seed":           {map[string]interface{}{"seed": &i5}, `"seed":5`},
		"ptr speed":          {map[string]interface{}{"speed": &f5}, `"speed":0.5`},
		"json.Number seed":   {map[string]interface{}{"seed": json.Number("5")}, `"seed":5`},
		"json.Number topP":   {map[string]interface{}{"topP": json.Number("0.5")}, `"top_p":0.5`},
		"ptr conversational": {map[string]interface{}{"conversational": &bt}, `"conversational":true`},
		"named int length":   {map[string]interface{}{"length": namedInt(5)}, `"length":5`},
		"uint8 sampleRate":   {map[string]interface{}{"sampleRate": uint8(8)}, `"sample_rate":8`},
	} {
		var body []byte
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			body, _ = io.ReadAll(r.Body)
			_, _ = w.Write([]byte("RIFF"))
		}))
		m, _ := New(Config{APIKey: "k", BaseURL: srv.URL}).SpeechModel("aurora")
		_, err := m.DoGenerate(context.Background(), &provider.SpeechGenerateOptions{Text: "hi", Voice: "v", ProviderOptions: map[string]interface{}{"lmnt": c.opts}})
		srv.Close()
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		if !containsStr(string(body), c.want) {
			t.Errorf("%s: body %s lacks %s", name, body, c.want)
		}
	}
}

func TestR116verifydroppedLmntWrongTypeStillFailsWithZeroRequests(t *testing.T) {
	s := "x"
	var reqs int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&reqs, 1)
		_, _ = w.Write([]byte("RIFF"))
	}))
	defer srv.Close()
	m, _ := New(Config{APIKey: "k", BaseURL: srv.URL}).SpeechModel("aurora")
	for name, v := range map[string]interface{}{"ptr string": &s, "json.Number string-ish": json.Number("x"), "string": "5"} {
		_, err := m.DoGenerate(context.Background(), &provider.SpeechGenerateOptions{Text: "hi", Voice: "v", ProviderOptions: map[string]interface{}{"lmnt": map[string]interface{}{"seed": v}}})
		if err == nil || atomic.LoadInt32(&reqs) != 0 {
			t.Errorf("%s: err=%v requests=%d", name, err, reqs)
		}
	}
}

func containsStr(s, sub string) bool {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return true
		}
	}
	return false
}
