package gateway

import (
	"context"
	"errors"
	"io"
	"reflect"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
)

// Ported from packages/gateway/src/gateway-batch.test.ts. TS builds a
// GatewayBatch with a fixed config (base https://api.test.com, bearer
// test-token); Go reaches the same class through Provider.ExperimentalBatch
// over a fake transport. o11y headers come from the VERCEL_* environment, the
// AbortSignal is the caller's context, and a JS DOMException named
// AbortError / TimeoutError is context.Canceled / context.DeadlineExceeded
// returned by the transport while the caller's context is done.

func tsgwBatch(t *testing.T, rt *tsgwTransport) provider.BatchV4 {
	t.Helper()
	p := tsgwNew(t, Config{BaseURL: "https://api.test.com", APIKey: "test-token"}, rt)
	return p.ExperimentalBatch()
}

func tsgwBatchReq(id, model string) provider.BatchV4Request {
	return testBatchTextRequest(id, model)
}

func TestTSPortBatchStart(t *testing.T) {
	// TS: packages/gateway/src/gateway-batch.test.ts :: GatewayBatch > doStartBatch > should reject unsupported request types before sending a request
	t.Run("reject unsupported request types", func(t *testing.T) {
		rt := &tsgwTransport{}
		_, err := tsgwBatch(t, rt).DoStartBatch(context.Background(), provider.BatchV4StartOptions{
			Requests: []provider.BatchV4Request{{Type: provider.BatchRequestTypeImage, Image: &provider.ImageBatchV4Request{ID: "image-1"}}},
		})
		var ue *providererrors.UnsupportedFunctionalityError
		if !errors.As(err, &ue) || ue.Functionality != "batch request type: image" || len(rt.reqs) != 0 {
			t.Fatalf("err = %T %v, requests = %d", err, err, len(rt.reqs))
		}
	})
	// TS: packages/gateway/src/gateway-batch.test.ts :: GatewayBatch > doStartBatch > should fail before sending a request when models are mixed
	t.Run("fail when models are mixed", func(t *testing.T) {
		rt := &tsgwTransport{}
		_, err := tsgwBatch(t, rt).DoStartBatch(context.Background(), provider.BatchV4StartOptions{
			Requests: []provider.BatchV4Request{tsgwBatchReq("req-1", "test-model-1"), tsgwBatchReq("req-2", "test-model-2")},
		})
		var ia *providererrors.InvalidArgumentError
		const want = `The AI Gateway Batch API requires all requests in a batch to use the same model. Found "test-model-1" and "test-model-2".`
		if !errors.As(err, &ia) || ia.Field != "requests" || ia.Message != want || len(rt.reqs) != 0 {
			t.Fatalf("err = %T %v, requests = %d", err, err, len(rt.reqs))
		}
	})
	// TS: packages/gateway/src/gateway-batch.test.ts :: GatewayBatch > doStartBatch > should send the shared request model in the model header
	t.Run("shared request model in the model header", func(t *testing.T) {
		t.Setenv("VERCEL_DEPLOYMENT_ID", "dpl_123")
		rt := &tsgwTransport{body: `{"batchId":"job_123","status":"pending","warnings":[]}`}
		_, err := tsgwBatch(t, rt).DoStartBatch(context.Background(), provider.BatchV4StartOptions{
			Requests: []provider.BatchV4Request{tsgwBatchReq("req-1", "test-model-1"), tsgwBatchReq("req-2", "test-model-1")},
			Headers:  map[string]string{"Custom-Header": "batch-value"},
		})
		if err != nil {
			t.Fatal(err)
		}
		h := rt.last(t).Header
		if h.Get("Authorization") != "Bearer test-token" || h.Get("Ai-Gateway-Auth-Method") != "api-key" || h.Get("Ai-Model-Id") != "test-model-1" ||
			h.Get("Ai-O11y-Deployment-Id") != "dpl_123" || h.Get("Custom-Header") != "batch-value" || h.Get("Idempotency-Key") != "" {
			t.Fatalf("headers = %v", h)
		}
	})
}

// tsgwKeptCancel: the HTTP client wraps a transport error (url.Error), so JS identity (toBe) becomes
// errors.Is on the original; the error must not have been turned into a gateway error.
func tsgwKeptCancel(err, orig error) bool {
	var ge interface{ GatewayErrorMarker() }
	return errors.Is(err, orig) && !errors.As(err, &ge)
}

func tsgwAbortCtx() (context.Context, context.CancelFunc) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	return ctx, cancel
}

func TestTSPortBatchAbortStart(t *testing.T) {
	// TS: packages/gateway/src/gateway-batch.test.ts :: GatewayBatch > doStartBatch > should preserve an AbortError instead of converting it to a retryable gateway error
	ctx, cancel := tsgwAbortCtx()
	defer cancel()
	rt := &tsgwTransport{err: context.Canceled}
	_, err := tsgwBatch(t, rt).DoStartBatch(ctx, provider.BatchV4StartOptions{Requests: []provider.BatchV4Request{tsgwBatchReq("req-1", "test-model-1")}})
	if !tsgwKeptCancel(err, context.Canceled) {
		t.Fatalf("err = %T %v, want context.Canceled unwrapped by a gateway error", err, err)
	}
}

