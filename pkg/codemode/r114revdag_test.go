package codemode

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

type r114revdagStr string
type r114revdagMarsh struct{}

func (r114revdagMarsh) MarshalJSON() ([]byte, error) { return []byte(`"code-mode-interrupt"`), nil }

// The "type" prefilter (r113dag) must keep every map whose "type" ENCODES as
// the interrupt type, whatever the Go type that holds it.
func TestR114revdagInterruptTypeValueKeepsEveryEncoding(t *testing.T) {
	tools := ToolSet{"connection": {
		Name:       "connection",
		Parameters: map[string]interface{}{"type": "object"},
		Execute: func(ctx context.Context, input map[string]interface{}, opts types.ToolExecutionOptions) (interface{}, error) {
			return nil, RequestCodeModeInterrupt(InterruptPayload{"kind": "connection-auth"})
		},
	}}
	pending, err := RunCodeMode(context.Background(), RunInput{JS: "return await tools.connection({});", Tools: tools})
	if err != nil {
		t.Fatal(err)
	}
	b, _ := json.Marshal(pending)
	var base map[string]interface{}
	if err := json.Unmarshal(b, &base); err != nil {
		t.Fatal(err)
	}
	s := "code-mode-interrupt"
	for name, c := range map[string]struct {
		set  func(m map[string]interface{})
		want bool
	}{
		"plain":      {func(m map[string]interface{}) {}, true},
		"named":      {func(m map[string]interface{}) { m["type"] = r114revdagStr(s) }, true},
		"marshaler":  {func(m map[string]interface{}) { m["type"] = r114revdagMarsh{} }, true},
		"pointer":    {func(m map[string]interface{}) { m["type"] = &s }, true},
		"rawmsg":     {func(m map[string]interface{}) { m["type"] = json.RawMessage(`"code-mode-interrupt"`) }, true},
		"other case": {func(m map[string]interface{}) { delete(m, "type"); m["TYPE"] = s }, true},
		"missing":    {func(m map[string]interface{}) { delete(m, "type") }, false},
		"wrong":      {func(m map[string]interface{}) { m["type"] = "x" }, false},
		"number":     {func(m map[string]interface{}) { m["type"] = 1.0 }, false},
	} {
		m := map[string]interface{}{}
		for k, v := range base {
			m[k] = v
		}
		c.set(m)
		if got := IsCodeModeInterrupt(m); got != c.want {
			t.Errorf("%s: IsCodeModeInterrupt = %v, want %v", name, got, c.want)
		}
	}
}
