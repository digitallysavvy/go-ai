package harness

import (
	"bytes"
	"context"
	"log"
	"os"
	"reflect"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/providerutils"
)

// More ports of the sandbox describe cases of TS harness-agent.test.ts.
// Fixtures: fakeProvider (prepare_test.go), mockNetworkSandbox, tsHARecipeHarness.

// tsHAResumeProvider is a SandboxProvider that can create and resume and
// counts both (TS createSession/resumeSession vi.fn()).
type tsHAResumeProvider struct {
	session          *mockNetworkSandbox
	creates, resumes atomic.Int32
	opts             []CreateSandboxSessionOptions
	runFirst         bool
}

func (p *tsHAResumeProvider) SpecificationVersion() string { return SandboxSpecificationVersion }
func (p *tsHAResumeProvider) ProviderID() string           { return "mock-sandbox" }
func (p *tsHAResumeProvider) CreateSession(ctx context.Context, o CreateSandboxSessionOptions) (NetworkSandboxSession, error) {
	p.creates.Add(1)
	p.opts = append(p.opts, o)
	if p.runFirst && o.OnFirstCreate != nil {
		if err := o.OnFirstCreate(ctx, p.session.Restricted()); err != nil {
			return nil, err
		}
	}
	return p.session, nil
}
func (p *tsHAResumeProvider) ResumeSession(context.Context, string) (NetworkSandboxSession, error) {
	p.resumes.Add(1)
	return p.session, nil
}

func tsHANewNet() *mockNetworkSandbox { return &mockNetworkSandbox{mockSandbox: newMockSandbox()} }

func tsHANoScript() mockHarnessOptions {
	return mockHarnessOptions{script: func(func(string, interface{})) []StreamPart { return nil }}
}

var tsHAMarkerRe = regexp.MustCompile(`^/home/agent/\.ai-sdk-harness/\.harness-bootstrap/mock/\.bootstrap-[0-9a-f]{16}\.ok$`)

func tsHARecipe() *Bootstrap {
	return &Bootstrap{HarnessID: "mock", BootstrapDir: ".harness-bootstrap/mock", Files: []BootstrapFile{}, Commands: []BootstrapCommand{}}
}

func tsHATouch(t *testing.T, adapter *mockHarnessAdapter) {
	t.Helper()
	if _, err := adapter.startCalls[0].SandboxSession.ReadTextFile(context.Background(), providerutils.SandboxReadTextFileOptions{Path: "/work/touch.txt"}); err != nil {
		t.Fatal(err)
	}
}

func tsHAResumeState(t *testing.T) *ResumeSessionState {
	t.Helper()
	rs, err := NewResumeSessionState("mock", map[string]any{})
	if err != nil {
		t.Fatal(err)
	}
	return rs
}

// log.SetOutput is process-global: these tests do not run in parallel.
func tsHACaptureLog(t *testing.T) *bytes.Buffer {
	t.Helper()
	var buf bytes.Buffer
	log.SetOutput(&buf)
	t.Cleanup(func() { log.SetOutput(os.Stderr) })
	return &buf
}

// TS: packages/harness/src/agent/harness-agent.test.ts :: HarnessAgent > deprecated constructor sandbox provider creates and resumes sessions and warns
func TestTSHarnessAgentDeprecatedSandboxProviderCreatesAndResumesSessionsAndWarns(t *testing.T) {
	buf := tsHACaptureLog(t)
	mock := newMockHarness(tsHANoScript())
	prov := &tsHAResumeProvider{session: tsHANewNet()}
	a, err := NewAgent(AgentSettings{Harness: mock.harness, Sandbox: prov})
	if err != nil {
		t.Fatal(err)
	}
	first, err := a.CreateSession(context.Background(), CreateSessionOptions{SessionID: "s1"})
	if err != nil {
		t.Fatal(err)
	}
	resumeFrom, err := first.Stop(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	resumed, err := a.CreateSession(context.Background(), CreateSessionOptions{SessionID: "s1", ResumeFrom: resumeFrom})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resumed.Destroy(context.Background()) }()
	// Go idiom: the warning names the Go identifiers and goes to the std logger.
	if !strings.Contains(buf.String(), "HarnessAgent: `Sandbox` is deprecated. Supply `SandboxSession` to CreateSession() instead.") {
		t.Fatalf("deprecation warning missing in %q", buf.String())
	}
	if prov.creates.Load() != 1 || prov.resumes.Load() != 1 {
		t.Fatalf("creates=%d resumes=%d, want 1/1", prov.creates.Load(), prov.resumes.Load())
	}
}

