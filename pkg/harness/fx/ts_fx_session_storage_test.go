package fx

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"sync"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/harness"
)

// memStorage is the in-memory SessionStorage of the TS tests.
type memStorage struct {
	mu      sync.Mutex
	entries []SessionStorageEntry
	readCtx context.Context
	// fixed, when non-nil, is what Read returns.
	fixed []SessionStorageEntry
}

func (m *memStorage) Append(_ context.Context, _ string, e SessionStorageEntry) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	e.Data = append(json.RawMessage(nil), e.Data...)
	m.entries = append(m.entries, e)
	return nil
}

func (m *memStorage) Read(ctx context.Context, _, _ string) ([]SessionStorageEntry, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.readCtx = ctx
	if m.fixed != nil {
		return m.fixed, nil
	}
	return append([]SessionStorageEntry(nil), m.entries...), nil
}

func (m *memStorage) all() []SessionStorageEntry {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]SessionStorageEntry(nil), m.entries...)
}

func testTurn() *fxTurnState {
	return &fxTurnState{ID: "turn-1", Prompt: json.RawMessage(`"go"`), Signature: "signature",
		Models: []*fxModelRecord{}, Tools: []*fxToolRecord{}, EmittedKeys: []string{}, Steers: []fxSteer{}}
}

func jsonOf(t *testing.T, v any) any {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	var out any
	if err := json.Unmarshal(b, &out); err != nil {
		t.Fatal(err)
	}
	return out
}

func rawOf(t *testing.T, s string) json.RawMessage {
	t.Helper()
	if !json.Valid([]byte(s)) {
		t.Fatalf("bad test JSON %s", s)
	}
	return json.RawMessage(s)
}

func entryJSON(t *testing.T, e SessionStorageEntry) any {
	t.Helper()
	return jsonOf(t, e)
}

func wantEqual(t *testing.T, got, want any) {
	t.Helper()
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got  %v\nwant %v", got, want)
	}
}

func newWriter(t *testing.T, st SessionStorage, leaf string, saved *fxStoredState) *sessionStorageWriter {
	t.Helper()
	w, err := newSessionStorageWriter(st, "session-1", leaf, saved)
	if err != nil {
		t.Fatal(err)
	}
	return w
}

// TS: packages/harness-fx/src/fx-session-storage.test.ts :: createFxSessionStorageWriter > appends the whole state as the first entry
func TestTSFxStorageWriterAppendsWholeStateFirst(t *testing.T) {
	st := &memStorage{}
	w := newWriter(t, st, "", nil)
	leaf, err := w.write(context.Background(), &fxStoredState{Provider: "gateway", Checkpoint: "AQID", Turn: testTurn()})
	if err != nil {
		t.Fatal(err)
	}
	entries := st.all()
	if len(entries) != 1 {
		t.Fatalf("entries = %d", len(entries))
	}
	wantEqual(t, entryJSON(t, entries[0]), map[string]any{
		"entryId": leaf,
		"data":    map[string]any{"provider": "gateway", "checkpoint": "AQID", "turn": jsonOf(t, testTurn())},
	})
}

// TS: packages/harness-fx/src/fx-session-storage.test.ts :: createFxSessionStorageWriter > appends only the changed fields, linked to the previous entry
func TestTSFxStorageWriterAppendsOnlyChangedFields(t *testing.T) {
	st := &memStorage{}
	w := newWriter(t, st, "", nil)
	state := &fxStoredState{Provider: "gateway", Checkpoint: "AQID", Turn: testTurn()}
	first, err := w.write(context.Background(), state)
	if err != nil {
		t.Fatal(err)
	}
	state.Turn.EmittedKeys = append(state.Turn.EmittedKeys, "start")
	second, err := w.write(context.Background(), state)
	if err != nil {
		t.Fatal(err)
	}
	turn := testTurn()
	turn.EmittedKeys = []string{"start"}
	wantEqual(t, entryJSON(t, st.all()[1]), map[string]any{
		"entryId": second, "parentEntryId": first,
		"data": map[string]any{"turn": jsonOf(t, turn)},
	})
}

