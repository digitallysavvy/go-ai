package vercel

// Ports of packages/sandbox-vercel/src/vercel-sandbox.test.ts against the
// in-memory fake API server: the native @vercel/sandbox mocks (create, get,
// getOrCreate, Snapshot.list) become the requests the fake receives. Go idiom
// differences: an error value for a throw, a context for AbortSignal, the
// sandbox name the server reports for the mock's name 'sbx_harness'.

import (
	"context"
	"encoding/json"
	"errors"
	"regexp"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/providerutils"
)

// TS: packages/sandbox-vercel/src/vercel-sandbox.test.ts :: new Vercel sandbox sessions > adapts basic and network sessions with explicit native lifecycle
func TestTSVercelSandboxAdaptsBasicAndNetworkSessionsWithExplicitNativeLifecycle(t *testing.T) {
	f := newFakeServer()
	defer f.Close()
	sbx := newTestSandbox(t, f, "sbx_harness")
	basic := SessionFromNativeSandbox(sbx)
	// TS `'stop' in basic` is false: the basic session has no lifecycle.
	if _, ok := basic.(interface{ Stop(context.Context) error }); ok {
		t.Fatal("the basic session must not have Stop")
	}
	if _, ok := basic.(interface{ Destroy(context.Context) error }); ok {
		t.Fatal("the basic session must not have Destroy")
	}
	adapted := NetworkSessionFromNativeSandbox(sbx)
	ctx := context.Background()
	if err := adapted.Stop(ctx); err != nil {
		t.Fatal(err)
	}
	if err := adapted.Destroy(ctx); err != nil {
		t.Fatal(err)
	}
	if n := len(f.requestsTo("POST", "/stop")); n != 2 {
		t.Fatalf("stop requests = %d, want 2 (stop, then destroy's stop)", n)
	}
	if n := len(f.requestsTo("DELETE", "/sbx_harness")); n != 1 {
		t.Fatalf("delete requests = %d, want 1", n)
	}
}

// TS: packages/sandbox-vercel/src/vercel-sandbox.test.ts :: new Vercel sandbox sessions > creates a newly named sandbox without looking up that ID
func TestTSVercelSandboxCreatesNewlyNamedSandboxWithoutLookup(t *testing.T) {
	f := newFakeServer()
	defer f.Close()
	session, err := CreateNetworkSandboxSession(context.Background(), CreateSessionOptions{
		Credentials: testCreds(), BaseURL: f.URL(), SandboxID: "live-session", Runtime: "node24",
	})
	if err != nil {
		t.Fatal(err)
	}
	// TS expects the mock's name 'sbx_harness'; the fake reports the name it
	// was asked to create.
	if session.ID() != "live-session" {
		t.Fatalf("id = %q, want live-session", session.ID())
	}
	if len(f.createRequests) != 1 || f.createRequests[0].Name != "live-session" || f.createRequests[0].Runtime != "node24" {
		t.Fatalf("create requests = %+v", f.createRequests)
	}
	// get and getOrCreate (a get, then a create) were not called, nor was a
	// template built.
	if len(f.getRequests) != 0 || f.listSnapshots != 0 || f.snapshotReqs != 0 {
		t.Fatalf("lookups: gets=%v lists=%d snapshots=%d", f.getRequests, f.listSnapshots, f.snapshotReqs)
	}
}

// TS: packages/sandbox-vercel/src/vercel-sandbox.test.ts :: new Vercel sandbox sessions > preserves native names and rejects a conflicting sandboxId
func TestTSVercelSandboxPreservesNativeNamesAndRejectsConflictingSandboxID(t *testing.T) {
	f := newFakeServer()
	defer f.Close()
	ctx := context.Background()
	if _, err := CreateNetworkSandboxSession(ctx, CreateSessionOptions{
		Credentials: testCreds(), BaseURL: f.URL(), Name: "same-name", SandboxID: "same-name",
	}); err != nil {
		t.Fatal(err)
	}
	if len(f.createRequests) != 1 || f.createRequests[0].Name != "same-name" {
		t.Fatalf("create requests = %+v", f.createRequests)
	}
	_, err := CreateNetworkSandboxSession(ctx, CreateSessionOptions{
		Credentials: testCreds(), BaseURL: f.URL(), Name: "native-name", SandboxID: "other-name",
	})
	if err == nil || !strings.Contains(err.Error(), "sandboxId and name must match") {
		t.Fatalf("err = %v, want sandboxId and name must match", err)
	}
	if len(f.createRequests) != 1 {
		t.Fatalf("a conflicting name created a sandbox: %+v", f.createRequests)
	}
}

