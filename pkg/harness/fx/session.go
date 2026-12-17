package fx

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sort"
	"strings"
	"sync"

	"github.com/digitallysavvy/go-ai/pkg/harness"
	"github.com/digitallysavvy/go-ai/pkg/harness/fx/internal/libfx"
	"github.com/digitallysavvy/go-ai/pkg/harness/harnessutil"
	"github.com/digitallysavvy/go-ai/pkg/harness/internal/jsstr"
	"github.com/digitallysavvy/go-ai/pkg/harness/internal/posixpath"
	"github.com/digitallysavvy/go-ai/pkg/harness/internal/securejson"
	"github.com/digitallysavvy/go-ai/pkg/internal/guard"
	"github.com/digitallysavvy/go-ai/pkg/internal/jsonorder"
)

// Port of TS fx-session.ts: a harness session on the libfx runtime. Each
// turn starts a fresh core from the session checkpoint, records every model
// response and tool outcome in a private state file in the sandbox, and
// checkpoints the core when the turn finishes. A suspended or interrupted
// turn continues cold from that state: recorded model responses replay
// without network requests, and a tool call that was executing when the
// turn stopped is answered with a fixed "outcome unknown" error instead of
// running again.

const interruptedToolText = "This tool execution was interrupted and its outcome is unknown. It was not executed again. Inspect the sandbox before retrying."

type libfxSession struct {
	h        *libfxHarness
	start    harness.StartOptions
	isResume bool
	store    *stateStore // nil when the session lives in Settings.SessionStorage
	storage  SessionStorage
	writer   *sessionStorageWriter
	remote   *remoteOps
	auth     fxAuthentication
	broker   *credentialBroker

	saveMu sync.Mutex // orders snapshots with their writes

	// approvalRequirements is decided once per tool call and shared by the
	// batch publication and the execution callback (TS approvalRequirements).
	approvalMu           sync.Mutex
	approvalRequirements map[string]*approvalRequirement

	mu      sync.Mutex // guards everything below and every turn's state
	state   *fxStoredState
	stopped bool
	active  *activeTurn
}

// approvalRequirement is one tool call's decided approval requirement.
type approvalRequirement struct {
	once  sync.Once
	value bool
}

// fxWriteProtectedPaths are the workspace paths that hold fx configuration or
// skills, which can run code or change the agent's behavior in later sessions.
// Writes to them always require host approval unless the permission mode is
// allow-all (TS FX_WRITE_PROTECTED_PATHS, 71bef690f9).
var fxWriteProtectedPaths = []string{".agents/skills", ".fx"}

// toolRequiresApprovalFor reports whether a tool call needs approval: the
// permission mode decides, and under allow-edits an edit tool still needs it
// for a write-protected path. A recorded approval ID means approval was already
// requested, including in a previous process. It runs a sandbox command for a
// protected-path check, so the caller must not hold s.mu. Mirrors TS
// toolRequiresApproval in fx-session.ts.
func (a *activeTurn) toolRequiresApprovalFor(recordID, approvalID string, input json.RawMessage, providerExecuted bool, kind harness.BuiltinToolUseKind) bool {
	if !providerExecuted {
		return false
	}
	if approvalID != "" {
		return true
	}
	s := a.s
	s.approvalMu.Lock()
	if s.approvalRequirements == nil {
		s.approvalRequirements = map[string]*approvalRequirement{}
	}
	requirement := s.approvalRequirements[recordID]
	if requirement == nil {
		requirement = &approvalRequirement{}
		s.approvalRequirements[recordID] = requirement
	}
	s.approvalMu.Unlock()
	requirement.once.Do(func() {
		mode := a.permissionMode()
		switch {
		case toolRequiresApproval(mode, kind):
			requirement.value = true
		case mode == harness.PermissionModeAllowEdits && kind == harness.BuiltinToolUseKindEdit:
			requirement.value = a.isFxWriteProtected(input)
		}
	})
	return requirement.value
}

// isFxWriteProtected is TS isFxWriteProtected: an edit tool call whose
// file_path is not a string, or that touches a write-protected path, needs
// approval.
func (a *activeTurn) isFxWriteProtected(input json.RawMessage) bool {
	var fields struct {
		FilePath  json.RawMessage `json:"file_path"`
		Content   json.RawMessage `json:"content"`
		NewString json.RawMessage `json:"new_string"`
	}
	var filePath string
	if json.Unmarshal(input, &fields) != nil || json.Unmarshal(fields.FilePath, &filePath) != nil {
		return true
	}
	// The guarded write carries the content in its command line: content over
	// its limit cannot be written by it and needs approval (an edit's result
	// size is estimated below; only a file that grows after the approval
	// fails at write time with ErrGuardedWriteTooLarge).
	for _, raw := range []json.RawMessage{fields.Content, fields.NewString} {
		var text string
		if len(raw) > 0 && json.Unmarshal(raw, &text) == nil && !harnessutil.GuardedWriteContentFits(text) {
			return true
		}
	}
	workDir := a.s.start.SessionWorkDir
	protected, err := harnessutil.IsSandboxWriteProtectedPath(a.ctx, harnessutil.IsSandboxWriteProtectedPathOptions{
		Sandbox:             a.s.remote.sandbox,
		WorkDir:             workDir,
		Paths:               []string{posixpath.Resolve(workDir, filePath)},
		WriteProtectedPaths: fxWriteProtectedPaths,
		// A symlink component is what a process in the sandbox swaps in
		// between this decision and the write: it needs approval.
		RejectSymlinkComponents: true,
	})
	if err != nil || protected {
		return true
	}
	// Without the tools the guarded write needs, an auto-approved write would
	// be unguarded: ask for approval instead.
	if !a.s.remote.guardedWriteSupported(a.ctx) {
		return true
	}
	// A target the guarded write cannot replace faithfully (a writable file in
	// a directory the user cannot write, a hard-linked file, a file of another
	// user, read-only, special) was writable in place before the guarded
	// write: ask for approval; the approved write is the ordinary one.
	target := posixpath.Resolve(workDir, filePath)
	replaceable, err := harnessutil.GuardedWriteReplaceable(a.ctx, a.s.remote.sandbox, target)
	if err != nil || !replaceable {
		return true
	}
	// An edit's result is the file with old_string replaced by new_string:
	// when that cannot fit the guarded write the edit asks for approval now
	// (the approved write is the ordinary one) instead of failing at write
	// time.
	var edit struct {
		OldString *string `json:"old_string"`
		NewString *string `json:"new_string"`
	}
	if json.Unmarshal(input, &edit) == nil && edit.OldString != nil && edit.NewString != nil {
		size, err := harnessutil.GuardedWriteFileSize(a.ctx, a.s.remote.sandbox, target)
		if err != nil {
			return true
		}
		result := size - int64(len(*edit.OldString)) + int64(len(*edit.NewString))
		return result > 0 && (result > int64(^uint(0)>>1) || !harnessutil.GuardedWriteSizeFits(int(result)))
	}
	return false
}

func newPlaceholderCredential() string {
	var b [24]byte
	_, _ = rand.Read(b[:])
	return "fx-brokered-" + hex.EncodeToString(b[:])
}

func startLibfxSession(ctx context.Context, h *libfxHarness, opts harness.StartOptions) (harness.Session, error) {
	if err := ctx.Err(); err != nil {
		return nil, context.Cause(ctx)
	}
	if err := harness.ValidatePermissionMode(HarnessID, opts.PermissionMode); err != nil {
		return nil, err
	}
	var resume *resumeRef
	switch {
	case opts.ContinueFrom != nil:
		resume = &resumeRef{opts.ContinueFrom.HarnessID, opts.ContinueFrom.SpecificationVersion, opts.ContinueFrom.Data}
	case opts.ResumeFrom != nil && opts.ResumeFrom.ContinueFrom != nil:
		c := opts.ResumeFrom.ContinueFrom
		resume = &resumeRef{c.HarnessID, c.SpecificationVersion, c.Data}
	case opts.ResumeFrom != nil:
		resume = &resumeRef{opts.ResumeFrom.HarnessID, opts.ResumeFrom.SpecificationVersion, opts.ResumeFrom.Data}
	}
	if resume != nil && (resume.harnessID != HarnessID || resume.spec != harness.SpecificationVersion) {
		return nil, errors.New("Cannot import lifecycle state from a different harness.") //nolint:staticcheck // matches TS SDK's exact error text
	}
	var stateFileName, leafID string
	storage := h.settings.SessionStorage
	if resume != nil {
		d, err := parseFxResumeStateData(resume.data)
		if err != nil {
			return nil, err
		}
		switch {
		case storage != nil && d.LeafID == "":
			return nil, harness.NewHarnessError(errStorageNeedsLeaf, nil)
		case storage == nil && d.LeafID != "":
			return nil, harness.NewHarnessError(errLeafWithoutStorage, nil)
		case storage == nil && d.File == nil:
			return nil, errors.New("invalid fx lifecycle state data: this fx harness keeps the session in the sandbox state file, not in the lifecycle state")
		}
		leafID = d.LeafID
		if d.File != nil {
			stateFileName = d.File.StateFileName
		}
	}
	var auth fxAuthentication
	var authErr error
	if resume == nil {
		if auth, authErr = h.resolve(ctx, h.settings.Auth, ""); authErr != nil {
			return nil, authErr
		}
	}
	sandbox := harnessutil.GetRestrictedSandboxSession(opts.SandboxSession)
	if sandbox == nil {
		return nil, errors.New("fx requires a sandbox session")
	}
	var store *stateStore
	var writer *sessionStorageWriter
	var err error
	state := &fxStoredState{Version: 1, SDKVersion: libfx.Version}
	if storage == nil {
		if store, err = newStateStore(ctx, sandbox, opts.SessionID, opts.SessionWorkDir, stateFileName); err != nil {
			return nil, err
		}
	}
	if resume != nil {
		if storage != nil {
			if state, err = readSessionState(ctx, storage, opts.SessionID, leafID); err != nil {
				return nil, err
			}
			if writer, err = newSessionStorageWriter(storage, opts.SessionID, leafID, state); err != nil {
				return nil, err
			}
		} else if state, err = store.load(ctx); err != nil {
			return nil, err
		}
		required := state.Provider
		if required == "" {
			required = "gateway"
		}
		if auth, err = h.resolve(ctx, h.settings.Auth, required); err != nil {
			return nil, err
		}
	}
	state.Provider = auth.Provider
	state.SDKVersion = libfx.Version
	if storage != nil && writer == nil {
		if writer, err = newSessionStorageWriter(storage, opts.SessionID, "", nil); err != nil {
			return nil, err
		}
	}
	s := &libfxSession{
		h:        h,
		start:    opts,
		isResume: resume != nil,
		store:    store,
		storage:  storage,
		writer:   writer,
		remote:   newRemoteOps(sandbox, opts.SessionWorkDir),
		auth:     auth,
		broker:   &credentialBroker{placeholder: newPlaceholderCredential(), real: auth.APIKey},
		state:    state,
	}
	if err := s.save(ctx); err != nil {
		return nil, err
	}
	return s, nil
}

