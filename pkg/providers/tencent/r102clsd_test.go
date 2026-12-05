package tencent

import (
	"reflect"
	"testing"
)

func r102clsdPO(v interface{}) map[string]interface{} { return map[string]interface{}{"tencent": v} }

// Class A.
func TestR102clsdTencentNilOptionsAreAbsent(t *testing.T) {
	for name, v := range map[string]interface{}{
		"typed nil":      (*VideoModelOptions)(nil),
		"nil map":        map[string]interface{}(nil),
		"nil string map": map[string]string(nil),
		"nil slice":      []string(nil),
		"nil interface":  nil,
	} {
		got, err := parseVideoOptions(r102clsdPO(v))
		if err != nil || got != nil {
			t.Errorf("%s: %#v, %v", name, got, err)
		}
	}
	if got, err := parseVideoOptions(r102clsdPO(&VideoModelOptions{})); err != nil || got == nil || len(got.present) != 0 {
		t.Errorf("zero struct: %#v, %v", got, err)
	}
}

// Class B: zod strips a key spelled differently, at every level.
func TestR102clsdTencentOptionKeysAreCaseSensitive(t *testing.T) {
	got, err := parseVideoOptions(r102clsdPO(map[string]interface{}{
		"Resolution": "4k", "AUDIO": "off", "MultiShot": true, "watermark": true,
		"elements": []interface{}{map[string]interface{}{"ElementID": "e", "elementId": "ok", "ID": "x"}},
		"assets":   []interface{}{map[string]interface{}{"url": "asset://a", "Usage": "LastFrame"}},
	}))
	if err != nil {
		t.Fatal(err)
	}
	o := got.opts
	if o.Resolution != nil || o.Audio != nil || o.MultiShot != nil || o.Watermark == nil {
		t.Errorf("top level: %#v", o)
	}
	if len(o.Elements) != 1 || o.Elements[0].ElementID != "ok" || o.Elements[0].ID != nil {
		t.Errorf("elements: %#v", o.Elements)
	}
	if len(o.Assets) != 1 || o.Assets[0].Usage != nil {
		t.Errorf("assets: %#v", o.Assets)
	}
}

// Class C: typed struct and map agree, including validation.
func TestR102clsdTencentTypedStructMatchesMap(t *testing.T) {
	res, yes := "1080p", true
	pri := 3
	typed, errA := parseVideoOptions(r102clsdPO(&VideoModelOptions{Resolution: &res, MultiShot: &yes, TasksPriority: &pri, Elements: []VideoElement{{ElementID: "e"}}}))
	asMap, errB := parseVideoOptions(r102clsdPO(map[string]interface{}{"resolution": "1080p", "multiShot": true, "tasksPriority": 3, "elements": []interface{}{map[string]interface{}{"elementId": "e"}}}))
	if errA != nil || errB != nil || !reflect.DeepEqual(typed, asMap) {
		t.Fatalf("typed %#v (%v) vs map %#v (%v)", typed, errA, asMap, errB)
	}
	bad := 99
	_, errA = parseVideoOptions(r102clsdPO(&VideoModelOptions{TasksPriority: &bad}))
	_, errB = parseVideoOptions(r102clsdPO(map[string]interface{}{"tasksPriority": 99}))
	if errA == nil || errB == nil || errA.Error() != errB.Error() {
		t.Errorf("validation: typed %v, map %v", errA, errB)
	}
}