// TS: packages/harness/src/agent/harness-agent.test.ts :: HarnessAgent > deprecated constructor sandbox provider is ignored when a sandbox session is provided
func TestTSHarnessAgentDeprecatedSandboxProviderIgnoredWhenSandboxSessionProvided(t *testing.T) {
	tsHACaptureLog(t)
	mock := newMockHarness(tsHANoScript())
	prov := &tsHAResumeProvider{session: tsHANewNet()}
	a, err := NewAgent(AgentSettings{Harness: mock.harness, Sandbox: prov})
	if err != nil {
		t.Fatal(err)
	}
	session, err := a.CreateSession(context.Background(), CreateSessionOptions{SandboxSession: tsHANewNet()})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = session.Destroy(context.Background()) }()
	if prov.creates.Load() != 0 || prov.resumes.Load() != 0 {
		t.Fatalf("creates=%d resumes=%d, want 0/0", prov.creates.Load(), prov.resumes.Load())
	}
}

// TS: packages/harness/src/agent/harness-agent.test.ts :: HarnessAgent > deprecated constructor sandbox provider runs sandboxConfig.onBootstrap during onFirstCreate
func TestTSHarnessAgentDeprecatedSandboxProviderRunsOnBootstrapDuringOnFirstCreate(t *testing.T) {
	tsHACaptureLog(t)
	mock := newMockHarness(tsHANoScript())
	adapter := mock.harness.(*mockHarnessAdapter)
	net := tsHANewNet()
	prov := &tsHAResumeProvider{session: net, runFirst: true}
	var boots []SandboxBootstrapContext
	var sessions []SandboxSessionContext
	a, err := NewAgent(AgentSettings{Harness: adapter, Sandbox: prov, SandboxConfig: SandboxConfig{
		WorkDir: "ai-sdk", BootstrapHash: "repo-v1",
		OnBootstrap: func(_ context.Context, c SandboxBootstrapContext) error { boots = append(boots, c); return nil },
		OnSession:   func(_ context.Context, c SandboxSessionContext) error { sessions = append(sessions, c); return nil },
	}})
	if err != nil {
		t.Fatal(err)
	}
	session, err := a.CreateSession(context.Background(), CreateSessionOptions{SessionID: "s1"})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = session.Destroy(context.Background()) }()
	tsHATouch(t, adapter)
	if len(prov.opts) != 1 {
		t.Fatalf("createSession calls = %d", len(prov.opts))
	}
	o := prov.opts[0]
	if o.SessionID != "s1" || !regexp.MustCompile(`^[0-9a-f]{16}$`).MatchString(o.Identity) || o.OnFirstCreate == nil {
		t.Fatalf("createSession opts = %+v", o)
	}
	restricted := providerutils.SandboxSession(net.Restricted())
	if len(boots) != 1 || boots[0].Session != restricted || boots[0].WorkDir != "/work/ai-sdk" {
		t.Fatalf("onBootstrap calls = %+v", boots)
	}
	if len(sessions) != 1 || sessions[0].Session != restricted || sessions[0].SessionWorkDir != "/work/ai-sdk" {
		t.Fatalf("onSession calls = %+v", sessions)
	}
}

