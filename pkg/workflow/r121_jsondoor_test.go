package workflow

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/ai"
	"github.com/digitallysavvy/go-ai/pkg/internal/faultcell"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

func requireWorkflowJSONCycle(t *testing.T, err error) {
	t.Helper()
	var cycle *json.UnsupportedValueError
	if !errors.As(err, &cycle) || !strings.HasPrefix(cycle.Str, "encountered a cycle via ") {
		t.Fatalf("error = %v, want a JSON cycle error", err)
	}
}

func TestR121WorkflowJSONDoor(t *testing.T) {
	faultcell.RunAll(t, []faultcell.Cell{
		{Name: "serializable-tool-def-marshal", Run: func(t *testing.T) {
			loop := new(any)
			*loop = loop
			out, err := (SerializableToolDef{InputSchema: map[string]any{"const": loop}}).MarshalJSON()
			requireWorkflowJSONCycle(t, err)
			if out != nil {
				t.Fatalf("MarshalJSON returned %q", out)
			}
		}},
		{Name: "marshal-schema", Run: func(t *testing.T) {
			loop := new(any)
			*loop = loop
			out, err := MarshalSchema(map[string]any{"const": loop})
			requireWorkflowJSONCycle(t, err)
			if out != nil {
				t.Fatal("MarshalSchema returned a schema on failure")
			}
		}},
		{Name: "unmarshal-schema", Run: func(t *testing.T) {
			loop := new(any)
			*loop = loop
			out, err := UnmarshalSchema(map[string]any{"const": loop})
			requireWorkflowJSONCycle(t, err)
			if out != nil {
				t.Fatal("UnmarshalSchema returned a schema on failure")
			}
		}},
		{Name: "serialize-tool-set", Run: func(t *testing.T) {
			loop := new(any)
			*loop = loop
			out, err := SerializeToolSet([]types.Tool{{Name: "example", Parameters: map[string]any{"const": loop}}})
			requireWorkflowJSONCycle(t, err)
			if out != nil {
				t.Fatal("SerializeToolSet returned tools on failure")
			}
		}},
		{Name: "serialize-tool-set-with-options", Run: func(t *testing.T) {
			loop := new(any)
			*loop = loop
			out, err := SerializeToolSetWithOptions(context.Background(), []types.Tool{{Name: "example", Parameters: map[string]any{"const": loop}}}, SerializeToolSetOptions{})
			requireWorkflowJSONCycle(t, err)
			if out != nil {
				t.Fatal("SerializeToolSetWithOptions returned tools on failure")
			}
		}},
		{Name: "validate-serializable-tool-input-schema", Run: func(t *testing.T) {
			loop := new(any)
			*loop = loop
			out, err := ValidateSerializableToolInput(SerializableToolDef{Name: "example", InputSchema: map[string]any{"const": loop}}, "input")
			requireWorkflowJSONCycle(t, err)
			if out != nil {
				t.Fatal("ValidateSerializableToolInput returned input on failure")
			}
		}},
		{Name: "multiplexer-send-messages", Run: func(t *testing.T) {
			loop := new(any)
			*loop = loop
			out, err := NewWorkflowRunMultiplexer().SendMessages(context.Background(), SendMessagesOptions{Body: map[string]any{"cycle": loop}})
			requireWorkflowJSONCycle(t, err)
			if out != nil {
				t.Fatal("SendMessages returned events on encoding failure")
			}
		}},
		{Name: "chat-transport-send-messages", Run: func(t *testing.T) {
			loop := new(any)
			*loop = loop
			out, errs := NewWorkflowChatTransport(WorkflowChatTransportOptions{}).SendMessages(context.Background(), ai.ChatTransportSendMessagesRequest{Body: map[string]any{"cycle": loop}})
			requireWorkflowJSONCycle(t, <-errs)
			if _, ok := <-out; ok {
				t.Fatal("SendMessages produced a chunk on encoding failure")
			}
		}},
	})
}
