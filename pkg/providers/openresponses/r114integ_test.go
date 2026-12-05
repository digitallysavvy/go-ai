package openresponses

import (
	"reflect"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
)

// Round 114 integrator (revdag CR 5): SerializeStrict reads the config with
// SerializableConfigChecked; the serialized config is the one
// SerializableConfig gives. The Config type holds only strings and string
// maps, so ErrConfigTooShared cannot be reached here (no field can hold a
// shared container ladder): this pins the unchanged success path.
func TestR114integSerializeStrictUsesCheckedConfig(t *testing.T) {
	cfg := Config{BaseURL: "https://example.test/v1", Headers: map[string]string{"X-Test": "1"}}
	m, err := New(cfg).LanguageModel("m")
	if err != nil {
		t.Fatal(err)
	}
	got, err := m.(provider.SerializableModelStrict).SerializeStrict()
	if err != nil {
		t.Fatal(err)
	}
	if want := provider.SerializableConfig(m.(*LanguageModel).provider.config); !reflect.DeepEqual(got.Config, want) || len(want) == 0 {
		t.Fatalf("config = %v, want %v", got.Config, want)
	}
}
