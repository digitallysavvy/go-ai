package providerutils_test

import (
	"reflect"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/securejson"
)

// TS: packages/provider-utils/src/parse-json.test.ts :: parseJSON > should parse basic JSON without schema
func TestCodexPutilsParseJSONWithoutSchema(t *testing.T) {
	var got any
	const input = `{"foo": "bar"}`
	if err := securejson.Unmarshal([]byte(input), &got); err != nil {
		t.Fatal(err)
	}
	if want := (map[string]any{"foo": "bar"}); !reflect.DeepEqual(got, want) {
		t.Fatalf("got %#v, want %#v", got, want)
	}
}
