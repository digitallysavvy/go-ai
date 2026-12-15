package harness

import (
	"context"
	"errors"
	"reflect"
	"regexp"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/providerutils"
)

// Ports of the sandbox-setup describe cases of TS harness-agent.test.ts.
// Fixtures: mockSandbox (records run/read/write in order), newMockHarness.

// tsHARecipeHarness is the mock harness with a bootstrap recipe (TS
// withBootstrapRecipe) that also logs DoStart into the sandbox event log.
type tsHARecipeHarness struct {
	*mockHarnessAdapter
	recipe *Bootstrap
	log    *mockSandbox
}

func (h tsHARecipeHarness) GetBootstrap(context.Context) (*Bootstrap, error) { return h.recipe, nil }
func (h tsHARecipeHarness) DoStart(ctx context.Context, o StartOptions) (Session, error) {
	if h.log != nil {
		h.log.mu.Lock()
		h.log.events = append(h.log.events, "doStart")
		h.log.mu.Unlock()
	}
	return h.mockHarnessAdapter.DoStart(ctx, o)
}

// tsHANetSandbox is a network sandbox counting Stop/Destroy.
type tsHANetSandbox struct {
	*r85carryNetSandbox
	stops, destroys atomic.Int32
}

func (s *tsHANetSandbox) Stop(context.Context) error    { s.stops.Add(1); return nil }
func (s *tsHANetSandbox) Destroy(context.Context) error { s.destroys.Add(1); return nil }

func tsHAMkdirEnv(sb *mockSandbox, dir string) bool {
	sb.mu.Lock()
	defer sb.mu.Unlock()
	for _, r := range sb.runs {
		if r.Command == `mkdir -p "$WORK_DIR"` && r.Env["WORK_DIR"] == dir {
			return true
		}
	}
	return false
}

func tsHAIndex(sb *mockSandbox, event string) int {
	sb.mu.Lock()
	defer sb.mu.Unlock()
	for i, e := range sb.events {
		if e == event {
			return i
		}
	}
	return -1
}

// TS: packages/harness/src/agent/harness-agent.test.ts :: HarnessAgent > requires a configured provider or a provided sandbox session
func TestTSHarnessAgentRequiresConfiguredProviderOrProvidedSandboxSession(t *testing.T) {
	mock := newMockHarness(mockHarnessOptions{script: func(func(string, interface{})) []StreamPart { return nil }})
	a, err := NewAgent(AgentSettings{Harness: mock.harness})
	if err != nil {
		t.Fatal(err)
	}
	_, err = a.CreateSession(context.Background(), CreateSessionOptions{})
	// Go idiom: the message names the Go identifiers (`Sandbox`, `SandboxSession`).
	if err == nil || err.Error() != "HarnessAgent.CreateSession: configure `Sandbox` on the agent or pass `SandboxSession`." {
		t.Fatalf("err = %v", err)
	}
}

// TS: packages/harness/src/agent/harness-agent.test.ts :: HarnessAgent > createSession() reports a missing sandbox before it asks the harness for a bootstrap recipe
func TestTSHarnessAgentCreateSessionReportsMissingSandboxBeforeAskingForBootstrapRecipe(t *testing.T) {
	mock := newMockHarness(mockHarnessOptions{script: func(func(string, interface{})) []StreamPart { return nil }})
	var asked atomic.Int32
	h := tsHARecipeHarnessCounting{tsHARecipeHarness{mockHarnessAdapter: mock.harness.(*mockHarnessAdapter), recipe: &Bootstrap{HarnessID: "mock", BootstrapDir: "mock-bootstrap"}}, &asked}
	a, err := NewAgent(AgentSettings{Harness: h})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := a.CreateSession(context.Background(), CreateSessionOptions{}); err == nil || !strings.Contains(err.Error(), "configure `Sandbox`") {
		t.Fatalf("err = %v", err)
	}
	if asked.Load() != 0 {
		t.Fatalf("GetBootstrap called %d times, want 0", asked.Load())
	}
}

type tsHARecipeHarnessCounting struct {
	tsHARecipeHarness
	asked *atomic.Int32
}

func (h tsHARecipeHarnessCounting) GetBootstrap(ctx context.Context) (*Bootstrap, error) {
	h.asked.Add(1)
	return h.tsHARecipeHarness.GetBootstrap(ctx)
}

