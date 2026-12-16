package gateway

import (
	"context"
	"testing"
)

// Ported from packages/gateway/src/vercel-environment.test.ts. TS reads the
// request id from the Vercel request context stored on globalThis under
// Symbol.for('@vercel/request-context'); the Go twin reads the x-vercel-id
// value a caller puts in the request context (gatewayRequestID, shown by
// GetO11yHeaders(ctx).RequestID).

type tsgwCtxKey = string

func TestTSPortVercelRequestID(t *testing.T) {
	// TS: packages/gateway/src/vercel-environment.test.ts :: getVercelRequestId > should get request ID from request headers when available
	t.Run("request id from request headers", func(t *testing.T) {
		ctx := context.WithValue(context.Background(), tsgwCtxKey("x-vercel-id"), "req_1234567890abcdef") //nolint:staticcheck // SA1029: the product reads the request id under the plain string key "x-vercel-id" (gateway/provider.go)
		if got := GetO11yHeaders(ctx).RequestID; got != "req_1234567890abcdef" {
			t.Fatalf("RequestID = %q", got)
		}
		h := map[string]string{}
		AddO11yHeaders(h, GetO11yHeaders(ctx))
		if h["ai-o11y-request-id"] != "req_1234567890abcdef" {
			t.Fatalf("headers = %v", h)
		}
	})
	// TS: packages/gateway/src/vercel-environment.test.ts :: getVercelRequestId > should return undefined when request ID header is not available
	t.Run("request id header not available", func(t *testing.T) {
		if got := GetO11yHeaders(context.Background()).RequestID; got != "" {
			t.Fatalf("RequestID = %q", got)
		}
	})
	// TS: packages/gateway/src/vercel-environment.test.ts :: getVercelRequestId > should return undefined when no headers are available
	t.Run("no headers available", func(t *testing.T) {
		ctx := context.WithValue(context.Background(), tsgwCtxKey("x-vercel-id"), 42) //nolint:staticcheck // SA1029: the product reads the request id under the plain string key "x-vercel-id" (gateway/provider.go)
		if got := GetO11yHeaders(ctx).RequestID; got != "" {
			t.Fatalf("RequestID = %q", got)
		}
	})
	// TS: packages/gateway/src/vercel-environment.test.ts :: getVercelRequestId > should handle missing request context gracefully
	t.Run("missing request context", func(t *testing.T) {
		//nolint:staticcheck // the nil context is the input
		if got := GetO11yHeaders(nil).RequestID; got != "" { //lint:ignore SA1012 nil context is the TS input (no request context)
			t.Fatalf("RequestID = %q", got)
		}
	})
}
