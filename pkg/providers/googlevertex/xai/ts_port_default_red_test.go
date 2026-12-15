//go:build tsportred

package xai

import "testing"

// TS: packages/google-vertex/src/xai/google-vertex-xai-provider-node.test.ts :: google-vertex-xai-provider-node > should export default googleVertexXai instance
//
// FAILS before the fix: the Go xai package exports no default provider
// instance (TS exports googleVertexXai; the anthropic package exports
// GoogleVertexAnthropic and the MaaS package VertexMaaS).
func TestTSPortXaiNodeDefaultInstance(t *testing.T) {
	if GoogleVertexXai == nil {
		t.Fatal("expected default provider")
	}
	if GoogleVertexXai.Name() != "googleVertex.xai" {
		t.Fatalf("Name() = %q", GoogleVertexXai.Name())
	}
}

// TS: packages/google-vertex/src/xai/edge/google-vertex-xai-provider-edge.test.ts :: google-vertex-xai-provider-edge > should export default googleVertexXai instance
func TestTSPortXaiEdgeDefaultInstance(t *testing.T) {
	if GoogleVertexXai == nil {
		t.Fatal("expected default provider")
	}
}
