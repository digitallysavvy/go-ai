package vercel

// Ports of the remaining cases of
// packages/sandbox-vercel/src/vercel-legacy-sandbox-provider.test.ts against
// the in-memory fake API server (the rest are cited to legacy_provider_test.go
// and legacy_r5_test.go). The native sandbox mock's spies are the requests the
// fake records.

import (
	"context"
	"errors"
	"net/url"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/harness"
	"github.com/digitallysavvy/go-ai/pkg/providerutils"
)

// legacySandboxWithRoute is a wrapped sandbox whose route for port has the
// subdomain "sub" (TS: domain(port) returns https://sub.vercel.run).
func legacySandboxWithRoute(t *testing.T, f *fakeServer, name string, port int) *NetworkSession {
	t.Helper()
	sbx := newTestSandbox(t, f, name)
	sbx.routes = []sandboxRouteWire{{Port: port, Subdomain: "sub"}}
	return NewNetworkSession(sbx, false)
}

func TestTSVercelLegacyGetPortEndpoint(t *testing.T) {
	ctx := context.Background()
	// TS: packages/sandbox-vercel/src/vercel-legacy-sandbox-provider.test.ts :: createVercelSandbox (wrap existing) > getPortEndpoint > returns the value from sandbox.domain for https
	t.Run("returns the value from sandbox.domain for https", func(t *testing.T) {
		f := newFakeServer()
		defer f.Close()
		got, err := legacySandboxWithRoute(t, f, "sbx_ep1", 3000).GetPortEndpoint(ctx, harness.PortEndpointOptions{Port: 3000})
		if err != nil || got.URL != "https://sub.vercel.run/" {
			t.Fatalf("endpoint = %+v, err %v, want https://sub.vercel.run/", got, err)
		}
	})
	// TS: packages/sandbox-vercel/src/vercel-legacy-sandbox-provider.test.ts :: createVercelSandbox (wrap existing) > getPortEndpoint > upgrades ws to wss when domain is https
	t.Run("upgrades ws to wss when domain is https", func(t *testing.T) {
		f := newFakeServer()
		defer f.Close()
		got, err := legacySandboxWithRoute(t, f, "sbx_ep2", 4000).GetPortEndpoint(ctx, harness.PortEndpointOptions{Port: 4000, Protocol: harness.PortProtocolWS})
		if err != nil || got.URL != "wss://sub.vercel.run/" {
			t.Fatalf("endpoint = %+v, err %v, want wss://sub.vercel.run/", got, err)
		}
	})
	// TS: packages/sandbox-vercel/src/vercel-legacy-sandbox-provider.test.ts :: createVercelSandbox (wrap existing) > getPortEndpoint > throws when the requested port is not in the sandbox routes
	t.Run("throws when the requested port is not in the sandbox routes", func(t *testing.T) {
		f := newFakeServer()
		defer f.Close()
		_, err := legacySandboxWithRoute(t, f, "sbx_ep3", 4000).GetPortEndpoint(ctx, harness.PortEndpointOptions{Port: 9999})
		if err == nil || !strings.Contains(err.Error(), "Port 9999 is not exposed") {
			t.Fatalf("err = %v, want Port 9999 is not exposed", err)
		}
	})
	// TS: packages/sandbox-vercel/src/vercel-legacy-sandbox-provider.test.ts :: createVercelSandbox (wrap existing) > getPortEndpoint > keeps getPortUrl as a compatibility wrapper
	t.Run("keeps getPortUrl as a compatibility wrapper", func(t *testing.T) {
		f := newFakeServer()
		defer f.Close()
		got, err := legacySandboxWithRoute(t, f, "sbx_ep4", 4000).GetPortURL(ctx, harness.PortEndpointOptions{Port: 4000, Protocol: harness.PortProtocolWS})
		if err != nil || got != "wss://sub.vercel.run/" {
			t.Fatalf("url = %q, err %v, want wss://sub.vercel.run/", got, err)
		}
	})
}

