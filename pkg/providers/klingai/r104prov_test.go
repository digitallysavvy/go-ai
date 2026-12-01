package klingai

import (
	"encoding/json"
	"math"
	"reflect"
	"strings"
	"testing"
)

func r104provFullOptions() ProviderOptions {
	s, i, f, b := "x", 7, 0.25, true
	return ProviderOptions{
		Mode: &s, PollIntervalMs: &i, PollTimeoutMs: &i, NegativePrompt: &s, Sound: &s, CfgScale: &f,
		CameraControl: &CameraControl{Type: "simple", Config: &CameraConfig{Zoom: &f}},
		MultiShot:     &b, ShotType: &s, MultiPrompt: []MultiShotPrompt{{Index: 1, Prompt: "p", Duration: "5"}},
		VoiceList: []VoiceRef{{VoiceID: "v"}}, ImageTail: &s, StaticMask: &s,
		DynamicMasks: []DynamicMask{{Mask: "m", Trajectories: []Trajectory{{X: 1, Y: 2}}}},
		ElementList:  []ElementRef{{ElementID: 3}}, VideoUrl: &s, CharacterOrientation: &s, KeepOriginalSound: &s, WatermarkEnabled: &b,
	}
}

// Without Additional the typed struct encodes exactly as the plain struct did
// before MarshalJSON existed (same keys, same omitempty), for value and
// pointer receivers, a zero struct and a fully set one.
func TestR104provMarshalWithoutAdditionalIsTheFieldEncoding(t *testing.T) {
	type plain ProviderOptions
	full := r104provFullOptions()
	for name, o := range map[string]ProviderOptions{"zero": {}, "full": full, "empty additional": {Additional: map[string]interface{}{}}} {
		want, _ := json.Marshal(plain(o))
		for label, v := range map[string]interface{}{"value": o, "pointer": &o} {
			got, err := json.Marshal(v)
			if err != nil || string(got) != string(want) {
				t.Errorf("%s/%s: %s (%v), want %s", name, label, got, err, want)
			}
		}
	}
	var members map[string]interface{}
	b, _ := json.Marshal(full)
	if err := json.Unmarshal(b, &members); err != nil {
		t.Fatal(err)
	}
	for k := range handledProviderOptionKeys {
		if _, ok := members[k]; !ok {
			t.Errorf("typed field for %q is not encoded", k)
		}
	}
	if len(members) != len(handledProviderOptionKeys) {
		t.Errorf("members = %v", members)
	}
}

// Additional is spread beside the typed keys, the typed field wins on a
// clash, and ParseProviderOptions-style extraction reads the same struct back.
func TestR104provMarshalSpreadsAdditionalAndRoundTrips(t *testing.T) {
	o := r104provFullOptions()
	o.Additional = map[string]interface{}{"custom": map[string]interface{}{"a": []interface{}{1.0, "<b>"}}, "mode": "std", "Mode": "kept", "flag": nil}
	b, err := json.Marshal(&o)
	if err != nil {
		t.Fatal(err)
	}
	var members map[string]interface{}
	if err := json.Unmarshal(b, &members); err != nil {
		t.Fatal(err)
	}
	if members["mode"] != "x" || members["Mode"] != "kept" || members["flag"] != nil {
		t.Fatalf("members = %v", members)
	}
	if _, ok := members["flag"]; !ok {
		t.Fatal("explicit nil Additional member dropped")
	}
	back, err := extractProviderOptions(map[string]interface{}{"klingai": &o})
	if err != nil {
		t.Fatal(err)
	}
	wantAdditional := map[string]interface{}{"custom": map[string]interface{}{"a": []interface{}{1.0, "<b>"}}, "Mode": "kept", "flag": nil}
	if !reflect.DeepEqual(back.Additional, wantAdditional) {
		t.Fatalf("Additional = %#v", back.Additional)
	}
	if back.Mode == nil || *back.Mode != "x" || back.CameraControl == nil || back.CameraControl.Config == nil || len(back.MultiPrompt) != 1 {
		t.Fatalf("typed fields lost: %+v", back)
	}
	// A value that cannot be encoded is an error, not a dropped member; a
	// func or chan member is omitted (R112, as JSON.stringify omits it).
	bad := ProviderOptions{Additional: map[string]interface{}{"c": math.NaN()}}
	if _, err := json.Marshal(bad); err == nil {
		t.Fatal("unencodable Additional member accepted")
	}
	omitted := ProviderOptions{Additional: map[string]interface{}{"c": make(chan int), "f": func() {}, "keep": 1}}
	if b, err := json.Marshal(omitted); err != nil || strings.Contains(string(b), `"c"`) || strings.Contains(string(b), `"f"`) || !strings.Contains(string(b), `"keep":1`) {
		t.Fatalf("func / chan Additional member: %s, %v", b, err)
	}
}
