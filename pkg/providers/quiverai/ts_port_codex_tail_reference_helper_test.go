//go:build tsportred && quiver_image_reference_helper

package quiverai

import (
	"encoding/base64"
	"testing"
)

// TS: packages/quiverai/src/prepare-quiverai-image-reference.test.ts :: prepareQuiverAIImageReference > prepares base64 and data URL references
func TestTSPortCodexTailQuiverAIReferenceStrings(t *testing.T) {
	b64 := base64.StdEncoding.EncodeToString([]byte(tsprSVG))
	for _, tc := range []struct{ name, input string }{{"base64", b64}, {"data_url", "data:image/svg+xml;base64," + b64}} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := PrepareImageReference(tc.input)
			if err != nil || got != (QuiverAIReferenceImageOption{Base64: b64}) {
				t.Fatalf("reference=%+v error=%v, want exactly the base64 member", got, err)
			}
		})
	}
}
