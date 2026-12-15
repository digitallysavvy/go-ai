package opencode

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/harness"
	"github.com/digitallysavvy/go-ai/pkg/harness/bridge"
	"github.com/digitallysavvy/go-ai/pkg/harness/harnessutil"
	"github.com/digitallysavvy/go-ai/pkg/internal/cycleguard"
	"github.com/digitallysavvy/go-ai/pkg/internal/guard"
	"github.com/digitallysavvy/go-ai/pkg/internal/jsonexact"
	"github.com/digitallysavvy/go-ai/pkg/providerutils"
)

type sessionParams struct {
	sessionID                      string
	channel                        *bridge.Channel
	proc                           providerutils.SandboxProcess // nil on attach
	provider                       string
	reasoningVariant               string
	openCodeConfig                 map[string]any
	mcpServers                     map[string]any
	headers                        map[string]string
	openCodeSessionID              string
	isResume                       bool
	seedResumeSessionOnFirstPrompt bool
	rerunContinue                  bool
	bridgePort                     int
	bridgePrivateKey               string
	sandboxID                      string
	sandboxCredentialEnvironment   map[string]string
	debug                          *harness.DebugConfig
	permissionMode                 harness.PermissionMode
	builtinToolFiltering           *harness.BuiltinToolFiltering
	sandbox                        providerutils.SandboxSession
	sandboxHomeDir                 string
	reconnect                      bridge.ReconnectOptions
	supportsUserMessageResponses   func() bool
	// transformModel remaps the wire `model` field when native GitLab
	// subscription credentials are brokered (resolveOpenCodeGitLabSubscriptionModel).
	// Nil otherwise. Mirrors TS `transformModel`.
	transformModel func(model string) (string, error)
}

type session struct {
	p sessionParams

	mu                      sync.Mutex
	stopped                 bool
	latestOpenCodeSessionID string
	pendingResumeSessionID  string
	selectedModel           string
	// turns are the wired turns that are not finished (turn_fsm.go);
	// activeTurn is len(turns) > 0, written only by (*turn).fire and wireTurn.
	turns             []*turn
	activeTurn        bool
	pendingCompaction []harness.StreamPart
	// pendingTurnDrain is closed once the most recently started turn has
	// fully finished (unsubscribed its channel listeners and — if aborted —
	// told OpenCode to stop generating). prepareTurn awaits it before
	// starting a replacement turn, so an aborted turn's stale events never
	// reach the next turn's Emit. Mirrors TS `pendingTurnDrain`/
	// `resolveTurnDrain` (TS #21683: "stop aborted OpenCode turns before
	// starting the next turn").
	pendingTurnDrain chan struct{}
	// abortedTurnDrain is the drain of the most recently aborted turn.
	// DoContinueTurn waits only on this: a turn paused for a tool approval or
	// tool result cannot finish before the continue answers it, so waiting on
	// pendingTurnDrain would deadlock (TS #23331).
	abortedTurnDrain chan struct{}
	// destroyed is closed when the first DoDestroy finishes its teardown.
	destroyed chan struct{}
	// rerunContinue is the live copy of p.rerunContinue: true until the single
	// recovery start has been sent. Mirrors TS `rerunContinue`.
	rerunContinue bool
}

func newSession(p sessionParams) *session {
	closedDrain := make(chan struct{})
	close(closedDrain)
	s := &session{p: p, latestOpenCodeSessionID: p.openCodeSessionID, pendingTurnDrain: closedDrain, abortedTurnDrain: closedDrain, rerunContinue: p.rerunContinue}
	if p.seedResumeSessionOnFirstPrompt {
		s.pendingResumeSessionID = p.openCodeSessionID
	}
	// One close handler for the session's life (a handler per turn would never
	// be removed): it tells every unfinished turn.
	s.p.channel.OnClose(func(_ int, reason string) {
		s.mu.Lock()
		turns := append([]*turn(nil), s.turns...)
		s.mu.Unlock()
		for _, t := range turns {
			if reason == bridge.CloseReasonSuspended {
				t.fire(evExit, nil, nil)
			} else {
				t.fire(evExit, errBridgeClosed, nil)
			}
		}
	})
	s.p.channel.On("bridge-thread", func(e bridge.Event) {
		if t, ok := e.Message.(*bridge.Thread); ok {
			s.mu.Lock()
			s.latestOpenCodeSessionID = t.ThreadID
			s.mu.Unlock()
		}
	})
	return s
}

