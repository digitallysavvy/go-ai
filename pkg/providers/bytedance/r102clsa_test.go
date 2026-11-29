package bytedance

import (
	"reflect"
	"testing"
)

func r102clsaOpts(v interface{}) map[string]interface{} {
	return map[string]interface{}{"bytedance": v}
}

// Class A: typed nil pointers, nil maps and zero structs are absent.
func TestR102clsaNilOptionsAreAbsent(t *testing.T) {
	for name, v := range map[string]interface{}{
		"typed nil video ptr": (*ProviderOptions)(nil),
		"typed nil image ptr": (*ImageModelOptions)(nil),
		"nil map":             map[string]interface{}(nil),
		"nil str map":         map[string]string(nil),
		"zero video ptr":      &ProviderOptions{},
		"zero image ptr":      &ImageModelOptions{},
	} {
		vo, err := extractProviderOptions(r102clsaOpts(v))
		if err != nil || vo == nil || !reflect.DeepEqual(*vo, ProviderOptions{}) {
			t.Errorf("video %s: %+v, %v", name, vo, err)
		}
		io, err := extractImageProviderOptions(r102clsaOpts(v))
		if err != nil || io == nil || !reflect.DeepEqual(*io, ImageModelOptions{}) {
			t.Errorf("image %s: %+v, %v", name, io, err)
		}
	}
}

// Class C: the typed structs and the equivalent maps read alike, including
// the Additional passthrough members.
func TestR102clsaTypedStructEqualsMap(t *testing.T) {
	yes, tier, poll := true, "flex", 2000
	typed, err := extractProviderOptions(r102clsaOpts(&ProviderOptions{
		Watermark: &yes, ServiceTier: &tier, PollIntervalMs: &poll, ReferenceImages: []string{"https://i"},
		Additional: map[string]interface{}{"customKey": "v", "watermark": false},
	}))
	if err != nil {
		t.Fatal(err)
	}
	mapped, err := extractProviderOptions(r102clsaOpts(map[string]interface{}{
		"watermark": true, "serviceTier": "flex", "pollIntervalMs": 2000, "referenceImages": []string{"https://i"}, "customKey": "v",
	}))
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(typed, mapped) || typed.Additional["customKey"] != "v" {
		t.Fatalf("typed %+v\nmap   %+v", typed, mapped)
	}

	size := "2K"
	ti, err := extractImageProviderOptions(r102clsaOpts(&ImageModelOptions{Size: &size, Additional: map[string]interface{}{"extra": 1.0}}))
	if err != nil {
		t.Fatal(err)
	}
	mi, err := extractImageProviderOptions(r102clsaOpts(map[string]interface{}{"size": "2K", "extra": 1.0}))
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(ti, mi) || ti.Additional["extra"] != 1.0 {
		t.Fatalf("typed %+v\nmap   %+v", ti, mi)
	}

	// The same validation errors.
	bad := "bogus"
	_, typedErr := extractProviderOptions(r102clsaOpts(&ProviderOptions{ServiceTier: &bad}))
	_, mapErr := extractProviderOptions(r102clsaOpts(map[string]interface{}{"serviceTier": "bogus"}))
	if typedErr == nil || mapErr == nil || typedErr.Error() != mapErr.Error() {
		t.Fatalf("typed %v, map %v", typedErr, mapErr)
	}
}

// Class B: only the exact keys fill the handled options; a differently cased
// key is a passthrough member (z.looseObject), as before.
func TestR102clsaKeysAreCaseSensitive(t *testing.T) {
	got, err := extractProviderOptions(r102clsaOpts(map[string]interface{}{"Watermark": true, "GenerateAudio": true, "draft": true}))
	if err != nil {
		t.Fatal(err)
	}
	if got.Watermark != nil || got.GenerateAudio != nil || got.Draft == nil {
		t.Fatalf("opts = %+v", got)
	}
	if got.Additional["Watermark"] != true {
		t.Fatalf("additional = %v", got.Additional)
	}
}