type resumeRef struct {
	harnessID string
	spec      string
	data      json.RawMessage
}

// save writes a snapshot of the state. Callers must not hold s.mu.
func (s *libfxSession) save(ctx context.Context) error {
	s.saveMu.Lock()
	defer s.saveMu.Unlock()
	s.mu.Lock()
	data, err := jsstr.Marshal(s.state)
	s.mu.Unlock()
	if err != nil {
		return err
	}
	if s.store == nil {
		// A session storage is written only when the session suspends or
		// stops (see persist).
		return nil
	}
	return s.store.save(ctx, data)
}

// persist appends the changes since the last entry to the session storage and
// returns the id of the entry the session now ends at. Without a session
// storage it writes the state file instead and returns "". Callers must not
// hold s.mu.
func (s *libfxSession) persist(ctx context.Context) (string, error) {
	if s.writer == nil {
		return "", s.save(ctx)
	}
	s.saveMu.Lock()
	defer s.saveMu.Unlock()
	s.mu.Lock()
	snapshot := *s.state
	if s.state.Turn != nil {
		turn := *s.state.Turn
		snapshot.Turn = &turn
	}
	s.mu.Unlock()
	return s.writer.write(ctx, &snapshot)
}

// lifecycleData is the `data` of the lifecycle states this session returns.
func (s *libfxSession) lifecycleData() any {
	if s.writer != nil {
		return struct {
			LeafID string `json:"leafId"`
		}{s.writer.last()}
	}
	return libfxResumeData{Version: 1, StateFileName: s.store.fileName}
}

func (s *libfxSession) SessionID() string { return s.start.SessionID }
func (s *libfxSession) IsResume() bool    { return s.isResume }

func (s *libfxSession) DoPromptTurn(ctx context.Context, opts harness.PromptTurnOptions) (harness.PromptControl, error) {
	return s.runTurn(ctx, opts.TurnSettings, &opts.Prompt, opts.ResponseFormat, opts.Emit)
}

func (s *libfxSession) DoContinueTurn(ctx context.Context, opts harness.ContinueTurnOptions) (harness.PromptControl, error) {
	return s.runTurn(ctx, opts.TurnSettings, nil, opts.ResponseFormat, opts.Emit)
}

func (s *libfxSession) DoCompact(context.Context, string) error {
	return harness.NewCapabilityUnsupportedError("Stable libfx does not expose manual context compaction.", HarnessID, nil)
}

func (s *libfxSession) continuation() *harness.ContinueTurnState {
	st, _ := harness.NewContinueTurnState(HarnessID, s.lifecycleData())
	return st
}

func (s *libfxSession) DoSuspendTurn(ctx context.Context) (*harness.ContinueTurnState, error) {
	s.mu.Lock()
	stopped, active := s.stopped, s.active
	s.mu.Unlock()
	if stopped {
		return nil, errors.New("fx session has been stopped.") //nolint:staticcheck // matches TS SDK's exact error text
	}
	if active != nil {
		active.suspend()
	}
	if _, err := s.persist(ctx); err != nil {
		return nil, err
	}
	return s.continuation(), nil
}

func (s *libfxSession) stop(ctx context.Context, destroy bool) (*harness.ResumeSessionState, error) {
	s.mu.Lock()
	stopped, active := s.stopped, s.active
	s.mu.Unlock()
	if !stopped {
		if active != nil {
			active.suspend()
		}
		s.mu.Lock()
		s.stopped = true
		s.mu.Unlock()
		// A destroyed session appends nothing to a session storage.
		if s.writer == nil || !destroy {
			if _, err := s.persist(ctx); err != nil {
				return nil, err
			}
		}
	}
	st, err := harness.NewResumeSessionState(HarnessID, s.lifecycleData())
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	open := s.state.Turn != nil
	s.mu.Unlock()
	if open {
		st.ContinueFrom = s.continuation()
	}
	return st, nil
}

func (s *libfxSession) DoDetach(ctx context.Context) (*harness.ResumeSessionState, error) {
	return s.stop(ctx, false)
}

func (s *libfxSession) DoStop(ctx context.Context) (*harness.ResumeSessionState, error) {
	return s.stop(ctx, false)
}

func (s *libfxSession) DoDestroy(ctx context.Context) error {
	_, err := s.stop(ctx, true)
	return err
}

// turnSignature hashes the settings a continued turn must not change. Go
// computes it its own way, so a turn suspended by a TS host continues only
// there.
func (s *libfxSession) turnSignature(settings harness.TurnSettings, responseFormat *harness.ResponseFormat, fast, ultrafast *bool) string {
	sig := struct {
		Model          string                        `json:"model,omitempty"`
		Skills         []harness.Skill               `json:"skills"`
		Instructions   string                        `json:"instructions,omitempty"`
		Tools          []harness.ToolSpec            `json:"tools"`
		ResponseFormat *harness.ResponseFormat       `json:"responseFormat,omitempty"`
		Filtering      *harness.BuiltinToolFiltering `json:"filtering,omitempty"`
		PermissionMode harness.PermissionMode        `json:"permissionMode,omitempty"`
		MCPServers     map[string]any                `json:"mcpServers,omitempty"`
		Effort         string                        `json:"effort,omitempty"`
		Fast           *bool                         `json:"fast,omitempty"`
		Ultrafast      *bool                         `json:"ultrafast,omitempty"`
		MCPServerOrder []string                      `json:"mcpServerOrder,omitempty"`
	}{settings.Model, settings.Skills, settings.Instructions, settings.Tools, responseFormat, s.start.BuiltinToolFiltering,
		s.start.PermissionMode, s.h.settings.MCPServers, s.h.settings.Effort, fast, ultrafast, s.mcpServerOrder()}
	data, _ := jsstr.MarshalCanonical(sig)
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

// mcpServerOrder is the server order a continued turn must keep: nil
// while it is the default sorted order, so signatures from before
// Settings.MCPServerOrder are unchanged.
func (s *libfxSession) mcpServerOrder() []string {
	servers := s.h.settings.MCPServers
	names := mcpServerNames(servers, s.h.settings.MCPServerOrder)
	if sort.StringsAreSorted(names) {
		return nil
	}
	return names
}

// promptJSON converts a harness prompt to the libfx prompt (TS toPrompt).
func promptJSON(p harness.Prompt) (json.RawMessage, error) {
	content, err := harnessutil.ExtractPromptContent(p)
	if err != nil {
		return nil, err
	}
	if content.IsText() {
		return jsstr.Marshal(content.Text)
	}
	type block struct {
		Type     string `json:"type"`
		Text     string `json:"text,omitempty"`
		Data     string `json:"data,omitempty"`
		MimeType string `json:"mimeType,omitempty"`
	}
	blocks := make([]block, 0, len(content.Parts))
	for _, part := range content.Parts {
		if part.Type == "text" {
			blocks = append(blocks, block{Type: "text", Text: part.Text})
		} else {
			blocks = append(blocks, block{Type: "image", Data: part.Data, MimeType: part.MediaType})
		}
	}
	return jsstr.Marshal(blocks)
}

func promptBlocks(raw json.RawMessage) ([]libfx.PromptBlock, error) {
	var text string
	if json.Unmarshal(raw, &text) == nil {
		return []libfx.PromptBlock{{Type: "text", Text: text}}, nil
	}
	var blocks []struct {
		Type     string `json:"type"`
		Text     string `json:"text"`
		Data     string `json:"data"`
		MimeType string `json:"mimeType"`
	}
	if err := json.Unmarshal(raw, &blocks); err != nil {
		return nil, fmt.Errorf("invalid saved fx prompt: %w", err)
	}
	out := make([]libfx.PromptBlock, len(blocks))
	for i, b := range blocks {
		out[i] = libfx.PromptBlock{Type: b.Type, Text: b.Text, Data: b.Data, MimeType: b.MimeType}
	}
	return out, nil
}

func (s *libfxSession) serviceTier() (fast, ultrafast *bool) {
	switch s.h.settings.ServiceTier {
	case ServiceTierFast:
		return boolPtr(true), boolPtr(false)
	case ServiceTierUltrafast:
		return boolPtr(false), boolPtr(true)
	}
	return nil, nil
}

func (s *libfxSession) runTurn(ctx context.Context, settings harness.TurnSettings, prompt *harness.Prompt, responseFormat *harness.ResponseFormat, emit harness.EmitFunc) (harness.PromptControl, error) {
	continuing := prompt == nil
	s.mu.Lock()
	if s.stopped {
		s.mu.Unlock()
		return nil, errors.New("fx session has been stopped.") //nolint:staticcheck // matches TS SDK's exact error text
	}
	// Wait for the previous turn's goroutine when it is ending: its state is
	// already cleared (Turn == nil), or the caller aborted it and its failure
	// path, which clears the turn, has not run yet. The agent settles a caller
	// abort at once, so a prompt that follows it can find the turn still
	// open (TS clears state.turn in the failing turn before the abort is
	// seen). A suspended turn keeps its state and is not waited for. The wait
	// is bounded by this prompt's own ctx.
	if active := s.active; active != nil && (s.state.Turn == nil || (!active.suspending && active.caller.Err() != nil)) {
		var waitErr error
		_ = active.controlWaitLocked(func() error {
			s.mu.Unlock()
			select {
			case <-active.settled:
			case <-ctx.Done():
				waitErr = context.Cause(ctx)
			}
			s.mu.Lock()
			return nil
		})
		if waitErr != nil {
			s.mu.Unlock()
			return nil, waitErr
		}
	}
	fast, ultrafast := s.serviceTier()
	signature := s.turnSignature(settings, responseFormat, fast, ultrafast)
	if continuing {
		if s.state.Turn == nil {
			s.mu.Unlock()
			return nil, errors.New("There is no suspended fx turn to continue.") //nolint:staticcheck // matches TS SDK's exact error text
		}
		if s.state.Turn.Signature != signature {
			s.mu.Unlock()
			return nil, errors.New("Cannot change fx settings while continuing an unfinished turn.") //nolint:staticcheck // matches TS SDK's exact error text
		}
		if a := s.active; a != nil {
			a.emitTarget = emit
			s.mu.Unlock()
			return a, nil
		}
	} else {
		if s.state.Turn != nil {
			s.mu.Unlock()
			return nil, errors.New("Continue the unfinished fx turn before prompting again.") //nolint:staticcheck // matches TS SDK's exact error text
		}
		s.mu.Unlock()
		promptRaw, err := promptJSON(*prompt)
		if err != nil {
			return nil, err
		}
		var rf json.RawMessage
		if responseFormat != nil {
			rf, _ = jsstr.Marshal(responseFormat)
		}
		s.mu.Lock()
		if s.state.Turn != nil {
			s.mu.Unlock()
			return nil, errors.New("Continue the unfinished fx turn before prompting again.") //nolint:staticcheck // matches TS SDK's exact error text
		}
		s.state.Turn = &fxTurnState{
			ID: randomUUID(), Prompt: promptRaw, Signature: signature, ResponseFormat: rf,
			Models: []*fxModelRecord{}, Tools: []*fxToolRecord{}, EmittedKeys: []string{}, Steers: []fxSteer{},
		}
	}
	turn := s.state.Turn
	a := newActiveTurn(ctx, s, turn, emit, settings, fast, ultrafast)
	s.active = a
	s.mu.Unlock()
	guard.Go("fx: the turn goroutine", a.runTurnBody, a.finishRun)
	return a, nil
}

func randomUUID() string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	h := hex.EncodeToString(b[:])
	return h[0:8] + "-" + h[8:12] + "-" + h[12:16] + "-" + h[16:20] + "-" + h[20:]
}