func (s *session) SessionID() string { return s.p.sessionID }
func (s *session) IsResume() bool    { return s.p.isResume }

var eventTypes = []string{
	harness.PartTypeStreamStart,
	harness.PartTypeTextStart, harness.PartTypeTextDelta, harness.PartTypeTextEnd,
	harness.PartTypeReasoningStart, harness.PartTypeReasoningDelta, harness.PartTypeReasoningEnd,
	harness.PartTypeToolCall, harness.PartTypeToolApprovalRequest, harness.PartTypeToolResult,
	harness.PartTypeFileChange, harness.PartTypeFinishStep, harness.PartTypeCompaction, harness.PartTypeRaw,
}

type promptControl struct {
	channel    *bridge.Channel
	submitter  *bridge.ExperimentalUserMessageSubmitter
	checkpoint *bridge.CheckpointRecorder
	// d carries the parts to the caller's Emit (a worker per turn, not a goroutine
	// per part; round 119). Done does not wait for it: see settle.
	d *bridge.Delivery

	// t is the turn's state machine (turn_fsm.go). Nil for a bare control.
	t *turn

	mu   sync.Mutex
	err  error
	done chan struct{}
}

// settle completes the caller-visible control: the one place Done closes. The
// turn's state machine calls it at most once (aSettle* are in the table only on
// the transitions that leave an unsettled state).
func (c *promptControl) settle(err error) {
	c.mu.Lock()
	c.err = err
	c.mu.Unlock()
	if c.submitter != nil {
		c.submitter.Close(err)
	}
	// Done closes at once, even while the terminal frame's Emit is still running:
	// the state machine (turn_fsm.go) settles the caller on a cancellation inside
	// that Emit by design (TestR116opencodefsmRealMatchesTable), and no part
	// starts after it (the table has no forward action in a settled state).
	close(c.done)
	if c.d != nil {
		c.d.Retire()
	}
}

// fail reports that the turn's start frame cannot go out (the Do* start paths):
// the machine finishes the turn and settles the control.
func (c *promptControl) fail(err error) { c.t.fire(evStartFail, err, nil) }

// markStarted reports that the start frame is written (or that a continue
// attaches to a running native turn).
func (c *promptControl) markStarted() { c.t.fire(evStartOK, nil, nil) }

// failOnPanic is deferred by the Do* start paths: a panic out of them (a model
// transform that panics) fails the turn. The panic continues. A runtime.Goexit
// out of them (a transform that calls t.FailNow) ends the goroutine, which a
// recover cannot see: every normal return has fired markStarted or fail, so a
// turn still wired when the defer runs without a panic is a Goexit, and it fails
// the turn too (the goroutine's own end continues).
func (c *promptControl) failOnPanic() {
	if r := recover(); r != nil {
		c.fail(cycleguard.Errorf("opencode: the turn could not start: %v", r))
		panic(r)
	}
	c.t.s.mu.Lock()
	pending := c.t.st == tsWired || c.t.st == tsCancelWired // a cancel during the start path moved it on
	c.t.s.mu.Unlock()
	if pending {
		c.fail(errors.New("opencode: the turn could not start: the start path ended its goroutine (runtime.Goexit)"))
	}
}

func (c *promptControl) SubmitToolResult(_ context.Context, r harness.ToolResultSubmission) error {
	return c.channel.Send(bridge.ToolResultCommand{ToolCallID: r.ToolCallID, Output: r.Output, IsError: r.IsError, ToolResult: r.ToolResult})
}

func (c *promptControl) SubmitToolApproval(_ context.Context, a harness.ToolApprovalSubmission) error {
	return c.channel.Send(bridge.ToolApprovalResponseCommand{ApprovalID: a.ApprovalID, Approved: a.Approved, Reason: a.Reason, ReasonSet: a.ReasonSet})
}

func (c *promptControl) SubmitUserMessage(ctx context.Context, text string) error {
	if c.submitter == nil {
		return harness.NewCapabilityUnsupportedError("Harness 'opencode' does not support experimental steering with this bridge version.", HarnessID, nil)
	}
	return c.submitter.Submit(ctx, text)
}

func (c *promptControl) Done() <-chan struct{} { return c.done }
func (c *promptControl) Err() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.err
}