// TS: packages/harness-fx/src/fx-session-storage.test.ts :: createFxSessionStorageWriter > records an ended turn and a new checkpoint
func TestTSFxStorageWriterRecordsEndedTurnAndCheckpoint(t *testing.T) {
	st := &memStorage{}
	w := newWriter(t, st, "", nil)
	if _, err := w.write(context.Background(), &fxStoredState{Provider: "gateway", Checkpoint: "AQID", Turn: testTurn()}); err != nil {
		t.Fatal(err)
	}
	leaf, err := w.write(context.Background(), &fxStoredState{Provider: "gateway", Checkpoint: "BAUG"})
	if err != nil {
		t.Fatal(err)
	}
	wantEqual(t, jsonOf(t, st.all()[1].Data), map[string]any{"checkpoint": "BAUG", "turn": nil})
	got, err := readSessionState(context.Background(), st, "session-1", leaf)
	if err != nil {
		t.Fatal(err)
	}
	if got.Provider != "gateway" || got.Checkpoint != "BAUG" || got.Turn != nil {
		t.Errorf("state = %+v", got)
	}
}

// TS: packages/harness-fx/src/fx-session-storage.test.ts :: createFxSessionStorageWriter > appends nothing when the state did not change
func TestTSFxStorageWriterAppendsNothingWhenUnchanged(t *testing.T) {
	st := &memStorage{}
	w := newWriter(t, st, "", nil)
	state := &fxStoredState{Provider: "gateway", Checkpoint: "AQID"}
	first, err := w.write(context.Background(), state)
	if err != nil {
		t.Fatal(err)
	}
	again, err := w.write(context.Background(), state)
	if err != nil || again != first {
		t.Fatalf("second write = %q, %v; want %q", again, err, first)
	}
	if n := len(st.all()); n != 1 {
		t.Errorf("entries = %d, want 1", n)
	}
}

// TS: packages/harness-fx/src/fx-session-storage.test.ts :: createFxSessionStorageWriter > continues from a restored leaf
func TestTSFxStorageWriterContinuesFromRestoredLeaf(t *testing.T) {
	st := &memStorage{}
	saved := &fxStoredState{Provider: "gateway", Checkpoint: "AQID"}
	w := newWriter(t, st, "restored", saved)
	leaf, err := w.write(context.Background(), saved)
	if err != nil || leaf != "restored" {
		t.Fatalf("write = %q, %v", leaf, err)
	}
	if _, err := w.write(context.Background(), &fxStoredState{Provider: "gateway", Checkpoint: "AQID", Turn: testTurn()}); err != nil {
		t.Fatal(err)
	}
	entries := st.all()
	if len(entries) != 1 || entries[0].EntryID == "" || entries[0].ParentEntryID != "restored" {
		t.Fatalf("entries = %+v", entries)
	}
	wantEqual(t, jsonOf(t, entries[0].Data), map[string]any{"turn": jsonOf(t, testTurn())})
}

// TS: packages/harness-fx/src/fx-session-storage.test.ts :: createFxSessionStorageWriter > writes the state as it was when write was called
func TestTSFxStorageWriterWritesStateAtCallTime(t *testing.T) {
	st := &memStorage{}
	w := newWriter(t, st, "", nil)
	state := &fxStoredState{Provider: "gateway", Turn: testTurn()}
	// write snapshots synchronously, so a change made after it returns cannot
	// reach the entry that was already appended.
	if _, err := w.write(context.Background(), state); err != nil {
		t.Fatal(err)
	}
	state.Turn.EmittedKeys = append(state.Turn.EmittedKeys, "later")
	wantEqual(t, jsonOf(t, st.all()[0].Data), map[string]any{"provider": "gateway", "turn": jsonOf(t, testTurn())})
}

// TS: packages/harness-fx/src/fx-session-storage.test.ts :: readFxSessionState > folds only the entries leading to the leaf, in any order
func TestTSFxStorageReadFoldsOnlyLeafChain(t *testing.T) {
	st := &memStorage{fixed: []SessionStorageEntry{
		{EntryID: "b", ParentEntryID: "a", Data: rawOf(t, `{"checkpoint":"Ag=="}`)},
		{EntryID: "other", ParentEntryID: "a", Data: rawOf(t, `{"checkpoint":"Aw=="}`)},
		{EntryID: "a", Data: rawOf(t, `{"provider":"codex","checkpoint":"AQ=="}`)},
	}}
	got, err := readSessionState(context.Background(), st, "session-1", "b")
	if err != nil {
		t.Fatal(err)
	}
	if got.Provider != "codex" || got.Checkpoint != "Ag==" || got.Turn != nil {
		t.Errorf("state = %+v", got)
	}
}

