package codex_test

import (
	"context"
	"reflect"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/harness"
	"github.com/digitallysavvy/go-ai/pkg/harness/bridge/bridgetest"
	"github.com/digitallysavvy/go-ai/pkg/harness/codex"
	"github.com/digitallysavvy/go-ai/pkg/internal/testwait"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// TS: packages/harness-codex/src/codex-harness.test.ts :: createCodex adapter > falls back to the default model, overridden by the per-turn model
func TestTSCXDefaultModelOverriddenByPerTurnModel(t *testing.T) {
	starts := make(chan map[string]any, 4)
	_, sess := startedHarness(t, codex.Settings{}, func(turn *bridgetest.Turn, start map[string]any) {
		starts <- start
		turn.Emit(finishFrame())
	})
	for _, c := range []struct{ turnModel, want string }{{"", "gpt-5.5"}, {"agent-model", "agent-model"}} {
		control, err := sess.DoPromptTurn(context.Background(), harness.PromptTurnOptions{
			TurnSettings: harness.TurnSettings{Model: c.turnModel},
			Prompt:       harness.TextPrompt("Hello"), Emit: func(harness.StreamPart) {},
		})
		if err != nil {
			t.Fatal(err)
		}
		start, _ := testwait.Recv(t, starts)
		testwait.Recv(t, control.Done())
		if start["model"] != c.want {
			t.Fatalf("start model = %v, want %q", start["model"], c.want)
		}
	}
}

// TS: packages/harness-codex/src/codex-harness.test.ts :: createCodex adapter > forwards inline image content to the bridge
func TestTSCXForwardsInlineImageContent(t *testing.T) {
	prompt, err := promptStart(t, harness.Prompt{Message: &types.Message{Role: types.RoleUser, Content: []types.ContentPart{
		types.TextContent{Text: "What is in this image?"},
		types.ImageContent{Image: mustB64(t, tinyPNG), MimeType: "image/png"},
	}}})
	if err != nil {
		t.Fatal(err)
	}
	want := []any{
		map[string]any{"type": "text", "text": "What is in this image?"},
		map[string]any{"type": "image", "mediaType": "image/png", "data": tinyPNG},
	}
	if !reflect.DeepEqual(prompt, want) {
		t.Fatalf("prompt = %#v, want %#v", prompt, want)
	}
}