// TS: packages/harness/src/agent/harness-agent.test.ts :: HarnessAgent > does not stop a provided sandbox session when harness startup fails
func TestTSHarnessAgentDoesNotStopProvidedSandboxSessionWhenHarnessStartupFails(t *testing.T) {
	mock := newMockHarness(mockHarnessOptions{script: func(func(string, interface{})) []StreamPart { return nil }})
	failing := tsHAFailingStart{mock.harness.(*mockHarnessAdapter)}
	a, err := NewAgent(AgentSettings{Harness: failing})
	if err != nil {
		t.Fatal(err)
	}
	sb := &tsHANetSandbox{r85carryNetSandbox: &r85carryNetSandbox{mockSandbox: newMockSandbox()}}
	if _, err := a.CreateSession(context.Background(), CreateSessionOptions{SandboxSession: sb}); err == nil || err.Error() != "start failed" {
		t.Fatalf("err = %v, want 'start failed'", err)
	}
	if sb.stops.Load() != 0 || sb.destroys.Load() != 0 {
		t.Fatalf("stop=%d destroy=%d, want 0/0", sb.stops.Load(), sb.destroys.Load())
	}
}

type tsHAFailingStart struct{ *mockHarnessAdapter }

func (tsHAFailingStart) DoStart(context.Context, StartOptions) (Session, error) {
	return nil, errors.New("start failed")
}

// TS: packages/harness/src/agent/harness-agent.test.ts :: HarnessAgent > uses a provided basic sandbox session, resolves its working directory, and applies the harness bootstrap recipe
func TestTSHarnessAgentUsesProvidedBasicSandboxSessionResolvesWorkDirAndAppliesBootstrapRecipe(t *testing.T) {
	mock := newMockHarness(mockHarnessOptions{script: func(func(string, interface{})) []StreamPart { return nil }})
	adapter := mock.harness.(*mockHarnessAdapter)
	h := tsHARecipeHarness{mockHarnessAdapter: adapter, recipe: &Bootstrap{HarnessID: "mock", BootstrapDir: ".harness-bootstrap/mock", Files: []BootstrapFile{}, Commands: []BootstrapCommand{}}}
	a, err := NewAgent(AgentSettings{Harness: h})
	if err != nil {
		t.Fatal(err)
	}
	sb := newMockSandbox()
	resume, err := NewResumeSessionState("mock", map[string]any{})
	if err != nil {
		t.Fatal(err)
	}
	session, err := a.CreateSession(context.Background(), CreateSessionOptions{SessionID: "s1", SandboxSession: sb, ResumeFrom: resume})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = session.Destroy(context.Background()) }()

	marker := regexp.MustCompile(`^/home/agent/\.ai-sdk-harness/\.harness-bootstrap/mock/\.bootstrap-[0-9a-f]{16}\.ok$`)
	sb.mu.Lock()
	writes := append([]providerutils.SandboxWriteTextFileOptions(nil), sb.writes...)
	runs := append([]providerutils.SandboxProcessOptions(nil), sb.runs...)
	sb.mu.Unlock()
	found := false
	for _, w := range writes {
		found = found || marker.MatchString(w.Path)
	}
	if !found {
		t.Fatalf("no bootstrap marker write matching %s in %+v", marker, writes)
	}
	pwd := false
	for _, r := range runs {
		pwd = pwd || r.Command == "pwd"
	}
	if !pwd {
		t.Fatalf("no `pwd` run in %+v", runs)
	}
	if len(adapter.startCalls) != 1 || adapter.startCalls[0].SandboxSession != providerutils.SandboxSession(sb) {
		t.Fatalf("doStart sandbox = %#v, want the provided sandbox", adapter.startCalls)
	}
}

// TS: packages/harness/src/agent/harness-agent.test.ts :: HarnessAgent > sandboxConfig.onSession runs after the session work dir exists and before harness start for a harness with a bootstrap recipe
func TestTSHarnessAgentOnSessionRunsAfterWorkDirExistsAndBeforeHarnessStartWithBootstrapRecipe(t *testing.T) {
	mock := newMockHarness(mockHarnessOptions{script: func(func(string, interface{})) []StreamPart { return nil }})
	sb := newMockSandbox()
	h := tsHARecipeHarness{mockHarnessAdapter: mock.harness.(*mockHarnessAdapter), recipe: &Bootstrap{HarnessID: "mock", BootstrapDir: "mock-bootstrap"}, log: sb}
	var got []SandboxSessionContext
	a, err := NewAgent(AgentSettings{Harness: h, SandboxConfig: SandboxConfig{OnSession: func(_ context.Context, c SandboxSessionContext) error {
		sb.mu.Lock()
		sb.events = append(sb.events, "onSession")
		sb.mu.Unlock()
		got = append(got, c)
		return nil
	}}})
	if err != nil {
		t.Fatal(err)
	}
	session, err := a.CreateSession(context.Background(), CreateSessionOptions{SessionID: "s1", SandboxSession: sb})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = session.Destroy(context.Background()) }()
	if !tsHAMkdirEnv(sb, "/work/mock-s1") {
		t.Fatalf("no mkdir -p \"$WORK_DIR\" run with WORK_DIR=/work/mock-s1: %+v", sb.runs)
	}
	if len(got) != 1 || got[0].SessionWorkDir != "/work/mock-s1" || got[0].Session == nil {
		t.Fatalf("onSession calls = %+v", got)
	}
	mk, on, st := tsHAIndex(sb, `run:mkdir -p "$WORK_DIR"`), tsHAIndex(sb, "onSession"), tsHAIndex(sb, "doStart")
	if !(mk >= 0 && mk < on && on < st) {
		t.Fatalf("event order mkdir=%d onSession=%d doStart=%d, want mkdir < onSession < doStart (%v)", mk, on, st, sb.events)
	}
}