// TS: packages/harness/src/agent/harness-agent.test.ts :: HarnessAgent > sandboxConfig.onBootstrap runs for a resumed session missing its marker while onSession still runs
func TestTSHarnessAgentOnBootstrapRunsForResumedSessionMissingMarkerWhileOnSessionStillRuns(t *testing.T) {
	mock := newMockHarness(tsHANoScript())
	adapter := mock.harness.(*mockHarnessAdapter)
	var boots atomic.Int32
	var sessions []SandboxSessionContext
	a, err := NewAgent(AgentSettings{Harness: adapter, SandboxConfig: SandboxConfig{
		WorkDir: "ai-sdk", BootstrapHash: "repo-v1",
		OnBootstrap: func(context.Context, SandboxBootstrapContext) error { boots.Add(1); return nil },
		OnSession:   func(_ context.Context, c SandboxSessionContext) error { sessions = append(sessions, c); return nil },
	}})
	if err != nil {
		t.Fatal(err)
	}
	session, err := a.CreateSession(context.Background(), CreateSessionOptions{SessionID: "s1", SandboxSession: newMockSandbox(), ResumeFrom: tsHAResumeState(t)})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = session.Destroy(context.Background()) }()
	tsHATouch(t, adapter)
	if boots.Load() != 1 {
		t.Fatalf("onBootstrap calls = %d, want 1", boots.Load())
	}
	if len(sessions) != 1 || sessions[0].Session == nil || sessions[0].SessionWorkDir != "/work/ai-sdk" {
		t.Fatalf("onSession calls = %+v", sessions)
	}
}

// TS: packages/harness/src/agent/harness-agent.test.ts :: HarnessAgent > deprecated constructor sandbox provider uses separate bootstrap and snapshot identities
func TestTSHarnessAgentDeprecatedSandboxProviderUsesSeparateBootstrapAndSnapshotIdentities(t *testing.T) {
	tsHACaptureLog(t)
	mock := newMockHarness(tsHANoScript())
	recipe := tsHARecipe()
	h := tsHARecipeHarness{mockHarnessAdapter: mock.harness.(*mockHarnessAdapter), recipe: recipe}
	net := tsHANewNet()
	prov := &tsHAResumeProvider{session: net, runFirst: true}
	a, err := NewAgent(AgentSettings{Harness: h, Sandbox: prov, SandboxConfig: SandboxConfig{WorkDir: "ai-sdk"}})
	if err != nil {
		t.Fatal(err)
	}
	session, err := a.CreateSession(context.Background(), CreateSessionOptions{SessionID: "s1"})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = session.Destroy(context.Background()) }()
	id := prov.opts[0].Identity
	if !regexp.MustCompile(`^[0-9a-f]{16}$`).MatchString(id) || id == HashHarnessBootstrap(*recipe) {
		t.Fatalf("identity = %q, want 16 hex different from the recipe hash %q", id, HashHarnessBootstrap(*recipe))
	}
	net.mu.Lock()
	defer net.mu.Unlock()
	if len(net.writes) == 0 || !tsHAMarkerRe.MatchString(net.writes[len(net.writes)-1].Path) {
		t.Fatalf("last write = %+v, want the bootstrap marker under HOME", net.writes)
	}
}

// TS: packages/harness/src/agent/harness-agent.test.ts :: HarnessAgent > ensures the harness bootstrap recipe on resumed sessions
func TestTSHarnessAgentEnsuresHarnessBootstrapRecipeOnResumedSessions(t *testing.T) {
	mock := newMockHarness(tsHANoScript())
	h := tsHARecipeHarness{mockHarnessAdapter: mock.harness.(*mockHarnessAdapter), recipe: tsHARecipe()}
	sb := newMockSandbox()
	a, err := NewAgent(AgentSettings{Harness: h, SandboxConfig: SandboxConfig{WorkDir: "ai-sdk"}})
	if err != nil {
		t.Fatal(err)
	}
	session, err := a.CreateSession(context.Background(), CreateSessionOptions{SessionID: "s1", SandboxSession: sb, ResumeFrom: tsHAResumeState(t)})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = session.Destroy(context.Background()) }()
	sb.mu.Lock()
	defer sb.mu.Unlock()
	if len(sb.reads) == 0 || !tsHAMarkerRe.MatchString(sb.reads[0]) {
		t.Fatalf("reads = %v, want first read of the bootstrap marker", sb.reads)
	}
	if len(sb.writes) == 0 || !tsHAMarkerRe.MatchString(sb.writes[len(sb.writes)-1].Path) {
		t.Fatalf("writes = %+v, want last write of the bootstrap marker", sb.writes)
	}
}