// PinCheckpoint implements harness.CheckpointPinner by pinning the bridge
// channel's replay checkpoint to the finish-step event's own seq, recorded
// synchronously in wireTurn's listener (WG13: run_prompt.go's StopWhen
// early-stop path pins this while deciding whether to suspend, but only
// after that finish-step's StreamPart has already crossed run_prompt.go's
// buffered parts channel — the live cursor may have moved on by then, so
// this must not pin "now").
func (c *promptControl) PinCheckpoint() (release func()) { return c.checkpoint.Pin() }

var _ harness.CheckpointPinner = (*promptControl)(nil)

// wireOpt tunes wireTurn. waitStart: the caller (a Do* start path) reports the
// start frame with markStarted / fail; an abort is held back until then.
// skipThrough: events the channel had already read when a prompt turn began
// belong to an earlier turn (a late finish after an error frame is set aside by
// the channel and would otherwise end this turn empty).
type wireOpt struct {
	waitStart   bool
	skipThrough float64
}

// wireTurn registers the turn: its listeners, its state machine (turn_fsm.go)
// and the context watcher. (The tests that find a blocked listener or the
// watcher by stack match this function's name, so the closures stay in it.)
func (s *session) wireTurn(ctx context.Context, emit harness.EmitFunc, opts ...wireOpt) *promptControl {
	var o wireOpt
	if len(opts) > 0 {
		o = opts[0]
	}
	c := &promptControl{channel: s.p.channel, d: bridge.NewDelivery(s.p.channel), done: make(chan struct{})}
	c.checkpoint = bridge.NewCheckpointRecorder(s.p.channel)
	if s.p.supportsUserMessageResponses != nil && s.p.supportsUserMessageResponses() {
		c.submitter = bridge.NewChannelUserMessageSubmitter(s.p.channel)
	}
	t := &turn{s: s, ctx: ctx, c: c, emit: emit, drain: make(chan struct{}), st: tsLive}
	if o.waitStart {
		t.st = tsWired
	}
	c.t = t
	s.mu.Lock()
	s.turns = append(s.turns, t)
	s.activeTurn = true
	s.pendingTurnDrain = t.drain
	pending := s.pendingCompaction
	s.pendingCompaction = nil
	s.mu.Unlock()

	on := func(typ string, fn func(bridge.Event)) {
		t.unsub.Add(s.p.channel.On(typ, func(e bridge.Event) {
			if staleEvent(o.skipThrough, e.HasSeq, e.Seq) {
				s.p.channel.NoteStaleFrame()
				return
			}
			fn(e)
		}))
	}
	for _, typ := range eventTypes {
		on(typ, func(e bridge.Event) {
			if typ == harness.PartTypeFinishStep {
				c.checkpoint.Record(e)
			}
			if part, ok := partOf(e); ok {
				t.fire(evPart, nil, part)
			}
		})
	}
	on(harness.PartTypeFinish, func(e bridge.Event) {
		part, _ := partOf(e)
		t.fire(evFinishFrame, nil, part)
		t.fire(evEmitted, nil, nil)
	})
	on(harness.PartTypeError, func(e bridge.Event) {
		part, ok := partOf(e)
		err := errors.New("opencode: bridge reported an error")
		if !ok {
			err = errors.New("opencode: malformed error frame")
		} else if ep, _ := part.(*harness.ErrorPart); ep != nil {
			err = ep.AsError()
		}
		t.fire(evErrorFrame, nil, part)
		t.fire(evEmitted, err, nil)
	})
	if s.p.channel.IsClosed() {
		// The channel was closed before this turn was wired: no close event will come.
		t.fire(evExit, errBridgeClosed, nil)
	}

	go func() {
		select {
		case <-ctx.Done():
			t.fire(evCancel, nil, nil)
		case <-c.done:
		}
	}()

	for _, p := range pending {
		t.fire(evPart, nil, p)
	}
	return c
}

// staleEvent: an event the channel had read before skipThrough belongs to an earlier turn.
func staleEvent(skipThrough float64, hasSeq bool, seq float64) bool {
	return skipThrough > 0 && hasSeq && seq <= skipThrough
}

func partOf(e bridge.Event) (harness.StreamPart, bool) {
	f, ok := e.Message.(bridge.StreamPartFrame)
	return f.Part, ok
}

