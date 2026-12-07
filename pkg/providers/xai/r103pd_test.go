package xai

import (
	"reflect"
	"testing"
)

// Round 103: the exact-key filter drops undeclared keys of a z.object but must
// keep every member of a record (z.record(z.string(), ...)) and of an opaque
// (z.any / z.unknown) value, whatever its spelling, and must still decode the
// declared keys of nested objects and embedded structs.
func TestR103pdExactKeysKeepRecordMembersAndOpaqueValues(t *testing.T) {
	// speech `replace` is z.record(z.string(), z.string()): arbitrary keys.
	sp, err := extractXAISpeechProviderOptions(r102clsdPO(map[string]interface{}{
		"replace": map[string]interface{}{"Acme Mobile": "Acme Mobull", "nginx": "/x/", "SampleRate": "kept"},
	}))
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"Acme Mobile": "Acme Mobull", "nginx": "/x/", "SampleRate": "kept"}
	if !reflect.DeepEqual(sp.Replace, want) {
		t.Errorf("replace = %v, want %v", sp.Replace, want)
	}

	// storageOptions.publicUrl is a boolean or an object; its object form is
	// read exactly (expiresAfter) and reaches the wire as expires_after.
	vid, _, err := extractVideoProviderOptions(r102clsdPO(map[string]interface{}{
		"storageOptions": map[string]interface{}{"filename": "a.mp4", "publicUrl": map[string]interface{}{"expiresAfter": 7200, "ExpiresAfter": 1}},
	}))
	if err != nil {
		t.Fatal(err)
	}
	wire := storageOptionsToWire(vid.StorageOptions)
	if got := wire["public_url"]; !reflect.DeepEqual(got, map[string]interface{}{"expires_after": float64(7200)}) {
		t.Errorf("public_url = %#v", got)
	}

	// keyterm is string | string[] (an opaque interface value).
	tr, err := extractXAITranscriptionProviderOptions(r102clsdPO(map[string]interface{}{"keyterm": []interface{}{"Foo", "bar"}}))
	if err != nil || !reflect.DeepEqual(xaiKeyterms(tr.Keyterm), []string{"Foo", "bar"}) {
		t.Errorf("keyterm = %#v, %v", tr.Keyterm, err)
	}
}

func TestR103pdExactKeysFilterShapes(t *testing.T) {
	type inner struct {
		A int `json:"a"`
	}
	type base struct {
		Shared string `json:"shared"`
	}
	type outer struct {
		base
		Named   inner            `json:"named"`
		Ptr     *inner           `json:"ptr"`
		List    []inner          `json:"list"`
		Arr     [2]inner         `json:"arr"`
		ByKey   map[string]inner `json:"byKey"`
		Any     interface{}      `json:"any"`
		Skipped string           `json:"-"`
		Tagless string
	}
	in := `{"shared":"s","Shared":"x","named":{"a":1,"A":2},"ptr":{"a":3,"A":4},"list":[{"a":5,"A":6}],` +
		`"arr":[{"a":7,"A":8},{"A":9}],"byKey":{"Key":{"a":10,"A":11}},"any":{"A":12},"Skipped":"no","Tagless":"t","tagless":"u"}`
	var got outer
	if err := unmarshalExactKeys([]byte(in), &got); err != nil {
		t.Fatal(err)
	}
	if got.Shared != "s" || got.Named.A != 1 || got.Ptr == nil || got.Ptr.A != 3 || got.List[0].A != 5 ||
		got.Arr[0].A != 7 || got.Arr[1].A != 0 || got.ByKey["Key"].A != 10 || got.Skipped != "" || got.Tagless != "t" {
		t.Errorf("decoded %#v", got)
	}
	if m, _ := got.Any.(map[string]interface{}); m["A"] != float64(12) {
		t.Errorf("opaque value changed: %#v", got.Any)
	}
	// A value that is not the declared shape is still an error for the caller.
	if err := unmarshalExactKeys([]byte(`{"named":[1]}`), &got); err == nil {
		t.Error("wrong shape accepted")
	}
}

// The documented typed reasoningEffort values are TS's enum: "minimal" is
// rejected from the struct and from the map alike.
func TestR103pdResponsesReasoningEffortMinimalRejectedLikeTS(t *testing.T) {
	_, errTyped := r102clsdResponsesBody(t, &XAIResponsesProviderOptions{ReasoningEffort: "minimal"})
	_, errMap := r102clsdResponsesBody(t, map[string]interface{}{"reasoningEffort": "minimal"})
	if errTyped == nil || errMap == nil || errTyped.Error() != errMap.Error() {
		t.Errorf("typed %v, map %v", errTyped, errMap)
	}
	for _, effort := range []string{"none", "low", "medium", "high", "xhigh"} {
		body, err := r102clsdResponsesBody(t, &XAIResponsesProviderOptions{ReasoningEffort: effort})
		if err != nil {
			t.Errorf("%s: %v", effort, err)
			continue
		}
		if r, _ := body["reasoning"].(map[string]interface{}); r["effort"] != effort {
			t.Errorf("%s: reasoning = %v", effort, body["reasoning"])
		}
	}
}
