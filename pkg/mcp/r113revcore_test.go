package mcp

import (
	"context"
	"encoding/json"
	"testing"
)

type r113revcorePanicker struct{ N int }

func (r113revcorePanicker) MarshalJSON() ([]byte, error) { panic("r113 boom") }

func TestR113revcoreMarshalerPanicIsAnError(t *testing.T) {
	defer func() {
		if r := recover(); r != nil {
			t.Fatalf("panic escaped: %v", r)
		}
	}()
	if _, err := normalizeMCPInputSchema(r113revcorePanicker{}); err == nil {
		t.Fatal("normalizeMCPInputSchema: expected an error")
	}
}

func TestR113revcoreElicitResultPanicIsReplyError(t *testing.T) {
	transport := newMockTransport()
	client := NewMCPClient(transport, MCPClientConfig{})
	if err := client.Connect(context.Background()); err != nil {
		t.Fatal(err)
	}
	defer client.Close() //nolint:errcheck
	client.OnElicitationRequest(func(context.Context, ElicitationRequest) (ElicitResult, error) {
		return ElicitResult{Action: "accept", Content: map[string]interface{}{"k": r113revcorePanicker{}}}, nil
	})
	transport.messages <- &MCPMessage{JSONRpc: "2.0", ID: "e1", Method: "elicitation/create", Params: json.RawMessage(`{"message":"m","requestedSchema":{}}`)}
	resp := awaitResponseTo(t, transport, "e1")
	if resp.Error == nil {
		t.Fatalf("expected an error reply, got %s", resp.Result)
	}
}

func TestR113revcoreCreateMCPToolsMarshalerPanic(t *testing.T) {
	defer func() {
		if r := recover(); r != nil {
			t.Fatalf("panic escaped: %v", r)
		}
	}()
	if _, err := CreateMCPTools([]r113revcorePanicker{{}}); err == nil {
		t.Fatal("expected an error")
	}
}

func TestR113revcoreCloneJSONMapMarshalerPanic(t *testing.T) {
	defer func() {
		if r := recover(); r != nil {
			t.Fatalf("panic escaped: %v", r)
		}
	}()
	in := map[string]interface{}{"k": r113revcorePanicker{}}
	if out := cloneJSONMap(in); out == nil {
		t.Fatal("want the input back")
	}
}