// TS: packages/sandbox-vercel/src/vercel-sandbox.test.ts :: new Vercel sandbox sessions > surfaces native duplicate-name failures without a preflight lookup
func TestTSVercelSandboxSurfacesNativeDuplicateNameFailureWithoutPreflightLookup(t *testing.T) {
	f := newFakeServer()
	defer f.Close()
	newTestSandbox(t, f, "already-exists") // a running sandbox of that name
	_, err := CreateNetworkSandboxSession(context.Background(), CreateSessionOptions{
		Credentials: testCreds(), BaseURL: f.URL(), SandboxID: "already-exists",
	})
	// TS rejects with the very error object the native create threw; Go has
	// no identity of a re-created error, so the API error's status, code and
	// message are asserted.
	var apiErr *APIError
	if !errors.As(err, &apiErr) || apiErr.StatusCode != 409 || apiErr.Code != "already_exists" || !strings.Contains(apiErr.Message, "sandbox name already exists") {
		t.Fatalf("err = %#v, want the 409 duplicate-name API error", err)
	}
	if len(f.getRequests) != 0 || f.listSnapshots != 0 {
		t.Fatalf("preflight lookup: gets=%v lists=%d", f.getRequests, f.listSnapshots)
	}
}

// TS: packages/sandbox-vercel/src/vercel-sandbox.test.ts :: new Vercel sandbox sessions > reattaches to a running or stopped named sandbox without creating one
func TestTSVercelSandboxReattachesToRunningOrStoppedNamedSandbox(t *testing.T) {
	f := newFakeServer()
	defer f.Close()
	newTestSandbox(t, f, "sbx_harness")
	creates := len(f.createRequests)
	creds := Credentials{Token: "token", TeamID: "team", ProjectID: "project"}
	for _, state := range []string{"running", "stopped"} {
		f.mu.Lock()
		f.byName["sbx_harness"].stopped = state == "stopped"
		f.mu.Unlock()
		before := len(f.getRequests)
		session, err := ResumeNetworkSandboxSession(context.Background(), ResumeSessionOptions{
			Credentials: creds, BaseURL: f.URL(), SandboxID: "sbx_harness",
		})
		if err != nil {
			t.Fatalf("%s: %v", state, err)
		}
		if session.ID() != "sbx_harness" {
			t.Fatalf("%s: id = %q", state, session.ID())
		}
		if len(f.getRequests) != before+1 {
			t.Fatalf("%s: get requests = %v", state, f.getRequests)
		}
		if got := f.getRequests[before]; got.Name != "sbx_harness" || got.Resume != "true" {
			t.Fatalf("%s: get = %+v, want name sbx_harness resume=true", state, got)
		}
		gets := f.requestsTo("GET", "/sbx_harness")
		last := gets[len(gets)-1]
		if last.Authorization != "Bearer token" || !strings.Contains(last.RawQuery, "teamId=team") {
			t.Fatalf("%s: credentials not forwarded: %+v", state, last)
		}
		f.mu.Lock()
		stillStopped := f.byName["sbx_harness"].stopped
		f.mu.Unlock()
		if stillStopped {
			t.Fatalf("%s: the sandbox is still stopped after the resume", state)
		}
	}
	if len(f.createRequests) != creates || f.listSnapshots != 0 {
		t.Fatalf("a sandbox was created: %+v", f.createRequests)
	}
	// destroy of the resumed session stops once and deletes once.
	stops, deletes := len(f.requestsTo("POST", "/stop")), len(f.requestsTo("DELETE", "/sbx_harness"))
	session, err := ResumeNetworkSandboxSession(context.Background(), ResumeSessionOptions{
		Credentials: creds, BaseURL: f.URL(), SandboxID: "sbx_harness",
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := session.Destroy(context.Background()); err != nil {
		t.Fatal(err)
	}
	if n := len(f.requestsTo("POST", "/stop")) - stops; n != 1 {
		t.Fatalf("stop requests = %d, want 1", n)
	}
	if n := len(f.requestsTo("DELETE", "/sbx_harness")) - deletes; n != 1 {
		t.Fatalf("delete requests = %d, want 1", n)
	}
}

// TS: packages/sandbox-vercel/src/vercel-sandbox.test.ts :: new Vercel sandbox sessions > rejects missing sandboxes and respects an aborted signal
func TestTSVercelSandboxRejectsMissingSandboxesAndRespectsAbortedContext(t *testing.T) {
	f := newFakeServer()
	defer f.Close()
	_, err := ResumeNetworkSandboxSession(context.Background(), ResumeSessionOptions{
		Credentials: testCreds(), BaseURL: f.URL(), SandboxID: "missing",
	})
	var apiErr *APIError
	if !errors.As(err, &apiErr) || !apiErr.IsNotFound() {
		t.Fatalf("err = %v, want the not-found API error", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err = ResumeNetworkSandboxSession(ctx, ResumeSessionOptions{
		Credentials: testCreds(), BaseURL: f.URL(), SandboxID: "missing",
	})
	// TS rejects with an AbortError; Go returns the context's cause.
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want context.Canceled", err)
	}
	if len(f.getRequests) != 1 {
		t.Fatalf("get requests = %v, want exactly the first one", f.getRequests)
	}
}

// TS: packages/sandbox-vercel/src/vercel-sandbox.test.ts :: new Vercel sandbox sessions > derives a reusable snapshot from a source snapshot without using the live name
func TestTSVercelSandboxDerivesReusableSnapshotFromSourceSnapshotWithoutLiveName(t *testing.T) {
	f := newFakeServer()
	defer f.Close()
	prepared := 0
	create := func(snapshotID, identity string) {
		t.Helper()
		session, err := CreateNetworkSandboxSession(context.Background(), CreateSessionOptions{
			Credentials: testCreds(), BaseURL: f.URL(),
			Source:    &SnapshotSource{Type: "snapshot", SnapshotID: snapshotID},
			SandboxID: "live-name",
			Template: &Template{Identity: identity, Prepare: func(context.Context, providerutils.SandboxSession) error {
				prepared++
				return nil
			}},
		})
		if err != nil {
			t.Fatal(err)
		}
		// The fake refuses a second running sandbox of the same name, which
		// the TS mock does not; stop the live one so its name can be reused.
		if err := session.Stop(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	create("base", "recipe-one")
	create("base", "recipe-one")
	create("other-base", "recipe-one")
	create("base", "recipe-two")

	// getOrCreate's lookup of the template name, one per call (TS getOrCreate calls).
	if len(f.getRequests) != 4 {
		t.Fatalf("template lookups = %v, want 4", f.getRequests)
	}
	names := make([]string, 4)
	for i, g := range f.getRequests {
		names[i] = g.Name
	}
	if !regexp.MustCompile(`^ai-sdk-harness-v3-[a-f0-9]{24}$`).MatchString(names[0]) {
		t.Fatalf("template name %q", names[0])
	}
	if names[0] != names[1] || names[0] == names[2] || names[0] == names[3] || names[0] == "live-name" {
		t.Fatalf("template names = %v", names)
	}
	// calls[0].source: the first builder forks the source snapshot.
	var builder *createSandboxRequest
	for i := range f.createRequests {
		if f.createRequests[i].Name == names[0] {
			builder = &f.createRequests[i]
			break
		}
	}
	if builder == nil || builder.Source == nil || builder.Source.Type != "snapshot" || builder.Source.SnapshotID != "base" {
		t.Fatalf("first template builder = %+v, want source snapshot base", builder)
	}
	// Every live sandbox is created under the live name from its template's
	// derived snapshot (TS mock: the constant 'derived-snapshot').
	snapshotOf := func(templateName string) string {
		f.mu.Lock()
		defer f.mu.Unlock()
		for _, s := range f.snapshots {
			if s.Name == templateName {
				return s.ID
			}
		}
		return ""
	}
	var live []createSandboxRequest
	for _, r := range f.createRequests {
		if r.Name == "live-name" {
			live = append(live, r)
		}
	}
	if len(live) != 4 {
		t.Fatalf("live creates = %d, want 4", len(live))
	}
	for i, r := range live {
		want := snapshotOf(names[i])
		if want == "" || r.Source == nil || r.Source.Type != "snapshot" || r.Source.SnapshotID != want {
			t.Fatalf("live create %d = %+v, want source snapshot %q", i, r.Source, want)
		}
	}
	if prepared != 3 {
		t.Fatalf("prepare called %d times, want 3", prepared)
	}
}

// TS: packages/sandbox-vercel/src/vercel-sandbox.test.ts :: new Vercel sandbox sessions > ignores templateName when there is no template
func TestTSVercelSandboxIgnoresTemplateNameWithoutTemplate(t *testing.T) {
	f := newFakeServer()
	defer f.Close()
	name := "app-template"
	if _, err := CreateNetworkSandboxSession(context.Background(), CreateSessionOptions{
		Credentials: testCreds(), BaseURL: f.URL(),
		SandboxID: "live-name", Runtime: "node24", Template: nil, TemplateName: &name,
	}); err != nil {
		t.Fatal(err)
	}
	if len(f.getRequests) != 0 || f.listSnapshots != 0 {
		t.Fatalf("getOrCreate was used: gets=%v lists=%d", f.getRequests, f.listSnapshots)
	}
	if len(f.createRequests) != 1 || f.createRequests[0].Name != "live-name" {
		t.Fatalf("create requests = %+v", f.createRequests)
	}
	body, err := json.Marshal(f.createRequests[0])
	if err != nil || strings.Contains(string(body), "templateName") || strings.Contains(string(body), "app-template") {
		t.Fatalf("templateName reached the create request: %s (%v)", body, err)
	}
}
