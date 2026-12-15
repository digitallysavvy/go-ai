package xai

import "testing"

// TS: packages/google-vertex/src/xai/google-vertex-xai-provider-node.test.ts :: google-vertex-xai-provider-node > should export default googleVertexXai instance
//
// Added with the default instance GoogleVertexXai (previously missing; the
// failing test was committed first under the tsportred tag).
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
