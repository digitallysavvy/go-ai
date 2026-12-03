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
	activeTurn              bool
	pendingCompaction       []harness.StreamPart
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

	mu      sync.Mutex
	settled bool
	err     error
	done    chan struct{}

	// fail finishes the turn and then settles the control with err (wireTurn's
	// settleError). The Do* start paths use it when the turn cannot start: a
	// bare settleError would leave the turn active and its drain open, and
	// every later prompt, continue or compaction would be refused or wait
	// forever.
	fail func(error)

	// startSent, when non-nil, is closed once the turn's start frame has been
	// sent (or the start failed). The abort goroutine waits on it: an abort
	// frame that went out before the start frame would reach the bridge with no
	// turn to stop, and the start that follows would run un-aborted.
	startSent     chan struct{}
	startSentOnce sync.Once
	// startFailed is set by fail before it releases the abort goroutine: the
	// start frame never went out, so there is no turn to abort.
	startFailed atomic.Bool
}

// failOnPanic is deferred by the Do* start paths: a panic out of them (a model
// transform that panics) fails the turn, so the abort goroutine is released
// and the turn does not stay active. The panic continues.
func (c *promptControl) failOnPanic() {
	if r := recover(); r != nil {
		c.fail(fmt.Errorf("opencode: the turn could not start: %v", r))
		panic(r)
	}
}

// markStarted releases the abort goroutine; a nil startSent is already released.
func (c *promptControl) markStarted() {
	if c.startSent != nil {
		c.startSentOnce.Do(func() { close(c.startSent) })
	}
}

func (c *promptControl) settleSuccess() {
	c.mu.Lock()
	if c.settled {
		c.mu.Unlock()
		return
	}
	c.settled = true
	c.mu.Unlock()
	if c.submitter != nil {
		c.submitter.Close(nil)
	}
	close(c.done)
}