type ctxKey struct{}

// TS: packages/harness-fx/src/fx-session-storage.test.ts :: readFxSessionState > passes the abort signal to the storage
func TestTSFxStorageReadPassesContext(t *testing.T) {
	ctx, cancel := context.WithCancel(context.WithValue(context.Background(), ctxKey{}, "marker"))
	st := &memStorage{fixed: []SessionStorageEntry{{EntryID: "a", Data: rawOf(t, `{"provider":"gateway"}`)}}}
	if _, err := readSessionState(ctx, st, "session-1", "a"); err != nil {
		t.Fatal(err)
	}
	if st.readCtx != ctx || st.readCtx.Value(ctxKey{}) != "marker" {
		t.Error("Read did not receive the caller's context")
	}
	cancel()
	if st.readCtx.Err() == nil {
		t.Error("cancelling the caller's context does not reach the storage")
	}
}

// TS: packages/harness-fx/src/fx-session-storage.test.ts :: readFxSessionState > fails on $name
func TestTSFxStorageReadFailures(t *testing.T) {
	tests := []struct {
		name    string
		entries []SessionStorageEntry
		leaf    string
		err     string
	}{
		{"an entry that is not an fx session entry", []SessionStorageEntry{{EntryID: "a", Data: rawOf(t, `{"provider":"unknown"}`)}}, "a",
			`Entry 0 of the fx session "session-1" is not an fx session entry.`},
		{"a missing leaf", []SessionStorageEntry{{EntryID: "a", Data: rawOf(t, `{"provider":"gateway"}`)}}, "missing",
			`The session storage has no entry "missing" for the fx session "session-1".`},
		{"a missing parent", []SessionStorageEntry{{EntryID: "a", ParentEntryID: "gone", Data: rawOf(t, `{}`)}}, "a",
			`The session storage has no entry "gone" for the fx session "session-1".`},
		{"a loop", []SessionStorageEntry{{EntryID: "a", ParentEntryID: "b", Data: rawOf(t, `{}`)}, {EntryID: "b", ParentEntryID: "a", Data: rawOf(t, `{}`)}}, "a",
			`The entries of the fx session "session-1" form a loop at entry "a".`},
		{"a chain without a provider", []SessionStorageEntry{{EntryID: "a", Data: rawOf(t, `{"checkpoint":"AQ=="}`)}}, "a",
			`The entries leading to "a" do not form an fx session for "session-1".`},
		// Go-specific bounds and malformed data: an error, never a panic.
		{"data that is not an object", []SessionStorageEntry{{EntryID: "a", Data: rawOf(t, `[1]`)}}, "a",
			`Entry 0 of the fx session "session-1" is not an fx session entry.`},
		{"an empty data field", []SessionStorageEntry{{EntryID: "a"}}, "a",
			`Entry 0 of the fx session "session-1" is not an fx session entry.`},
		{"a checkpoint that is not a string", []SessionStorageEntry{{EntryID: "a", Data: rawOf(t, `{"provider":"gateway","checkpoint":5}`)}}, "a",
			`Entry 0 of the fx session "session-1" is not an fx session entry.`},
		{"a malformed turn", []SessionStorageEntry{{EntryID: "a", Data: rawOf(t, `{"provider":"gateway","turn":{"id":"x"}}`)}}, "a",
			`Entry 0 of the fx session "session-1" is not an fx session entry.`},
		{"an entry without an id", []SessionStorageEntry{{Data: rawOf(t, `{"provider":"gateway"}`)}}, "a",
			`Entry 0 of the fx session "session-1" is not an fx session entry.`},
		{"a prototype-polluting key", []SessionStorageEntry{{EntryID: "a", Data: rawOf(t, `{"provider":"gateway","__proto__":{"x":1}}`)}}, "a",
			`Entry 0 of the fx session "session-1" is not an fx session entry.`},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			_, err := readSessionState(context.Background(), &memStorage{fixed: tc.entries}, "session-1", tc.leaf)
			if err == nil || err.Error() != tc.err {
				t.Fatalf("err = %v, want %q", err, tc.err)
			}
			var he *harness.HarnessError
			if !errors.As(err, &he) {
				t.Errorf("%T is not a *harness.HarnessError", err)
			}
		})
	}
}

