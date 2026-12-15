package bridge

import (
	"reflect"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/harness"
)

// TS: packages/harness/src/v1/harness-v1-bridge-protocol.test.ts :: idempotent bridge starts > preserves start identifiers and the retry capability
func TestTSBridgeProtocolPreservesStartIdentifiersAndRetryCapability(t *testing.T) {
	cmd, err := DecodeInbound([]byte(`{"type":"start","startId":"turn-1","prompt":"Hello"}`))
	if err != nil {
		t.Fatal(err)
	}
	start, ok := cmd.(*StartBase)
	if !ok || start.StartID != "turn-1" || start.Prompt != "Hello" || start.Model != "" || len(start.Tools) != 0 || start.ResponseFormat != nil {
		t.Fatalf("start = %#v", cmd)
	}
	msg, _, err := DecodeOutbound([]byte(`{"type":"bridge-hello","capabilities":{"idempotentStart":true}}`))
	if err != nil {
		t.Fatal(err)
	}
	hello, ok := msg.(*Hello)
	if !ok || hello.Capabilities == nil || hello.Capabilities.IdempotentStart == nil || !*hello.Capabilities.IdempotentStart ||
		hello.Capabilities.ExperimentalUserMessageResponses != nil || hello.State != "" || hello.LastSeq != nil {
		t.Fatalf("hello = %#v", msg)
	}
}

// TS: packages/harness/src/v1/harness-v1-bridge-protocol.test.ts :: harnessV1BridgeResponseFormatSchema > preserves JSON Schema response formats across the bridge boundary
func TestTSBridgeProtocolPreservesJSONSchemaResponseFormats(t *testing.T) {
	cmd, err := DecodeInbound([]byte(`{"type":"start","prompt":"p","responseFormat":{"type":"json","name":"answer","description":"A structured answer.","schema":{"type":"object","properties":{"answer":{"type":"string","enum":["yes","no"]}},"required":["answer"],"additionalProperties":false}}}`))
	if err != nil {
		t.Fatal(err)
	}
	want := &harness.ResponseFormat{
		Type: harness.ResponseFormatJSON, Name: "answer", Description: "A structured answer.",
		Schema: map[string]any{
			"type":                 "object",
			"properties":           map[string]any{"answer": map[string]any{"type": "string", "enum": []any{"yes", "no"}}},
			"required":             []any{"answer"},
			"additionalProperties": false,
		},
	}
	if got := cmd.(*StartBase).ResponseFormat; !reflect.DeepEqual(got, want) {
		t.Fatalf("responseFormat = %#v, want %#v", got, want)
	}
}

// TS: packages/harness/src/v1/harness-v1-bridge-protocol.test.ts :: harnessV1BridgeUserMessageInboundSchema > accepts the original user-message payload without a messageId
func TestTSBridgeProtocolAcceptsUserMessageWithoutMessageID(t *testing.T) {
	cmd, err := DecodeInbound([]byte(`{"type":"user-message","text":"/compact"}`))
	if err != nil {
		t.Fatal(err)
	}
	if got, ok := cmd.(*UserMessageCommand); !ok || *got != (UserMessageCommand{Text: "/compact"}) {
		t.Fatalf("cmd = %#v", cmd)
	}
}

// TS: packages/harness/src/v1/harness-v1-bridge-protocol.test.ts :: harnessV1BridgeUserMessageInboundSchema > requires a messageId on the experimental acknowledged payload
func TestTSBridgeProtocolExperimentalUserMessageRequiresMessageID(t *testing.T) {
	// Go idiom: the shared decoder accepts both shapes; the experimental
	// schema's required messageId is ValidateExperimentalUserMessage.
	without, err := DecodeInbound([]byte(`{"type":"user-message","text":"Change course."}`))
	if err != nil {
		t.Fatal(err)
	}
	if err := ValidateExperimentalUserMessage(*without.(*UserMessageCommand)); err == nil {
		t.Fatal("a user-message without messageId passed the experimental validation")
	}
	with, err := DecodeInbound([]byte(`{"type":"user-message","messageId":"message-1","text":"Change course."}`))
	if err != nil {
		t.Fatal(err)
	}
	got := *with.(*UserMessageCommand)
	if err := ValidateExperimentalUserMessage(got); err != nil || got != (UserMessageCommand{MessageID: "message-1", Text: "Change course."}) {
		t.Fatalf("cmd = %#v, err = %v", got, err)
	}
}
