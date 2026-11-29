package local

import (
	"context"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/harness"
	"github.com/digitallysavvy/go-ai/pkg/providerutils"
)

// Run ignores Stdin (SandboxProcessOptions docs): a command reading stdin sees
// EOF instead of waiting on a pipe nobody closes.
func TestR100toolsaRunIgnoresStdin(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	s, err := newTestProvider(t).CreateSession(ctx, harness.CreateSandboxSessionOptions{SessionID: "stdin"})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Destroy(context.Background()) //nolint:errcheck
	for _, limit := range []int64{0, 100} {
		res, err := s.Run(ctx, providerutils.SandboxProcessOptions{Command: "cat; echo eof", Stdin: true, MaxOutputLength: limit})
		if err != nil || res.ExitCode != 0 || res.Stdout != "eof\n" {
			t.Fatalf("limit %d: res=%+v err=%v", limit, res, err)
		}
	}
}