type registeredTool struct {
	providerExecuted bool
	kind             harness.BuiltinToolUseKind
}

type toolIdentity struct{ id, name string }

// pendingOutputEntry is a model request context for the next delta, or a
// deferred flush (TS pendingOutput).
type pendingOutputEntry struct {
	requestIndex int
	record       *fxModelRecord
	flush        func()
}

// activeTurn is one running turn and its prompt control. All fields after
// the immutable ones are guarded by s.mu.
type activeTurn struct {
	s         *libfxSession
	turn      *fxTurnState
	settings  harness.TurnSettings
	fast      *bool
	ultrafast *bool

	// caller is the DoPromptTurn/DoContinueTurn ctx: its cancellation is
	// the caller's abort, read synchronously at every abort check. ctx is
	// the turn's own ctx, cancelled by that abort or by a suspension.
	caller context.Context
	ctx    context.Context
	cancel context.CancelCauseFunc
	// settled closes when the turn body and its cleanup have finished;
	// suspend and the next turn wait for it. done (PromptControl.Done)
	// closes after that, once every queued part has been delivered.
	settled chan struct{}
	done    chan struct{}
	err     error
	// emitPanic is the first panic of the caller's Emit (guarded by s.mu).
	emitPanic error

	// Parts reach emitTarget from one dispatcher goroutine, in order, so no
	// goroutine that runs the turn ever blocks in the caller's Emit. An Emit
	// may therefore call DoSuspendTurn, DoStop or DoPromptTurn synchronously
	// (TS emit is synchronous and those calls return promises).
	emitTarget harness.EmitFunc
	emitQueue  []queuedPart
	emitSignal chan struct{} // capacity 1: wakes the dispatcher
	emitClosed bool          // set once settled; the dispatcher then drains and closes done
	inEmit     bool          // the dispatcher is inside the caller's Emit (touched by the dispatcher goroutine and its done only, which never overlap)
	enqueued   int           // parts queued so far
	delivered  int           // parts the dispatcher has handed to Emit
	// controlWaiters counts control calls blocked on turn progress. While
	// one waits, producers stop waiting for delivery, since that call may
	// be running inside Emit.
	controlWaiters int

	suspending     bool
	emitted        map[string]bool
	translator     *translator
	engine         fxEngine
	runtimeTurn    fxTurn
	transport      *transport
	credentialFail error
	mcp            *fxMCPRuntime
	mcpTools       []fxMCPTool
	results        map[string]harness.ToolResultSubmission
	approvals      map[string]fxApproval
	registered     map[string]registeredTool
	toolRequests   map[string]int
	wake           chan struct{}
	identities     []toolIdentity
	seenIdentities map[string]bool
	callbackIndex  int
	replaySteers   []fxSteer
	pendingSteers  []string
	pendingOutput  []pendingOutputEntry
}

func newActiveTurn(ctx context.Context, s *libfxSession, turn *fxTurnState, emit harness.EmitFunc, settings harness.TurnSettings, fast, ultrafast *bool) *activeTurn {
	tctx, cancel := context.WithCancelCause(context.WithoutCancel(ctx))
	stop := context.AfterFunc(ctx, func() { cancel(context.Cause(ctx)) })
	a := &activeTurn{
		s: s, turn: turn, settings: settings, fast: fast, ultrafast: ultrafast,
		caller: ctx, ctx: tctx, cancel: cancel, settled: make(chan struct{}), done: make(chan struct{}),
		emitTarget: emit, emitSignal: make(chan struct{}, 1), emitted: map[string]bool{},
		results: map[string]harness.ToolResultSubmission{}, approvals: map[string]fxApproval{},
		registered: map[string]registeredTool{}, toolRequests: map[string]int{},
		wake: make(chan struct{}), seenIdentities: map[string]bool{},
		replaySteers: append([]fxSteer(nil), turn.Steers...),
	}
	for _, key := range turn.EmittedKeys {
		a.emitted[key] = true
	}
	a.translator = newTranslator(turn.ID, a.emitLocked, a.emitOnceLocked)
	go func() {
		<-a.settled
		stop()
	}()
	a.dispatch()
	return a
}

// queuedPart is a part waiting for the dispatcher, with the emitted key
// that emitOnceLocked recorded for it.
type queuedPart struct {
	part harness.StreamPart
	key  string
}

// emitLocked queues a part; the caller holds s.mu and calls deliver after
// unlocking.
func (a *activeTurn) emitLocked(part harness.StreamPart) {
	a.enqueueLocked(part, "")
}

func (a *activeTurn) enqueueLocked(part harness.StreamPart, key string) {
	if !a.suspending {
		a.emitQueue = append(a.emitQueue, queuedPart{part, key})
		a.enqueued++
	}
}

func (a *activeTurn) emitOnceLocked(key string, part harness.StreamPart) {
	if a.suspending || a.emitted[key] {
		return
	}
	a.emitted[key] = true
	a.turn.EmittedKeys = append(a.turn.EmittedKeys, key)
	a.enqueueLocked(part, key)
}

// discardQueueLocked drops the parts the caller has not received when the
// turn starts suspending, as TS drops every emit after `suspending = true`.
// Their keys are unrecorded so the continuation emits them again.
func (a *activeTurn) discardQueueLocked() {
	dropped := map[string]bool{}
	for _, q := range a.emitQueue {
		if q.key != "" {
			dropped[q.key] = true
			delete(a.emitted, q.key)
		}
	}
	a.emitQueue = nil
	if len(dropped) == 0 {
		return
	}
	keys := a.turn.EmittedKeys[:0]
	for _, k := range a.turn.EmittedKeys {
		if !dropped[k] {
			keys = append(keys, k)
		}
	}
	a.turn.EmittedKeys = keys
}

// deliver wakes the dispatcher. It never blocks.
func (a *activeTurn) deliver() {
	select {
	case a.emitSignal <- struct{}{}:
	default:
	}
}

