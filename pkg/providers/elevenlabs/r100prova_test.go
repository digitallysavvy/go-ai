package elevenlabs

import (
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
)

// TS getElevenLabsSpeechModelEntry (04b91cce5d), ruling 13: defaultDialogue is
// a listed policy, so only eleven_v4 itself sends plain text through Text to
// Dialogue; a neighbouring or unknown ID goes to text-to-speech.
func TestR100provaDefaultDialoguePolicyForUnknownIDs(t *testing.T) {
	p := New(Config{APIKey: "k"})
	for _, c := range []struct{ id, wantPath string }{
		{"eleven_v4", "/v1/text-to-dialogue"},
		{"eleven_v4_turbo", "/v1/text-to-speech/"}, // listed, no default policy
		{"eleven_v4_future", "/v1/text-to-speech/"},
		{"eleven_v3", "/v1/text-to-speech/"},
		{"eleven_v3_conversational", "/v1/text-to-speech/"},
		{"my.eleven_v4", "/v1/text-to-speech/"},
		{"unknown", "/v1/text-to-speech/"},
	} {
		model := NewSpeechModel(p, c.id)
		req, err := model.buildRequest(&provider.SpeechGenerateOptions{Text: "hi"})
		if err != nil {
			t.Errorf("%s: %v", c.id, err)
			continue
		}
		if !strings.HasPrefix(req.path, c.wantPath) {
			t.Errorf("%s: path = %s, want prefix %s", c.id, req.path, c.wantPath)
		}
	}
}
