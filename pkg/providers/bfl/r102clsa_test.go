package bfl

import (
	"reflect"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
)

func r102clsaVideoArgs(t *testing.T, value interface{}) map[string]interface{} {
	t.Helper()
	m := NewVideoModel(New(Config{APIKey: "k"}), "flux-3-video")
	opts := &provider.VideoModelV3CallOptions{Prompt: "p"}
	if value != nil {
		opts.ProviderOptions = map[string]interface{}{"blackForestLabs": value}
	}
	body, _, err := m.buildVideoArgs(opts)
	if err != nil {
		t.Fatalf("buildVideoArgs(%#v): %v", value, err)
	}
	return body
}

func r102clsaImageArgs(t *testing.T, model string, value interface{}) map[string]interface{} {
	t.Helper()
	m := NewImageModel(New(Config{APIKey: "k"}), model)
	opts := &provider.ImageGenerateOptions{Prompt: "p"}
	if value != nil {
		opts.ProviderOptions = map[string]interface{}{"blackForestLabs": value}
	}
	body, _, err := m.buildFlux3Request(opts, bflAPILatest)
	if err != nil {
		t.Fatalf("buildFlux3Request(%#v): %v", value, err)
	}
	return body
}

// Class A.
func TestR102clsaNilOptionsAreAbsent(t *testing.T) {
	wantV := r102clsaVideoArgs(t, nil)
	wantI := r102clsaImageArgs(t, "flux-3-image", nil)
	for name, v := range map[string]interface{}{
		"typed nil ptr": (*VideoModelOptions)(nil),
		"nil map":       map[string]interface{}(nil),
		"nil str map":   map[string]string(nil),
		"zero ptr":      &VideoModelOptions{},
		"zero struct":   VideoModelOptions{},
	} {
		if got := r102clsaVideoArgs(t, v); !reflect.DeepEqual(got, wantV) {
			t.Errorf("video %s: %v, want %v", name, got, wantV)
		}
	}
	for name, v := range map[string]interface{}{
		"typed nil ptr": (*VideoModelOptions)(nil),
		"nil map":       map[string]interface{}(nil),
		"nil str map":   map[string]string(nil),
	} {
		if got := r102clsaImageArgs(t, "flux-3-image", v); !reflect.DeepEqual(got, wantI) {
			t.Errorf("image %s: %v, want %v", name, got, wantI)
		}
	}
}

// Class B: zod strips a key that is not exactly a schema key.
func TestR102clsaKeysAreCaseSensitive(t *testing.T) {
	want := r102clsaVideoArgs(t, nil)
	got := r102clsaVideoArgs(t, map[string]interface{}{"Draft": true, "SafetyTolerance": 0, "RESOLUTION": "fhd"})
	if !reflect.DeepEqual(got, want) {
		t.Errorf("video body = %v, want %v", got, want)
	}
	wantI := r102clsaImageArgs(t, "flux-3-image", nil)
	gotI := r102clsaImageArgs(t, "flux-3-image", map[string]interface{}{"SafetyTolerance": 1, "Seed": 7})
	if !reflect.DeepEqual(gotI, wantI) {
		t.Errorf("image body = %v, want %v", gotI, wantI)
	}
}

// Class C: the typed struct and the map give the same request.
func TestR102clsaTypedStructEqualsMap(t *testing.T) {
	res, ar, draft, tol := "hd", "16:9", true, 1
	typed := r102clsaVideoArgs(t, &VideoModelOptions{Resolution: &res, AspectRatio: &ar, Draft: &draft, SafetyTolerance: &tol, Keyframes: []interface{}{"https://a"}})
	mapped := r102clsaVideoArgs(t, map[string]interface{}{"resolution": "hd", "aspectRatio": "16:9", "draft": true, "safetyTolerance": 1, "keyframes": []string{"https://a"}})
	if !reflect.DeepEqual(typed, mapped) {
		t.Fatalf("typed %v\nmap   %v", typed, mapped)
	}
	if len(typed) <= len(r102clsaVideoArgs(t, nil)) {
		t.Fatalf("typed struct ignored: %v", typed)
	}
	// Same validation errors.
	bad := "bogus"
	typedErr := validateBFLVideoOptions(map[string]interface{}{"blackForestLabs": &VideoModelOptions{Resolution: &bad}})
	mapErr := validateBFLVideoOptions(map[string]interface{}{"blackForestLabs": map[string]interface{}{"resolution": "bogus"}})
	if typedErr == nil || mapErr == nil || typedErr.Error() != mapErr.Error() {
		t.Fatalf("typed %v, map %v", typedErr, mapErr)
	}
}
