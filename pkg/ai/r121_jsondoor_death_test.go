package ai_test

import (
	"context"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/ai"
	"github.com/digitallysavvy/go-ai/pkg/internal/faultcell"
	"github.com/digitallysavvy/go-ai/pkg/mcp"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/providers/bedrock"
	"github.com/digitallysavvy/go-ai/pkg/providers/openai"
	"github.com/digitallysavvy/go-ai/pkg/providerutils/jsonstr"
	"github.com/digitallysavvy/go-ai/pkg/testutil"
	"github.com/digitallysavvy/go-ai/pkg/workflow"
)

type vPtrRecv struct{ X any }

func (*vPtrRecv) MarshalJSON() ([]byte, error) { return []byte(`"m"`), nil }

func vSelf() any { p := new(any); *p = p; return p }

func vLong() any {
	v := vSelf()
	for i := 0; i < 10010; i++ {
		y := v
		v = &y
	}
	return v
}

func toolLoopModel() *testutil.MockLanguageModel {
	n := 0
	return &testutil.MockLanguageModel{ToolSupport: true, DoGenerateFunc: func(ctx context.Context, o *provider.GenerateOptions) (*types.GenerateResult, error) {
		n++
		if n == 1 {
			return &types.GenerateResult{FinishReason: types.FinishReasonToolCalls, ToolCalls: []types.ToolCall{{ID: "c1", ToolName: "t", Arguments: map[string]any{}}}}, nil
		}
		return &types.GenerateResult{Text: "done", FinishReason: types.FinishReasonStop}, nil
	}}
}

func genWithToolResult(t *testing.T, res any) {
	_, err := ai.GenerateText(context.Background(), ai.GenerateTextOptions{
		Model:  toolLoopModel(),
		Prompt: "x",
		Tools: []types.Tool{{Name: "t", Parameters: map[string]any{"type": "object"}, Execute: func(ctx context.Context, in map[string]any, o types.ToolExecutionOptions) (any, error) {
			return res, nil
		}}},
		StopWhen: []ai.StopCondition{ai.StepCountIs(3)},
	})
	t.Logf("err=%v", err)
}

func openaiWithToolParams(t *testing.T, params any) {
	m, err := openai.New(openai.Config{APIKey: "k", BaseURL: "http://127.0.0.1:1/v1"}).ChatModel("m")
	if err != nil {
		t.Fatal(err)
	}
	_, err = ai.GenerateText(context.Background(), ai.GenerateTextOptions{Model: m, Prompt: "x", MaxRetries: new(int),
		Tools: []types.Tool{{Name: "t", Parameters: params}}})
	t.Logf("err=%v", err)
}

func TestR121JSONDoorDeathCore(t *testing.T) {
	faultcell.RunAll(t, []faultcell.Cell{
		{Name: "jsonstr-Marshal-ptrrecv-by-value", Run: func(t *testing.T) {
			_, err := jsonstr.Marshal(map[string]any{"m": vPtrRecv{X: vSelf()}})
			t.Logf("err=%v", err)
		}},
		{Name: "jsonstr-Marshal-long-chain", Run: func(t *testing.T) {
			_, err := jsonstr.Marshal(vLong())
			t.Logf("err=%v", err)
		}},
		{Name: "GenerateText-toolresult-self", Run: func(t *testing.T) { genWithToolResult(t, vSelf()) }},
		{Name: "GenerateText-toolresult-ptrrecv", Run: func(t *testing.T) {
			genWithToolResult(t, map[string]any{"m": vPtrRecv{X: vSelf()}})
		}},
		{Name: "openai-toolparams-self", Run: func(t *testing.T) {
			openaiWithToolParams(t, map[string]any{"type": "object", "x": vSelf()})
		}},
		{Name: "openai-toolparams-ptrrecv", Run: func(t *testing.T) {
			openaiWithToolParams(t, map[string]any{"type": "object", "x": vPtrRecv{X: vSelf()}})
		}},
		{Name: "bedrock-Serialize-self", Run: func(t *testing.T) {
			p := bedrock.New(bedrock.Config{Region: "us-east-1", AWSAccessKeyID: "a", AWSSecretAccessKey: "b"})
			m, err := p.LanguageModelWithOptions("anthropic.claude-3", &bedrock.ModelOptions{AdditionalModelRequestFields: map[string]interface{}{"x": vSelf()}})
			if err != nil {
				t.Fatal(err)
			}
			t.Logf("%v", m.(interface {
				Serialize() provider.SerializedModel
			}).Serialize().Config != nil)
		}},
		{Name: "workflow-SerializableToolDef-via-jsonstr", Run: func(t *testing.T) {
			_, err := jsonstr.Marshal(workflow.SerializableToolDef{Parameters: map[string]interface{}{"x": vSelf()}})
			t.Logf("err=%v", err)
		}},
		{Name: "mcp-RegisterOAuthClient-jwks-self", Run: func(t *testing.T) {
			_, err := mcp.RegisterOAuthClientWithOptions(context.Background(), "https://auth.example.com", mcp.RegisterOAuthClientOptions{
				Metadata:       &mcp.OAuthAuthorizationServerMetadata{RegistrationEndpoint: "https://auth.example.com/register"},
				ClientMetadata: mcp.OAuthClientMetadata{RedirectURIs: []string{"https://app.example.com/cb"}, JWKS: vSelf()},
			})
			t.Logf("err=%v", err)
		}},
		{Name: "GenerateObjectInto-self-target", Run: func(t *testing.T) {
			m := &testutil.MockLanguageModel{StructuredSupport: true, DoGenerateFunc: func(ctx context.Context, o *provider.GenerateOptions) (*types.GenerateResult, error) {
				return &types.GenerateResult{Text: `{"a":1}`, FinishReason: types.FinishReasonStop}, nil
			}}
			var target any
			target = &target
			err := ai.GenerateObjectInto(context.Background(), ai.GenerateObjectOptions{Model: m, Prompt: "x", OutputMode: ai.ObjectModeNoSchema}, &target)
			t.Logf("err=%v", err)
		}},
	})
}