// TS: packages/harness/src/agent/harness-agent.test.ts :: HarnessAgent > workDir dot uses the sandbox default working directory for the session and harness
func TestTSHarnessAgentWorkDirDotUsesSandboxDefaultWorkingDirectory(t *testing.T) {
	mock := newMockHarness(mockHarnessOptions{script: func(func(string, interface{})) []StreamPart { return nil }})
	adapter := mock.harness.(*mockHarnessAdapter)
	sb := newMockSandbox()
	var got []SandboxSessionContext
	a, err := NewAgent(AgentSettings{Harness: adapter, SandboxConfig: SandboxConfig{WorkDir: ".", OnSession: func(_ context.Context, c SandboxSessionContext) error {
		got = append(got, c)
		return nil
	}}})
	if err != nil {
		t.Fatal(err)
	}
	session, err := a.CreateSession(context.Background(), CreateSessionOptions{SessionID: "s1", SandboxSession: sb})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = session.Destroy(context.Background()) }()
	// The harness has no bootstrap recipe, so setup runs on the first operation.
	if _, err := adapter.startCalls[0].SandboxSession.Run(context.Background(), providerutils.SandboxProcessOptions{Command: "true"}); err != nil {
		t.Fatal(err)
	}
	if !tsHAMkdirEnv(sb, "/work") {
		t.Fatalf("no mkdir -p \"$WORK_DIR\" run with WORK_DIR=/work: %+v", sb.runs)
	}
	if len(got) != 1 || got[0].SessionWorkDir != "/work" {
		t.Fatalf("onSession calls = %+v, want one with /work", got)
	}
	if adapter.startCalls[0].SessionWorkDir != "/work" {
		t.Fatalf("doStart sessionWorkDir = %q, want /work", adapter.startCalls[0].SessionWorkDir)
	}
}

// TS: packages/harness/src/agent/harness-agent.test.ts :: HarnessAgent > for a harness without a bootstrap recipe, sandbox setup runs on the first sandbox operation, not at createSession()
func TestTSHarnessAgentSandboxSetupRunsOnFirstSandboxOperationNotAtCreateSession(t *testing.T) {
	mock := newMockHarness(mockHarnessOptions{script: func(func(string, interface{})) []StreamPart { return nil }})
	adapter := mock.harness.(*mockHarnessAdapter)
	sb := newMockSandbox()
	var got []SandboxSessionContext
	a, err := NewAgent(AgentSettings{Harness: adapter, SandboxConfig: SandboxConfig{OnSession: func(_ context.Context, c SandboxSessionContext) error {
		sb.mu.Lock()
		sb.events = append(sb.events, "onSession")
		sb.mu.Unlock()
		got = append(got, c)
		return nil
	}}})
	if err != nil {
		t.Fatal(err)
	}
	session, err := a.CreateSession(context.Background(), CreateSessionOptions{SessionID: "s1", SandboxSession: sb})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = session.Destroy(context.Background()) }()
	// TS: run is not called at createSession() (the `pwd` probe of the default
	// working directory is the sandbox's own defaultWorkingDirectory in TS).
	sb.mu.Lock()
	mkdirsBefore := 0
	for _, r := range sb.runs {
		if strings.HasPrefix(r.Command, "mkdir") {
			mkdirsBefore++
		}
	}
	sb.mu.Unlock()
	if len(adapter.startCalls) != 1 || mkdirsBefore != 0 || len(got) != 0 {
		t.Fatalf("doStart=%d mkdirs=%d onSession=%d at createSession, want 1/0/0", len(adapter.startCalls), mkdirsBefore, len(got))
	}
	started := adapter.startCalls[0].SandboxSession
	if _, err := started.ReadTextFile(context.Background(), providerutils.SandboxReadTextFileOptions{Path: "/work/mock-s1/a.txt"}); err != nil {
		t.Fatal(err)
	}
	if !tsHAMkdirEnv(sb, "/work/mock-s1") || len(got) != 1 || got[0].SessionWorkDir != "/work/mock-s1" {
		t.Fatalf("setup after first operation: mkdir=%v onSession=%+v", tsHAMkdirEnv(sb, "/work/mock-s1"), got)
	}
	mk, on, rd := tsHAIndex(sb, `run:mkdir -p "$WORK_DIR"`), tsHAIndex(sb, "onSession"), tsHAIndex(sb, "read:/work/mock-s1/a.txt")
	if !(mk >= 0 && mk < on && on < rd) {
		t.Fatalf("event order mkdir=%d onSession=%d read=%d, want mkdir < onSession < read (%v)", mk, on, rd, sb.events)
	}
}

