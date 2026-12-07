package googlevertex

import "testing"

// Round 116, sweep-dropped2: the members of providerOptions for a Vertex (Chirp)
// transcription model are z.<type>().optional(): absent is fine, null is not.
func TestR116sweepdropped2TranscriptionNullMembersAreRejected(t *testing.T) {
	for _, name := range []string{"region", "languageCodes", "enableWordTimeOffsets", "enableAutomaticPunctuation"} {
		_, err := vertexTranscriptionOptionsChecked(map[string]interface{}{"vertex": map[string]interface{}{name: nil}})
		if err == nil {
			t.Errorf("%s: null accepted", name)
		}
	}
	if _, err := vertexTranscriptionOptionsChecked(map[string]interface{}{"vertex": map[string]interface{}{"region": "us"}}); err != nil {
		t.Errorf("a valid region failed: %v", err)
	}
}
