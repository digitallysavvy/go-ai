package bridge

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/harness"
)

// A start frame built by hand with nil Tools must not send "tools":null: the
// TS bridge schema is z.array(...).optional(), which rejects null (v0.5.2
// omitted the member; b880a09eb made it "tools" so empty specs go out as []).
// nil is omitted, an empty non-nil slice is still [] (what the adapters send),
// and the member is omitted or [] through an embedding struct too.
func TestR112integStartBaseNilToolsNeverNull(t *testing.T) {
	type embedded struct {
		Type string `json:"type"`
		StartBase
		Extra string `json:"extra,omitempty"`
	}
	cases := []struct {
		name string
		v    any
		want string // "" = member absent
	}{
		{"nil", StartBase{Prompt: "p"}, ""},
		{"empty", StartBase{Prompt: "p", Tools: []harness.ToolSpec{}}, `"tools":[]`},
		{"embedded nil", embedded{Type: "start", StartBase: StartBase{Prompt: "p"}}, ""},
		{"embedded empty", embedded{Type: "start", StartBase: StartBase{Prompt: "p", Tools: []harness.ToolSpec{}}}, `"tools":[]`},
		{"one tool", StartBase{Prompt: "p", Tools: []harness.ToolSpec{{Name: "t"}}}, `"tools":[{`},
	}
	for _, c := range cases {
		b, err := json.Marshal(c.v)
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		s := string(b)
		if strings.Contains(s, `"tools":null`) {
			t.Errorf("%s: %s sends tools:null", c.name, s)
		}
		if c.want == "" && strings.Contains(s, `"tools"`) {
			t.Errorf("%s: %s, want no tools member", c.name, s)
		}
		if c.want != "" && !strings.Contains(s, c.want) {
			t.Errorf("%s: %s, want %s", c.name, s, c.want)
		}
	}
}
