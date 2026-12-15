package providers_test

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"reflect"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// c4Fake answers every request with a minimal valid body, so that the
// warnings a provider returns can be read from the call result.
type c4Fake struct{ body string }

func (f c4Fake) RoundTrip(req *http.Request) (*http.Response, error) {
	if req.Body != nil {
		_, _ = io.Copy(io.Discard, req.Body)
	}
	return &http.Response{
		StatusCode: 200, Status: "200 OK", Proto: "HTTP/1.1", ProtoMajor: 1, ProtoMinor: 1,
		Header:  http.Header{"Content-Type": []string{"application/json"}},
		Body:    io.NopCloser(strings.NewReader(f.body)),
		Request: req,
	}, nil
}

const c4ResponsesBody = `{"id":"resp_1","object":"response","created_at":1,"status":"completed","model":"m","output":[],"usage":{"input_tokens":1,"output_tokens":1,"total_tokens":2}}`
const c4ChatBody = `{"id":"x","object":"chat.completion","created":1,"model":"m","choices":[{"index":0,"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}],"usage":{"prompt_tokens":1,"completion_tokens":1,"total_tokens":2}}`

func c4ToolFilePrompt(mediaType string, data types.FileData) types.Prompt {
	return types.Prompt{Messages: []types.Message{
		{Role: types.RoleUser, Content: []types.ContentPart{types.TextContent{Text: "hi"}}},
		{Role: types.RoleAssistant, Content: []types.ContentPart{types.ToolCallContent{ToolCallID: "c1", ToolName: "t", Input: "{}"}}},
		{Role: types.RoleTool, Content: []types.ContentPart{types.ToolResultContent{ToolCallID: "c1", ToolName: "t", Output: &types.ToolResultOutput{
			Type: types.ToolResultOutputContent, Content: []types.ToolResultContentBlock{types.FileContentBlock{MediaType: mediaType, FileData: data}},
		}}}},
	}}
}

// The warnings a provider gives for a tool-result file it cannot carry reach
// the call result (DoGenerate), for every provider that drops the part, with
// the exact text. Run against a fake that returns a valid response.
func TestCoverage4DroppedToolFileWarnsInTheResult(t *testing.T) {
	ref := types.FileData{Type: types.FileDataTypeReference, Reference: types.ProviderReference{"": "file-1"}}
	refWarn := []types.Warning{{Type: "other", Message: "unsupported tool content part type: file with data type: reference"}}
	rows := []struct {
		name string
		row  c3Row
		body string
		// want is nil where TS gives no warning either.
		want []types.Warning
	}{
		{"openresponses", c3Row{dir: "openresponses"}, c4ResponsesBody, refWarn},
		{"quiverai", c3Row{dir: "quiverai"}, c4ResponsesBody, refWarn},
		{"xai", c3Row{dir: "xai"}, c4ResponsesBody, refWarn},
		{"huggingface", c3Row{dir: "huggingface"}, strings.Replace(c4ResponsesBody, `"output":[]`, `"output":[],"tools":[],"temperature":1,"top_p":1`, 1), []types.Warning{{Type: "unsupported", Feature: "tool messages"}}},
		{"mistral", c3Row{dir: "mistral"}, c4ChatBody, []types.Warning{{Type: "other", Message: "Mistral supports only text, image and PDF tool result content. An unsupported content part was omitted."}}},
	}
	for _, r := range rows {
		t.Run(r.name, func(t *testing.T) {
			model, err := c3Build(r.row, &http.Client{Transport: c4Fake{body: r.body}})
			if err != nil {
				t.Fatal(err)
			}
			res, err := model.DoGenerate(context.Background(), &provider.GenerateOptions{Prompt: c4ToolFilePrompt("application/pdf", ref)})
			if err != nil {
				t.Fatalf("DoGenerate: %v", err)
			}
			if !reflect.DeepEqual(res.Warnings, r.want) {
				t.Fatalf("warnings = %#v\nwant       %#v", res.Warnings, r.want)
			}
		})
	}
}

// A warning the prompt converter raises reaches the result of OpenAI chat.
func TestCoverage4ConverterWarningReachesTheResult(t *testing.T) {
	prompt := types.Prompt{Messages: []types.Message{
		{Role: types.RoleUser, Content: []types.ContentPart{types.TextContent{Text: "hi"}}},
		{Role: types.RoleAssistant, Content: []types.ContentPart{types.ToolCallContent{ToolCallID: "c1", ToolName: "t", Input: "{}"}}},
		{Role: types.RoleTool, ProviderOptions: map[string]interface{}{"openai": map[string]interface{}{"name": "n"}}, Content: []types.ContentPart{
			types.ToolResultContent{ToolCallID: "c1", ToolName: "t", Output: &types.ToolResultOutput{Type: types.ToolResultOutputText, Value: "ok"}},
		}},
	}}
	model, err := c3Build(c3Row{dir: "openai", model: "ChatModel"}, &http.Client{Transport: c4Fake{body: c4ChatBody}})
	if err != nil {
		t.Fatal(err)
	}
	res, err := model.DoGenerate(context.Background(), &provider.GenerateOptions{Prompt: prompt})
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, w := range res.Warnings {
		if w.Type == "unsupported" && w.Feature == "message name on tool messages" {
			found = true
		}
	}
	if !found {
		t.Fatalf("warnings = %s", fmt.Sprint(res.Warnings))
	}
}
