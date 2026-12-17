package fx

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"sync"

	"github.com/digitallysavvy/go-ai/pkg/harness"
	"github.com/digitallysavvy/go-ai/pkg/harness/fx/internal/libfx"
	"github.com/digitallysavvy/go-ai/pkg/harness/internal/securejson"
)

// Port of TS fx-session-storage.ts and the session-storage half of
// fx-resume-state.ts.

// maxSessionStorageEntries bounds how many entries one Read may return, so a
// misbehaving storage cannot make a resume allocate or walk without limit.
// A parent chain is never longer than the entries read.
const maxSessionStorageEntries = 100_000

// SessionStorageEntry is one record of a session's append-only log.
type SessionStorageEntry struct {
	// EntryID identifies the entry.
	EntryID string `json:"entryId"`
	// ParentEntryID is the entry this one continues from. It is empty on the
	// first entry of a session.
	ParentEntryID string `json:"parentEntryId,omitempty"`
	// Data is opaque JSON written by the harness. The storage keeps it as is.
	Data json.RawMessage `json:"data"`
}

// SessionStorage is a caller-provided append-only log for libfx fx sessions,
// such as an object store, a database table or a stream. When a session
// suspends a turn, detaches or stops, the harness appends one entry holding
// what changed since the previous entry, and the lifecycle state holds only
// the id of that entry (`{"leafId": ...}`). Entries are never changed or
// deleted. A second turn resumed from the same state appends a new branch, and
// each lifecycle state selects its own branch. Without a SessionStorage, the
// lifecycle state holds the whole session (`{"session": ...}`). Either way the
// session is never written into the sandbox. A session that is destroyed
// appends nothing, and a save that failed is retried by the next stop,
// detach or suspend. Port of TS FxSessionStorage.
//
// Implementations must be safe for concurrent use.
type SessionStorage interface {
	// Append adds one entry to the log of a session. An entry whose EntryID
	// the log already holds is a retry of an earlier append and can be
	// ignored.
	Append(ctx context.Context, sessionID string, entry SessionStorageEntry) error

	// Read returns the entries of the log of a session that lead to leafID:
	// the entry whose EntryID is leafID, its parent entry, and so on back to
	// the first entry. The result may also contain other entries of the
	// session, in any order, but at most 100000 of them. ctx is cancelled
	// when the caller gives up on the resume.
	Read(ctx context.Context, sessionID, leafID string) ([]SessionStorageEntry, error)
}

// Lifecycle data errors.
const (
	errLeafWithoutStorage = "The fx lifecycle state was saved through a session storage, but createFx has no sessionStorage to load it from."
	errStorageNeedsLeaf   = "createFx has a sessionStorage, so its lifecycle state must hold a leafId."
)

// fxResumeData is the parsed lifecycle data of an fx session (TS
// FxResumeStateData).
type fxResumeData struct {
	// LeafID is set for `{"leafId": ...}`.
	LeafID string
	// Session is set for `{"session": ...}`.
	Session *fxStoredState
}

var sessionProviders = []string{"gateway", "codex", "grok"}

// parseFxSessionState validates a whole session (TS fxSessionStateSchema):
// a provider, an optional checkpoint and an optional open turn. Unknown keys
// are ignored. It never panics on malformed data.
func parseFxSessionState(raw []byte) (*fxStoredState, error) {
	if err := securejson.Check(raw); err != nil {
		return nil, err
	}
	var probe map[string]json.RawMessage
	if err := json.Unmarshal(raw, &probe); err != nil || probe == nil {
		return nil, errors.New("session must be an object")
	}
	var provider string
	if err := json.Unmarshal(probe["provider"], &provider); err != nil || !containsString(sessionProviders, provider) {
		return nil, errors.New("provider must be one of gateway, codex, grok")
	}
	state := &fxStoredState{Version: 1, SDKVersion: libfx.Version, Provider: provider}
	if v, ok := probe["checkpoint"]; ok {
		if err := json.Unmarshal(v, &state.Checkpoint); err != nil || isNull(v) {
			return nil, errors.New("checkpoint must be a string")
		}
	}
	if v, ok := probe["turn"]; ok {
		if isNull(v) {
			return nil, errors.New("turn must not be null")
		}
		if err := validateTurnState(v); err != nil {
			return nil, fmt.Errorf("turn: %w", err)
		}
		state.Turn = &fxTurnState{}
		if err := json.Unmarshal(v, state.Turn); err != nil {
			return nil, fmt.Errorf("turn: %w", err)
		}
	}
	return state, nil
}

