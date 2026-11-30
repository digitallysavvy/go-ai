package deepgram

import (
	"encoding/json"
	"math"
	"testing"
)

// The zod bounds of the Deepgram options added with the streaming port, at the
// boundary and one step outside (z.number().int() accepts 5.0 and safe
// integers only; NaN and Infinity are not numbers; `.optional()` rejects
// null, `.nullish()` accepts it). Where the Go type can carry the value, the
// typed form is decoded from the same JSON and must give the same verdict and
// the same error text as the map form.
func TestR111port2DeepgramOptionBoundsExhaustive(t *testing.T) {
	type c struct {
		v  interface{}
		ok bool
	}
	nan, inf := math.NaN(), math.Inf(1)
	streaming := map[string][]c{
		"interimResults":    {{true, true}, {false, true}, {nil, false}, {"true", false}, {1, false}},
		"endpointing":       {{0, true}, {10, true}, {false, true}, {-1, false}, {0.5, false}, {true, false}, {"10", false}, {nil, false}, {nan, false}, {float64(1<<53 - 1), true}, {float64(1 << 53), false}},
		"channels":          {{1, true}, {2, true}, {0, false}, {-1, false}, {1.5, false}, {2.0, true}, {nil, false}},
		"multichannel":      {{true, true}, {nil, false}, {"x", false}},
		"vadEvents":         {{true, true}, {nil, false}, {0, false}},
		"utteranceEndMs":    {{1000, true}, {5000, true}, {999, false}, {1000.5, false}, {1000.0, true}, {nil, false}, {inf, false}},
		"eotThreshold":      {{0.5, true}, {1, true}, {0.4999999, false}, {1.0000001, false}, {nan, false}, {inf, false}, {nil, false}},
		"eagerEotThreshold": {{0.3, true}, {0.9, true}, {0.2999999, false}, {0.9000001, false}, {nan, false}, {nil, false}},
		"eotTimeoutMs":      {{500, true}, {60000, true}, {499, false}, {60001, false}, {500.5, false}, {500.0, true}, {nil, false}},
		"languageHints":     {{[]interface{}{"en"}, true}, {[]interface{}{}, true}, {[]interface{}{""}, false}, {[]interface{}{"é"}, true}, {[]interface{}{nil}, false}, {"en", false}, {nil, false}},
	}
	speech := map[string][]c{
		"expressivity":   {{-2, true}, {2, true}, {-3, false}, {3, false}, {1.5, false}, {2.0, true}, {nan, false}, {inf, false}, {nil, true}},
		"mipOptOut":      {{true, true}, {false, true}, {nil, true}, {"true", false}},
		"tag":            {{"a", true}, {[]interface{}{"a", "b"}, true}, {[]interface{}{}, true}, {[]interface{}{1}, false}, {1, false}, {"", true}, {nil, true}},
		"callbackMethod": {{"POST", true}, {"PUT", true}, {"GET", false}, {"post", false}, {nil, true}},
		"bitRate":        {{24000, true}, {"24k", true}, {nil, true}, {true, false}, {[]interface{}{}, false}},
		"sampleRate":     {{24000, true}, {24000.5, true}, {nil, true}, {"24000", false}},
		"container":      {{"wav", true}, {"", true}, {nil, true}, {1, false}},
		"encoding":       {{"linear16", true}, {nil, true}, {1, false}},
		"callback":       {{"https://example.com/cb", true}, {"not a url", false}, {nil, true}, {1, false}},
	}
	check := func(name string, wrap func(interface{}) map[string]interface{}, typedOf func([]byte) interface{}, key string, cases []c) {
		for _, tc := range cases {
			opts := wrap(map[string]interface{}{key: tc.v})
			var mapErr error
			if name == "speech" {
				mapErr = validateSpeechOptions(opts)
			} else {
				mapErr = validateTranscriptionOptions(opts)
			}
			if (mapErr == nil) != tc.ok {
				t.Errorf("%s %s=%v: err = %v, want ok=%v", name, key, tc.v, mapErr, tc.ok)
				continue
			}
			raw, err := json.Marshal(map[string]interface{}{key: tc.v})
			if err != nil || tc.v == nil { // NaN / Infinity are not JSON; null has no typed spelling
				continue
			}
			typed := typedOf(raw)
			if typed == nil {
				continue // the Go field type cannot hold the value: the compiler enforces it
			}
			var typedErr error
			if name == "speech" {
				typedErr = validateSpeechOptions(map[string]interface{}{"deepgram": typed})
			} else {
				typedErr = validateTranscriptionOptions(map[string]interface{}{"deepgram": typed})
			}
			if (typedErr == nil) != (mapErr == nil) || (mapErr != nil && typedErr.Error() != mapErr.Error()) {
				t.Errorf("%s %s=%v: typed %v, map %v", name, key, tc.v, typedErr, mapErr)
			}
		}
	}
	for key, cases := range streaming {
		check("streaming", func(v interface{}) map[string]interface{} {
			return map[string]interface{}{"deepgram": map[string]interface{}{"streaming": v}}
		}, func(raw []byte) interface{} {
			var st StreamingOptions
			if json.Unmarshal(raw, &st) != nil {
				return nil
			}
			return &TranscriptionModelOptions{Streaming: &st}
		}, key, cases)
	}
	for key, cases := range speech {
		check("speech", func(v interface{}) map[string]interface{} {
			return map[string]interface{}{"deepgram": v}
		}, func(raw []byte) interface{} {
			var o SpeechModelOptions
			if json.Unmarshal(raw, &o) != nil {
				return nil
			}
			return &o
		}, key, cases)
	}
}
