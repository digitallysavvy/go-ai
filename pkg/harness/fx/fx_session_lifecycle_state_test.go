package fx

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/harness"
	"github.com/digitallysavvy/go-ai/pkg/harness/fx/internal/libfx"
)

// Rulings 20 and 21 (2026-12-17): the libfx session never leaves the process
// and the lifecycle state; a failed save on stop is retried by the next call.

// failingAppendStorage is a session storage whose first failures Appends fail.
type failingAppendStorage struct {
	memStorage
	fmu      sync.Mutex
	failures int
	attempts int
}

func (f *failingAppendStorage) Append(ctx context.Context, id string, e SessionStorageEntry) error {
	f.fmu.Lock()
	f.attempts++
	if f.failures > 0 {
		f.failures--
		f.fmu.Unlock()
		return errors.New("storage unavailable")
	}
	f.fmu.Unlock()
	return f.memStorage.Append(ctx, id, e)
}

func leafOf(t *testing.T, st *harness.ResumeSessionState) string {
	t.Helper()
	var d struct {
		LeafID string `json:"leafId"`
	}
	if err := json.Unmarshal(st.Data, &d); err != nil {
		t.Fatal(err)
	}
	return d.LeafID
}

// Without a session storage the lifecycle state is {"session": ...}, a deep
// copy that later turns do not change, and a resume in another sandbox (one
// that never held a file) continues from it.
func TestFxLifecycleStateHoldsTheSession(t *testing.T) {
	h, m := newMockHarness(t, Settings{})
	ctx := context.Background()
	sb := newFakeSandbox()
	s, err := h.DoStart(ctx, startOpts(sb, "lifecycle"))
	if err != nil {
		t.Fatal(err)
	}
	runStoragePrompt(t, s)
	first, err := s.DoStop(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var probe map[string]json.RawMessage
	if err := json.Unmarshal(first.Data, &probe); err != nil || len(probe) != 1 || probe["session"] == nil {
		t.Fatalf("lifecycle data = %s (%v)", first.Data, err)
	}
	var session struct {
		Provider   string `json:"provider"`
		Checkpoint string `json:"checkpoint"`
	}
	if err := json.Unmarshal(probe["session"], &session); err != nil || session.Provider != "gateway" || session.Checkpoint != "AQID" {
		t.Fatalf("session = %s (%v)", probe["session"], err)
	}
	snapshot := string(first.Data)
	// The stopped session cannot change it; a second resume must not either.
	other := newFakeSandbox()
	resumed, err := h.DoStart(ctx, harness.StartOptions{SandboxSession: other, SessionID: "lifecycle", SessionWorkDir: "/workspace", ResumeFrom: first})
	if err != nil {
		t.Fatal(err)
	}
	runStoragePrompt(t, resumed)
	if got := m.opts(); string(got[len(got)-1].Checkpoint) != "\x01\x02\x03" {
		t.Errorf("resumed checkpoint = %v", got[len(got)-1].Checkpoint)
	}
	if string(first.Data) != snapshot {
		t.Errorf("returned lifecycle state changed:\nbefore %s\nafter  %s", snapshot, first.Data)
	}
	if _, err := resumed.DoStop(ctx); err != nil {
		t.Fatal(err)
	}
	assertNoSandboxState(t, sb)
	assertNoSandboxState(t, other)
}

// The lifecycle state and the storage entries hold no credential: not the
// API key, not a subscription token, not a configured header value.
func TestFxLifecycleStateHoldsNoCredentials(t *testing.T) {
	const (
		apiKey = "FAKE-gateway-key-for-lifecycle-test"
		header = "FAKE-configured-header-value"
		token  = "FAKE-subscription-access-token"
	)
	for _, mode := range []string{"gateway", "gateway+storage", "subscription"} {
		t.Run(mode, func(t *testing.T) {
			settings := Settings{Headers: map[string]string{"x-fake-header": header}}
			var st *memStorage
			if strings.HasSuffix(mode, "+storage") {
				st = &memStorage{}
				settings.SessionStorage = st
			}
			if mode == "gateway" || st != nil {
				settings.Auth = harness.AuthEnvironment(map[string]string{"AI_GATEWAY_API_KEY": apiKey})
			}
			h, m := newMockHarness(t, settings)
			if mode == "subscription" {
				stubSubscription(h, "grok", &fxSubscription{provider: "grok",
					read: func(context.Context) (libfx.Credentials, error) {
						return libfx.Credentials{AccessToken: token, AccountID: "FAKE-account"}, nil
					},
					write: func(context.Context, libfx.Credentials) error { return nil }})
			}
			ctx := context.Background()
			m.setRun(func(_ context.Context, o runtimeOptions) error {
				_, _ = invoke(o, "custom", "custom-id", map[string]any{})
				return nil
			})
			opts := harness.TurnSettings{Tools: []harness.ToolSpec{{Name: "custom"}}}
			s, err := h.DoStart(ctx, startOpts(newFakeSandbox(), "no-credentials"))
			if err != nil {
				t.Fatal(err)
			}
			waiting := newSignal()
			first, err := s.DoPromptTurn(ctx, harness.PromptTurnOptions{TurnSettings: opts, Prompt: harness.TextPrompt("wait"), Emit: func(p harness.StreamPart) {
				if p.PartType() == harness.PartTypeFinishStep {
					waiting.fire()
				}
			}})
			if err != nil {
				t.Fatal(err)
			}
			waiting.wait(t)
			cont, err := s.DoSuspendTurn(ctx)
			if err != nil {
				t.Fatal(err)
			}
			_ = waitDone(t, first)
			stopped, err := s.DoStop(ctx)
			if err != nil {
				t.Fatal(err)
			}
			contJSON, _ := json.Marshal(cont)
			stopJSON, _ := json.Marshal(stopped)
			all := string(contJSON) + string(stopJSON)
			if st != nil {
				for _, e := range st.all() {
					all += string(e.Data) + e.EntryID
				}
			}
			if !strings.Contains(all, "custom-id") && st == nil {
				t.Fatalf("the open turn is missing from the lifecycle state: %s", all)
			}
			for _, secret := range []string{apiKey, header, token, "FAKE-account"} {
				if strings.Contains(all, secret) {
					t.Errorf("%s: %q is in the lifecycle state or the storage", mode, secret)
				}
			}
		})
	}
}

// Lifecycle data in the old state-file form is refused with the typed error,
// and the sandbox is never read.
func TestFxStateFileFormIsRefused(t *testing.T) {
	data := json.RawMessage(`{"version":1,"stateFileName":"state.json"}`)
	for _, withStorage := range []bool{false, true} {
		settings := Settings{}
		if withStorage {
			settings.SessionStorage = &memStorage{}
		}
		h, _ := newMockHarness(t, settings)
		sb := newFakeSandbox()
		sb.files["/home/sandbox/.ai-sdk-harness/.agent-runs/s/fx/state.json"] = `{"version":1,"sdkVersion":"0.0.14","provider":"gateway"}`
		var inc *IncompatibleStateError
		if err := h.ValidateLifecycleStateData(data); !errors.As(err, &inc) || !strings.Contains(err.Error(), "state file") {
			t.Errorf("validate (storage %v) = %v", withStorage, err)
		}
		for name, opts := range map[string]harness.StartOptions{
			"resume":   {SandboxSession: sb, SessionID: "s", SessionWorkDir: "/workspace", ResumeFrom: &harness.ResumeSessionState{Type: "resume-session", HarnessID: "fx", SpecificationVersion: "harness-v1", Data: data}},
			"continue": {SandboxSession: sb, SessionID: "s", SessionWorkDir: "/workspace", ContinueFrom: &harness.ContinueTurnState{Type: "continue-turn", HarnessID: "fx", SpecificationVersion: "harness-v1", Data: data}},
		} {
			inc = nil
			if _, err := h.DoStart(context.Background(), opts); !errors.As(err, &inc) || !strings.Contains(err.Error(), "state file") {
				t.Errorf("%s (storage %v): %v", name, withStorage, err)
			}
		}
		sb.mu.Lock()
		if len(sb.reads) != 0 || len(sb.writes) != 0 || len(sb.commands) != 0 {
			t.Errorf("sandbox touched (storage %v): reads=%v writes=%d commands=%d", withStorage, sb.reads, len(sb.writes), len(sb.commands))
		}
		sb.mu.Unlock()
	}
}

// A save that failed on stop is retried by the next DoStop or DoDetach; the
// call never returns an older save point as success (ruling 21).
func TestFxStopRetriesAFailedSave(t *testing.T) {
	for _, second := range []string{"stop", "detach"} {
		t.Run(second, func(t *testing.T) {
			st := &failingAppendStorage{failures: 1}
			h, _ := newMockHarness(t, Settings{SessionStorage: st})
			ctx := context.Background()
			s, err := h.DoStart(ctx, startOpts(newFakeSandbox(), "retry"))
			if err != nil {
				t.Fatal(err)
			}
			runStoragePrompt(t, s)
			if _, err := s.DoStop(ctx); err == nil || !strings.Contains(err.Error(), "storage unavailable") {
				t.Fatalf("first stop = %v", err)
			}
			var res *harness.ResumeSessionState
			if second == "stop" {
				res, err = s.DoStop(ctx)
			} else {
				res, err = s.DoDetach(ctx)
			}
			if err != nil {
				t.Fatal(err)
			}
			entries := st.all()
			if len(entries) != 1 || leafOf(t, res) == "" || leafOf(t, res) != entries[0].EntryID {
				t.Fatalf("leaf %q, entries %v", leafOf(t, res), entries)
			}
			if !strings.Contains(string(entries[0].Data), `"checkpoint"`) {
				t.Errorf("the retried entry lost the work: %s", entries[0].Data)
			}
			// A third call changes nothing.
			again, err := s.DoStop(ctx)
			if err != nil || leafOf(t, again) != leafOf(t, res) || len(st.all()) != 1 {
				t.Errorf("third stop = %v, %v, entries %d", again, err, len(st.all()))
			}
		})
	}
}

// A resumed session whose stop fails once must not report the leaf it resumed
// from when the next stop is called with new work.
func TestFxStopAfterFailedSaveDoesNotReturnOldLeaf(t *testing.T) {
	st := &failingAppendStorage{}
	h, _ := newMockHarness(t, Settings{SessionStorage: st})
	ctx := context.Background()
	s, _ := h.DoStart(ctx, startOpts(newFakeSandbox(), "old-leaf"))
	runStoragePrompt(t, s)
	first, err := s.DoStop(ctx)
	if err != nil {
		t.Fatal(err)
	}
	resumed, err := h.DoStart(ctx, harness.StartOptions{SandboxSession: newFakeSandbox(), SessionID: "old-leaf", SessionWorkDir: "/workspace", ResumeFrom: first})
	if err != nil {
		t.Fatal(err)
	}
	// New work: a turn that changes the checkpoint cannot be produced by the
	// mock, so end a turn and fail the save of the second stop only.
	runStoragePrompt(t, resumed)
	st.fmu.Lock()
	st.failures = 1
	st.fmu.Unlock()
	rs := resumed.(*libfxSession)
	rs.mu.Lock()
	rs.state.Checkpoint = "BAUG"
	rs.mu.Unlock()
	if _, err := resumed.DoStop(ctx); err == nil {
		t.Fatal("the failing stop succeeded")
	}
	res, err := resumed.DoDetach(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if leafOf(t, res) == leafOf(t, first) {
		t.Fatalf("the old leaf %q was returned as success", leafOf(t, res))
	}
}

// Concurrent stops: every success names an entry the storage holds, none an
// empty leaf, and only one entry is appended for an unchanged state.
func TestFxConcurrentStops(t *testing.T) {
	st := &failingAppendStorage{failures: 1}
	h, _ := newMockHarness(t, Settings{SessionStorage: st})
	ctx := context.Background()
	s, _ := h.DoStart(ctx, startOpts(newFakeSandbox(), "concurrent"))
	runStoragePrompt(t, s)
	const n = 8
	results := make([]*harness.ResumeSessionState, n)
	errs := make([]error, n)
	var wg sync.WaitGroup
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if i%2 == 0 {
				results[i], errs[i] = s.DoStop(ctx)
			} else {
				results[i], errs[i] = s.DoDetach(ctx)
			}
		}()
	}
	wg.Wait()
	failed := 0
	for i := range results {
		if errs[i] != nil {
			failed++
			continue
		}
		if leafOf(t, results[i]) == "" {
			t.Errorf("stop %d returned an empty leaf", i)
		}
	}
	if failed != 1 {
		t.Errorf("%d stops failed, want the one that met the failing append", failed)
	}
	final, err := s.DoStop(ctx)
	if err != nil {
		t.Fatal(err)
	}
	entries := st.all()
	if len(entries) != 1 || leafOf(t, final) != entries[0].EntryID {
		t.Fatalf("leaf %q, entries %v", leafOf(t, final), entries)
	}
	for i := range results {
		if errs[i] == nil && leafOf(t, results[i]) != entries[0].EntryID {
			t.Errorf("stop %d leaf %q", i, leafOf(t, results[i]))
		}
	}
}

// After destroy a stop appends nothing and never hands out a leaf.
func TestFxStopAfterDestroy(t *testing.T) {
	for _, withStorage := range []bool{true, false} {
		st := &memStorage{}
		settings := Settings{}
		if withStorage {
			settings.SessionStorage = st
		}
		h, _ := newMockHarness(t, settings)
		ctx := context.Background()
		s, _ := h.DoStart(ctx, startOpts(newFakeSandbox(), "destroyed"))
		runStoragePrompt(t, s)
		if err := s.DoDestroy(ctx); err != nil {
			t.Fatal(err)
		}
		for name, stop := range map[string]func(context.Context) (*harness.ResumeSessionState, error){"stop": s.DoStop, "detach": s.DoDetach} {
			res, err := stop(ctx)
			if err == nil || res != nil {
				t.Errorf("%s after destroy (storage %v) = %+v, %v", name, withStorage, res, err)
			}
		}
		if n := len(st.all()); n != 0 {
			t.Errorf("entries after destroy = %d", n)
		}
	}
}
