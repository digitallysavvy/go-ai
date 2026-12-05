package mcp

import (
	"encoding/json"
	"reflect"
	"testing"
)

// TS MCPEventSchema is a z.looseObject: members it does not declare pass
// through the parse, and a nullish cursor keeps its null.
func TestR101integMCPEventKeepsExtraKeys(t *testing.T) {
	in := `{"eventId":"e1","name":"issue.created","timestamp":"2026-11-29T00:00:00Z","data":{"id":1},"cursor":null,"source":"github","meta":{"attempt":2},"tags":["a"],"nothing":null}`
	var ev MCPEvent
	if err := json.Unmarshal([]byte(in), &ev); err != nil {
		t.Fatal(err)
	}
	want := map[string]interface{}{"source": "github", "meta": map[string]interface{}{"attempt": float64(2)}, "tags": []interface{}{"a"}, "nothing": nil}
	if !reflect.DeepEqual(ev.Extra, want) {
		t.Fatalf("Extra = %#v, want %#v", ev.Extra, want)
	}
	out, err := json.Marshal(ev)
	if err != nil {
		t.Fatal(err)
	}
	var got, wantJSON map[string]interface{}
	if err := json.Unmarshal(out, &got); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal([]byte(in), &wantJSON); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, wantJSON) {
		t.Fatalf("re-encoded = %s, want the input members %s", out, in)
	}

	// No extra members and no cursor: nothing added.
	var plain MCPEvent
	if err := json.Unmarshal([]byte(`{"eventId":"e2","name":"n","timestamp":"2026-11-29T00:00:00Z","data":{}}`), &plain); err != nil {
		t.Fatal(err)
	}
	if plain.Extra != nil {
		t.Fatalf("Extra = %#v, want nil", plain.Extra)
	}
	out, err = json.Marshal(plain)
	if err != nil {
		t.Fatal(err)
	}
	if string(out) != `{"eventId":"e2","name":"n","timestamp":"2026-11-29T00:00:00Z","data":{}}` {
		t.Fatalf("re-encoded = %s", out)
	}
}
