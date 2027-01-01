package workflow

import (
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
)

// A commit-step part has no UI chunk. ai.ToUIMessageChunk now rejects chunk
// types it does not know (ruling 33), so the workflow conversion must not
// pass this workflow-only type on.
func TestV060core13CommitStepHasNoUIChunk(t *testing.T) {
	chunk, ok := ToUIMessageChunk(ModelCallStreamPart{Type: ChunkTypeCommitStep, CommitAttemptID: "a"})
	if ok || chunk != nil {
		t.Fatalf("commit-step = %#v, %v; want no chunk", chunk, ok)
	}
}

// TS workflow toUIMessageChunk returns undefined for part types it does not
// know (its default branch), unlike ai's toUIMessageChunk, which throws.
func TestV060core13WorkflowUnknownPartTypeHasNoUIChunk(t *testing.T) {
	for _, typ := range []string{"model-call-start", "model-call-response-metadata", "model-call-end", "something-else"} {
		chunk, ok := ToUIMessageChunk(ModelCallStreamPart{Type: provider.ChunkType(typ)})
		if ok || chunk != nil {
			t.Fatalf("%s = %#v, %v; want no chunk", typ, chunk, ok)
		}
	}
}
