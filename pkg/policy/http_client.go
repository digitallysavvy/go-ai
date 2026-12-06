package policy

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"github.com/digitallysavvy/go-ai/pkg/internal/textdecode"
	"net/http"

	internalhttp "github.com/digitallysavvy/go-ai/pkg/internal/http"
	"net/url"
	"path"
	"strings"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/internal/fileutil"
	"github.com/digitallysavvy/go-ai/pkg/internal/guard"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	"github.com/digitallysavvy/go-ai/pkg/providerutils/jsonstr"
)

// maxPolicyResponseBytes caps the OPA REST API response body this client
// reads. The policy server is typically trusted/internal, but an unbounded
// io.ReadAll is the same memory-exhaustion hazard as any other inbound HTTP
// body (see pkg/mcp's OAuth response reads), so it gets the same limit
// pattern as pkg/internal/fileutil/download.go.
const maxPolicyResponseBytes = 1 << 20 // 1 MiB

// HTTPClientOptions configures HTTPPolicyClient.
type HTTPClientOptions struct {
	Headers map[string]string
	Timeout time.Duration
	Client  *http.Client
}

type httpPolicyClient struct {
	baseURL string
	headers map[string]string
	client  *http.Client
}

// HTTPPolicyClient constructs a client for the OPA REST API.
func HTTPPolicyClient(baseURL string, opts ...HTTPClientOptions) PolicyClient {
	cfg := HTTPClientOptions{}
	if len(opts) > 0 {
		cfg = opts[0]
	}
	client := cfg.Client
	if client == nil {
		if cfg.Timeout > 0 {
			client = &http.Client{Timeout: cfg.Timeout}
		} else {
			client = http.DefaultClient
		}
	}
	return &httpPolicyClient{baseURL: baseURL, headers: cfg.Headers, client: client}
}

func (c *httpPolicyClient) Evaluate(ctx context.Context, policyPath string, input any) (any, error) {
	payload, err := jsonstr.StdMarshal(map[string]any{"input": input})
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.evaluateURL(policyPath), bytes.NewReader(payload))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	for key, value := range c.headers {
		req.Header.Set(key, value)
	}
	resp, err := internalhttp.WithFetchRedirects(c.client).Do(req)
	if err != nil {
		return nil, err
	}
	var body []byte
	// The read of the caller's body is guarded too: a Read that panics must not
	// skip the Close below (the old defer closed the body while it unwound).
	readFault := guard.Call("policy evaluation", func() {
		body, err = fileutil.ReadResponseWithSizeLimit(resp, c.evaluateURL(policyPath), maxPolicyResponseBytes)
	})
	// The body belongs to the caller's http.Client: its Close is the caller's
	// code, a guarded call after the read, not a defer that would unwind with the
	// fault of the evaluation goroutine. A panic of it is the evaluation's fault
	// (a denial), as it was when it escaped the deferred call.
	closeFault := guard.Call("policy evaluation", func() { _ = resp.Body.Close() })
	if readFault != nil {
		return nil, readFault
	}
	if closeFault != nil {
		return nil, closeFault
	}
	if err != nil {
		return nil, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		// A typed API error (status, headers, body); the text is unchanged.
		return nil, providererrors.NewProviderError("opa", 0, "", fmt.Sprintf("OPA HTTP status %d: %s", resp.StatusCode, string(body)), internalhttp.StatusErrorFromRaw(resp, body))
	}
	// A member that appears twice takes its last value (encoding/json, as
	// JSON.parse in TS); OPA itself never emits duplicate members.
	var decoded any
	if err := json.Unmarshal([]byte(textdecode.UTF8(body)), &decoded); err != nil {
		return nil, err
	}
	if record, ok := decoded.(map[string]any); ok {
		// OPA answers an undefined decision (no rule matched) with `{}`: the
		// TS client returns the response's `result` field, undefined here,
		// which normalizes to not-applicable rather than a denial.
		return record["result"], nil
	}
	return decoded, nil
}

func (c *httpPolicyClient) evaluateURL(policyPath string) string {
	base, err := url.Parse(c.baseURL)
	if err != nil {
		return c.baseURL
	}
	if strings.Contains(base.Path, "/v1/data") {
		if policyPath != "" {
			base.Path = path.Join(base.Path, policyPath)
		}
		return base.String()
	}
	base.Path = path.Join(base.Path, "/v1/data", policyPath)
	return base.String()
}
