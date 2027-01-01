package parallel

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/provider"
)

// TS: packages/parallel/src/parallel-decision-model.test.ts :: passes abort signals through unchanged
func TestTSPortParallelPassesCancellationToTheRequest(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	s, m, _ := r85toolsSetup(t, r85toolsFixture(t), 200)
	canceled, stop := context.WithCancel(ctx)
	stop()
	if _, err := m.DoDecide(canceled, r85toolsOptions()); err == nil {
		t.Fatal("expected the canceled context to fail the request")
	}
	if len(s.calls) != 0 {
		t.Fatalf("%d requests were sent with a canceled context", len(s.calls))
	}
	if _, err := m.DoDecide(ctx, r85toolsOptions()); err != nil {
		t.Fatal(err)
	}
}

// Pin of a known difference (ruling, 2027-01-01): Go drops credentials when a
// decision model is serialized and the restored model reads PARALLEL_API_KEY;
// TS keeps the resolved headers, so the TS case (x-api-key from the stored
// config) is not applicable.
func TestTSPortParallelSerializesAndRestores(t *testing.T) {
	t.Setenv("PARALLEL_API_KEY", "restored-key")
	s, m, _ := r85toolsSetup(t, r85toolsFixture(t), 200)
	serialized := m.Serialize()
	if serialized.ModelID != "fast" || serialized.Provider != "parallel.decision" {
		t.Fatalf("serialized = %+v", serialized)
	}
	encoded, _ := json.Marshal(serialized)
	var round provider.SerializedModel
	if err := json.Unmarshal(encoded, &round); err != nil {
		t.Fatal(err)
	}
	if _, ok := round.Config["APIKey"]; ok {
		t.Fatalf("credential serialized: %s", encoded)
	}
	restored, err := provider.DeserializeDecisionModel(round)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := restored.DoDecide(context.Background(), r85toolsOptions()); err != nil {
		t.Fatal(err)
	}
	if got := s.calls[0].headers.Get("x-api-key"); got != "restored-key" || s.calls[0].path != "/v1/decisions" || s.calls[0].headers.Get("x-provider") != "custom" {
		t.Fatalf("restored call = %+v", s.calls[0])
	}
}
