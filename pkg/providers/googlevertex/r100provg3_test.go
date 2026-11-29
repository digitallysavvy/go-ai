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
