package topaz

import (
	"reflect"
	"testing"
)

func r102clsdPO(v interface{}) map[string]interface{} { return map[string]interface{}{"topaz": v} }

func r102clsdNilForms() map[string]interface{} {
	return map[string]interface{}{
		"typed nil image": (*ImageModelOptions)(nil),
		"typed nil video": (*VideoModelOptions)(nil),
		"nil map":         map[string]interface{}(nil),
		"nil string map":  map[string]string(nil),
		"nil slice":       []string(nil),
	}
}

// Class A.
func TestR102clsdTopazNilOptionsAreAbsent(t *testing.T) {
	for name, v := range r102clsdNilForms() {
		if err := validateImageOptions(r102clsdPO(v)); err != nil {
			t.Errorf("image %s: %v", name, err)
		}
		if err := validateVideoOptions(r102clsdPO(v)); err != nil {
			t.Errorf("video %s: %v", name, err)
		}
		if got := parseImageModelOptions(r102clsdPO(v)); got != nil {
			t.Errorf("image parse %s: %#v", name, got)
		}
		if got := parseVideoModelOptions(r102clsdPO(v)); got != nil {
			t.Errorf("video parse %s: %#v", name, got)
		}
	}
	if err := validateImageOptions(r102clsdPO(&ImageModelOptions{})); err != nil {
		t.Errorf("zero image struct: %v", err)
	}
	if err := validateVideoOptions(r102clsdPO(&VideoModelOptions{})); err != nil {
		t.Errorf("zero video struct: %v", err)
	}
}

// Class B: zod strips a key spelled differently.
func TestR102clsdTopazOptionKeysAreCaseSensitive(t *testing.T) {
	img := parseImageModelOptions(r102clsdPO(map[string]interface{}{"OutputWidth": 5, "GRAIN": true, "outputFormat": "png"}))
	if img == nil || img.OutputWidth != nil || img.Grain != nil || img.OutputFormat == nil {
		t.Errorf("image: %#v", img)
	}
	vid := parseVideoModelOptions(r102clsdPO(map[string]interface{}{
		"Noise": 0.5, "WATERMARK": true, "blur": 0.1,
		"source": map[string]interface{}{"Width": 1, "height": 2},
		"output": map[string]interface{}{"VIDEOENCODER": "H264", "width": 3},
	}))
	if vid == nil || vid.Noise != nil || vid.Watermark != nil || vid.Blur == nil {
		t.Fatalf("video: %#v", vid)
	}
	if vid.Source == nil || vid.Source.Width != nil || vid.Source.Height == nil || vid.Output == nil || vid.Output.VideoEncoder != nil || vid.Output.Width == nil {
		t.Errorf("video nested: %#v %#v", vid.Source, vid.Output)
	}
	filter, err := buildFilter("m", vid)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := filter["noise"]; ok {
		t.Errorf("filter: %v", filter)
	}
}

// Class C: the typed struct is validated like the equivalent map.
func TestR102clsdTopazTypedStructValidatedLikeMap(t *testing.T) {
	bad := 2.0
	if a, b := validateImageOptions(r102clsdPO(&ImageModelOptions{GrainDensity: &bad})), validateImageOptions(r102clsdPO(map[string]interface{}{"grainDensity": 2.0})); a == nil || b == nil || a.Error() != b.Error() {
		t.Errorf("image: typed %v, map %v", a, b)
	}
	strength := "bogus"
	if a, b := validateImageOptions(r102clsdPO(&ImageModelOptions{EnhancementStrength: &strength})), validateImageOptions(r102clsdPO(map[string]interface{}{"enhancementStrength": "bogus"})); a == nil || b == nil || a.Error() != b.Error() {
		t.Errorf("image enum: typed %v, map %v", a, b)
	}
	if a, b := validateVideoOptions(r102clsdPO(&VideoModelOptions{Noise: &bad})), validateVideoOptions(r102clsdPO(map[string]interface{}{"noise": 2.0})); a == nil || b == nil || a.Error() != b.Error() {
		t.Errorf("video: typed %v, map %v", a, b)
	}
	w := -1
	if a, b := validateVideoOptions(r102clsdPO(&VideoModelOptions{Source: &VideoSource{Width: &w}})), validateVideoOptions(r102clsdPO(map[string]interface{}{"source": map[string]interface{}{"width": -1}})); a == nil || b == nil || a.Error() != b.Error() {
		t.Errorf("video nested: typed %v, map %v", a, b)
	}
	// Equivalent valid forms parse to the same options.
	n, g := 0.25, true
	typed := parseVideoModelOptions(r102clsdPO(&VideoModelOptions{Noise: &n, Watermark: &g}))
	asMap := parseVideoModelOptions(r102clsdPO(map[string]interface{}{"noise": 0.25, "watermark": true}))
	if !reflect.DeepEqual(typed, asMap) || typed == nil || typed.Noise == nil {
		t.Errorf("typed %#v vs map %#v", typed, asMap)
	}
}
