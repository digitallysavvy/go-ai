package openai

import (
	"math"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
)

// A provider option JSON cannot hold must fail the call before any request:
// the multipart field is never written half-encoded (`{"type":}`).
func TestR116revredactTranscriptionUnencodableOptionsFail(t *testing.T) {
	cyc := map[string]interface{}{}
	cyc["self"] = cyc
	for name, openai := range map[string]map[string]interface{}{
		"threshold cycle": {"chunkingStrategy": map[string]interface{}{"type": "server_vad", "threshold": cyc}},
		"type cycle":      {"chunkingStrategy": map[string]interface{}{"type": cyc}},
		"threshold NaN":   {"chunkingStrategy": map[string]interface{}{"type": "server_vad", "threshold": math.NaN()}},
		"temperature NaN": {"temperature": math.NaN()},
	} {
		m := NewTranscriptionModel(New(Config{APIKey: "k"}), "whisper-1")
		body, _, err := m.buildMultipartBody(&provider.TranscriptionOptions{Audio: []byte("a"), MimeType: "audio/mpeg",
			ProviderOptions: map[string]interface{}{"openai": openai}})
		if err == nil {
			t.Errorf("%s: no error, body built (%d bytes)", name, bodyLen(body))
		}
	}
}

func bodyLen(r interface{ Read([]byte) (int, error) }) int {
	if r == nil {
		return 0
	}
	n, buf := 0, make([]byte, 4096)
	for {
		k, err := r.Read(buf)
		n += k
		if err != nil {
			return n
		}
	}
}
