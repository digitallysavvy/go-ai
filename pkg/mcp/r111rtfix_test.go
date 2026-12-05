package mcp

import (
	"encoding/json"
	"testing"
)

// r111rtfix CR-4: an empty events/list result is written as {"events":[]} and
// read back, not written as null and rejected.
func TestR111rtfixListEventsResultZeroRoundTrips(t *testing.T) {
	b, err := json.Marshal(ListEventsResult{})
	if err != nil {
		t.Fatal(err)
	}
	if string(b) != `{"events":[]}` {
		t.Fatalf("got %s", b)
	}
	var r ListEventsResult
	if err := json.Unmarshal(b, &r); err != nil {
		t.Fatal(err)
	}
}
