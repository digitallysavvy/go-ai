package ai

import (
	"context"
	"reflect"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/schema"
)

// Ports of the two array-output-stream.test.ts cases (ai@7.0.187) that were
// still open, against arrayOutputStreamParser (StreamText's ArrayOutput stage
// of TS createArrayOutputStreamParser with skipInvalidElements true).
func tsPC15ArrayParser(t *testing.T) *arrayOutputStreamParser {
	t.Helper()
	number := schema.NewSimpleJSONSchema(map[string]interface{}{"type": "number"})
	out := ArrayOutput[float64](ArrayOutputOptions[float64]{ElementSchema: number})
	p := newArrayOutputStreamParser(context.Background(), out.(outputProcessor))
	if p == nil {
		t.Fatal("no array stream parser for ArrayOutput")
	}
	return p
}

func TestTSPortCore15_ArrayOutputStreamParser(t *testing.T) {
	for _, text := range []string{
		`{"other":[],"elements":[1]}`,
		`{"elem\` + `u0065nts":[1]}`,
		`{"elements":[1,]}`,
		`{"elements":[1e,2]}`,
		`{"elements":[1],"elements":[2]}`,
		`{"elements":[1]} trailing`,
	} {
		// TS: packages/ai/src/util/array-output-stream.test.ts :: createArrayOutputStreamParser > falls back for unsupported or malformed JSON: %s
		t.Run("falls back for unsupported or malformed JSON: "+text, func(t *testing.T) {
			if _, _, fallback := tsPC15ArrayParser(t).feed(context.Background(), text); !fallback {
				t.Errorf("feed(%q) did not fall back", text)
			}
		})
	}

	// TS: packages/ai/src/util/array-output-stream.test.ts :: createArrayOutputStreamParser > preserves transformed elements and skips invalid elements when requested
	t.Run("preserves transformed elements and skips invalid elements when requested", func(t *testing.T) {
		// TS elements are z.number().transform(String), so the TS partial is
		// ['1','2'] and textDelta '["1","2"]'. Go element schemas have no
		// transform and the parser has no textDelta: the skip of the invalid
		// element is asserted, with the untransformed numbers 1 and 2.
		partial, publish, fallback := tsPC15ArrayParser(t).feed(context.Background(), `{"elements":[1,"invalid",2]}`)
		if fallback || !publish {
			t.Fatalf("publish=%v fallback=%v", publish, fallback)
		}
		if want := []float64{1, 2}; !reflect.DeepEqual(partial, want) {
			t.Errorf("partial = %#v, want %#v", partial, want)
		}
	})
}