// parseFxResumeStateData validates lifecycle data like TS fxResumeStateSchema:
// exactly one of `session` and a non-empty `leafId`. Data in the old
// state-file form is refused with an *IncompatibleStateError.
func parseFxResumeStateData(data json.RawMessage) (fxResumeData, error) {
	var probe map[string]json.RawMessage
	if json.Unmarshal(bytes.TrimSpace(data), &probe) != nil || probe == nil {
		return fxResumeData{}, errors.New("invalid fx lifecycle state data: must be an object")
	}
	_, hasSession := probe["session"]
	_, hasLeaf := probe["leafId"]
	if !hasSession && !hasLeaf {
		if isLegacyACPData(data) {
			return fxResumeData{}, &IncompatibleStateError{Message: errLegacyStateUnderLibfx, Reason: "sandbox-ACP lifecycle data"}
		}
		if isLibfxData(data) {
			return fxResumeData{}, &IncompatibleStateError{Message: errStateFileForm, Reason: "sandbox state-file lifecycle data"}
		}
		return fxResumeData{}, errors.New("invalid fx lifecycle state data: must hold exactly one of session and leafId")
	}
	if len(probe) != 1 {
		return fxResumeData{}, errors.New("invalid fx lifecycle state data: must hold exactly one of session and leafId")
	}
	if hasLeaf {
		var leaf string
		if err := json.Unmarshal(probe["leafId"], &leaf); err != nil || leaf == "" {
			return fxResumeData{}, errors.New("invalid fx lifecycle state data: leafId must be a non-empty string")
		}
		return fxResumeData{LeafID: leaf}, nil
	}
	session, err := parseFxSessionState(probe["session"])
	if err != nil {
		return fxResumeData{}, fmt.Errorf("invalid fx lifecycle state data: session: %w", err)
	}
	return fxResumeData{Session: session}, nil
}

// parseStorageEntry validates one entry and returns its changed fields. A
// present turn of null records that the open turn ended.
func parseStorageEntry(entry SessionStorageEntry) (map[string]json.RawMessage, error) {
	if entry.EntryID == "" {
		return nil, errors.New("entryId must be a non-empty string")
	}
	if err := securejson.Check(entry.Data); err != nil {
		return nil, err
	}
	var data map[string]json.RawMessage
	if err := json.Unmarshal(entry.Data, &data); err != nil || data == nil {
		return nil, errors.New("data must be an object")
	}
	if v, ok := data["provider"]; ok {
		var p string
		if err := json.Unmarshal(v, &p); err != nil || !containsString(sessionProviders, p) {
			return nil, errors.New("provider must be one of gateway, codex, grok")
		}
	}
	if v, ok := data["checkpoint"]; ok {
		var c string
		if err := json.Unmarshal(v, &c); err != nil {
			return nil, errors.New("checkpoint must be a string")
		}
	}
	if v, ok := data["turn"]; ok && !isNull(v) {
		if err := validateTurnState(v); err != nil {
			return nil, fmt.Errorf("turn: %w", err)
		}
	}
	return data, nil
}

// readSessionState folds the entries of the log that lead to leafID into the
// session state (TS readFxSessionState). Any failure is a *harness.HarnessError.
func readSessionState(ctx context.Context, storage SessionStorage, sessionID, leafID string) (*fxStoredState, error) {
	values, err := storage.Read(ctx, sessionID, leafID)
	if err != nil {
		return nil, err
	}
	if len(values) > maxSessionStorageEntries {
		return nil, harness.NewHarnessError(fmt.Sprintf("The session storage returned more than %d entries for the fx session %q.", maxSessionStorageEntries, sessionID), nil)
	}
	type parsed struct {
		parent string
		data   map[string]json.RawMessage
	}
	entries := make(map[string]parsed, len(values))
	for i, value := range values {
		data, perr := parseStorageEntry(value)
		if perr != nil {
			return nil, harness.NewHarnessError(fmt.Sprintf("Entry %d of the fx session %q is not an fx session entry.", i, sessionID), perr)
		}
		entries[value.EntryID] = parsed{parent: value.ParentEntryID, data: data}
	}

	var chain []map[string]json.RawMessage // leaf first
	visited := map[string]bool{}
	for id := leafID; id != ""; {
		if visited[id] {
			return nil, harness.NewHarnessError(fmt.Sprintf("The entries of the fx session %q form a loop at entry %q.", sessionID, id), nil)
		}
		visited[id] = true
		entry, ok := entries[id]
		if !ok {
			return nil, harness.NewHarnessError(fmt.Sprintf("The session storage has no entry %q for the fx session %q.", id, sessionID), nil)
		}
		chain = append(chain, entry.data)
		id = entry.parent
	}

	state := map[string]json.RawMessage{}
	for i := len(chain) - 1; i >= 0; i-- {
		data := chain[i]
		for _, key := range []string{"provider", "checkpoint"} {
			if v, ok := data[key]; ok {
				state[key] = v
			}
		}
		if v, ok := data["turn"]; ok {
			if isNull(v) {
				delete(state, "turn")
			} else {
				state["turn"] = v
			}
		}
	}
	folded, err := json.Marshal(state)
	if err != nil {
		return nil, err
	}
	result, perr := parseFxSessionState(folded)
	if perr != nil {
		return nil, harness.NewHarnessError(fmt.Sprintf("The entries leading to %q do not form an fx session for %q.", leafID, sessionID), perr)
	}
	return result, nil
}