func TestFxStorageReadBoundsEntryCount(t *testing.T) {
	entries := make([]SessionStorageEntry, 0, maxSessionStorageEntries+1)
	for i := 0; i <= maxSessionStorageEntries; i++ {
		entries = append(entries, SessionStorageEntry{EntryID: "e", Data: json.RawMessage(`{}`)})
	}
	_, err := readSessionState(context.Background(), &memStorage{fixed: entries}, "session-1", "e")
	if err == nil || !strings.Contains(err.Error(), "more than") {
		t.Fatalf("err = %v", err)
	}
}

func TestFxStorageReadPropagatesStorageError(t *testing.T) {
	want := errors.New("boom")
	_, err := readSessionState(context.Background(), failingStorage{want}, "session-1", "a")
	if !errors.Is(err, want) {
		t.Errorf("err = %v", err)
	}
}

type failingStorage struct{ err error }

func (f failingStorage) Append(context.Context, string, SessionStorageEntry) error { return f.err }
func (f failingStorage) Read(context.Context, string, string) ([]SessionStorageEntry, error) {
	return nil, f.err
}

func TestFxStorageWriterFailureDoesNotBlockLaterWrites(t *testing.T) {
	st := &flakyStorage{memStorage: &memStorage{}, failures: 1}
	w := newWriter(t, st, "", nil)
	state := &fxStoredState{Provider: "gateway"}
	if _, err := w.write(context.Background(), state); err == nil {
		t.Fatal("first write succeeded")
	}
	if _, err := w.write(context.Background(), state); err != nil {
		t.Fatalf("retry failed: %v", err)
	}
	entries := st.all()
	if len(entries) != 1 || entries[0].ParentEntryID != "" {
		t.Errorf("entries = %+v", entries)
	}
}

type flakyStorage struct {
	*memStorage
	failures int
}

func (f *flakyStorage) Append(ctx context.Context, id string, e SessionStorageEntry) error {
	if f.failures > 0 {
		f.failures--
		return errors.New("append failed")
	}
	return f.memStorage.Append(ctx, id, e)
}

var sessionJSON = `{"provider":"gateway","checkpoint":"Y2hlY2twb2ludA==","turn":{"id":"turn-1","prompt":"go","signature":"signature","models":[{"fingerprint":"fingerprint","body":"data: {}\n\n","status":200,"complete":true,"emittedParts":0,"emittedOutput":{"text":0,"reasoning":0},"attempt":0}],"tools":[{"id":"call-1","name":"bash","input":{"command":"pwd"},"status":"waiting","approvalId":"fx:call-1"}],"emittedKeys":["start"],"steers":[]}}`

// TS: packages/harness-fx/src/fx-resume-state.test.ts :: fxResumeStateSchema > accepts the whole session
func TestTSFxResumeStateAcceptsWholeSession(t *testing.T) {
	d, err := parseFxResumeStateData(rawOf(t, `{"session":`+sessionJSON+`}`))
	if err != nil {
		t.Fatal(err)
	}
	if d.Session == nil || d.LeafID != "" || d.Session.Provider != "gateway" || d.Session.Checkpoint != "Y2hlY2twb2ludA==" ||
		d.Session.Turn == nil || d.Session.Turn.EmittedKeys[0] != "start" || d.Session.Turn.Tools[0].ApprovalID != "fx:call-1" {
		t.Errorf("parsed = %+v", d)
	}
}

// TS: packages/harness-fx/src/fx-resume-state.test.ts :: fxResumeStateSchema > accepts a session storage leaf
func TestTSFxResumeStateAcceptsLeaf(t *testing.T) {
	d, err := parseFxResumeStateData(rawOf(t, `{"leafId":"entry-1"}`))
	if err != nil || d.LeafID != "entry-1" || d.Session != nil {
		t.Errorf("parsed = %+v, %v", d, err)
	}
}

// TS: packages/harness-fx/src/fx-resume-state.test.ts :: fxResumeStateSchema > rejects $name
func TestTSFxResumeStateRejects(t *testing.T) {
	for name, data := range map[string]string{
		"both a session and a leaf":     `{"session":{"provider":"gateway"},"leafId":"entry-1"}`,
		"neither a session nor a leaf":  `{}`,
		"an empty leaf":                 `{"leafId":""}`,
		"a session without a provider":  `{"session":{}}`,
		"a leaf that is not a string":   `{"leafId":5}`,
		"a null session":                `{"session":null}`,
		"data that is not an object":    `[1]`,
		"a session with a bad turn":     `{"session":{"provider":"gateway","turn":{}}}`,
		"a session with a bad provider": `{"session":{"provider":"other"}}`,
		"a session with a null turn":    `{"session":{"provider":"gateway","turn":null}}`,
		"an extra key next to the leaf": `{"leafId":"a","extra":1}`,
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := parseFxResumeStateData(rawOf(t, data)); err == nil {
				t.Error("accepted")
			}
		})
	}
}

