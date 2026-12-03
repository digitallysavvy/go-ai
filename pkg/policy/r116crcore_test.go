package policy

import (
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/internal/vboracle"
)

func TestR116crcoreSnapshotBoxedLadder(t *testing.T) {
	for _, rung := range []string{"boxN2", "arr2", "anon"} {
		v := vboracle.Ladder(rung, 40, 2)
		done := make(chan struct{})
		go func() { defer close(done); _, _ = snapshotPolicyInput(v) }()
		select {
		case <-done:
		case <-time.After(15 * time.Second):
			t.Fatalf("%s: snapshotPolicyInput did not finish", rung)
		}
	}
}
