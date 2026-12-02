package ai

import (
	"context"
	"testing"
)

type r113revcorePanicker struct{ N int }

func (r113revcorePanicker) MarshalJSON() ([]byte, error) { panic("r113 boom") }

// A UIMessage whose metadata marshals by panicking is a validation error, not
// a crash of ValidateUIMessages.
func TestR113revcoreValidateUIMessagesMarshalerPanic(t *testing.T) {
	msgs := []UIMessage{{ID: "1", Role: "user", Metadata: r113revcorePanicker{}, Parts: []UIMessagePart{&TextUIPart{Text: "hi"}}}}
	defer func() {
		if r := recover(); r != nil {
			t.Fatalf("panic escaped: %v", r)
		}
	}()
	_, err := ValidateUIMessages(context.Background(), ValidateUIMessagesOptions{Messages: msgs})
	if err == nil {
		t.Fatal("expected an error")
	}
}
