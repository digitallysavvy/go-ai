package workflow

import "testing"

// A commit-step part has no UI chunk. ai.ToUIMessageChunk now rejects chunk
// types it does not know (ruling 33), so the workflow conversion must not
// pass this workflow-only type on.
func TestV060core13CommitStepHasNoUIChunk(t *testing.T) {
	chunk, ok := ToUIMessageChunk(ModelCallStreamPart{Type: ChunkTypeCommitStep, CommitAttemptID: "a"})
	if ok || chunk != nil {
		t.Fatalf("commit-step = %#v, %v; want no chunk", chunk, ok)
	}
}
