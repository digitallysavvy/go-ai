package ai

import (
	"context"
	"testing"
)

type r115revrestBoom struct{}

func (r115revrestBoom) MarshalJSON() ([]byte, error) { panic("r115 marshal boom") }

// A message whose metadata holds a value with a panicking marshaler: an error
// (SafeValidateUIMessages returns a result), not a crash.
func TestR115revrestValidateUIMessagesMarshalPanic(t *testing.T) {
	msgs := []UIMessage{{ID: "m1", Role: "user", Metadata: r115revrestBoom{}, Parts: []UIMessagePart{}}}
	res := SafeValidateUIMessages(context.Background(), ValidateUIMessagesOptions{Messages: msgs})
	if res.Success {
		t.Fatal("expected a failure result")
	}
}