// deliverWait wakes the dispatcher and waits until it has handed every part
// queued so far to Emit, so the turn does not move on before the caller
// has seen its parts (TS emit is synchronous; an emit handler that suspends
// stops the turn before the core continues). The wait ends early once the
// turn is suspending or aborted, or while a control call is waiting on the
// turn, so an Emit that calls back into the session cannot deadlock. The
// caller must not hold s.mu.
func (a *activeTurn) deliverWait() {
	a.deliver()
	s := a.s
	s.mu.Lock()
	seq := a.enqueued
	for a.delivered < seq && !a.suspending && a.controlWaiters == 0 && a.ctx.Err() == nil {
		wake := a.wake
		s.mu.Unlock()
		select {
		case <-wake:
		case <-a.ctx.Done():
		}
		s.mu.Lock()
	}
	s.mu.Unlock()
}

// controlWaitLocked marks a control call as waiting on the turn for the
// duration of wait (see controlWaiters). Called and returns with s.mu held.
func (a *activeTurn) controlWaitLocked(wait func() error) error {
	a.controlWaiters++
	a.notifyLocked()
	defer func() { a.controlWaiters-- }()
	return wait()
}

// dispatch starts the goroutine that hands queued parts to the caller in order
// and closes done once the turn has settled and the queue is empty. It is the
// guard's hot-path pattern (round 120): guard.Go roots the goroutine, guard.Call
// survives a panic of Emit per part (a few ns, no allocation), and the guard's
// done restarts the dispatcher after a runtime.Goexit of Emit ended it (the
// part is counted as delivered first, so the turn still ends). Callers start it
// once per turn and never twice.
func (a *activeTurn) dispatch() {
	guard.Go("fx dispatcher", a.dispatchLoop, a.dispatchDone)
}

func (a *activeTurn) dispatchLoop() {
	s := a.s
	for {
		s.mu.Lock()
		if len(a.emitQueue) == 0 {
			closed := a.emitClosed
			s.mu.Unlock()
			if closed {
				return // dispatchDone closes a.done
			}
			<-a.emitSignal
			continue
		}
		q := a.emitQueue[0]
		a.emitQueue[0] = queuedPart{}
		a.emitQueue = a.emitQueue[1:]
		target := a.emitTarget
		s.mu.Unlock()
		if target != nil {
			a.deliverPart(target, q.part)
		}
		s.mu.Lock()
		a.delivered++
		a.notifyLocked()
		s.mu.Unlock()
	}
}

// dispatchDone ends one run of the dispatcher goroutine. A normal end (the turn
// settled and the queue is empty) publishes done. A fault ended the run: a
// runtime.Goexit of Emit (t.Fatal in a test callback); the part that was in
// flight counts as delivered, the fault is the turn's emit error, and the
// dispatcher starts again for the parts behind it (round 118 needed an extra
// goroutine per part for the same guarantee).
func (a *activeTurn) dispatchDone(f *guard.Fault) {
	if f == nil {
		close(a.done)
		return
	}
	a.s.mu.Lock()
	if a.emitPanic == nil {
		a.emitPanic = emitFaultError(f)
	}
	if a.inEmit { // set by the dispatcher goroutine itself, which has ended
		a.inEmit = false
		a.delivered++
		a.notifyLocked()
	}
	a.s.mu.Unlock()
	a.dispatch()
}

// emitFaultError is the turn's error for a fault of the caller's Emit.
func emitFaultError(f *guard.Fault) error {
	if f.Kind == guard.Goexit {
		return errors.New("fx: the Emit callback ended its goroutine (runtime.Goexit)")
	}
	return fmt.Errorf("fx: the Emit callback panicked: %s", f.Text)
}

// deliverPart hands one part to the caller's Emit. A panic of Emit would end
// the process (this is the dispatcher's own goroutine): guard.Call recovers it,
// the first one becomes the turn's error (PromptControl.Err, after the turn
// ends, when nothing else failed it) and later parts still reach Emit, so the
// turn and its cleanup run to the end. The stream cannot carry the panic itself:
// the part that carries it would go to the Emit that just panicked (round 117
// harness; the panic ruling: call error first, silent only inside an error
// callback). Emit runs on the dispatcher itself (no goroutine, no allocation
// per part; round 119 measured the goroutine-per-part form at 4 allocations and
// about 400 ns per part). A Goexit of Emit ends the dispatcher: dispatchDone
// counts the part and starts it again.
func (a *activeTurn) deliverPart(target harness.EmitFunc, part harness.StreamPart) {
	a.inEmit = true
	if f := guard.Call("the Emit callback", func() { target(part) }); f != nil {
		a.s.mu.Lock()
		if a.emitPanic == nil {
			a.emitPanic = emitFaultError(f)
		}
		a.s.mu.Unlock()
	}
	a.inEmit = false
}

// notifyLocked wakes every waitFor.
func (a *activeTurn) notifyLocked() {
	close(a.wake)
	a.wake = make(chan struct{})
}

// waitFor waits until get reports ok (called with s.mu held, returns with
// it held) or the turn is aborted.
func (a *activeTurn) waitForLocked(get func() bool) error {
	return a.waitForCallerLocked(context.Background(), get)
}

