package prompt

import "testing"

type r112corePanic struct{}

func (r112corePanic) MarshalJSON() ([]byte, error) { panic("r112core marshaler panic") }

// A by-value tool addition whose value cannot be encoded is "not a tool", never
// a crash of the converter.
func TestR112coreAnthropicInlineToolMarshalerPanic(t *testing.T) {
	for name, v := range map[string]interface{}{
		"direct": r112corePanic{},
		"member": struct{ P r112corePanic }{},
	} {
		if tool, ok := anthropicInlineTool(v); ok {
			t.Errorf("%s: accepted as tool %+v", name, tool)
		}
	}
}
