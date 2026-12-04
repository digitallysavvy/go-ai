package agent

// Round 118 core: the whitespace-only approval secret check over every entry
// point x every place the secret can be set (cross product). Round 117 covered
// Generate / GenerateAgent / Stream with the secret on the agent or on
// PrepareCall; this adds Execute / ExecuteWithMessages.
// Contract: a whitespace-only secret is an error with zero model calls; nil /
// empty / non-blank secrets are not an error.

import (
	"context"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

func TestR118coreWhitespaceApprovalSecretCross(t *testing.T) {
	secrets := []struct {
		s   []byte
		bad bool
	}{
		{nil, false}, {[]byte{}, false}, {[]byte("x"), false}, {[]byte(" x "), false},
		{[]byte(" "), true}, {[]byte("\t"), true}, {[]byte("\n"), true}, {[]byte(" \t\r\n "), true}, {[]byte("\v\f"), true},
	}
	for _, c := range secrets {
		for _, where := range []string{"agent", "preparecall"} {
			for _, entry := range []string{"Generate", "GenerateAgent", "Stream", "Execute", "ExecuteWithMessages"} {
				m := &r117c2AgentModel{}
				cfg := AgentConfig{Model: m}
				call := AgentGenerateOptions{Prompt: "p"}
				switch where {
				case "agent":
					cfg.ExperimentalToolApprovalSecret = c.s
				case "preparecall":
					cfg.PrepareCall = func(_ context.Context, pc PrepareCallConfig) PrepareCallConfig {
						pc.ExperimentalToolApprovalSecret = c.s
						return pc
					}
				}
				a := NewToolLoopAgent(cfg)
				var err error
				switch entry {
				case "Generate":
					_, err = a.Generate(context.Background(), call)
				case "GenerateAgent":
					_, err = a.GenerateAgent(context.Background(), call)
				case "Stream":
					var r interface{ ReadAll() (string, error) }
					res, serr := a.Stream(context.Background(), AgentStreamOptions{AgentGenerateOptions: call})
					err = serr
					if serr == nil {
						r = res
						_, err = r.ReadAll()
					}
				case "Execute":
					_, err = a.Execute(context.Background(), "p")
				case "ExecuteWithMessages":
					_, err = a.ExecuteWithMessages(context.Background(), []types.Message{{Role: types.RoleUser, Content: []types.ContentPart{types.TextContent{Text: "p"}}}})
				}
				name := where + "/" + entry
				if c.bad && err == nil {
					t.Errorf("%s with secret %q: no error", name, c.s)
				}
				if c.bad && m.n.Load() != 0 {
					t.Errorf("%s with secret %q: the model was called", name, c.s)
				}
				if !c.bad && err != nil {
					t.Errorf("%s with secret %q: %v", name, c.s, err)
				}
			}
		}
	}
}
