package googlevertex

import "testing"

func TestR103pbVideoReferenceImagesNullElementIsInvalid(t *testing.T) {
	for _, key := range []string{"googleVertex", "vertex"} {
		_, _, err := extractVideoProviderOptions(map[string]interface{}{key: map[string]interface{}{"referenceImages": []interface{}{nil}}})
		if err == nil {
			t.Fatalf("%s: null referenceImages element accepted", key)
		}
	}
}

// The start/status poll defaults read a Go-typed options value in its JSON
// form, as google's twin does.
func TestR103pbVideoPollDefaultsReadTypedOptions(t *testing.T) {
	m := &VideoModel{}
	interval, timeout := m.VideoStartStatusPollDefaults(map[string]interface{}{"googleVertex": map[string]int{"pollIntervalMs": 1500, "pollTimeoutMs": 90000}})
	if interval != 1500 || timeout != 90000 {
		t.Fatalf("got %d, %d", interval, timeout)
	}
	interval, timeout = m.VideoStartStatusPollDefaults(map[string]interface{}{"googleVertex": map[string]int(nil), "vertex": map[string]interface{}{"pollIntervalMs": 7}})
	if interval != 7 || timeout != 0 {
		t.Fatalf("nil googleVertex must fall through to vertex: got %d, %d", interval, timeout)
	}
}
