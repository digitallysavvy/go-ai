package ai

import (
	"reflect"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/jsonrt"
)

// TestJSONRoundTripAllTypes is the W11c round trip for the marshaler types of
// this package (see pkg/internal/jsonrt for what is asserted).
func TestJSONRoundTripAllTypes(t *testing.T) {
	jsonrt.Run(t, "pkg/ai", []jsonrt.Case{
		{Key: "pkg/ai.CustomContentUIPart", Type: reflect.TypeFor[CustomContentUIPart]()},
		{Key: "pkg/ai.DataUIPart", Type: reflect.TypeFor[DataUIPart]()},
		{Key: "pkg/ai.FileUIPart", Type: reflect.TypeFor[FileUIPart]()},
		{Key: "pkg/ai.GeneratedVideoFile", Type: reflect.TypeFor[GeneratedVideoFile](), Make: func() any {
			return &GeneratedVideoFile{MediaType: "video/mp4", data: []byte{1, 2, 3}}
		}},
		{Key: "pkg/ai.ReasoningFileUIPart", Type: reflect.TypeFor[ReasoningFileUIPart]()},
		{Key: "pkg/ai.ReasoningUIPart", Type: reflect.TypeFor[ReasoningUIPart]()},
		{Key: "pkg/ai.SourceDocumentUIPart", Type: reflect.TypeFor[SourceDocumentUIPart]()},
		{Key: "pkg/ai.SourceURLUIPart", Type: reflect.TypeFor[SourceURLUIPart]()},
		{Key: "pkg/ai.SteeringMessageUIPart", Type: reflect.TypeFor[SteeringMessageUIPart](), Normalised: map[string]string{"Parts": "nil slice (zero value) decodes as an empty slice"}, Make: func() any {
			return &SteeringMessageUIPart{ID: "s1", Parts: []UIMessagePart{&TextUIPart{Text: "hello"}}}
		}},
		{Key: "pkg/ai.StepStartUIPart", Type: reflect.TypeFor[StepStartUIPart]()},
		{Key: "pkg/ai.TextUIPart", Type: reflect.TypeFor[TextUIPart](), Discriminators: map[string][]string{"SourceType": {"url", "document"}}},
		{Key: "pkg/ai.ToolUIPart", Type: reflect.TypeFor[ToolUIPart](), Fix: fixToolUIPart, Discriminators: toolUIDisc, Normalised: map[string]string{"Approval": "presence flags of the approval (reason, requestReason, inputSchemaInput null) are set by the decoder", "(unexported state)": "inputAbsent: the decoder marks a part written without an input member"}},
		{Key: "pkg/ai.ToolUIPartApproval", Type: reflect.TypeFor[ToolUIPartApproval](), Normalised: map[string]string{"(unexported state)": "presence flags set by the decoder"}},
		{Key: "pkg/ai.UIMessage", Type: reflect.TypeFor[UIMessage](), Make: func() any { return r111rtfixUIMessage() }, Discriminators: toolUIDisc, Normalised: map[string]string{"Parts": "nil slice (zero value) decodes as an empty slice"}},
		{Key: "pkg/ai.sfSchema", Type: reflect.TypeFor[sfSchema]()},
		{Key: "pkg/ai.sfValidator", Type: reflect.TypeFor[sfValidator]()},
	})
}

// toolUIDisc: tool-<name> and dynamic-tool, and every tool state; the marker
// runs use each (run i takes index i of both lists).
var toolUIDisc = map[string][]string{
	"Type":  {"tool-x", "dynamic-tool"},
	"State": {"input-streaming", "input-available", "approval-requested", "approval-responded", "output-available", "output-error", "output-denied"},
}

// fixToolUIPart makes the filled part one the decoder gives back: ToolName and
// Dynamic exist for dynamic-tool parts only, every other member is set.
func fixToolUIPart(v any) {
	p := v.(*ToolUIPart)
	if p.Type != "dynamic-tool" {
		p.ToolName, p.Dynamic = "", nil
	}
	p.Input = map[string]interface{}{"a": "x", "n": 1.0}
	p.Output = map[string]interface{}{"o": []interface{}{"y", 2.0}}
	p.RawInput = "{\"a\":"
	if p.Approval != nil {
		p.Approval.Descriptor = map[string]interface{}{"d": "v"}
		p.Approval.InputSchemaInput = map[string]interface{}{"i": "v"}
	}
}

// r111rtfixUIMessage holds one part of every kind and every tool state.
func r111rtfixUIMessage() *UIMessage {
	t, f := true, false
	parts := []UIMessagePart{
		&TextUIPart{Text: "t", State: UIPartStateDone, ProviderMetadata: map[string]interface{}{"p": "v"}},
		&CustomContentUIPart{Kind: "openai.compaction", ProviderMetadata: map[string]interface{}{"p": "v"}},
		&ReasoningUIPart{ID: "r1", Text: "think", State: UIPartStateStreaming, ProviderMetadata: map[string]interface{}{"p": "v"}},
		&SourceURLUIPart{SourceID: "s1", URL: "https://example.com", Title: "T"},
		&SourceDocumentUIPart{SourceID: "s2", MediaType: "application/pdf", Title: "T", Filename: "a.pdf"},
		&FileUIPart{MediaType: "image/png", Filename: "a.png", URL: "https://example.com/a.png", ProviderReference: map[string]string{"openai": "file_1"}},
		&ReasoningFileUIPart{MediaType: "image/png", URL: "data:image/png;base64,AAAA"},
		&StepStartUIPart{},
		&SteeringMessageUIPart{ID: "st1", Parts: []UIMessagePart{&TextUIPart{Text: "steer"}, &FileUIPart{MediaType: "text/plain", URL: "https://example.com/a.txt"}}},
		&DataUIPart{Type: "data-weather", ID: "d1", Data: map[string]interface{}{"c": 3.0}},
	}
	for _, st := range []ToolUIPartState{ToolStateInputStreaming, ToolStateInputAvailable, ToolStateApprovalRequested, ToolStateApprovalResponded, ToolStateOutputAvailable, ToolStateOutputError, ToolStateOutputDenied} {
		for _, dyn := range []bool{false, true} {
			p := &ToolUIPart{Type: "tool-x", ToolCallID: "c1", State: st, Title: "T", Input: map[string]interface{}{"a": "x"}, ProviderExecuted: &t, CallProviderMetadata: map[string]interface{}{"p": "v"}}
			if dyn {
				p.Type, p.ToolName, p.Dynamic = "dynamic-tool", "x", &f
			}
			switch st {
			case ToolStateInputStreaming:
				p.Input, p.RawInput, p.InputEncoding = nil, "{\"a\":", "text"
			case ToolStateApprovalRequested:
				p.Approval = &ToolUIPartApproval{ID: "ap1", RequestReason: "why"}
			case ToolStateApprovalResponded:
				p.Approval = &ToolUIPartApproval{ID: "ap1", Approved: &t, Reason: "ok", IsAutomatic: &f}
			case ToolStateOutputAvailable:
				p.Output, p.Preliminary, p.ResultProviderMetadata = map[string]interface{}{"o": "y"}, &f, map[string]interface{}{"p": "v"}
			case ToolStateOutputError:
				p.ErrorText, p.Input = "boom", nil
			case ToolStateOutputDenied:
				p.Approval = &ToolUIPartApproval{ID: "ap1", Approved: &f, Reason: "no"}
			}
			parts = append(parts, p)
		}
	}
	return &UIMessage{ID: "m1", Role: UIMessageRoleAssistant, Metadata: map[string]interface{}{"m": "v"}, Parts: parts}
}
