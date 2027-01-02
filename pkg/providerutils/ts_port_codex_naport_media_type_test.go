package providerutils_test

import (
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/fileutil"
)

// TS key ca1eac3b1ac7
// TS: packages/provider-utils/src/detect-media-type.test.ts :: detectMediaType > returns undefined for inherited property name %s
func TestTSPortCodexNaportMediaTypeUnknownTopLevel(t *testing.T) {
	for _, name := range []string{"constructor", "__proto__", "toString", "hasOwnProperty"} {
		t.Run(name, func(t *testing.T) {
			got, ok := fileutil.DetectMediaTypeSignature([]byte{0x89, 0x50, 0x4e, 0x47}, name)
			if got != "" || ok {
				t.Fatalf("unexpected media type %q (present %v)", got, ok)
			}
		})
	}
}
