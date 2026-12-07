package anthropicaws

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"

	internalhttp "github.com/digitallysavvy/go-ai/pkg/internal/http"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

type restoreCapture struct{ urls, text []string }

func (c *restoreCapture) RoundTrip(r *http.Request) (*http.Response, error) {
	c.urls = append(c.urls, r.URL.String())
	var sb strings.Builder
	for k, v := range r.Header {
		sb.WriteString(k + ": " + strings.Join(v, ",") + "\n")
	}
	c.text = append(c.text, sb.String())
	return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": []string{"application/json"}}, Body: io.NopCloser(strings.NewReader(`{}`)), Request: r}, nil
}

// A restored anthropic-aws model computes its endpoint like New does (the stored
// base URL, else the regional AWS endpoint of the stored region) and never
// reaches the Anthropic API or ANTHROPIC_BASE_URL with the AWS key; with
// neither a base URL nor a region the restore fails.
func TestRestoredModelNeverInheritsTheAnthropicEndpoint(t *testing.T) {
	// Generated test fixture, not a credential.
	awsKey := "sk-" + "FAKE" + "anthropicawsrestorefixture"
	t.Setenv("ANTHROPIC_AWS_API_KEY", awsKey)
	t.Setenv("ANTHROPIC_BASE_URL", "https://anthropic-proxy.example.test/v1")
	t.Setenv("AWS_REGION", "")
	cap := &restoreCapture{}
	old := internalhttp.DefaultHTTPClient.Transport
	internalhttp.DefaultHTTPClient.Transport = cap
	defer func() { internalhttp.DefaultHTTPClient.Transport = old }()

	restore := func(cfg map[string]interface{}) (provider.LanguageModel, error) {
		return provider.DeserializeModel(provider.SerializedModel{Provider: "anthropic-aws.messages", ModelID: "claude-x", Config: cfg})
	}
	m, err := restore(map[string]interface{}{"region": "us-east-1"})
	if err != nil {
		t.Fatal(err)
	}
	_, _ = m.DoGenerate(context.Background(), &provider.GenerateOptions{Prompt: types.Prompt{Text: "hi"}})
	if len(cap.urls) != 1 || !strings.HasPrefix(cap.urls[0], "https://aws-external-anthropic.us-east-1.api.aws/v1/") {
		t.Fatalf("requests = %v, want one to the regional AWS endpoint", cap.urls)
	}
	if !strings.Contains(cap.text[0], awsKey) {
		t.Errorf("the AWS key was not sent to the AWS endpoint: %s", cap.text[0])
	}

	cap.urls, cap.text = nil, nil
	for _, cfg := range []map[string]interface{}{nil, {}, {"workspaceId": "w"}, {"region": "evil.example.com/#"}} {
		if m, err := restore(cfg); err == nil {
			_, _ = m.DoGenerate(context.Background(), &provider.GenerateOptions{Prompt: types.Prompt{Text: "hi"}})
			t.Errorf("restore from %v succeeded, want an error", cfg)
		}
	}
	if len(cap.urls) != 0 {
		t.Errorf("requests were sent: %v", cap.urls)
	}

	// A stored base URL is used as it is.
	m, err = restore(map[string]interface{}{"baseURL": "https://aws-own.example.test/v1"})
	if err != nil {
		t.Fatal(err)
	}
	_, _ = m.DoGenerate(context.Background(), &provider.GenerateOptions{Prompt: types.Prompt{Text: "hi"}})
	if len(cap.urls) != 1 || !strings.HasPrefix(cap.urls[0], "https://aws-own.example.test/v1/") {
		t.Errorf("requests = %v, want one to the stored base URL", cap.urls)
	}
}
