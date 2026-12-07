package anthropic

import (
	"errors"
	"testing"

	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
)

func TestAnthropicJSONParseFailureUnwrapsInnerParseError(t *testing.T) {
	root := errors.New("bad json")
	got := jsonParseFailure("raw", providererrors.NewJSONParseError("old", root))
	if got.Text != "raw" || !errors.Is(got.Cause, root) {
		t.Fatalf("got Text=%q Cause=%v", got.Text, got.Cause)
	}
}
