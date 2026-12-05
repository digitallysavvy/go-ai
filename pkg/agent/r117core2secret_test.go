package agent

// Round 117 core2: a whitespace-only approval signing secret is a loud error
// at the start of every agent entry point, configured on the agent or passed
// per call, with zero model calls.

import (
	"context"
	"sync/atomic"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/testutil"
)

type r117c2AgentModel struct{ n atomic.Int32 }

func (m *r117c2AgentModel) SpecificationVersion() string   { return "v3" }
func (m *r117c2AgentModel) Provider() string               { return "r117" }
func (m *r117c2AgentModel) ModelID() string                { return "r117" }
func (m *r117c2AgentModel) SupportsTools() bool            { return true }
func (m *r117c2AgentModel) SupportsStructuredOutput() bool { return false }
func (m *r117c2AgentModel) SupportsImageInput() bool       { return false }
func (m *r117c2AgentModel) DoGenerate(context.Context, *provider.GenerateOptions) (*types.GenerateResult, error) {
	m.n.Add(1)
	return &types.GenerateResult{Text: "done", FinishReason: types.FinishReasonStop}, nil
}
func (m *r117c2AgentModel) DoStream(context.Context, *provider.GenerateOptions) (provider.TextStream, error) {
	m.n.Add(1)
	return testutil.NewMockTextStream([]provider.StreamChunk{
		{Type: provider.ChunkTypeText, Text: "done"},
		{Type: provider.ChunkTypeFinish, FinishReason: types.FinishReasonStop}}), nil
}

func TestR117core2WhitespaceApprovalSecret(t *testing.T) {
	secrets := []struct {
		s   []byte
		bad bool
	}{
		{nil, false}, {[]byte{}, false}, {[]byte("x"), false}, {[]byte(" x "), false},
		{[]byte(" "), true}, {[]byte("\t\n"), true}, {[]byte("   "), true},
	}
	for _, c := range secrets {
		for _, where := range []string{"agent", "preparecall"} {
			for _, entry := range []string{"Generate", "GenerateAgent", "Stream"} {
				m := &r117c2AgentModel{}
				cfg := AgentConfig{Model: m}
				call := AgentGenerateOptions{Prompt: "p"}
				if where == "agent" {
					cfg.ExperimentalToolApprovalSecret = c.s
				} else {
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
					_, err = a.Stream(context.Background(), AgentStreamOptions{AgentGenerateOptions: call})
				}
				if c.bad && err == nil {
					t.Errorf("%s/%s with secret %q: no error", where, entry, c.s)
				}
				if c.bad && m.n.Load() != 0 {
					t.Errorf("%s/%s with secret %q: the model was called", where, entry, c.s)
				}
				if !c.bad && err != nil {
					t.Errorf("%s/%s with secret %q: %v", where, entry, c.s, err)
				}
			}
		}
	}
}