// waitForCallerLocked is waitForLocked that also stops when the waiting
// call's own ctx ends (a control call such as SubmitUserMessage).
func (a *activeTurn) waitForCallerLocked(ctx context.Context, get func() bool) error {
	for {
		if err := a.abortErr(); err != nil {
			return err
		}
		if get() {
			return nil
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		wake := a.wake
		a.s.mu.Unlock()
		select {
		case <-wake:
		case <-a.ctx.Done():
		case <-ctx.Done():
		}
		a.s.mu.Lock()
	}
}

// abortErr is the turn's abort reason once the caller aborted or the turn
// is suspending (TS signal.throwIfAborted).
func (a *activeTurn) abortErr() error {
	if a.caller.Err() != nil {
		cause := context.Cause(a.caller)
		a.cancel(cause)
		return cause
	}
	if a.ctx.Err() != nil {
		return context.Cause(a.ctx)
	}
	return nil
}

func (a *activeTurn) flushStepLocked(requestIndex int) {
	if step, ok := a.translator.steps[requestIndex]; ok {
		a.emitOnceLocked(fmt.Sprintf("step:%d", requestIndex), &harness.FinishStepPart{FinishReason: step.finishReason, Usage: step.usage})
	}
}

func (a *activeTurn) flushOutputLocked() {
	for len(a.pendingOutput) > 0 && a.pendingOutput[0].flush != nil {
		f := a.pendingOutput[0].flush
		a.pendingOutput = a.pendingOutput[1:]
		if !a.suspending {
			f()
		}
	}
}

func (a *activeTurn) recordSteerLocked(text string) {
	for i, t := range a.pendingSteers {
		if t == text {
			a.pendingSteers = append(a.pendingSteers[:i], a.pendingSteers[i+1:]...)
			index := -1
			if a.transport != nil {
				index = a.transport.requestIndex
			}
			a.turn.Steers = append(a.turn.Steers, fxSteer{Text: text, BeforeRequest: index + 1})
			return
		}
	}
}

func (a *activeTurn) earlyStepLocked(record *fxToolRecord) {
	key := "waiting:" + record.ID
	if index, ok := a.toolRequests[record.ID]; ok {
		key = fmt.Sprintf("waiting-step:%d", index)
	}
	a.emitOnceLocked(key, &harness.FinishStepPart{FinishReason: harness.FinishReason{Unified: harness.FinishReasonToolCalls}})
}

// sameJSON compares two JSON texts by value.
func sameJSON(x, y json.RawMessage) bool {
	var vx, vy any
	if json.Unmarshal(x, &vx) != nil || json.Unmarshal(y, &vy) != nil {
		return string(x) == string(y)
	}
	bx, _ := jsstr.Marshal(vx)
	by, _ := jsstr.Marshal(vy)
	return string(bx) == string(by)
}

// orderedJSON re-serializes JSON text in its own key order.
func orderedJSON(raw json.RawMessage) json.RawMessage {
	v, ok := jsonorder.Parse(raw)
	if !ok {
		return jsonValue(raw)
	}
	return json.RawMessage(jsonorder.Stringify(v))
}

func (a *activeTurn) toolRecordLocked(id, name string, value json.RawMessage) (*fxToolRecord, error) {
	for _, r := range a.turn.Tools {
		if r.ID == id {
			if r.Name != name || !sameJSON(r.Input, value) {
				return nil, errors.New("fx continuation changed a recorded tool call.") //nolint:staticcheck // matches TS SDK's exact error text
			}
			return r, nil
		}
	}
	r := &fxToolRecord{ID: id, Name: name, Input: orderedJSON(value), Status: toolWaiting}
	a.turn.Tools = append(a.turn.Tools, r)
	return r, nil
}

func (a *activeTurn) emitToolCallLocked(r *fxToolRecord, providerExecuted bool) {
	part := &harness.ToolCallPart{ToolCallID: r.ID, ToolName: r.Name, Input: string(r.Input), ProviderExecuted: providerExecuted, Dynamic: strings.HasPrefix(r.Name, "mcp_")}
	if providerExecuted {
		part.NativeName = r.Name
	}
	a.emitOnceLocked("call:"+r.ID, part)
}

func (a *activeTurn) emitToolApprovalLocked(r *fxToolRecord) {
	if r.ApprovalID == "" {
		r.ApprovalID = "fx:" + r.ID
	}
	if r.Approval != nil {
		return
	}
	a.emitOnceLocked("approval:"+r.ID, &harness.ToolApprovalRequestPart{ApprovalID: r.ApprovalID, ToolCallID: r.ID})
}

func (a *activeTurn) emitToolResultLocked(r *fxToolRecord) {
	var result any = ""
	if len(r.Output) > 0 && !isNull(r.Output) {
		result = decodeJSONValue(r.Output)
	}
	part := &harness.ToolResultPart{ToolCallID: r.ID, ToolName: r.Name, Result: result, Dynamic: strings.HasPrefix(r.Name, "mcp_")}
	if r.Result != nil && r.Result.IsError != nil {
		part.IsError = *r.Result.IsError
	}
	a.emitOnceLocked("result:"+r.ID, part)
}

func (a *activeTurn) permissionMode() harness.PermissionMode {
	if a.s.start.PermissionMode == "" {
		return harness.PermissionModeAllowAll
	}
	return a.s.start.PermissionMode
}

// publishToolBatch emits every call of a recorded model response, and the
// approvals it needs, before the core's sequential tool callbacks start
// (TS publishToolBatch).
func (a *activeTurn) publishToolBatch(ctx context.Context, requestIndex int) error {
	if err := a.abortErr(); err != nil {
		return err
	}
	type entry struct {
		record *fxToolRecord
		tool   registeredTool
	}
	var batch []entry
	s := a.s
	calls := a.transport.toolCallsAt(requestIndex)
	s.mu.Lock()
	for _, call := range calls {
		tool, ok := a.registered[call.ToolName]
		if !ok {
			continue
		}
		var value json.RawMessage
		if str, isStr := call.Input.(string); isStr {
			if securejson.Check([]byte(str)) != nil || !json.Valid([]byte(str)) {
				continue
			}
			value = json.RawMessage(str)
		} else {
			value = jsonValue(call.Input)
		}
		trimmed := strings.TrimSpace(string(value))
		if !strings.HasPrefix(trimmed, "{") {
			continue
		}
		record, err := a.toolRecordLocked(call.ToolCallID, call.ToolName, value)
		if err != nil {
			s.mu.Unlock()
			return err
		}
		a.toolRequests[record.ID] = requestIndex
		batch = append(batch, entry{record, tool})
	}
	s.mu.Unlock()
	if err := s.save(ctx); err != nil {
		return err
	}
	if err := a.abortErr(); err != nil {
		return err
	}
	// The requirement may run a sandbox command, so it is decided before the
	// state lock is taken again.
	type snapshot struct {
		id, approvalID string
		input          json.RawMessage
		completed      bool
	}
	s.mu.Lock()
	snapshots := make([]snapshot, len(batch))
	for i, e := range batch {
		snapshots[i] = snapshot{e.record.ID, e.record.ApprovalID, e.record.Input, e.record.Status == toolCompleted}
	}
	s.mu.Unlock()
	requires := make([]bool, len(batch))
	for i, e := range batch {
		if !snapshots[i].completed {
			requires[i] = a.toolRequiresApprovalFor(snapshots[i].id, snapshots[i].approvalID, snapshots[i].input, e.tool.providerExecuted, e.tool.kind)
		}
	}
	if err := a.abortErr(); err != nil {
		return err
	}
	s.mu.Lock()
	for i, e := range batch {
		a.emitToolCallLocked(e.record, e.tool.providerExecuted)
		if e.record.Status != toolCompleted && requires[i] {
			a.emitToolApprovalLocked(e.record)
		}
	}
	s.mu.Unlock()
	a.deliverWait()
	return nil
}

// executeTool is every host tool's executor (TS executeTool).
func (a *activeTurn) executeTool(name string, impl func(ctx context.Context, input json.RawMessage) (any, error), providerExecuted bool, kind harness.BuiltinToolUseKind, value json.RawMessage) (any, error) {
	s := a.s
	if err := a.abortErr(); err != nil {
		return nil, err
	}
	s.mu.Lock()
	var identity *toolIdentity
	if a.callbackIndex < len(a.identities) {
		identity = &a.identities[a.callbackIndex]
	}
	a.callbackIndex++
	if identity == nil || identity.name != name {
		s.mu.Unlock()
		return nil, errors.New("fx tool callback could not be matched to its original call ID.") //nolint:staticcheck // matches TS SDK's exact error text
	}
	current, err := a.toolRecordLocked(identity.id, name, value)
	if err != nil {
		s.mu.Unlock()
		return nil, err
	}
	a.emitToolCallLocked(current, providerExecuted)
	status := current.Status
	s.mu.Unlock()
	a.deliverWait()

	if status != toolCompleted {
		if err := s.save(a.ctx); err != nil {
			return nil, err
		}
		s.mu.Lock()
		switch {
		case current.Status == toolExecuting:
			current.Result = &fxToolResult{Type: "libfx.tool-result", Text: interruptedToolText, Images: []fxToolImage{}, IsError: boolPtr(true)}
			current.Output = jsonValue(interruptedToolText)
		case !providerExecuted:
			if _, ok := a.results[current.ID]; !ok {
				a.earlyStepLocked(current)
			}
			s.mu.Unlock()
			a.deliverWait()
			s.mu.Lock()
			var submission harness.ToolResultSubmission
			if err := a.waitForLocked(func() bool {
				sub, ok := a.results[current.ID]
				submission = sub
				return ok
			}); err != nil {
				s.mu.Unlock()
				return nil, err
			}
			result, err := toToolResult(submission)
			if err != nil {
				s.mu.Unlock()
				return nil, err
			}
			if current.Status != toolCompleted {
				current.Result = result
				current.Output = jsonValue(submission.Output)
			}
		default:
			recordID, approvalID, recordInput := current.ID, current.ApprovalID, current.Input
			s.mu.Unlock()
			needsApproval := a.toolRequiresApprovalFor(recordID, approvalID, recordInput, providerExecuted, kind)
			s.mu.Lock()
			if needsApproval {
				a.emitToolApprovalLocked(current)
				if current.Approval == nil {
					if ap, ok := a.approvals[current.ApprovalID]; ok {
						current.Approval = &ap
					}
				}
				if current.Approval == nil {
					a.earlyStepLocked(current)
				}
				s.mu.Unlock()
				a.deliverWait()
				if err := s.save(a.ctx); err != nil {
					return nil, err
				}
				s.mu.Lock()
				if current.Approval == nil {
					if err := a.waitForLocked(func() bool {
						if ap, ok := a.approvals[current.ApprovalID]; ok {
							current.Approval = &ap
							return true
						}
						return current.Approval != nil
					}); err != nil {
						s.mu.Unlock()
						return nil, err
					}
				}
				if !current.Approval.Approved {
					text := "Tool execution denied."
					if current.Approval.Reason != nil {
						text = *current.Approval.Reason
					}
					current.Result = &fxToolResult{Type: "libfx.tool-result", Text: text, Images: []fxToolImage{}, IsError: boolPtr(true)}
					current.Output = jsonValue(text)
				}
			}
			if current.Result == nil {
				if err := a.abortErr(); err != nil {
					s.mu.Unlock()
					return nil, err
				}
				current.Status = toolExecuting
				s.mu.Unlock()
				if err := s.save(a.ctx); err != nil {
					return nil, err
				}
				if err := a.abortErr(); err != nil {
					return nil, err
				}
				// An edit the allow-edits mode auto-approved is written through
				// the guarded write: the decision above was made earlier and
				// the sandbox can change in between.
				execCtx := a.ctx
				if !needsApproval && a.permissionMode() == harness.PermissionModeAllowEdits && kind == harness.BuiltinToolUseKindEdit {
					execCtx = withFxWriteGuard(execCtx)
				}
				output, failure := callHostTool(impl, execCtx, value)
				if failure != nil {
					if failure.protected {
						// A write landed in a protected location: a security
						// event, the turn fails loudly with the path. The cause
						// carries the text read once under the guard; the caller's
						// error stays reachable through Unwrap (errors.Is), but its
						// Error is not called again.
						a.cancel(protectedCause(failure))
					}
					if aerr := a.abortErr(); aerr != nil {
						return nil, aerr
					}
				}
				s.mu.Lock()
				if failure != nil && failure.rich != nil {
					// A failure carrying a rich result (TS error.toolResult).
					current.Result = fromTypedResult(failure.rich.Result)
					current.Result.IsError = boolPtr(true)
					current.Output = jsonValue(current.Result.Text)
				} else if failure != nil {
					current.Result = &fxToolResult{Type: "libfx.tool-result", Text: failure.text, Images: []fxToolImage{}, IsError: boolPtr(true)}
					current.Output = jsonValue(current.Result.Text)
				} else if rich, ok := output.(*libfx.TypedToolResult); ok && rich != nil && rich.Type == "libfx.tool-result" {
					current.Result = fromTypedResult(*rich)
					current.Output = jsonValue(current.Result)
				} else {
					current.Output = jsonValue(output)
					if text, ok := output.(string); ok {
						current.Result = &fxToolResult{Type: "libfx.tool-result", Text: text, Images: []fxToolImage{}}
					} else {
						current.Result = &fxToolResult{Type: "libfx.tool-result", Text: string(current.Output), Images: []fxToolImage{}}
					}
				}
			}
		}
		current.Status = toolCompleted
		s.mu.Unlock()
	}
	if err := s.save(a.ctx); err != nil {
		return nil, err
	}
	if err := a.abortErr(); err != nil {
		return nil, err
	}
	s.mu.Lock()
	a.emitToolResultLocked(current)
	result := current.Result
	s.mu.Unlock()
	a.deliverWait()
	if err := s.save(a.ctx); err != nil {
		return nil, err
	}
	if result == nil {
		return nil, errors.New("Recorded fx tool result is missing.") //nolint:staticcheck // matches TS SDK's exact error text
	}
	typed := &libfx.TypedToolResult{Type: result.Type, Text: result.Text, IsError: result.IsError, Images: make([]libfx.ToolImage, len(result.Images))}
	for i, img := range result.Images {
		typed.Images[i] = libfx.ToolImage(img)
	}
	if result.IsError != nil && *result.IsError {
		return nil, &libfx.ToolResultError{Result: *typed}
	}
	return typed, nil
}

// callHostTool runs one host tool's executor. A panic of the caller's tool is
// the tool's failure, as in codemode: the process must not end, and this
// runs on the runtime's request goroutine (round 117 harness callback sweep). A
// tool that ends the goroutine (runtime.Goexit, as t.Fatal does) would end the
// goroutine of the SDK that called it and leave whatever waits on that goroutine
// waiting for good (round 118): the call runs isolated and waits for the tool
// (once per tool call; ctx never ends: an abort is the tool's own business, as
// it was).
func callHostTool(impl func(ctx context.Context, input json.RawMessage) (any, error), ctx context.Context, value json.RawMessage) (v any, failure *hostToolFailure) {
	// The tool itself runs isolated and is waited for (an abort is its own business).
	var returned error
	if f := guard.CallIsolated(context.Background(), "host tool", func() { v, returned = impl(ctx, value) }, nil); f != nil {
		err := callerFaultError("host tool", f)
		return nil, &hostToolFailure{err: err, text: err.Error()}
	}
	if returned == nil {
		return v, nil
	}
	return nil, inspectHostToolError(ctx, returned)
}

// inspectHostToolError reads the error the caller's tool returned (Is, As,
// Unwrap, Error: caller code) through guard.Inspect, which waits on the TURN's
// context: an Is that blocks, or an Unwrap that returns itself, ends with the
// turn instead of holding it for good. The write-protection decision is its own
// call and fails closed: when it cannot be made (a fault of any kind, or the
// turn's context ending) the call counts as a protection violation, with a fixed
// text that holds no caller value.
func inspectHostToolError(ctx context.Context, err error) *hostToolFailure {
	protected, f := guard.ErrorIs(ctx, "host tool error", err, harnessutil.ErrWriteProtectionViolation)
	if f != nil {
		return &hostToolFailure{err: errToolErrorUninspectable, text: errToolErrorUninspectable.Error(), protected: true}
	}
	type toolErrRead struct {
		rich *libfx.ToolResultError
		text string
	}
	r, f := guard.Inspect(ctx, "host tool error text", err, func(e error) toolErrRead {
		var rich *libfx.ToolResultError
		if errors.As(e, &rich) {
			return toolErrRead{rich: rich}
		}
		return toolErrRead{text: e.Error()}
	})
	out := &hostToolFailure{err: err, protected: protected, rich: r.rich, text: r.text}
	if f != nil {
		out.text = errToolErrorUninspectable.Error()
	}
	return out
}

// protectedCause is the turn's cancel cause for a host tool failure that counts
// as a write-protection violation: the text was read under the guard.
func protectedCause(f *hostToolFailure) error {
	if f.err == errToolErrorUninspectable {
		return f.err
	}
	text := f.text
	if text == "" {
		text = errToolErrorUninspectable.Error()
	}
	return &guardedToolError{text: text, cause: f.err}
}

// guardedToolError is a caller's tool error with its text already read.
type guardedToolError struct {
	text  string
	cause error
}

func (e *guardedToolError) Error() string { return e.text }
func (e *guardedToolError) Unwrap() error { return e.cause }

// errToolErrorUninspectable is the turn's error for a host tool whose error
// could not be read (its Is, As, Unwrap or Error faulted, or the turn ended while
// it read): it is treated as a write-protection violation.
var errToolErrorUninspectable = errors.New("the host tool's error could not be inspected: it is treated as a write-protection violation")

// hostToolFailure is a failed host tool: its error and what the turn reads of it.
type hostToolFailure struct {
	err       error
	text      string                 // err.Error(), when there is no rich result
	rich      *libfx.ToolResultError // a failure carrying a rich result (TS error.toolResult)
	protected bool                   // a write landed in a protected location
}

// callerFault marks the error of a caller function that panicked or ended
// its goroutine: a suspending turn must not read it as the suspension.
type callerFault struct{ msg string }

func (e *callerFault) Error() string { return e.msg }

// callerFaultError is the turn's error for a caller function (a tool, the turn
// body) whose guarded run ended in the fault f, in the wording of fx (the
// guard's own text adds "without returning" to the Goexit form).
func callerFaultError(what string, f *guard.Fault) error {
	if f.Kind == guard.Goexit {
		return &callerFault{fmt.Sprintf("%s ended its goroutine (runtime.Goexit)", what)}
	}
	return &callerFault{fmt.Sprintf("%s panicked: %s", what, f.Text)}
}

// runBodySafe is runBody with a panic or Goexit of anything the turn calls (the
// caller's sandbox, an engine, a hook) turned into the turn's error; faulted
// says the error is such a fault. Once per turn, isolated; ctx never ends (the
// turn waits for its own body).
func (a *activeTurn) runBodySafe() (faulted bool, err error) {
	if f := guard.CallIsolated(context.Background(), "fx: the turn", func() { err = a.runBody() }, nil); f != nil {
		return true, callerFaultError("fx: the turn", f)
	}
	return false, err
}

// fromTypedResult converts a host tool's rich result for the record.
func fromTypedResult(r libfx.TypedToolResult) *fxToolResult {
	out := &fxToolResult{Type: r.Type, Text: r.Text, Images: make([]fxToolImage, len(r.Images)), IsError: r.IsError}
	for i, img := range r.Images {
		out.Images[i] = fxToolImage(img)
	}
	return out
}

// suspend freezes the turn (TS active.suspend).
func (a *activeTurn) suspend() {
	s := a.s
	s.mu.Lock()
	a.suspending = true
	a.discardQueueLocked()
	rt := a.runtimeTurn
	a.notifyLocked()
	s.mu.Unlock()
	a.cancel(errTurnSuspended)
	if rt != nil {
		rt.Cancel()
	}
	<-a.settled
}

func (a *activeTurn) buildTools(ctx context.Context) ([]libfx.Tool, error) {
	s := a.s
	custom := map[string]bool{}
	for _, spec := range a.settings.Tools {
		custom[spec.Name] = true
	}
	var tools []libfx.Tool
	for _, name := range libfxBuiltinToolNames {
		if custom[name] || !harness.IsBuiltinToolIncluded(name, s.start.BuiltinToolFiltering) {
			continue
		}
		builtin := LibfxBuiltinTools[name]
		kind := builtin.ToolUseKind
		if kind == "" {
			kind = harness.BuiltinToolUseKindReadonly
		}
		description := builtin.Description
		if description == "" {
			description = name
		}
		providerExecuted := name != "askUserQuestions"
		toolName := name
		impl := func(ctx context.Context, input json.RawMessage) (any, error) {
			return s.remote.execute(ctx, toolName, input)
		}
		a.registered[name] = registeredTool{providerExecuted: providerExecuted, kind: kind}
		tools = append(tools, libfx.Tool{
			Name: name, Description: description, InputSchema: builtin.Parameters,
			Execute: func(callCtx context.Context, input json.RawMessage) (any, error) {
				// The sandbox command stops when libfx aborts the call as
				// well as when the turn ends.
				run := func(ctx context.Context, input json.RawMessage) (any, error) {
					ctx, cancel := context.WithCancel(ctx)
					defer cancel()
					stop := context.AfterFunc(callCtx, cancel)
					defer stop()
					return impl(ctx, input)
				}
				return a.executeTool(toolName, run, providerExecuted, kind, input)
			},
		})
	}
	for _, spec := range a.settings.Tools {
		description := spec.Description
		if description == "" {
			description = spec.Name
		}
		schema := spec.InputSchema
		if schema == nil {
			schema = map[string]any{"type": "object", "properties": map[string]any{}}
		}
		toolName := spec.Name
		a.registered[toolName] = registeredTool{kind: harness.BuiltinToolUseKindReadonly}
		tools = append(tools, libfx.Tool{
			Name: toolName, Description: description, InputSchema: schema,
			Execute: func(_ context.Context, input json.RawMessage) (any, error) {
				return a.executeTool(toolName, func(context.Context, json.RawMessage) (any, error) { return nil, nil }, false, harness.BuiltinToolUseKindReadonly, input)
			},
		})
	}
	for _, tool := range a.mcpTools {
		name := tool.name
		for suffix := 2; hasTool(tools, name); suffix++ {
			name = fmt.Sprintf("%s_%d", truncate(tool.name, 58), suffix)
		}
		toolName := name
		impl := tool.execute
		a.registered[toolName] = registeredTool{providerExecuted: true, kind: harness.BuiltinToolUseKindBash}
		tools = append(tools, libfx.Tool{
			Name: toolName, Description: tool.description, InputSchema: tool.inputSchema,
			Execute: func(callCtx context.Context, input json.RawMessage) (any, error) {
				run := func(ctx context.Context, input json.RawMessage) (any, error) {
					ctx, cancel := context.WithCancel(ctx)
					defer cancel()
					stop := context.AfterFunc(callCtx, cancel)
					defer stop()
					return impl(ctx, input)
				}
				return a.executeTool(toolName, run, true, harness.BuiltinToolUseKindBash, input)
			},
		})
	}
	_ = ctx
	return tools, nil
}

func hasTool(tools []libfx.Tool, name string) bool {
	for _, t := range tools {
		if t.Name == name {
			return true
		}
	}
	return false
}

// runTurnBody is the turn goroutine's body (rooted in guard.Go at its one start): the
// turn body, the failure record and the cleanup. What publishes the end of the
// turn (settled, the closed queue, the dispatcher wake-up) is finishRun, which
// the guard calls after runTurnBody ended, whatever way it ended.
func (a *activeTurn) runTurnBody() {
	s := a.s
	callerFaulted, err := a.runBodySafe()
	s.mu.Lock()
	suspending := a.suspending
	s.mu.Unlock()
	// A fault of the caller's code is a failure even while the turn suspends: it
	// must not look like the suspension (a truncated turn read as complete). The
	// fault is known from the guard's result, not by walking the error chain (a
	// caller's error value has methods of its own that run caller code).
	if err != nil && (!suspending || callerFaulted) {
		s.mu.Lock()
		s.state.Turn = nil
		failure := err
		if a.credentialFail != nil {
			failure = a.credentialFail
		}
		a.emitLocked(&harness.ErrorPart{Error: failure})
		s.mu.Unlock()
		a.deliver()
		a.err = failure
	}
	// The cleanup closes the runtime and saves the session state through the
	// caller's sandbox, on this goroutine: a panic or Goexit there is the turn's
	// error like one in the body (round 118: it ended the process).
	// Once per turn, isolated; ctx never ends.
	var cerr error
	if f := guard.CallIsolated(context.Background(), "fx: the turn cleanup", func() { cerr = a.cleanup() }, nil); f != nil {
		cerr = callerFaultError("fx: the turn cleanup", f)
	}
	if cerr != nil {
		a.err = cerr
	}
}

// finishRun publishes the end of the turn goroutine: after runTurnBody ended normally, or
// after a fault of the SDK's own bookkeeping in it (every call of caller code in
// it is isolated, so only an SDK defect can fault it): that fault is
// the turn's error unless one was recorded, and the turn still settles, so no
// waiter (suspend, the next prompt, PromptControl.Done) waits for good.
func (a *activeTurn) finishRun(f *guard.Fault) {
	s := a.s
	s.mu.Lock()
	if f != nil && a.err == nil {
		a.err = callerFaultError("fx: the turn", f)
		s.state.Turn = nil
		a.emitLocked(&harness.ErrorPart{Error: a.err})
	}
	if s.active == a {
		s.active = nil
	}
	a.emitClosed = true
	s.mu.Unlock()
	a.cancel(context.Canceled)
	close(a.settled)
	a.deliver()
}

// cleanup closes the runtime and the transport and saves (TS finally).
func (a *activeTurn) cleanup() error {
	var first error
	a.s.mu.Lock()
	engine := a.engine
	tr := a.transport
	a.s.mu.Unlock()
	if engine != nil {
		if err := engine.Close(context.Background()); err != nil {
			first = err
		}
	}
	if tr != nil {
		tr.stop()
	}
	a.s.mu.Lock()
	mcpRuntime := a.mcp
	a.mcp = nil
	a.s.mu.Unlock()
	if err := mcpRuntime.close(); err != nil && first == nil {
		first = err
	}
	if err := a.s.save(context.Background()); err != nil && first == nil {
		first = err
	}
	return first
}

func (a *activeTurn) runBody() error {
	s := a.s
	if err := s.save(a.ctx); err != nil {
		return err
	}
	skills, err := skillsInstructions(a.settings.Skills)
	if err != nil {
		return err
	}
	mcpRuntime, err := createFxMCPRuntime(a.ctx, s.h.settings.MCPServers, s.h.settings.MCPServerOrder)
	if err != nil {
		return err
	}
	s.mu.Lock()
	a.mcp = mcpRuntime
	a.mcpTools = mcpRuntime.tools
	s.mu.Unlock()
	tools, err := a.buildTools(a.ctx)
	if err != nil {
		return err
	}
	network, err := s.h.networkFetch(s.auth.BaseURL)
	if err != nil {
		return err
	}
	headers := map[string]string{}
	for k, v := range s.h.settings.Headers {
		headers[k] = v
	}
	for k, v := range s.start.Headers {
		headers[k] = v
	}
	headers["user-agent"] = clientApp
	headers["x-client-app"] = clientApp
	var protocol transportProtocol = gatewayProtocol{}
	if s.auth.Subscription != nil {
		protocol = responsesProtocol{provider: s.auth.Provider}
	}
	tr := newTransport(transportOptions{
		protocol:       protocol,
		baseURL:        s.auth.BaseURL,
		headers:        headers,
		responseFormat: a.turn.ResponseFormat,
		mu:             &s.mu,
		turn:           a.turn,
		save:           s.save,
		network:        network,
		broker:         s.broker,
		onRequest: func(requestIndex int, modelID *string) {
			s.mu.Lock()
			if requestIndex > 0 {
				prev := requestIndex - 1
				a.pendingOutput = append(a.pendingOutput, pendingOutputEntry{flush: func() { a.flushStepLocked(prev) }})
			}
			part := &harness.StreamStartPart{}
			if modelID != nil {
				part.ModelID = *modelID
			}
			a.emitOnceLocked("start", part)
			s.mu.Unlock()
			a.deliverWait()
		},
		beforeRelease: func(ctx context.Context, requestIndex int, _ bool) error {
			if err := a.publishToolBatch(ctx, requestIndex); err != nil {
				return err
			}
			s.mu.Lock()
			var steers []string
			for _, st := range a.replaySteers {
				if st.BeforeRequest == requestIndex+1 {
					steers = append(steers, st.Text)
				}
			}
			// The core can fetch before Prompt has returned the turn a
			// replayed steer must reach.
			if len(steers) > 0 {
				if err := a.waitForLocked(func() bool { return a.runtimeTurn != nil }); err != nil {
					s.mu.Unlock()
					return err
				}
			}
			rt := a.runtimeTurn
			a.notifyLocked()
			s.mu.Unlock()
			for _, text := range steers {
				_, _ = rt.Steer(text)
			}
			return nil
		},
	})
	s.mu.Lock()
	a.transport = tr
	s.mu.Unlock()
	if err := a.abortErr(); err != nil {
		return err
	}
	instructions := []string{}
	for _, part := range []string{a.settings.Instructions, skills, mcpRuntime.instructions, fmt.Sprintf("All filesystem and shell tools operate in the sandbox workspace %s.", s.start.SessionWorkDir)} {
		if part != "" {
			instructions = append(instructions, part)
		}
	}
	s.mu.Lock()
	var checkpoint []byte
	if s.state.Checkpoint != "" {
		checkpoint, err = base64.StdEncoding.DecodeString(s.state.Checkpoint)
	}
	s.mu.Unlock()
	if err != nil {
		return fmt.Errorf("invalid saved fx checkpoint: %w", err)
	}
	opts := runtimeOptions{
		APIKey:       s.broker.placeholder,
		Model:        resolveFxModel(s.auth.Provider, a.settings.Model, s.h.homeDir),
		Effort:       s.h.settings.Effort,
		Fast:         a.fast,
		Ultrafast:    a.ultrafast,
		Instructions: strings.Join(instructions, "\n\n"),
		Tools:        tools,
		Checkpoint:   checkpoint,
		Fetch:        tr.fetch,
		OnHook:       a.onHook,
		OnReceive:    a.onReceive,
	}
	if sub := s.auth.Subscription; sub != nil {
		opts.APIKey = ""
		opts.Provider = s.auth.Provider
		opts.Subscription = a.subscriptionAuth(sub)
	}
	engine, err := s.h.newEngine(a.ctx, opts)
	if err != nil {
		return err
	}
	s.mu.Lock()
	a.engine = engine
	s.mu.Unlock()
	if err := a.abortErr(); err != nil {
		return err
	}
	s.mu.Lock()
	needCheckpoint := s.state.Checkpoint == ""
	s.mu.Unlock()
	if needCheckpoint {
		cp, err := engine.Checkpoint(context.WithoutCancel(a.ctx))
		if err != nil {
			return err
		}
		s.mu.Lock()
		s.state.Checkpoint = base64.StdEncoding.EncodeToString(cp)
		s.mu.Unlock()
		if err := s.save(a.ctx); err != nil {
			return err
		}
	}
	blocks, err := promptBlocks(a.turn.Prompt)
	if err != nil {
		return err
	}
	rt, err := engine.Prompt(a.ctx, blocks)
	if err != nil {
		return err
	}
	s.mu.Lock()
	a.runtimeTurn = rt
	a.notifyLocked()
	s.mu.Unlock()

	drainErr := a.drain(rt)
	result, waitErr := rt.Wait(context.Background())
	if drainErr != nil {
		return drainErr
	}
	if waitErr != nil {
		return waitErr
	}
	s.mu.Lock()
	if a.suspending {
		s.mu.Unlock()
		return nil
	}
	s.mu.Unlock()
	if err := a.abortErr(); err != nil {
		return err
	}
	s.mu.Lock()
	index := tr.requestIndex
	a.flushStepLocked(index)
	finishReason := harness.FinishReason{Unified: harness.FinishReasonStop, Raw: result.StopReason}
	if result.StopReason == "max_output_tokens" {
		finishReason.Unified = harness.FinishReasonLength
	}
	if step, ok := a.translator.steps[index]; ok {
		finishReason = step.finishReason
	}
	s.mu.Unlock()
	a.deliverWait()
	cp, err := engine.Checkpoint(context.WithoutCancel(a.ctx))
	if err != nil {
		return err
	}
	s.mu.Lock()
	s.state.Checkpoint = base64.StdEncoding.EncodeToString(cp)
	s.state.Turn = nil
	s.mu.Unlock()
	if err := s.save(a.ctx); err != nil {
		return err
	}
	s.mu.Lock()
	a.emitLocked(&harness.FinishPart{FinishReason: finishReason, TotalUsage: a.translator.totalUsage()})
	s.mu.Unlock()
	a.deliver()
	return nil
}

// subscriptionAuth hands libfx the selected store. A store failure is
// what the turn reports, rather than libfx's wrapped transport error.
func (a *activeTurn) subscriptionAuth(sub *fxSubscription) *libfx.SubscriptionAuth {
	fail := func(err error) error {
		a.s.mu.Lock()
		if a.credentialFail == nil {
			a.credentialFail = err
		}
		a.s.mu.Unlock()
		return err
	}
	return &libfx.SubscriptionAuth{
		Credentials: func(ctx context.Context, _ libfx.CredentialRequest) (libfx.Credentials, error) {
			c, err := sub.read(ctx)
			if err != nil {
				return libfx.Credentials{}, fail(err)
			}
			return c, nil
		},
		OnCredentials: func(ctx context.Context, next libfx.Credentials, _ libfx.CredentialRequest) error {
			if err := sub.write(ctx, next); err != nil {
				return fail(err)
			}
			return nil
		},
	}
}

// drain reads the runtime turn's events (TS draining).
func (a *activeTurn) drain(rt fxTurn) error {
	s := a.s
	for {
		ev, err := rt.Next(a.ctx)
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			if aerr := a.abortErr(); aerr != nil {
				return aerr
			}
			return err
		}
		s.mu.Lock()
		a.flushOutputLocked()
		if ev.Type == "text_delta" || ev.Type == "reasoning_delta" {
			var entry *pendingOutputEntry
			if len(a.pendingOutput) > 0 {
				e := a.pendingOutput[0]
				a.pendingOutput = a.pendingOutput[1:]
				entry = &e
			}
			if entry == nil || entry.flush != nil {
				index := a.transport.requestIndex
				s.mu.Unlock()
				if rej, ok := a.transport.rejectedAt(index + 1); ok {
					model := "(unknown model)"
					if rej.modelID != nil {
						model = *rej.modelID
					}
					return fmt.Errorf("fx %s model request %s failed with HTTP %d.", s.auth.Provider, model, rej.status) //nolint:staticcheck // matches TS SDK's exact error text
				}
				return errors.New("fx parsed output could not be matched to its model request.") //nolint:staticcheck // matches TS SDK's exact error text
			}
			if !a.suspending {
				kind := "text"
				if ev.Type == "reasoning_delta" {
					kind = "reasoning"
				}
				a.translator.onDelta(kind, ev.Delta, entry.requestIndex, entry.record)
			}
		}
		if ev.Type == "user_message" {
			a.recordSteerLocked(ev.Text)
		}
		s.mu.Unlock()
		a.deliverWait()
	}
	s.mu.Lock()
	a.flushOutputLocked()
	s.mu.Unlock()
	a.deliverWait()
	return nil
}