func storageSessionStart(sb *fakeSandbox) harness.StartOptions {
	return startOpts(sb, "state-session")
}

func runStoragePrompt(t *testing.T, s harness.Session) {
	t.Helper()
	if err := doTurn(t, s, harness.PromptTurnOptions{Prompt: harness.TextPrompt("go")}); err != nil {
		t.Fatal(err)
	}
}

func assertNoSandboxState(t *testing.T, sb *fakeSandbox) {
	t.Helper()
	sb.mu.Lock()
	defer sb.mu.Unlock()
	if len(sb.files) != 0 || len(sb.writes) != 0 || len(sb.reads) != 0 || len(sb.commands) != 0 {
		t.Errorf("sandbox touched: files=%v writes=%d reads=%v commands=%d", sb.files, len(sb.writes), sb.reads, len(sb.commands))
	}
}

// TS: packages/harness-fx/src/fx-harness.test.ts :: fx session state > resumes from the storage leaf and appends only changed state
func TestTSFxSessionResumesFromStorageLeaf(t *testing.T) {
	st := &memStorage{}
	h, m := newMockHarness(t, Settings{SessionStorage: st})
	ctx := context.Background()
	sb := newFakeSandbox()
	first, err := h.DoStart(ctx, storageSessionStart(sb))
	if err != nil {
		t.Fatal(err)
	}
	runStoragePrompt(t, first)
	firstState, err := first.DoStop(ctx)
	if err != nil {
		t.Fatal(err)
	}
	entries := st.all()
	if len(entries) != 1 {
		t.Fatalf("entries = %d", len(entries))
	}
	wantEqual(t, jsonOf(t, firstState.Data), map[string]any{"leafId": entries[0].EntryID})
	wantEqual(t, jsonOf(t, entries[0]), map[string]any{
		"entryId": entries[0].EntryID,
		"data":    map[string]any{"provider": "gateway", "checkpoint": "AQID"},
	})

	opts := storageSessionStart(sb)
	opts.ResumeFrom = firstState
	second, err := h.DoStart(ctx, opts)
	if err != nil {
		t.Fatal(err)
	}
	runStoragePrompt(t, second)
	if got := m.opts(); string(got[len(got)-1].Checkpoint) != "\x01\x02\x03" {
		t.Errorf("resumed checkpoint = %v", got[len(got)-1].Checkpoint)
	}
	secondState, err := second.DoStop(ctx)
	if err != nil {
		t.Fatal(err)
	}
	wantEqual(t, jsonOf(t, secondState.Data), jsonOf(t, firstState.Data))
	if n := len(st.all()); n != 1 {
		t.Errorf("entries = %d, want 1", n)
	}
}

// TS: packages/harness-fx/src/fx-harness.test.ts :: fx session state > never stores session state in the sandbox
func TestTSFxSessionNeverStoresStateInSandbox(t *testing.T) {
	// TS runs this with createFx() and no session storage: the session lives
	// in the lifecycle state. Go checks that configuration and the storage one.
	t.Run("no session storage", func(t *testing.T) { neverStoresStateInSandbox(t, nil) })
	t.Run("session storage", func(t *testing.T) { neverStoresStateInSandbox(t, &memStorage{}) })
}