// TS: packages/harness/src/agent/harness-agent.test.ts :: HarnessAgent > for a harness without a bootstrap recipe, a failed sandbox setup rejects its operation and is retried on the next one
func TestTSHarnessAgentFailedSandboxSetupRejectsItsOperationAndIsRetriedOnNextOne(t *testing.T) {
	mock := newMockHarness(mockHarnessOptions{script: func(func(string, interface{})) []StreamPart { return nil }})
	adapter := mock.harness.(*mockHarnessAdapter)
	sb := newMockSandbox()
	var mkdirs atomic.Int32
	base := sb.runFn
	sb.runFn = func(o providerutils.SandboxProcessOptions) providerutils.SandboxRunResult {
		if strings.HasPrefix(o.Command, "mkdir") && mkdirs.Add(1) == 1 {
			return providerutils.SandboxRunResult{ExitCode: 1, Stderr: "denied"}
		}
		return base(o)
	}
	a, err := NewAgent(AgentSettings{Harness: adapter})
	if err != nil {
		t.Fatal(err)
	}
	session, err := a.CreateSession(context.Background(), CreateSessionOptions{SessionID: "s1", SandboxSession: sb})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = session.Destroy(context.Background()) }()
	started := adapter.startCalls[0].SandboxSession
	_, err = started.ReadTextFile(context.Background(), providerutils.SandboxReadTextFileOptions{Path: "/work/mock-s1/a.txt"})
	if err == nil || err.Error() != "Failed to create sandbox work directory /work/mock-s1 (exit 1): denied" {
		t.Fatalf("first read err = %v", err)
	}
	sb.mu.Lock()
	readsAfterFailure := len(sb.reads)
	sb.mu.Unlock()
	if readsAfterFailure != 0 {
		t.Fatalf("readTextFile ran %d times after a failed setup, want 0", readsAfterFailure)
	}
	if _, err := started.ReadTextFile(context.Background(), providerutils.SandboxReadTextFileOptions{Path: "/work/mock-s1/a.txt"}); err != nil {
		t.Fatalf("second read: %v", err)
	}
	if mkdirs.Load() != 2 {
		t.Fatalf("mkdir runs = %d, want 2 (retried)", mkdirs.Load())
	}
	sb.mu.Lock()
	defer sb.mu.Unlock()
	if !reflect.DeepEqual(sb.reads, []string{"/work/mock-s1/a.txt"}) {
		t.Fatalf("reads = %v, want exactly one", sb.reads)
	}
}

// TS: packages/harness/src/agent/harness-agent.test.ts :: HarnessAgent > for a harness without a bootstrap recipe, stopping and destroying the sandbox does not run setup
func TestTSHarnessAgentStoppingAndDestroyingSandboxDoesNotRunSetup(t *testing.T) {
	mock := newMockHarness(mockHarnessOptions{script: func(func(string, interface{})) []StreamPart { return nil }})
	adapter := mock.harness.(*mockHarnessAdapter)
	sb := &tsHANetSandbox{r85carryNetSandbox: &r85carryNetSandbox{mockSandbox: newMockSandbox()}}
	var onSession atomic.Int32
	a, err := NewAgent(AgentSettings{Harness: adapter, SandboxConfig: SandboxConfig{OnSession: func(context.Context, SandboxSessionContext) error { onSession.Add(1); return nil }}})
	if err != nil {
		t.Fatal(err)
	}
	session, err := a.CreateSession(context.Background(), CreateSessionOptions{SessionID: "s1", SandboxSession: sb})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = session.Destroy(context.Background()) }()
	started, ok := AsNetworkSandboxSession(adapter.startCalls[0].SandboxSession)
	if !ok {
		t.Fatalf("started sandbox %T is not a network sandbox", adapter.startCalls[0].SandboxSession)
	}
	if err := started.Stop(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := started.Destroy(context.Background()); err != nil {
		t.Fatal(err)
	}
	if sb.stops.Load() != 1 || sb.destroys.Load() != 1 {
		t.Fatalf("stop=%d destroy=%d, want 1/1", sb.stops.Load(), sb.destroys.Load())
	}
	sb.mu.Lock()
	runs := len(sb.runs)
	sb.mu.Unlock()
	if runs != 0 || onSession.Load() != 0 {
		t.Fatalf("run calls=%d onSession=%d, want 0/0", runs, onSession.Load())
	}
}