// onHook handles semantic hooks on the guest goroutine.
func (a *activeTurn) onHook(e libfx.HookEvent) {
	if e.Type != "model.end" {
		return
	}
	s := a.s
	s.mu.Lock()
	defer s.mu.Unlock()
	if a.transport == nil {
		return
	}
	index := a.transport.requestIndex
	if index < 0 || index >= len(a.turn.Models) || a.turn.Models[index] == nil {
		return
	}
	record := a.turn.Models[index]
	a.translator.onModelEnd(e.Data, index)
	a.pendingOutput = append(a.pendingOutput, pendingOutputEntry{flush: func() { a.translator.endOutput(index, record) }})
}

// onReceive sees core notifications on the guest goroutine, before the
// turn queues them (TS onEvent acp.receive).
func (a *activeTurn) onReceive(method string, params json.RawMessage) {
	var p struct {
		Update struct {
			SessionUpdate string `json:"sessionUpdate"`
			ToolCallID    string `json:"toolCallId"`
			// TS `update.name ?? update.toolName ?? update.title ?? 'tool'`
			// keeps an empty string, hence pointers.
			Name     *string `json:"name"`
			ToolName *string `json:"toolName"`
			Title    *string `json:"title"`
			Content  *struct {
				Type string `json:"type"`
				Text string `json:"text"`
			} `json:"content"`
		} `json:"update"`
	}
	if json.Unmarshal(params, &p) != nil {
		return
	}
	u := p.Update
	s := a.s
	s.mu.Lock()
	defer s.mu.Unlock()
	isUpdate := method == "session/update"
	if a.transport != nil && isUpdate {
		index := a.transport.requestIndex
		if index >= 0 && index < len(a.turn.Models) && a.turn.Models[index] != nil && u.Content != nil && u.Content.Text != "" &&
			(u.SessionUpdate == "agent_thought_chunk" || (u.SessionUpdate == "agent_message_chunk" && !strings.HasPrefix(u.Content.Text, "[context]"))) {
			a.pendingOutput = append(a.pendingOutput, pendingOutputEntry{requestIndex: index, record: a.turn.Models[index]})
		}
	}
	if u.SessionUpdate == "user_message_chunk" && u.Content != nil && u.Content.Type == "text" {
		a.recordSteerLocked(u.Content.Text)
	}
	if isUpdate && u.SessionUpdate == "tool_call" && u.ToolCallID != "" && !a.seenIdentities[u.ToolCallID] {
		a.seenIdentities[u.ToolCallID] = true
		a.identities = append(a.identities, toolIdentity{id: u.ToolCallID, name: firstNonNilString("tool", u.Name, u.ToolName, u.Title)})
	}
}

