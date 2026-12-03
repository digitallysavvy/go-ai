package lmnt

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/cycleguard"
)

// The check reads the JSON form the reader reads: a pointer or a json.Number
// is a number (v0.5.3 honoured both); a wrong type is still an error.
func TestR116crprovLmntOptionSpellings(t *testing.T) {
	n, f, b := 7, 1.5, true
	for name, v := range map[string]interface{}{
		"seed ptr":          map[string]interface{}{"seed": &n},
		"seed Number":       map[string]interface{}{"seed": json.Number("7")},
		"speed ptr":         map[string]interface{}{"speed": &f},
		"conversational":    map[string]interface{}{"conversational": &b},
		"topP Number float": map[string]interface{}{"topP": json.Number("0.5")},
	} {
		if err := validateSpeechOptions(map[string]interface{}{"lmnt": v}); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
	if err := validateSpeechOptions(map[string]interface{}{"lmnt": map[string]interface{}{"seed": "7"}}); err == nil {
		t.Error("a string seed must be rejected")
	}
}

// Over the work budget the options are an error, not a call without them.
func TestR116crprovLmntOptionsTooLarge(t *testing.T) {
	t.Cleanup(cycleguard.SetWorkLimitForTest(4096))
	below := map[string]interface{}{"leaf": "x"}
	for i := 0; i < 14; i++ {
		below = map[string]interface{}{"a": below, "b": below}
	}
	err := validateSpeechOptions(map[string]interface{}{"lmnt": map[string]interface{}{"x": below}})
	if err == nil || !strings.Contains(err.Error(), "too large") {
		t.Fatalf("err = %v, want too large", err)
	}
}
