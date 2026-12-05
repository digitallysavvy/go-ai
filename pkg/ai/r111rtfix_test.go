package ai

import (
	"encoding/json"
	"reflect"
	"testing"
)

// r111rtfix: a UIMessage with one part of every kind and a tool part in every
// state (static and dynamic) decodes from its own JSON, keeps every part's
// type and every tool member, and re-marshals to the same bytes.
func TestR111rtfixUIMessageEveryPartAndToolState(t *testing.T) {
	m := r111rtfixUIMessage()
	b1, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	var back UIMessage
	if err := json.Unmarshal(b1, &back); err != nil {
		t.Fatalf("decode own output: %v\n%s", err, b1)
	}
	b2, err := json.Marshal(back)
	if err != nil {
		t.Fatal(err)
	}
	if string(b1) != string(b2) {
		t.Fatalf("wire changed on round trip:\n%s\n%s", b1, b2)
	}
	if len(back.Parts) != len(m.Parts) {
		t.Fatalf("parts %d, want %d", len(back.Parts), len(m.Parts))
	}
	for i, want := range m.Parts {
		got := back.Parts[i]
		if got.UIPartType() != want.UIPartType() {
			t.Errorf("part %d: type %q, want %q", i, got.UIPartType(), want.UIPartType())
		}
		wt, ok := want.(*ToolUIPart)
		if !ok {
			continue
		}
		gt := got.(*ToolUIPart)
		// exported members survive; the unexported presence flags are decoder state
		w, g := *wt, *gt
		w.inputNull, w.inputAbsent, w.rawInputNull = false, false, false
		g.inputNull, g.inputAbsent, g.rawInputNull = false, false, false
		if w.Approval != nil && g.Approval != nil {
			wa, ga := *w.Approval, *g.Approval
			wa.reasonSet, wa.requestReasonSet, wa.inputSchemaInputNull = false, false, false
			ga.reasonSet, ga.requestReasonSet, ga.inputSchemaInputNull = false, false, false
			w.Approval, g.Approval = &wa, &ga
		}
		if !reflect.DeepEqual(w, g) {
			t.Errorf("tool part %d (%s %s) changed:\n%#v\n%#v", i, wt.Type, wt.State, w, g)
		}
	}
}

// Wire documents of the edge shapes (null / absent input and output, an
// empty-string reason, null inputSchemaInput) are a fixed point of decode and
// encode.
func TestR111rtfixToolPartEdgeDocsAreStable(t *testing.T) {
	for _, doc := range []string{
		`{"type":"tool-x","toolCallId":"c","state":"input-streaming"}`,
		`{"type":"tool-x","toolCallId":"c","state":"input-streaming","input":null}`,
		`{"type":"tool-x","toolCallId":"c","state":"input-streaming","input":{"a":1},"rawInput":"{\"a\":","inputEncoding":"text"}`,
		`{"type":"tool-x","toolCallId":"c","state":"input-available","input":null}`,
		`{"type":"tool-x","toolCallId":"c","state":"output-available","input":{},"output":null}`,
		`{"type":"tool-x","toolCallId":"c","state":"output-available","input":{},"output":"s","preliminary":true}`,
		`{"type":"tool-x","toolCallId":"c","state":"output-error","errorText":"e"}`,
		`{"type":"tool-x","toolCallId":"c","state":"output-error","errorText":"e","input":null,"rawInput":null}`,
		`{"type":"dynamic-tool","dynamic":false,"toolName":"n","toolCallId":"c","state":"approval-requested","input":{},"approval":{"id":"a","requestReason":"","inputSchemaInput":null}}`,
		`{"type":"dynamic-tool","toolName":"n","toolCallId":"c","state":"approval-responded","input":{},"approval":{"id":"a","approved":true,"reason":"","isAutomatic":true,"signature":"s"}}`,
		`{"type":"tool-x","toolCallId":"c","state":"output-denied","input":{},"approval":{"id":"a","approved":false,"descriptor":{"k":[1,2]}}}`,
	} {
		var p ToolUIPart
		if err := json.Unmarshal([]byte(doc), &p); err != nil {
			t.Errorf("%s: %v", doc, err)
			continue
		}
		out, err := json.Marshal(p)
		if err != nil {
			t.Fatal(err)
		}
		var a, b interface{}
		_ = json.Unmarshal([]byte(doc), &a)
		_ = json.Unmarshal(out, &b)
		if !reflect.DeepEqual(a, b) {
			t.Errorf("not a fixed point:\n in  %s\n out %s", doc, out)
		}
	}
}