// TS: packages/harness/src/agent/harness-agent.test.ts :: HarnessAgent > sandboxConfig.onSession runs for resumed sessions
func TestTSHarnessAgentOnSessionRunsForResumedSessions(t *testing.T) {
	mock := newMockHarness(tsHANoScript())
	adapter := mock.harness.(*mockHarnessAdapter)
	var dirs []string
	a, err := NewAgent(AgentSettings{Harness: adapter, SandboxConfig: SandboxConfig{OnSession: func(_ context.Context, c SandboxSessionContext) error {
		dirs = append(dirs, c.SessionWorkDir)
		return nil
	}}})
	if err != nil {
		t.Fatal(err)
	}
	session, err := a.CreateSession(context.Background(), CreateSessionOptions{SessionID: "s1", SandboxSession: newMockSandbox(), ResumeFrom: tsHAResumeState(t)})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = session.Destroy(context.Background()) }()
	tsHATouch(t, adapter)
	if !reflect.DeepEqual(dirs, []string{"/work/mock-s1"}) {
		t.Fatalf("onSession workdirs = %v, want [/work/mock-s1]", dirs)
	}
}

// TS: packages/harness/src/agent/harness-agent.test.ts :: HarnessAgent > for a harness without a bootstrap recipe, a sandbox provider is still called at createSession() while the work dir waits
func TestTSHarnessAgentSandboxProviderCalledAtCreateSessionWhileWorkDirWaits(t *testing.T) {
	tsHACaptureLog(t)
	mock := newMockHarness(tsHANoScript())
	adapter := mock.harness.(*mockHarnessAdapter)
	net := tsHANewNet()
	prov := &tsHAResumeProvider{session: net}
	a, err := NewAgent(AgentSettings{Harness: adapter, Sandbox: prov})
	if err != nil {
		t.Fatal(err)
	}
	session, err := a.CreateSession(context.Background(), CreateSessionOptions{SessionID: "s1"})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = session.Destroy(context.Background()) }()
	net.mu.Lock()
	nRuns := len(net.runs)
	net.mu.Unlock()
	if prov.creates.Load() != 1 || nRuns != 0 {
		t.Fatalf("creates=%d runs=%d at createSession, want 1/0", prov.creates.Load(), nRuns)
	}
	if _, err := adapter.startCalls[0].SandboxSession.Run(context.Background(), providerutils.SandboxProcessOptions{Command: "ls"}); err != nil {
		t.Fatal(err)
	}
	net.mu.Lock()
	defer net.mu.Unlock()
	if len(net.runs) != 2 || net.runs[0].Command != `mkdir -p "$WORK_DIR"` || !reflect.DeepEqual(net.runs[0].Env, map[string]string{"WORK_DIR": "/work/mock-s1"}) || net.runs[1].Command != "ls" {
		t.Fatalf("runs = %+v, want [mkdir -p \"$WORK_DIR\" with WORK_DIR=/work/mock-s1, ls]", net.runs)
	}
}