func (s *session) startBase(turnModel string) (StartMessage, error) {
	if s.p.transformModel != nil {
		transformed, err := s.p.transformModel(turnModel)
		if err != nil {
			return StartMessage{}, err
		}
		turnModel = transformed
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	msg := StartMessage{
		StartBase: bridge.StartBase{
			Model: turnModel, PermissionMode: s.p.permissionMode,
		},
		InactiveBuiltinToolNames: resolveInactiveBuiltinToolNames(s.p.builtinToolFiltering),
		Provider:                 s.p.provider, Variant: s.p.reasoningVariant, OpenCodeConfig: s.p.openCodeConfig,
		MCPServers: s.p.mcpServers, Headers: s.p.headers,
	}
	switch {
	case s.pendingResumeSessionID != "":
		msg.ResumeSessionID = s.pendingResumeSessionID
	case s.latestOpenCodeSessionID != "":
		msg.ResumeSessionID = s.latestOpenCodeSessionID
	}
	if s.p.debug != nil {
		msg.Debug = s.p.debug
	}
	return msg, nil
}

// waitForTurnDrain blocks until the given drain is closed or ctx ends.
func (s *session) waitForTurnDrain(ctx context.Context, which func() chan struct{}) error {
	s.mu.Lock()
	drain := which()
	s.mu.Unlock()
	select {
	case <-drain:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// prepareTurn waits for the drain selected by opts.drain first: prompts wait
// for the previous turn (so an aborted turn's stale events never reach the
// new turn's Emit, TS #21683), continues only for an aborted turn (TS #23331).
func (s *session) prepareTurn(ctx context.Context, opts turnPrepareOptions) (*promptControl, *harnessutil.WriteSkillsResult, error) {
	if err := s.waitForTurnDrain(ctx, opts.drain); err != nil {
		return nil, nil, err
	}
	if opts.ResponseFormat != nil && opts.ResponseFormat.Type == harness.ResponseFormatJSON && opts.ResponseFormat.Schema == nil {
		return nil, nil, harness.NewCapabilityUnsupportedError(
			"Harness 'opencode' requires a JSON schema for structured output.", HarnessID, nil)
	}
	result, err := harnessutil.WriteSkills(ctx, harnessutil.WriteSkillsOptions{
		Sandbox: s.p.sandbox, HomePath: s.p.sandboxHomeDir, SkillsDir: ".agents/skills", Skills: opts.Skills,
		InvalidSkillNameMessage: func(name string) string { return "Invalid OpenCode skill name: " + name },
		InvalidSkillFilePathMessage: func(skillName, filePath string) string {
			return fmt.Sprintf("Invalid OpenCode skill file path for %s: %s", skillName, filePath)
		},
	})
	if err != nil {
		return nil, nil, err
	}
	o := wireOpt{waitStart: true}
	if opts.skipRead {
		o.skipThrough = s.p.channel.LastSeenEventID()
	}
	control := s.wireTurn(ctx, opts.Emit, o)
	return control, result, nil
}

type turnPrepareOptions struct {
	ResponseFormat *harness.ResponseFormat
	Skills         []harness.Skill
	Emit           harness.EmitFunc
	// skipRead: a prompt turn never owns an event the channel has already read
	// (a continue attaches to replayed events and skips none).
	skipRead bool
	// drain selects the drain channel to await; called with s.mu held.
	drain func() chan struct{}
}

func (s *session) DoPromptTurn(ctx context.Context, opts harness.PromptTurnOptions) (harness.PromptControl, error) {
	control, skillResult, err := s.prepareTurn(ctx, turnPrepareOptions{ResponseFormat: opts.ResponseFormat, Skills: opts.Skills, Emit: opts.Emit, skipRead: true, drain: func() chan struct{} { return s.pendingTurnDrain }})
	if err != nil {
		return nil, err
	}
	defer control.failOnPanic()
	content, err := harnessutil.ExtractPromptContent(opts.Prompt)
	if err != nil {
		control.fail(err)
		return nil, err
	}
	turnModel := opts.Model
	s.mu.Lock()
	if turnModel == "" {
		turnModel = s.selectedModel
	} else {
		s.selectedModel = turnModel
	}
	s.mu.Unlock()

	msg, err := s.startBase(turnModel)
	if err != nil {
		control.fail(err)
		return nil, err
	}
	msg.Operation = OperationPrompt
	msg.Prompt = content.Text
	if !content.IsText() {
		msg.PromptContent = &content
	}
	msg.Tools = opts.Tools
	msg.ResponseFormat = opts.ResponseFormat
	msg.Instructions = opts.Instructions
	msg.SkillsChanged = skillResult.Changed
	msg.ReadableSkillRoots = s.readableSkillRoots(opts.Skills)
	if err := s.p.channel.Send(msg); err != nil {
		control.fail(err)
		return nil, err
	}
	s.mu.Lock()
	s.pendingResumeSessionID = ""
	// Recovery starts a native turn once. Later continuations attach to it.
	s.rerunContinue = false
	s.mu.Unlock()
	control.markStarted()
	return control, nil
}

func (s *session) DoContinueTurn(ctx context.Context, opts harness.ContinueTurnOptions) (harness.PromptControl, error) {
	control, skillResult, err := s.prepareTurn(ctx, turnPrepareOptions{ResponseFormat: opts.ResponseFormat, Skills: opts.Skills, Emit: opts.Emit, drain: func() chan struct{} { return s.abortedTurnDrain }})
	if err != nil {
		return nil, err
	}
	defer control.failOnPanic()
	s.mu.Lock()
	rerun := s.rerunContinue
	if rerun {
		s.rerunContinue = false
	}
	s.mu.Unlock()
	if rerun {
		turnModel := opts.Model
		s.mu.Lock()
		if turnModel == "" {
			turnModel = s.selectedModel
		} else {
			s.selectedModel = turnModel
		}
		s.mu.Unlock()

		msg, err := s.startBase(turnModel)
		if err != nil {
			control.fail(err)
			return nil, err
		}
		msg.Operation = OperationPrompt
		msg.Prompt = "Continue."
		msg.Tools = opts.Tools
		msg.ResponseFormat = opts.ResponseFormat
		msg.Instructions = opts.Instructions
		msg.SkillsChanged = skillResult.Changed
		msg.ReadableSkillRoots = s.readableSkillRoots(opts.Skills)
		if err := s.p.channel.Send(msg); err != nil {
			control.fail(err)
			return nil, err
		}
		s.mu.Lock()
		s.pendingResumeSessionID = ""
		s.mu.Unlock()
	}
	control.markStarted()
	return control, nil
}

// readableSkillRoots builds the start frame's readableSkillRoots like TS:
// always a list (maybe empty), each root without path cleaning.
func (s *session) readableSkillRoots(skills []harness.Skill) *[]string {
	roots := make([]string, 0, len(skills))
	for _, skill := range skills {
		roots = append(roots, s.p.sandboxHomeDir+"/.agents/skills/"+skill.Name)
	}
	return &roots
}

func (s *session) DoCompact(ctx context.Context, customInstructions string) error {
	if providerutils.JSTrim(customInstructions) != "" {
		return harness.NewCapabilityUnsupportedError(
			"Harness 'opencode' supports native manual compaction, but OpenCode does not expose custom compaction instructions through the supported API.", HarnessID, nil)
	}
	// A turn that ended with an error frame still owes its finish frame (the
	// owed state): wait for it, or the finish would complete this compaction.
	for _, d := range s.owedDrains() {
		select {
		case <-d:
		case <-ctx.Done():
			return context.Cause(ctx)
		}
	}
	s.mu.Lock()
	active := s.activeTurn
	s.mu.Unlock()
	if active {
		return harness.NewCapabilityUnsupportedError(
			"Harness 'opencode' supports manual compaction between turns; compacting during an active turn is not supported by the bridge transport.", HarnessID, nil)
	}
	model := s.currentModel()
	msg, err := s.startBase(model)
	if err != nil {
		return err
	}
	msg.Operation = OperationCompact
	msg.Prompt = ""
	msg.Tools = nil
	// TS `runCompactOperation` sends neither a reasoning variant nor a
	// pending-seed resume id: only the latest OpenCode session id.
	msg.Variant = ""
	s.mu.Lock()
	msg.ResumeSessionID = s.latestOpenCodeSessionID
	s.mu.Unlock()
	return s.runCompactOperation(ctx, msg)
}

// owedDrains are the drains of the turns that wait for the finish frame after an error.
func (s *session) owedDrains() []chan struct{} {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []chan struct{}
	for _, t := range s.turns {
		if t.st == tsOwed {
			out = append(out, t.drain)
		}
	}
	return out
}

func (s *session) currentModel() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.selectedModel
}

func (s *session) runCompactOperation(ctx context.Context, msg StartMessage) error {
	done := make(chan error, 1)
	var unsub harnessutil.Subscriptions
	settle := func(err error) {
		unsub.UnsubscribeAll()
		select {
		case done <- err:
		default:
		}
	}
	unsub.Add(s.p.channel.On(harness.PartTypeCompaction, func(e bridge.Event) {
		if f, ok := e.Message.(bridge.StreamPartFrame); ok {
			s.mu.Lock()
			s.pendingCompaction = append(s.pendingCompaction, f.Part)
			s.mu.Unlock()
		}
	}))
	unsub.Add(s.p.channel.On(harness.PartTypeFinish, func(bridge.Event) { settle(nil) }))
	unsub.Add(s.p.channel.On(harness.PartTypeError, func(e bridge.Event) {
		if f, ok := e.Message.(bridge.StreamPartFrame); ok {
			if ep, ok := f.Part.(*harness.ErrorPart); ok {
				// TS rejects with the raw error value; a wire object keeps its
				// wire key order and typed errors keep their type.
				settle(ep.AsError())
				return
			}
		}
		settle(errors.New("opencode: bridge reported an error"))
	}))
	if err := s.p.channel.Send(msg); err != nil {
		settle(err)
	}
	// TS waits unconditionally; a Go caller needs a way out when the bridge
	// never answers (the listeners are removed so they cannot leak).
	select {
	case err := <-done:
		return err
	case <-ctx.Done():
		settle(nil)
		return context.Cause(ctx)
	}
}

func (s *session) DoSuspendTurn(ctx context.Context) (*harness.ContinueTurnState, error) {
	s.mu.Lock()
	if s.stopped {
		s.mu.Unlock()
		return nil, fmt.Errorf("OpenCode session %s is stopped; cannot suspend.", s.p.sessionID) //nolint:staticcheck // matches TS SDK's exact error text
	}
	s.stopped = true
	latest := s.latestOpenCodeSessionID
	s.mu.Unlock()

	lastSeenEventID := <-s.p.channel.Suspend()
	data := resumeStateData{
		OpenCodeSessionID: latest, SandboxCredentialEnvironment: s.p.sandboxCredentialEnvironment,
		Bridge: &bridgeCoords{Port: s.p.bridgePort, PrivateKey: s.p.bridgePrivateKey, LastSeenEventID: lastSeenEventID, SandboxID: s.p.sandboxID},
	}
	return harness.NewContinueTurnState(HarnessID, data)
}

func (s *session) DoDetach(ctx context.Context) (*harness.ResumeSessionState, error) {
	s.mu.Lock()
	if s.stopped {
		s.mu.Unlock()
		return nil, fmt.Errorf("OpenCode session %s is already stopped; cannot detach.", s.p.sessionID) //nolint:staticcheck // matches TS SDK's exact error text
	}
	s.stopped = true
	latest := s.latestOpenCodeSessionID
	s.mu.Unlock()

	lastSeenEventID := <-s.p.channel.Suspend()
	data := resumeStateData{
		OpenCodeSessionID: latest, SandboxCredentialEnvironment: s.p.sandboxCredentialEnvironment,
		Bridge: &bridgeCoords{Port: s.p.bridgePort, PrivateKey: s.p.bridgePrivateKey, LastSeenEventID: lastSeenEventID, SandboxID: s.p.sandboxID},
	}
	return harness.NewResumeSessionState(HarnessID, data)
}

func (s *session) DoStop(ctx context.Context) (*harness.ResumeSessionState, error) {
	s.mu.Lock()
	if s.stopped {
		s.mu.Unlock()
		return nil, fmt.Errorf("OpenCode session %s is already stopped; cannot stop.", s.p.sessionID) //nolint:staticcheck // matches TS SDK's exact error text
	}
	s.stopped = true
	s.mu.Unlock()

	s.p.channel.BeginClose()
	var stopData map[string]any
	if !s.p.channel.IsClosed() {
		replyCh := make(chan map[string]any, 1)
		unsub := s.p.channel.On(bridge.TypeStop, func(e bridge.Event) {
			if stop, ok := e.Message.(*bridge.Stop); ok {
				var m map[string]any
				_ = jsonexact.Unmarshal(stop.Data, &m)
				select {
				case replyCh <- m:
				default:
				}
			}
		})
		if err := s.p.channel.Send(bridge.StopCommand{}); err != nil {
			unsub()
			s.abandonStop()
			return nil, err
		}
		select {
		case stopData = <-replyCh:
			unsub()
		case <-time.After(stopReplyTimeout):
			unsub()
			s.abandonStop()
			return nil, fmt.Errorf("OpenCode session %s did not reply to stop within 5s.", s.p.sessionID) //nolint:staticcheck // matches TS SDK's exact error text
		}
	}

	teardownProc(s.p.proc)
	s.p.channel.Close()

	data := map[string]any{}
	for k, v := range stopData {
		data[k] = v
	}
	if s.p.sandboxCredentialEnvironment != nil {
		data["sandboxCredentialEnvironment"] = s.p.sandboxCredentialEnvironment
	}
	return harness.NewResumeSessionState(HarnessID, data)
}

// stopReplyTimeout is how long DoStop waits for the bridge's stop reply.
var stopReplyTimeout = 5 * time.Second

// abandonStop releases what a stop that failed would otherwise leave behind:
// DoStop has already marked the session stopped, so DoDestroy no longer tears
// anything down, and nobody else would kill the bridge process or close the
// channel.
func (s *session) abandonStop() {
	if s.p.proc != nil {
		_ = s.p.proc.Kill()
	}
	s.p.channel.Close()
}

func (s *session) DoDestroy(ctx context.Context) error {
	s.mu.Lock()
	if s.stopped {
		// A second destroy awaits the first one's teardown (TS returns the
		// same `stopPromise`). A destroy after stop/detach has nothing to do.
		done := s.destroyed
		s.mu.Unlock()
		if done != nil {
			select {
			case <-done:
			case <-ctx.Done():
				return ctx.Err()
			}
		}
		return nil
	}
	s.stopped = true
	s.destroyed = make(chan struct{})
	done := s.destroyed
	s.mu.Unlock()
	defer close(done)

	s.p.channel.BeginClose()
	if !s.p.channel.IsClosed() {
		_ = s.p.channel.Send(bridge.DestroyCommand{})
	}
	teardownProc(s.p.proc)
	s.p.channel.Close()
	return nil
}

func teardownProc(proc providerutils.SandboxProcess) {
	if proc == nil {
		return
	}
	done := make(chan struct{})
	// the process is the caller's: a Wait that panics or ends the goroutine is "exited"
	// (round 119); done closes the channel after the fault is known (round 120)
	guard.Go("process Wait", func() { _, _ = proc.Wait() }, func(*guard.Fault) { close(done) })
	select {
	case <-done:
	case <-time.After(5 * time.Second):
	}
	_ = proc.Kill()
}

func attachToRunningBridge(ctx context.Context, sandboxSession providerutils.SandboxSession, settings Settings, coords *bridgeCoords, isContinue bool, resumeSessionID string, helloTimeout time.Duration, onBridgeErr func(*harness.ErrorPart), onDiagnostic func(bridge.OutboundMessage), p sessionParams) (*session, bool) {
	if coords.PrivateKey == "" {
		// Legacy token coordinates (rejected by ValidateLifecycleStateData):
		// a current bridge cannot be authenticated without the key.
		return nil, false
	}
	endpoint, err := bridge.ResolveBridgeEndpointOrUnsupported(ctx, sandboxSession, settings.PortEndpoint, coords.Port, HarnessID)
	if err != nil {
		return nil, false
	}
	var supportsUserMessageResponses atomic.Bool
	channel := bridge.NewChannel(bridge.ChannelOptions{
		Connect: bridge.NewBridgeConnectFunc(endpoint, bridge.BridgeConnectOptions{
			Name:           "OpenCode bridge",
			OnHello:        trackUserMessageResponses(&supportsUserMessageResponses),
			AuthPrivateKey: coords.PrivateKey,
		}),
		InitialLastSeenEventID: coords.LastSeenEventID, OnBridgeError: onBridgeErr, OnDiagnostic: onDiagnostic, Reconnect: settings.Reconnect,
		KeepAlive: settings.KeepAlive,
	})
	if err := channel.Open(ctx, isContinue); err != nil {
		return nil, false
	}
	p.channel = channel
	p.proc = nil
	p.openCodeSessionID = resumeSessionID
	p.isResume = true
	p.seedResumeSessionOnFirstPrompt = false
	p.rerunContinue = false
	p.bridgePort = coords.Port
	p.bridgePrivateKey = coords.PrivateKey
	p.supportsUserMessageResponses = supportsUserMessageResponses.Load
	return newSession(p), true
}
