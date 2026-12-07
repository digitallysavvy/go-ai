package gladia

import "testing"

// Round 102 integrator (zoda CR): a typed nil option pointer is absent (TS
// undefined), not "expected object, received *T".
func TestR102integTypedNilOptionsAreAbsent(t *testing.T) {
	po := map[string]interface{}{"gladia": (*TranscriptionModelOptions)(nil)}
	if err := validateOptions(normalizeGladiaOptions(po)); err != nil {
		t.Fatalf("typed nil options: %v, want absent", err)
	}
	if m, ok := gladiaOptionsObject(po); ok || m != nil {
		t.Fatalf("gladiaOptionsObject = %v, %v; want no options", m, ok)
	}
	// Negative case: a non-object value still fails.
	if err := validateOptions(map[string]interface{}{"gladia": "x"}); err == nil {
		t.Fatal("string options accepted")
	}
}
