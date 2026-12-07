package elevenlabs

import (
	"errors"
	"testing"

	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
)

func TestElevenLabsSharedHelpers(t *testing.T) {
	var nilPtr *int
	if !isAbsentOption(nilPtr) || isAbsentOption("ok") {
		t.Fatal("unexpected isAbsentOption result")
	}
	root := errors.New("bad json")
	got := jsonParseFailure("raw", providererrors.NewJSONParseError("old", root))
	if got.Text != "raw" || !errors.Is(got.Cause, root) {
		t.Fatalf("got Text=%q Cause=%v", got.Text, got.Cause)
	}
}