// firstNonNilString is the `??` chain: the first present value, even when
// it is empty, else the fallback.
func firstNonNilString(fallback string, values ...*string) string {
	for _, v := range values {
		if v != nil {
			return *v
		}
	}
	return fallback
}

// PromptControl.

func (a *activeTurn) Done() <-chan struct{} { return a.done }

func (a *activeTurn) Err() error {
	select {
	case <-a.done:
		if a.err != nil {
			return a.err
		}
		a.s.mu.Lock()
		defer a.s.mu.Unlock()
		return a.emitPanic
	default:
		return nil
	}
}

func (a *activeTurn) SubmitToolResult(ctx context.Context, sub harness.ToolResultSubmission) error {
	s := a.s
	s.mu.Lock()
	a.results[sub.ToolCallID] = sub
	var record *fxToolRecord
	for _, r := range a.turn.Tools {
		if r.ID == sub.ToolCallID {
			record = r
		}
	}
	if record != nil && record.Status != toolCompleted {
		// A later call can settle while libfx is blocked on an earlier
		// approval; its durable result and echo must not wait for libfx to
		// reach its executor.
		result, err := toToolResult(sub)
		if err != nil {
			a.notifyLocked()
			s.mu.Unlock()
			return err
		}
		record.Result = result
		record.Output = jsonValue(sub.Output)
		record.Status = toolCompleted
		s.mu.Unlock()
		if err := s.save(ctx); err != nil {
			return err
		}
		s.mu.Lock()
		a.emitToolResultLocked(record)
		s.mu.Unlock()
		a.deliver()
		if err := s.save(ctx); err != nil {
			return err
		}
		s.mu.Lock()
	}
	a.notifyLocked()
	s.mu.Unlock()
	return nil
}