// TS: packages/harness/src/agent/harness-agent.test.ts :: HarnessAgent > for a harness without a bootstrap recipe, createSandboxSession runs on the first sandbox operation with setup before it
func TestTSHarnessAgentSandboxCreatorRunsOnFirstOperationWithSetupBeforeIt(t *testing.T) {
	mock := newMockHarness(tsHANoScript())
	adapter := mock.harness.(*mockHarnessAdapter)
	var onSession atomic.Int32
	a, err := NewAgent(AgentSettings{Harness: adapter, SandboxConfig: SandboxConfig{OnSession: func(context.Context, SandboxSessionContext) error { onSession.Add(1); return nil }}})
	if err != nil {
		t.Fatal(err)
	}
	sb := newMockSandbox()
	var creates atomic.Int32
	creator := &SandboxCreator{DefaultWorkingDirectory: "/work", CreateSandboxSession: func(context.Context) (providerutils.SandboxSession, error) {
		creates.Add(1)
		return sb, nil
	}}
	session, err := a.CreateSession(context.Background(), CreateSessionOptions{SessionID: "s1", SandboxCreator: creator})
	if err != nil {
		t.Fatal(err)
	}
	if creates.Load() != 0 || adapter.startCalls[0].SessionWorkDir != "/work/mock-s1" {
		t.Fatalf("creates=%d workDir=%q at createSession", creates.Load(), adapter.startCalls[0].SessionWorkDir)
	}
	started := adapter.startCalls[0].SandboxSession
	if want := "Sandbox with the working directory /work. It starts on first use."; started.Description() != want {
		t.Fatalf("description = %q", started.Description())
	}
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		_, _ = started.Run(context.Background(), providerutils.SandboxProcessOptions{Command: "ls"})
	}()
	go func() {
		defer wg.Done()
		_, _ = started.ReadTextFile(context.Background(), providerutils.SandboxReadTextFileOptions{Path: "/work/mock-s1/a.txt"})
	}()
	wg.Wait()
	if creates.Load() != 1 || onSession.Load() != 1 {
		t.Fatalf("creates=%d onSession=%d, want 1/1", creates.Load(), onSession.Load())
	}
	sb.mu.Lock()
	runs := append([]providerutils.SandboxProcessOptions(nil), sb.runs...)
	sb.mu.Unlock()
	if len(runs) != 2 || runs[0].Command != `mkdir -p "$WORK_DIR"` || runs[0].Env["WORK_DIR"] != "/work/mock-s1" || runs[1].Command != "ls" {
		t.Fatalf("runs = %+v", runs)
	}
	// Go idiom: the mock describes itself as "mock" (TS "Test sandbox.").
	if started.Description() != "mock" {
		t.Fatalf("description after creation = %q", started.Description())
	}
	if err := session.Destroy(context.Background()); err != nil {
		t.Fatal(err)
	}
}

// TS: packages/harness/src/agent/harness-agent.test.ts :: HarnessAgent > for a harness with a bootstrap recipe, createSandboxSession runs in createSession() and skips pwd
func TestTSHarnessAgentSandboxCreatorRunsInCreateSessionAndSkipsPwdWithRecipe(t *testing.T) {
	mock := newMockHarness(tsHANoScript())
	adapter := mock.harness.(*mockHarnessAdapter)
	h := tsHARecipeHarness{mockHarnessAdapter: adapter, recipe: &Bootstrap{HarnessID: "mock", BootstrapDir: ".harness-bootstrap/mock"}}
	a, err := NewAgent(AgentSettings{Harness: h})
	if err != nil {
		t.Fatal(err)
	}
	sb := newMockSandbox()
	ctx, cancel := context.WithCancel(context.Background())
	var seen context.Context
	var creates atomic.Int32
	creator := &SandboxCreator{DefaultWorkingDirectory: "/custom", CreateSandboxSession: func(c context.Context) (providerutils.SandboxSession, error) {
		creates.Add(1)
		seen = c
		return sb, nil
	}}
	session, err := a.CreateSession(ctx, CreateSessionOptions{SessionID: "s1", SandboxCreator: creator})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = session.Destroy(context.Background()) }()
	if creates.Load() != 1 {
		t.Fatalf("creates = %d, want 1 at createSession", creates.Load())
	}
	// Go idiom: the abortSignal is the context; cancelling the caller's
	// context cancels the one the creator received.
	cancel()
	if seen == nil || seen.Err() == nil {
		t.Fatal("creator context is not tied to the caller's context")
	}
	for _, r := range sb.runs {
		if r.Command == "pwd" {
			t.Fatal("pwd ran")
		}
	}
	if adapter.startCalls[0].SandboxSession != providerutils.SandboxSession(sb) || adapter.startCalls[0].SessionWorkDir != "/custom/mock-s1" {
		t.Fatalf("doStart = %+v", adapter.startCalls[0])
	}
}
