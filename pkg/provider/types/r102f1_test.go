package types

import (
	"encoding/json"
	"errors"
	"math/rand"
	"reflect"
	"testing"
)

func r102f1RandString(r *rand.Rand) string {
	letters := []string{"a", "b", "c", "é", "\"", "x y", ""}
	n := r.Intn(4)
	out := ""
	for i := 0; i < n; i++ {
		out += letters[r.Intn(len(letters))]
	}
	return out
}

func r102f1RandRequest(r *rand.Rand) ToolApprovalRequestContent {
	req := ToolApprovalRequestContent{
		ApprovalID:  "ap-" + r102f1RandString(r),
		Signature:   r102f1RandString(r),
		IsAutomatic: r.Intn(2) == 0,
	}
	req.ToolCall = ToolCall{ID: "call-" + r102f1RandString(r), ToolName: "tool" + r102f1RandString(r)}
	req.ToolCallID = req.ToolCall.ID
	if r.Intn(2) == 0 {
		req.ToolCall.Title = "t" + r102f1RandString(r)
	}
	switch r.Intn(3) {
	case 0:
		req.ToolCall.Arguments = map[string]interface{}{"k": r102f1RandString(r), "n": float64(r.Intn(100)), "nested": map[string]interface{}{"z": true}}
	case 1:
		req.ToolCall.RawArguments = r102f1RandString(r)
		if req.ToolCall.RawArguments == "" || json.Valid([]byte(req.ToolCall.RawArguments)) {
			req.ToolCall.RawArguments = "not json " + req.ToolCall.RawArguments
		}
	}
	req.ToolCall.ProviderExecuted = r.Intn(2) == 0
	req.ToolCall.Dynamic = r.Intn(2) == 0
	if r.Intn(3) == 0 {
		req.ToolCall.ThoughtSignature = "sig" + r102f1RandString(r)
	}
	if r.Intn(3) == 0 {
		req.ToolCall.ProviderMetadata = map[string]interface{}{"p": map[string]interface{}{"a": "b"}}
	}
	if r.Intn(3) == 0 {
		req.ToolCall.ToolMetadata = map[string]interface{}{"m": float64(1)}
	}
	switch r.Intn(3) {
	case 0:
		req.Reason = "why" + r102f1RandString(r)
	case 1:
		req.ReasonSet = true // empty reason given
	}
	switch r.Intn(4) {
	case 0:
		req.InputSchemaInput = map[string]interface{}{"raw": "v"}
	case 1:
		req.InputSchemaInputSet = true // JSON null
	}
	return req
}

func TestR102f1ToolApprovalRequestJSONRoundTrip(t *testing.T) {
	r := rand.New(rand.NewSource(102))
	for i := 0; i < 500; i++ {
		in := r102f1RandRequest(r)
		data, err := json.Marshal(in)
		if err != nil {
			t.Fatal(err)
		}
		var out ToolApprovalRequestContent
		if err := json.Unmarshal(data, &out); err != nil {
			t.Fatalf("%s: %v", data, err)
		}
		if !reflect.DeepEqual(in, out) {
			t.Fatalf("round trip differs for %s\n in: %#v\nout: %#v", data, in, out)
		}
		again, err := json.Marshal(out)
		if err != nil || string(again) != string(data) {
			t.Fatalf("second marshal differs:\n%s\n%s (%v)", data, again, err)
		}
	}
}

func TestR102f1ToolApprovalRequestReadsToolCallObject(t *testing.T) {
	const wire = `{"type":"tool-approval-request","approvalId":"a1","toolCall":{"type":"tool-call","toolCallId":"c1","toolName":"weather","input":{"city":"SF"},"error":"boom"},"reason":""}`
	var req ToolApprovalRequestContent
	if err := json.Unmarshal([]byte(wire), &req); err != nil {
		t.Fatal(err)
	}
	if req.ToolCall.ID != "c1" || req.ToolCallID != "c1" || req.ToolCall.ToolName != "weather" ||
		req.ToolCall.Arguments["city"] != "SF" || !req.ReasonSet {
		t.Fatalf("decoded = %#v", req)
	}
	if req.ToolCall.Error == nil || !errors.Is(req.ToolCall.Error, req.ToolCall.Error) || req.ToolCall.Error.Error() != "boom" {
		t.Fatalf("error = %v", req.ToolCall.Error)
	}
	// JSON written with the ToolCall struct keys still decodes.
	var legacy ToolApprovalRequestContent
	if err := json.Unmarshal([]byte(`{"approvalId":"a","toolCallId":"c2","toolCall":{"id":"c2","toolName":"t","arguments":{"x":1}}}`), &legacy); err != nil {
		t.Fatal(err)
	}
	if legacy.ToolCall.ID != "c2" || legacy.ToolCall.Arguments["x"] != float64(1) {
		t.Fatalf("legacy decoded = %#v", legacy.ToolCall)
	}
}