func (a *activeTurn) SubmitToolApproval(ctx context.Context, approval harness.ToolApprovalSubmission) error {
	s := a.s
	ap := fxApproval{Approved: approval.Approved}
	// TS stores `reason: approval.reason`: a given "" is kept.
	if approval.HasReason() {
		reason := approval.Reason
		ap.Reason = &reason
	}
	s.mu.Lock()
	a.approvals[approval.ApprovalID] = ap
	var record *fxToolRecord
	for _, r := range a.turn.Tools {
		if r.ApprovalID == approval.ApprovalID {
			record = r
		}
	}
	if record != nil {
		cp := ap
		record.Approval = &cp
		s.mu.Unlock()
		if err := s.save(ctx); err != nil {
			return err
		}
		s.mu.Lock()
	}
	a.notifyLocked()
	s.mu.Unlock()
	return nil
}

func (a *activeTurn) SubmitUserMessage(ctx context.Context, text string) error {
	s := a.s
	s.mu.Lock()
	err := a.controlWaitLocked(func() error {
		return a.waitForCallerLocked(ctx, func() bool {
			return a.runtimeTurn != nil && a.transport != nil && a.transport.requestIndex >= len(a.turn.Models)-1
		})
	})
	if err == nil && ctx.Err() != nil {
		err = ctx.Err()
	}
	if err != nil {
		s.mu.Unlock()
		return err
	}
	a.pendingSteers = append(a.pendingSteers, text)
	rt := a.runtimeTurn
	s.mu.Unlock()
	if _, err := rt.Steer(text); err != nil {
		return err
	}
	s.mu.Lock()
	a.recordSteerLocked(text)
	s.mu.Unlock()
	return s.save(ctx)
}

// Interface checks.
var (
	_ harness.Session               = (*libfxSession)(nil)
	_ harness.PromptControl         = (*activeTurn)(nil)
	_ harness.ToolApprovalSubmitter = (*activeTurn)(nil)
	_ harness.UserMessageSubmitter  = (*activeTurn)(nil)
)