func neverStoresStateInSandbox(t *testing.T, st *memStorage) {
	settings := Settings{}
	if st != nil {
		settings.SessionStorage = st
	}
	h, m := newMockHarness(t, settings)
	ctx := context.Background()
	sb := newFakeSandbox()
	m.setRun(func(_ context.Context, o runtimeOptions) error {
		_, _ = invoke(o, "custom", "custom-id", map[string]any{})
		return nil
	})
	opts := harness.TurnSettings{Tools: []harness.ToolSpec{{Name: "custom"}}}
	s, err := h.DoStart(ctx, storageSessionStart(sb))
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
	continueFrom, err := s.DoSuspendTurn(ctx)
	if err != nil {
		t.Fatal(err)
	}
	_ = waitDone(t, first)
	resumeOpts := storageSessionStart(sb)
	resumeOpts.ContinueFrom = continueFrom
	resumed, err := h.DoStart(ctx, resumeOpts)
	if err != nil {
		t.Fatal(err)
	}
	continued, err := resumed.DoContinueTurn(ctx, harness.ContinueTurnOptions{TurnSettings: opts, Emit: func(harness.StreamPart) {}})
	if err != nil {
		t.Fatal(err)
	}
	if err := continued.SubmitToolResult(ctx, harness.ToolResultSubmission{ToolCallID: "custom-id", Output: "ok"}); err != nil {
		t.Fatal(err)
	}
	if err := waitDone(t, continued); err != nil {
		t.Fatal(err)
	}
	if _, err := resumed.DoStop(ctx); err != nil {
		t.Fatal(err)
	}
	if err := s.DoDestroy(ctx); err != nil {
		t.Fatal(err)
	}
	assertNoSandboxState(t, sb)
	// The suspended turn reached the storage instead.
	if st != nil {
		if n := len(st.all()); n == 0 {
			t.Error("nothing was appended to the session storage")
		}
	}
}

// TS: packages/harness-fx/src/fx-harness.test.ts :: fx session state > appends nothing when the session is destroyed
func TestTSFxSessionDestroyAppendsNothing(t *testing.T) {
	st := &memStorage{}
	h, _ := newMockHarness(t, Settings{SessionStorage: st})
	s, err := h.DoStart(context.Background(), storageSessionStart(newFakeSandbox()))
	if err != nil {
		t.Fatal(err)
	}
	runStoragePrompt(t, s)
	if err := s.DoDestroy(context.Background()); err != nil {
		t.Fatal(err)
	}
	if n := len(st.all()); n != 0 {
		t.Errorf("entries = %v, want none", st.all())
	}
}

// TS: packages/harness-fx/src/fx-harness.test.ts :: fx session state > fails to start from a leaf without a session storage
func TestTSFxSessionLeafWithoutStorageFails(t *testing.T) {
	h, _ := newMockHarness(t, Settings{})
	opts := storageSessionStart(newFakeSandbox())
	opts.ResumeFrom = &harness.ResumeSessionState{HarnessID: "fx", SpecificationVersion: "harness-v1", Data: rawOf(t, `{"leafId":"entry-1"}`)}
	_, err := h.DoStart(context.Background(), opts)
	if err == nil || !strings.Contains(err.Error(), "createFx has no sessionStorage to load it from") {
		t.Errorf("err = %v", err)
	} else if err.Error() != "The fx lifecycle state was saved through a session storage, but createFx has no sessionStorage to load it from." {
		t.Errorf("message differs from TS: %v", err)
	}
}

// TS: packages/harness-fx/src/fx-harness.test.ts :: fx session state > fails to start from a whole session with a session storage
func TestTSFxSessionWholeSessionWithStorageFails(t *testing.T) {
	ctx := context.Background()
	sb := newFakeSandbox()
	plain, _ := newMockHarness(t, Settings{})
	s, err := plain.DoStart(ctx, storageSessionStart(sb))
	if err != nil {
		t.Fatal(err)
	}
	runStoragePrompt(t, s)
	resumeFrom, err := s.DoStop(ctx)
	if err != nil {
		t.Fatal(err)
	}
	withStorage, _ := newMockHarness(t, Settings{SessionStorage: &memStorage{}})
	opts := storageSessionStart(sb)
	opts.ResumeFrom = resumeFrom
	_, err = withStorage.DoStart(ctx, opts)
	if err == nil || !strings.Contains(err.Error(), "createFx has a sessionStorage, so its lifecycle state must hold a leafId.") {
		t.Errorf("err = %v", err)
	}
	// A TS-style whole-session lifecycle state is refused the same way.
	opts.ResumeFrom = &harness.ResumeSessionState{HarnessID: "fx", SpecificationVersion: "harness-v1", Data: rawOf(t, `{"session":{"provider":"gateway"}}`)}
	if _, err = withStorage.DoStart(ctx, opts); err == nil || !strings.Contains(err.Error(), "must hold a leafId") {
		t.Errorf("session data err = %v", err)
	}
}
