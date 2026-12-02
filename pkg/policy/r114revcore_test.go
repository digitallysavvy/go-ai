package policy

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

type r114revcorePanicClient struct{}

func (r114revcorePanicClient) Evaluate(context.Context, string, any) (any, error) {
	panic("r114 policy engine panic")
}

// A policy engine that panics while deciding is a denial, not a crash and
// never an approval.
func TestR114revcorePolicyPanicFailsClosed(t *testing.T) {
	a := NewOPAPolicy(r114revcorePanicClient{}, OPAPolicyOptions{Path: "p"})
	res := a.Func()(types.ToolApprovalOptions{ToolCall: types.ToolCall{ToolName: "t"}})
	if res.Status != types.ToolApprovalStatusDenied {
		t.Fatalf("status = %q, want denied", res.Status)
	}
}

// The HTTP client sends no request for an input whose marshaler panics, and
// the approval is denied.
func TestR114revcoreHTTPPolicyMarshalPanicDenied(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		_, _ = w.Write([]byte(`{"result":{"type":"approved"}}`))
	}))
	defer srv.Close()
	client := HTTPPolicyClient(srv.URL)
	a := NewOPAPolicy(client, OPAPolicyOptions{Path: "p", ToInput: func(types.ToolApprovalOptions) any { return r113revcorePanicker{} }})
	res := a.Func()(types.ToolApprovalOptions{ToolCall: types.ToolCall{ToolName: "t"}})
	if res.Status != types.ToolApprovalStatusDenied || hits.Load() != 0 {
		t.Fatalf("status = %q hits = %d", res.Status, hits.Load())
	}
}

// The capability middleware drops every tool when the engine panics.
func TestR114revcoreCapabilityPanicDropsTools(t *testing.T) {
	mw := OPACapabilityMiddleware(r114revcorePanicClient{})
	params := &provider.GenerateOptions{Tools: []types.Tool{{Name: "a"}}}
	out, err := mw.TransformParams(context.Background(), "generate", params, nil)
	if err != nil || len(out.Tools) != 0 {
		t.Fatalf("tools = %v err = %v", out.Tools, err)
	}
}