func TestTSPortBatchAbortStatus(t *testing.T) {
	// TS: packages/gateway/src/gateway-batch.test.ts :: GatewayBatch > doGetBatchStatus > should preserve an AbortError instead of converting it to a retryable gateway error
	ctx, cancel := tsgwAbortCtx()
	defer cancel()
	_, err := tsgwBatch(t, &tsgwTransport{err: context.Canceled}).DoGetBatchStatus(ctx, provider.BatchV4OperationOptions{BatchID: "job_123"})
	if !tsgwKeptCancel(err, context.Canceled) {
		t.Fatalf("err = %T %v, want context.Canceled unwrapped by a gateway error", err, err)
	}
}

func TestTSPortBatchAbortResults(t *testing.T) {
	// TS: packages/gateway/src/gateway-batch.test.ts :: GatewayBatch > doGetBatchResults > should preserve an AbortError instead of converting it to a retryable gateway error
	ctx, cancel := tsgwAbortCtx()
	defer cancel()
	_, err := tsgwBatch(t, &tsgwTransport{err: context.Canceled}).DoGetBatchResults(ctx, provider.BatchV4OperationOptions{BatchID: "job_123"})
	if !tsgwKeptCancel(err, context.Canceled) {
		t.Fatalf("err = %T %v, want context.Canceled unwrapped by a gateway error", err, err)
	}
}

func TestTSPortBatchCancelAcknowledge(t *testing.T) {
	type ctxKey struct{}
	// TS: packages/gateway/src/gateway-batch.test.ts :: GatewayBatch > doCancelBatch > should acknowledge cancellation without treating %s as a cancellation result
	for _, c := range [][2]string{{"pending", "cancel_requested"}, {"completed", "completed"}, {"failed", "cancelled"}} {
		t.Run(c[0], func(t *testing.T) {
			t.Setenv("VERCEL_DEPLOYMENT_ID", "dpl_123")
			rt := &tsgwTransport{body: `{"batchId":"job_123","status":"` + c[0] + `","providerMetadata":{"gateway":{"asyncJob":{"jobId":"job_123","status":"` + c[1] + `"}}}}`}
			ctx := context.WithValue(context.Background(), ctxKey{}, "signal")
			res, err := tsgwBatch(t, rt).(provider.BatchV4Canceller).DoCancelBatch(ctx, provider.BatchV4OperationOptions{BatchID: "job_123", Headers: map[string]string{"custom-header": "cancel-value"}})
			if err != nil {
				t.Fatal(err)
			}
			want := map[string]interface{}{"gateway": map[string]interface{}{"asyncJob": map[string]interface{}{"jobId": "job_123", "status": c[1]}}}
			if !reflect.DeepEqual(res.ProviderMetadata, want) {
				t.Fatalf("providerMetadata = %#v", res.ProviderMetadata)
			}
			if len(rt.reqs) != 1 {
				t.Fatalf("requests = %d", len(rt.reqs))
			}
			r := rt.last(t)
			b, _ := io.ReadAll(r.Body)
			if string(b) != `{"batchId":"job_123"}` {
				t.Fatalf("body = %s", b)
			}
			h := r.Header
			if h.Get("Authorization") != "Bearer test-token" || h.Get("Ai-Gateway-Auth-Method") != "api-key" || h.Get("Ai-O11y-Deployment-Id") != "dpl_123" || h.Get("Custom-Header") != "cancel-value" || h.Get("Ai-Model-Id") != "" {
				t.Fatalf("headers = %v", h)
			}
			if r.Context().Value(ctxKey{}) != "signal" {
				t.Fatal("the request context is not the caller's (TS signal identity)")
			}
		})
	}
}

func TestTSPortBatchCancelPreservesAbortTimeout(t *testing.T) {
	// TS: packages/gateway/src/gateway-batch.test.ts :: GatewayBatch > doCancelBatch > should preserve %s without wrapping or retrying it
	for _, name := range []string{"AbortError", "TimeoutError"} {
		t.Run(name, func(t *testing.T) {
			ctx, cancel, e := tsgwCanceled(name)
			defer cancel()
			rt := &tsgwTransport{err: e}
			_, err := tsgwBatch(t, rt).(provider.BatchV4Canceller).DoCancelBatch(ctx, provider.BatchV4OperationOptions{BatchID: "job_123"})
			if !tsgwKeptCancel(err, e) || len(rt.reqs) != 1 {
				t.Fatalf("err = %T %v, requests = %d, want the original error after one attempt", err, err, len(rt.reqs))
			}
		})
	}
}
