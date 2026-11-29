package heygen

import (
	"reflect"
	"testing"
)

func TestR102clsbHeyGenTypedNilOptions(t *testing.T) {
	for i, v := range []interface{}{nil, (*VideoModelOptions)(nil), map[string]interface{}(nil), []VideoAsset(nil), (*VideoAsset)(nil)} {
		var got *VideoModelOptions
		var err error
		func() {
			defer func() {
				if r := recover(); r != nil {
					t.Errorf("case %d panicked: %v", i, r)
				}
			}()
			got, err = parseVideoModelOptions(map[string]interface{}{"heygen": v})
		}()
		if (err != nil || got != nil) {
			t.Errorf("case %d: got %+v, %v; want absent", i, got, err)
		}
	}
	zero, err := parseVideoModelOptions(map[string]interface{}{"heygen": &VideoModelOptions{}})
	if err != nil || zero == nil {
		t.Errorf("pointer to zero struct: %+v, %v", zero, err)
	}
}

func TestR102clsbHeyGenKeysAreExactAndTypedMatchesMap(t *testing.T) {
	got, err := parseVideoModelOptions(map[string]interface{}{"heygen": map[string]interface{}{"Mode": "bogus", "RESOLUTION": "bogus", "promptEnhancement": "turbo"}})
	if err != nil || got.Mode != "" || got.Resolution != "" || got.PromptEnhancement != "turbo" {
		t.Fatalf("wrongly-cased keys applied: %+v, %v", got, err)
	}
	_, e1 := parseVideoModelOptions(map[string]interface{}{"heygen": &VideoModelOptions{Mode: "bogus"}})
	_, e2 := parseVideoModelOptions(map[string]interface{}{"heygen": map[string]interface{}{"mode": "bogus"}})
	if e1 == nil || e2 == nil || e1.Error() != e2.Error() {
		t.Fatalf("typed %v, map %v", e1, e2)
	}
	a, _ := parseVideoModelOptions(map[string]interface{}{"heygen": &VideoModelOptions{Resolution: "1080p", Image: &VideoAsset{Type: "url", URL: "https://x.test/a.png"}}})
	b, _ := parseVideoModelOptions(map[string]interface{}{"heygen": map[string]interface{}{"resolution": "1080p", "image": map[string]interface{}{"type": "url", "url": "https://x.test/a.png"}}})
	if !reflect.DeepEqual(a, b) {
		t.Fatalf("%+v vs %+v", a, b)
	}
}
