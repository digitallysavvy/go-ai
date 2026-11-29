package klingai

import (
	"testing"
)

// Class B: nested z.object members match keys exactly too ("HORIZONTAL" is an
// unknown key of cameraControl.config and is stripped).
func TestR102clscNestedOptionKeysAreCaseExact(t *testing.T) {
	po := map[string]interface{}{"klingai": map[string]interface{}{
		"cameraControl": map[string]interface{}{
			"type":   "simple",
			"config": map[string]interface{}{"HORIZONTAL": 5.0, "Zoom": 2.0, "pan": 1.0},
		},
	}}
	if err := validateProviderOptions(po); err != nil {
		t.Fatal(err)
	}
	opts, err := extractProviderOptions(po)
	if err != nil {
		t.Fatal(err)
	}
	cfg := opts.CameraControl.Config
	if cfg.Horizontal != nil || cfg.Zoom != nil || cfg.Pan == nil || *cfg.Pan != 1 {
		t.Errorf("config = %+v", cfg)
	}
}

// Class A: nil values of typed fields in the map form and nil containers in a
// typed struct are absent (the schema is nullish).
func TestR102clscNilFieldValuesAreAbsent(t *testing.T) {
	var nilCam *CameraControl
	var nilPrompts []MultiShotPrompt
	var nilMap map[string]interface{}
	for name, v := range map[string]interface{}{
		"map nil ptr":   map[string]interface{}{"cameraControl": nilCam},
		"map nil slice": map[string]interface{}{"multiPrompt": nilPrompts, "voiceList": []VoiceRef(nil)},
		"typed":         &ProviderOptions{CameraControl: nilCam, MultiPrompt: nilPrompts},
		"nil map":       nilMap,
	} {
		po := map[string]interface{}{"klingai": v}
		if err := validateProviderOptions(po); err != nil {
			t.Errorf("%s: validate %v", name, err)
			continue
		}
		opts, err := extractProviderOptions(po)
		if err != nil || opts == nil || opts.CameraControl != nil || opts.MultiPrompt != nil {
			t.Errorf("%s: %+v %v", name, opts, err)
		}
	}
}
