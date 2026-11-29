package vercel

import (
	"context"
	"testing"
)

// @vercel/sandbox 3.9.0 Sandbox.getOrCreate tests `!params?.name`: an explicit
// empty name takes the create path (no get-by-"" request), and create still
// sends "name":"" on the wire.
func TestR100toolsaGetOrCreateEmptyNameCreatesWithoutGet(t *testing.T) {
	f := newFakeServer()
	defer f.Close()
	client := NewAPIClient(f.URL(), testCreds())
	created := 0
	_, err := GetOrCreateSandbox(context.Background(), client,
		CreateParams{Runtime: "node24", Name: "", NameSet: true},
		func(context.Context, *Sandbox) error { created++; return nil })
	if err != nil {
		t.Fatal(err)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.getRequests) != 0 {
		t.Fatalf("get requests = %v, want none for an empty name", f.getRequests)
	}
	if created != 1 || len(f.createRequests) != 1 || !f.createRequests[0].NameSet || f.createRequests[0].Name != "" {
		t.Fatalf("created=%d requests=%+v, want one create with name \"\" on the wire", created, f.createRequests)
	}
}