// sessionSnapshot is the comparable form of a session state.
type sessionSnapshot struct {
	provider   string
	checkpoint string
	turn       string // JSON; empty when there is no open turn
}

func snapshotOf(state *fxStoredState) (sessionSnapshot, error) {
	snap := sessionSnapshot{provider: state.Provider, checkpoint: state.Checkpoint}
	if state.Turn != nil {
		data, err := json.Marshal(state.Turn)
		if err != nil {
			return sessionSnapshot{}, err
		}
		snap.turn = string(data)
	}
	return snap, nil
}

// sessionStorageWriter appends the changes between session states (TS
// createFxSessionStorageWriter). It is safe for concurrent use; writes run one
// at a time, and a failed write does not block later ones.
type sessionStorageWriter struct {
	storage   SessionStorage
	sessionID string

	mu     sync.Mutex
	leafID string
	saved  *sessionSnapshot
}

func newSessionStorageWriter(storage SessionStorage, sessionID, leafID string, savedState *fxStoredState) (*sessionStorageWriter, error) {
	w := &sessionStorageWriter{storage: storage, sessionID: sessionID, leafID: leafID}
	if savedState != nil {
		snap, err := snapshotOf(savedState)
		if err != nil {
			return nil, err
		}
		w.saved = &snap
	}
	return w, nil
}

// write appends the changes since the last written state and returns the id
// of the entry the session now ends at. It appends nothing when nothing
// changed and the session already has an entry.
func (w *sessionStorageWriter) write(ctx context.Context, state *fxStoredState) (string, error) {
	current, err := snapshotOf(state)
	if err != nil {
		return "", err
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	data := map[string]json.RawMessage{}
	if w.saved == nil || w.saved.provider != current.provider {
		if current.provider != "" {
			data["provider"], _ = json.Marshal(current.provider)
		}
	}
	if current.checkpoint != "" && (w.saved == nil || w.saved.checkpoint != current.checkpoint) {
		data["checkpoint"], _ = json.Marshal(current.checkpoint)
	}
	if (w.saved == nil && current.turn != "") || (w.saved != nil && w.saved.turn != current.turn) {
		if current.turn == "" {
			data["turn"] = json.RawMessage("null")
		} else {
			data["turn"] = json.RawMessage(current.turn)
		}
	}
	if w.leafID != "" && len(data) == 0 {
		return w.leafID, nil
	}
	encoded, err := json.Marshal(data)
	if err != nil {
		return "", err
	}
	entryID, err := newEntryID()
	if err != nil {
		return "", err
	}
	// The append is not tied to the caller's cancellation: a suspend or stop
	// that was started must leave the log consistent with the lifecycle state.
	if err := w.storage.Append(context.WithoutCancel(ctx), w.sessionID, SessionStorageEntry{EntryID: entryID, ParentEntryID: w.leafID, Data: encoded}); err != nil {
		return "", err
	}
	w.leafID = entryID
	w.saved = &current
	return entryID, nil
}

// last is the id of the entry the session currently ends at.
func (w *sessionStorageWriter) last() string {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.leafID
}

func newEntryID() (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	b[6] = b[6]&0x0f | 0x40
	b[8] = b[8]&0x3f | 0x80
	h := hex.EncodeToString(b[:])
	return h[0:8] + "-" + h[8:12] + "-" + h[12:16] + "-" + h[16:20] + "-" + h[20:], nil
}
