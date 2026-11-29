package googlevertex

import "testing"

// TS google-vertex-model-matrix.ts lists these IDs; each has a constant.
func TestR100provg3CatalogIDConstants(t *testing.T) {
	for got, want := range map[string]string{
		EmbeddingModelTextEmbedding004: "text-embedding-004",
		EmbeddingModelTextEmbedding005: "text-embedding-005",
		TranscriptionModelChirp2:       "chirp_2",
	} {
		if got != want {
			t.Errorf("constant %q, want %q", got, want)
		}
	}
}

func TestR100provg3TranscriptionNilOptionValuesRejected(t *testing.T) {
	for _, key := range []string{"languageCodes", "customVocabulary", "wordTimestamp", "diarization", "mode"} {
		_, err := parseVertexGeminiTranscriptionOptionsChecked(map[string]interface{}{"vertex": map[string]interface{}{key: nil}})
		if err == nil {
			t.Errorf("%s: nil accepted", key)
		}
	}
	if _, err := parseVertexGeminiTranscriptionOptionsChecked(map[string]interface{}{"vertex": map[string]interface{}{}}); err != nil {
		t.Error(err)
	}
}
