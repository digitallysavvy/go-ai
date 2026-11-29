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

// @vercel/sandbox 3.9.0 updateSandbox sends `timeout: params.timeout` and
// `ports: params.ports` whenever they are defined: an explicit 0 timeout and
// an explicit empty port list reach the PATCH body, while absent ones do not.
func TestR100toolsaUpdateSendsExplicitZeroTimeoutAndEmptyPorts(t *testing.T) {
	f := newFakeServer()
	defer f.Close()
	sbx := newTestSandbox(t, f, "sbx_update_zero")
	zero := int64(0)
	if err := sbx.Update(context.Background(), UpdateParams{TimeoutMs: &zero, Ports: []int{}}); err != nil {
		t.Fatal(err)
	}
	if err := sbx.Update(context.Background(), UpdateParams{}); err != nil {
		t.Fatal(err)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.updateRequests) != 2 {
		t.Fatalf("update requests = %d, want 2", len(f.updateRequests))
	}
	first, second := f.updateRequests[0].Req, f.updateRequests[1].Req
	if first.Timeout == nil || *first.Timeout != 0 || first.Ports == nil || len(first.Ports) != 0 {
		t.Fatalf("explicit zero/empty not sent: %+v", first)
	}
	if second.Timeout != nil || second.Ports != nil {
		t.Fatalf("absent timeout/ports were sent: %+v", second)
	}
}
