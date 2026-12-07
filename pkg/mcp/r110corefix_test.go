package mcp

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestR110corefixMCPEventWithoutDataReadsBack(t *testing.T) {
	in := MCPEvent{EventID: "e", Name: "n", Timestamp: "2026-01-02T03:04:05Z"}
	b, err := json.Marshal(in)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), `"data":{}`) {
		t.Fatalf("nil Data written as %s, want an empty object", b)
	}
	var out MCPEvent
	if err := json.Unmarshal(b, &out); err != nil {
		t.Fatalf("own output rejected: %v", err)
	}
	if out.EventID != "e" || len(out.Data) != 0 {
		t.Errorf("got %+v", out)
	}
}