// TS: packages/sandbox-vercel/src/vercel-legacy-sandbox-provider.test.ts :: createVercelSandbox (wrap existing) > setRequestTransformations > keeps transformations pending when the initial policy does not allow their host
func TestTSVercelLegacyKeepsTransformationsPendingWhenInitialPolicyDoesNotAllowTheirHost(t *testing.T) {
	f := newFakeServer()
	defer f.Close()
	client := NewAPIClient(f.URL(), testCreds())
	sbx, err := CreateSandbox(context.Background(), client, CreateParams{
		Runtime: "node24", NetworkPolicy: &NetworkPolicy{AllowList: []string{"registry.npmjs.org"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	session := NewNetworkSession(sbx, false)
	if err := session.SetRequestTransformations(context.Background(), []harness.RequestTransformation{legacyCredentialTransformation}); err != nil {
		t.Fatal(err)
	}
	if len(f.updateRequests) != 0 {
		t.Fatalf("update requests = %d, want 0 (the host is not allowed yet)", len(f.updateRequests))
	}
	if err := session.SetNetworkPolicy(context.Background(), harness.NetworkPolicy{Mode: harness.NetworkPolicyCustom, AllowedHosts: []string{"ai-gateway.vercel.sh"}}); err != nil {
		t.Fatal(err)
	}
	got := lastPolicy(t, f)
	rules, ok := got.AllowMap["ai-gateway.vercel.sh"]
	if len(got.AllowMap) != 1 || !ok || len(rules) != 1 || len(got.AllowList) != 0 || got.Subnets != nil {
		t.Fatalf("policy = %#v, want allow map with only ai-gateway.vercel.sh and its rules", got)
	}
}

func legacyCreds() Credentials {
	return Credentials{Token: "token_test", TeamID: "team_test", ProjectID: "prj_test"}
}

// TS: packages/sandbox-vercel/src/vercel-legacy-sandbox-provider.test.ts :: createVercelSandbox (create from scratch) > uses an image for a template without forwarding it to snapshot forks
func TestTSVercelLegacyUsesImageForTemplateWithoutForwardingItToSnapshotForks(t *testing.T) {
	ResetLegacySnapshotCache()
	defer ResetLegacySnapshotCache()
	f := newFakeServer()
	defer f.Close()
	p := NewLegacyProvider(LegacySettings{Credentials: testCreds(), BaseURL: f.URL(), Image: "vercel/sandbox/universal"})
	if _, err := p.CreateSession(context.Background(), harness.CreateSandboxSessionOptions{
		Identity: "template-test", OnFirstCreate: func(context.Context, providerutils.SandboxSession) error { return nil },
	}); err != nil {
		t.Fatal(err)
	}
	f.mu.Lock()
	made := append([]fakeSnapshot(nil), f.snapshots...)
	f.mu.Unlock()
	if len(f.createRequests) != 2 || len(made) != 1 {
		t.Fatalf("creates=%+v snapshots=%+v, want a template builder and a fork", f.createRequests, made)
	}
	builder, fork := f.createRequests[0], f.createRequests[1]
	if builder.Image != "vercel/sandbox/universal" {
		t.Fatalf("template builder = %+v, want the image", builder)
	}
	// TS expects the mock's 'snap_123'; the fake's own snapshot id is the same
	// derived snapshot.
	if fork.Source == nil || fork.Source.Type != "snapshot" || fork.Source.SnapshotID != made[0].ID || fork.Image != "" || fork.Runtime != "" {
		t.Fatalf("fork = %+v, want only the snapshot source", fork)
	}
}

// TS: packages/sandbox-vercel/src/vercel-legacy-sandbox-provider.test.ts :: createVercelSandbox (create from scratch) > does not add the legacy runtime when restoring a snapshot
func TestTSVercelLegacyDoesNotAddRuntimeWhenRestoringSnapshot(t *testing.T) {
	f := newFakeServer()
	defer f.Close()
	p := NewLegacyProvider(LegacySettings{Credentials: testCreds(), BaseURL: f.URL(), Source: &SnapshotSource{Type: "snapshot", SnapshotID: "snap_123"}})
	if _, err := p.CreateSession(context.Background(), harness.CreateSandboxSessionOptions{}); err != nil {
		t.Fatal(err)
	}
	req := f.createRequests[0]
	if req.Source == nil || req.Source.Type != "snapshot" || req.Source.SnapshotID != "snap_123" || req.Runtime != "" {
		t.Fatalf("create request = %+v", req)
	}
}

// TS: packages/sandbox-vercel/src/vercel-legacy-sandbox-provider.test.ts :: createVercelSandbox (create from scratch) > destroy stops before deleting owned sandboxes
func TestTSVercelLegacyDestroyStopsBeforeDeletingOwnedSandboxes(t *testing.T) {
	f := newFakeServer()
	defer f.Close()
	p := NewLegacyProvider(LegacySettings{Credentials: testCreds(), BaseURL: f.URL()})
	session, err := p.CreateSession(context.Background(), harness.CreateSandboxSessionOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if err := session.Destroy(context.Background()); err != nil {
		t.Fatal(err)
	}
	// The order of the calls: stop, then delete, one of each.
	var calls []string
	f.mu.Lock()
	for _, r := range f.requests {
		switch {
		case r.Method == "POST" && strings.HasSuffix(r.Path, "/stop"):
			calls = append(calls, "stop")
		case r.Method == "DELETE":
			calls = append(calls, "delete")
		}
	}
	f.mu.Unlock()
	if strings.Join(calls, ",") != "stop,delete" {
		t.Fatalf("calls = %v, want [stop delete]", calls)
	}
}

// TS: packages/sandbox-vercel/src/vercel-legacy-sandbox-provider.test.ts :: createVercelSandbox (create from scratch) > destroy deletes owned sandboxes even when stop fails
func TestTSVercelLegacyDestroyDeletesOwnedSandboxesEvenWhenStopFails(t *testing.T) {
	f := newFakeServer()
	defer f.Close()
	f.failStop = true
	p := NewLegacyProvider(LegacySettings{Credentials: testCreds(), BaseURL: f.URL()})
	session, err := p.CreateSession(context.Background(), harness.CreateSandboxSessionOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if err := session.Destroy(context.Background()); err != nil {
		t.Fatalf("destroy: %v", err)
	}
	if n := len(f.requestsTo("POST", "/stop")); n != 1 {
		t.Fatalf("stop requests = %d, want 1", n)
	}
	if n := len(f.requestsTo("DELETE", session.ID())); n != 1 {
		t.Fatalf("delete requests = %d, want 1", n)
	}
}

// TS: packages/sandbox-vercel/src/vercel-legacy-sandbox-provider.test.ts :: createVercelSandbox (create from scratch) > forwards credentials when resuming a named session
func TestTSVercelLegacyForwardsCredentialsWhenResumingNamedSession(t *testing.T) {
	f := newFakeServer()
	defer f.Close()
	newTestSandbox(t, f, "ai-sdk-harness-session-session-123")
	p := NewLegacyProvider(LegacySettings{Credentials: legacyCreds(), BaseURL: f.URL()})
	if _, err := p.ResumeSession(context.Background(), "session-123"); err != nil {
		t.Fatal(err)
	}
	// TS get() has no resume key: the lookup is a plain get. The abort
	// signal TS also forwards is the request context in Go (not asserted).
	if len(f.getRequests) != 1 || f.getRequests[0].Name != "ai-sdk-harness-session-session-123" || f.getRequests[0].Resume != "" {
		t.Fatalf("get requests = %+v", f.getRequests)
	}
	gets := f.requestsTo("GET", "/ai-sdk-harness-session-session-123")
	if len(gets) != 1 || gets[0].Authorization != "Bearer token_test" || !strings.Contains(gets[0].RawQuery, "teamId=team_test") {
		t.Fatalf("credentials not forwarded: %+v", gets)
	}
}

// TS: packages/sandbox-vercel/src/vercel-legacy-sandbox-provider.test.ts :: createVercelSandbox (create from scratch) > forwards credentials when polling for a template snapshot
func TestTSVercelLegacyForwardsCredentialsWhenPollingForTemplateSnapshot(t *testing.T) {
	ResetLegacySnapshotCache()
	defer ResetLegacySnapshotCache()
	f := newFakeServer()
	defer f.Close()
	// getOrCreate resolves to the existing template sandbox without calling
	// onCreate, so the snapshot is found by polling.
	newTestSandbox(t, f, "ai-sdk-harness-template-test")
	f.snapshots = []fakeSnapshot{{ID: "snap_123", Name: "ai-sdk-harness-template-test", Status: "created", CreationMethod: "manual"}}
	p := NewLegacyProvider(LegacySettings{Credentials: legacyCreds(), BaseURL: f.URL()})
	if _, err := p.CreateSession(context.Background(), harness.CreateSandboxSessionOptions{
		Identity: "template-test", OnFirstCreate: func(context.Context, providerutils.SandboxSession) error { return nil },
	}); err != nil {
		t.Fatal(err)
	}
	if len(f.snapshotListQueries) != 1 {
		t.Fatalf("snapshot list calls = %d, want 1", len(f.snapshotListQueries))
	}
	q := f.snapshotListQueries[0]
	// The list endpoint takes the project as `project`, the team as `teamId`
	// (see TestListSnapshotsUsesRealQueryAndStringCursor).
	if q.Get("name") != "ai-sdk-harness-template-test" || q.Get("sortOrder") != "desc" || q.Get("teamId") != "team_test" || q.Get("project") != "prj_test" {
		t.Fatalf("list query = %v", url.Values(q))
	}
	lists := f.requestsTo("GET", "/snapshots")
	if len(lists) != 1 || lists[0].Authorization != "Bearer token_test" {
		t.Fatalf("list requests = %+v", lists)
	}
}

// The Go equivalent of "reports the opaque missing-auth path failure as sandbox
// authentication" (that TS case injects a Node TypeError, see the TSV): the
// error for missing credentials carries the exact message, the provider id and
// the cause. Not a TS case directive.
func TestLegacyMissingCredentialsAuthErrorMessageAndCause(t *testing.T) {
	t.Setenv("VERCEL_OIDC_TOKEN", "")
	f := newFakeServer()
	defer f.Close()
	_, err := NewLegacyProvider(LegacySettings{BaseURL: f.URL()}).CreateSession(context.Background(), harness.CreateSandboxSessionOptions{})
	var authErr *harness.SandboxAuthenticationError
	if !errors.As(err, &authErr) {
		t.Fatalf("err = %T %v", err, err)
	}
	if authErr.Error() != vercelAuthMessage || authErr.SandboxProviderID != "vercel-sandbox" || errors.Unwrap(authErr) == nil {
		t.Fatalf("auth error = %+v", authErr)
	}
}