func (c *promptControl) settleError(err error) {
	c.mu.Lock()
	if c.settled {
		c.mu.Unlock()
		return
	}
	c.settled = true
	c.err = err
	c.mu.Unlock()
	if c.submitter != nil {
		c.submitter.Close(err)
	}
	close(c.done)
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

// wireTurn registers the turn. waitStart (the Do* start paths pass true) holds
// the abort frame back until the caller has sent the turn's start frame
// (markStarted). (The test helper that finds the blocked reader goroutine
// matches this function's name, so it is not split.)
func (s *session) wireTurn(ctx context.Context, emit harness.EmitFunc, waitStart ...bool) *promptControl {
	turnDrain := make(chan struct{})
	s.mu.Lock()
	s.activeTurn = true
	s.pendingTurnDrain = turnDrain
	s.mu.Unlock()

	c := &promptControl{channel: s.p.channel, done: make(chan struct{})}
	if len(waitStart) > 0 && waitStart[0] {
		c.startSent = make(chan struct{})
	}
	c.checkpoint = bridge.NewCheckpointRecorder(s.p.channel)
	if s.p.supportsUserMessageResponses != nil && s.p.supportsUserMessageResponses() {
		c.submitter = bridge.NewChannelUserMessageSubmitter(s.p.channel)
	}

	var unsub harnessutil.Subscriptions
	// turnMu guards this turn's own settlement bookkeeping below
	// (isSettled/isFinished/drainingAfterAbort), separate from
	// promptControl's own c.mu (which only guards the caller-visible
	// Done()/Err()). Mirrors TS's closure-local `isSettled`/`isFinished`/
	// `drainingAfterAbort` variables (TS #21683).
	var turnMu sync.Mutex
	isSettled := false
	isFinished := false
	drainingAfterAbort := false
	// terminalSeen is set when the bridge's finish or error frame has been
	// received and is being emitted (before the turn is settled): the bridge's
	// turn is over, so a cancel that lands now settles the turn but must not send
	// an abort frame (it would reach the bridge's next turn). Emit may block on
	// a slow consumer, which keeps this window open for as long as it takes.
	terminalSeen := false

	forward := func(part harness.StreamPart) {
		turnMu.Lock()
		settled := isSettled
		turnMu.Unlock()
		if settled {
			return
		}
		defer func() { _ = recover() }()
		emit(part)
	}
	// finishTurn does the actual teardown (unsubscribe every channel
	// listener, flip activeTurn off, unblock prepareTurn's drain wait) --
	// distinct from settling the caller-visible PromptControl, which an
	// abort may already have done well before the bridge actually stops
	// sending events for this turn. Mirrors TS `finishTurn`.
	finishTurn := func() {
		turnMu.Lock()
		if isFinished {
			turnMu.Unlock()
			return
		}
		isFinished = true
		turnMu.Unlock()
		s.mu.Lock()
		s.activeTurn = false
		s.mu.Unlock()
		unsub.UnsubscribeAll()
		close(turnDrain)
	}
	settleSuccess := func() {
		turnMu.Lock()
		if isSettled {
			// An abort that landed after the finish listener read its
			// draining flag settled the turn first. The finish has arrived:
			// no later event finishes the turn, so finish it here.
			draining := drainingAfterAbort
			turnMu.Unlock()
			if draining {
				finishTurn()
			}
			return
		}
		isSettled = true
		turnMu.Unlock()
		// finishTurn first: a caller woken by Done may compact at once, and
		// must not see the turn still active (TS resolves the promise before
		// finishTurn too, but its awaiting caller runs only afterwards).
		finishTurn()
		c.settleSuccess()
	}
	settleError := func(err error) {
		turnMu.Lock()
		if isSettled {
			turnMu.Unlock()
			return
		}
		isSettled = true
		turnMu.Unlock()
		finishTurn()
		c.settleError(err)
	}

	c.fail = func(err error) {
		c.startFailed.Store(true)
		settleError(err)
		c.markStarted()
	}

	for _, t := range eventTypes {
		unsub.Add(s.p.channel.On(t, func(e bridge.Event) {
			if t == harness.PartTypeFinishStep {
				c.checkpoint.Record(e)
			}
			if f, ok := e.Message.(bridge.StreamPartFrame); ok {
				forward(f.Part)
			}
		}))
	}
	unsub.Add(s.p.channel.On(harness.PartTypeFinish, func(e bridge.Event) {
		turnMu.Lock()
		draining := drainingAfterAbort
		if !draining {
			terminalSeen = true
		}
		turnMu.Unlock()
		if draining {
			finishTurn()
			return
		}
		if f, ok := e.Message.(bridge.StreamPartFrame); ok {
			forward(f.Part)
		}
		settleSuccess()
	}))
	unsub.Add(s.p.channel.On(harness.PartTypeError, func(e bridge.Event) {
		turnMu.Lock()
		draining := drainingAfterAbort
		if !draining {
			terminalSeen = true
		}
		turnMu.Unlock()
		if draining {
			// The bridge emits finish from its finally block after an
			// error; finishTurn runs there, not here.
			return
		}
		f, ok := e.Message.(bridge.StreamPartFrame)
		if !ok {
			settleError(errors.New("opencode: malformed error frame"))
			return
		}
		forward(f.Part)
		errPart, _ := f.Part.(*harness.ErrorPart)
		if errPart != nil {
			settleError(errPart.AsError())
		} else {
			settleError(errors.New("opencode: bridge reported an error"))
		}
	}))

	s.p.channel.OnClose(func(_ int, reason string) {
		turnMu.Lock()
		draining := drainingAfterAbort
		turnMu.Unlock()
		if draining {
			finishTurn()
			return
		}
		if reason == bridge.CloseReasonSuspended {
			settleSuccess()
			return
		}
		settleError(errors.New("OpenCode bridge closed before the turn finished.")) //nolint:staticcheck // matches TS SDK's exact error text
		// A cancel that claimed the turn between the read of draining above and
		// settleError made that a no-op, and the bridge is gone: no later frame
		// finishes the turn, so finish it here (idempotent).
		finishTurn()
	})

	go func() {
		select {
		case <-ctx.Done():
			// Like TS `onAbort`, do nothing when the turn already settled: a
			// late abort frame would hit the bridge's next turn.
			select {
			case <-c.done:
				return
			default:
			}
			turnMu.Lock()
			if isSettled {
				turnMu.Unlock()
				return
			}
			isSettled = true
			drainingAfterAbort = true
			// The bridge's turn is already over when its terminal frame is being
			// emitted: the caller still gets the cancellation (Done must not wait
			// for a blocked Emit), but no abort frame goes out.
			turnOver := terminalSeen
			turnMu.Unlock()
			if c.startSent != nil {
				<-c.startSent
				if c.startFailed.Load() {
					// The start frame never went out: the bridge has no turn
					// to abort (an abort frame would hit its next turn), and
					// fail's own settle found the turn already claimed by this
					// abort, so finish it here.
					finishTurn()
					c.settleError(context.Cause(ctx))
					return
				}
			}
			if !turnOver {
				_ = s.p.channel.Send(bridge.AbortCommand{})
			}
			s.mu.Lock()
			s.abortedTurnDrain = turnDrain
			s.mu.Unlock()
			err := context.Cause(ctx)
			if c.submitter != nil {
				c.submitter.Close(err)
			}
			c.settleError(err)
		case <-c.done:
		}
	}()

	s.mu.Lock()
	pending := s.pendingCompaction
	s.pendingCompaction = nil
	s.mu.Unlock()
	for _, p := range pending {
		forward(p)
	}

	return c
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
	control := s.wireTurn(ctx, opts.Emit, true)
	return control, result, nil
}

type turnPrepareOptions struct {
	ResponseFormat *harness.ResponseFormat
	Skills         []harness.Skill
	Emit           harness.EmitFunc
	// drain selects the drain channel to await; called with s.mu held.
	drain func() chan struct{}
}

func (s *session) DoPromptTurn(ctx context.Context, opts harness.PromptTurnOptions) (harness.PromptControl, error) {
	control, skillResult, err := s.prepareTurn(ctx, turnPrepareOptions{ResponseFormat: opts.ResponseFormat, Skills: opts.Skills, Emit: opts.Emit, drain: func() chan struct{} { return s.pendingTurnDrain }})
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
			return nil, err
		}
		select {
		case stopData = <-replyCh:
			unsub()
		case <-time.After(5 * time.Second):
			unsub()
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
	go func() { _, _ = proc.Wait(); close(done) }()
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
