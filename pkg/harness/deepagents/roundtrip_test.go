package deepagents

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/harness/harnessutil"
	"github.com/digitallysavvy/go-ai/pkg/internal/jsonrt"
)

// TestJSONRoundTripAllTypes is the W11c round trip for the marshaler types of
// this package (see pkg/internal/jsonrt for what is asserted).
func TestJSONRoundTripAllTypes(t *testing.T) {
	jsonrt.Run(t, "pkg/harness/deepagents", []jsonrt.Case{
		{Key: "pkg/harness/deepagents.StartMessage", Type: reflect.TypeFor[StartMessage](), Fix: fixStart, Discriminators: map[string][]string{"Type": {"enabled", "adaptive", "disabled"}}},
		{Key: "pkg/harness/deepagents.ThinkingConfig", Type: reflect.TypeFor[ThinkingConfig](), Fix: func(v any) {
			// an absent type is not a valid member of the union
			if c := v.(*ThinkingConfig); c.Type == "" {
				c.Type = "enabled"
			}
		}, Discriminators: map[string][]string{"Type": {"enabled", "adaptive", "disabled"}}},
	})
}

// fixStart leaves PromptContent nil: when it is set, Marshal writes it as the
// "prompt" member in place of the string StartBase.Prompt and the default
// decoder cannot read an array into that string (the frame is only ever sent;
// the bridge side is TS). That branch is pinned by TestStartMessagePromptContentWire.
func fixStart(v any) {
	if m, ok := v.(*StartMessage); ok {
		m.PromptContent = nil
	}
}

func TestStartMessagePromptContentWire(t *testing.T) {
	m := StartMessage{PromptContent: &harnessutil.PromptContent{Parts: []harnessutil.PromptContentPart{{Type: "text", Text: "t1"}, {Type: "image", Data: "ZGF0YQ==", MediaType: "image/png"}}}}
	m.Prompt = "shadowed"
	b, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	var got struct {
		Prompt []harnessutil.PromptContentPart `json:"prompt"`
	}
	if err := json.Unmarshal(b, &got); err != nil || len(got.Prompt) != 2 || got.Prompt[0].Text != "t1" || got.Prompt[1].Data != "ZGF0YQ==" || got.Prompt[1].MediaType != "image/png" {
		t.Fatalf("prompt member is not the parts array: %s (err %v)", b, err)
	}
	if strings.Contains(string(b), "shadowed") {
		t.Fatalf("StartBase.Prompt string must not be written when PromptContent is set: %s", b)
	}
}
