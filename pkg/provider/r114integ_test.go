package provider

import (
	"encoding/json"
	"fmt"
	"reflect"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// r114integSharedObject builds one config object of c maps (about 3c values)
// and, with fresh, an equal object that shares nothing.
func r114integSharedObject(c int) map[string]interface{} {
	obj := map[string]interface{}{"type": "object"}
	cur := obj
	for i := 1; i < c; i++ {
		n := map[string]interface{}{"type": "string", "description": fmt.Sprintf("d%d", i)}
		cur[fmt.Sprintf("c%d", i)] = n
		if i%4 == 0 {
			cur = n
		}
	}
	return obj
}

// Round 114 integrator (verification of the revdag re-visit budget): one
// config object referenced from 1,000 places is kept, and its serialized form
// equals the form of the same config built without sharing (a plain tree,
// which is sanitized exactly as at 8c5fdb72b: checked at 11M values on
// exports of both). Round 114 had a 2^16 re-visit budget here (66 maps kept,
// 100 dropped, where 8c5fdb72b and v0.5.2 keep it); round 115 replaced it by
// cycleguard.Budget, which keeps the 100- and 1,000-map cases too. The row
// below pins the 50-map case.
func TestR114integSerializableConfigKeepsAnObjectSharedByAThousandPlaces(t *testing.T) {
	for _, c := range []int{1, 10, 50} {
		shared := r114integSharedObject(c)
		refs, plain := make([]interface{}, 1000), make([]interface{}, 1000)
		for i := range refs {
			refs[i] = shared
			plain[i] = r114integSharedObject(c)
		}
		got, err := SerializableConfigChecked(map[string]interface{}{"model": "m", "refs": refs})
		if err != nil {
			t.Fatalf("%d maps x 1,000 references: %v", c, err)
		}
		want := SerializableConfig(map[string]interface{}{"model": "m", "refs": plain})
		gb, _ := json.Marshal(got)
		wb, _ := json.Marshal(want)
		if !reflect.DeepEqual(gb, wb) || len(got["refs"].([]interface{})) != 1000 {
			t.Fatalf("%d maps x 1,000 references: shared form differs from the plain form (%d vs %d bytes)", c, len(gb), len(wb))
		}
	}
}

type r114integPanicker struct{}

func (r114integPanicker) MarshalJSON() ([]byte, error) { panic("r114 marshal boom") }

// Round 114 integrator (revcore CR 3): DecisionStatePart and ExtractionAnswer
// MarshalJSON return an error for a caller value whose MarshalJSON panics
// (text provider options, json value, file provider options; answer value).
func TestR114integDecisionAndExtractionMarshalPanic(t *testing.T) {
	defer func() {
		if r := recover(); r != nil {
			t.Fatalf("panic escaped: %v", r)
		}
	}()
	bad := map[string]interface{}{"x": r114integPanicker{}}
	for name, p := range map[string]DecisionStatePart{
		"text": {Type: "text", Text: "t", ProviderOptions: bad},
		"json": {Type: "json", Value: r114integPanicker{}},
		"file": {Type: "file", File: &types.FileContent{MediaType: "text/plain", Data: []byte("x"), ProviderOptions: bad}},
	} {
		if _, err := p.MarshalJSON(); err == nil {
			t.Errorf("%s: want an error", name)
		}
	}
	if _, err := (ExtractionAnswer{Type: "value", Value: r114integPanicker{}}).MarshalJSON(); err == nil {
		t.Error("ExtractionAnswer: want an error")
	}
}
