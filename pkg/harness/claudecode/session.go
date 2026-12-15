package claudecode

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/digitallysavvy/go-ai/pkg/harness/internal/chanseam"
	"github.com/digitallysavvy/go-ai/pkg/harness/internal/startgate"
	"sync"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/harness"
	"github.com/digitallysavvy/go-ai/pkg/harness/bridge"
	"github.com/digitallysavvy/go-ai/pkg/harness/harnessutil"
	"github.com/digitallysavvy/go-ai/pkg/internal/guard"
	"github.com/digitallysavvy/go-ai/pkg/providerutils"
)

var _ harness.Session = (*session)(nil)
var _ harness.PromptControl = (*promptControl)(nil)
var _ harness.ToolApprovalSubmitter = (*promptControl)(nil)
var _ harness.UserMessageSubmitter = (*promptControl)(nil)
var _ harness.CheckpointPinner = (*promptControl)(nil)

// sessionOptions is the input of newSession. Mirrors the object TS
// `createSession` closes over.
type sessionOptions struct {
	sessionID string
	channel   *bridge.Channel
	// proc is nil when attached to a bridge spawned by another process (not
	// reachable from this port — see package doc: DoStart never attaches).
	proc providerutils.SandboxProcess

	maxTurns               int
	startSettings          startSettings
	agentProgressSummaries bool
	forwardSubagentText    bool
	env                    map[string]string
	thinking               ThinkingConfig
	effort                 string

	isResume              bool
	continueOnFirstPrompt bool
	rerunContinue         bool
	resumeSessionID       string
	// startID is the start of the attached or replayed turn (TS
	// `createSession({startId})`); "" otherwise.
	startID string
	// deferredToolUseID is sent on the rerun-continue start (TS
	// `deferredToolUseId`).
	deferredToolUseID string

	bridgePort                   int
	bridgePrivateKey             string
	sandboxID                    string
	sandboxCredentialEnvironment map[string]string

	permissionMode       harness.PermissionMode
	builtinToolFiltering *harness.BuiltinToolFiltering
	mcpServers           map[string]any

	sandbox        providerutils.SandboxSession
	sandboxHomeDir string

	// supportsUserMessages is whether the bridge advertised acknowledged
	// mid-turn user messages (experimental_userMessageResponses) on the
	// hello it sent during the connection this session was built from.
	// DoStart captures it via OpenBridgeWebSocket's OnHello — the hello
	// frame is consumed by the dial/hello-wait handshake itself and never
	// reaches the Channel's normal dispatch, so it cannot be observed via
	// channel.On. Mirrors TS `supportsUserMessageResponses()`, captured once
	// at channel-build (session) time, the same way.
	supportsUserMessages func() bool

	// finishListenerAttachment releases the channel's buffered events once
	// the first turn has registered its listeners (attach/replay hold them
	// back until then). Mirrors TS `finishListenerAttachment`.
	finishListenerAttachment func()

	// debug is the observability debug config forwarded on `start`.
	debug *harness.DebugConfig

	// bridgeHello returns the latest bridge-hello of the channel's current
	// connection (nil before any). Mirrors TS `getBridgeHello`.
	bridgeHello func() *bridge.Hello
	// turnStartTimeout bounds the wait for a turn's first event (0 only in
	// internal tests: no deadline). Mirrors TS `turnStartTimeoutMs`.
	turnStartTimeout time.Duration
}

// startSettings are the Settings forwarded unchanged on every start frame.
// Mirrors the TS `createSession` parameters skillOverrides, maxBudgetUsd,
// strictMcpConfig, autoMode, questionTimeoutMs, excludeDynamicSections and
// toolHints.
type startSettings struct {
	skillOverrides         map[string]SkillOverride
	maxBudgetUSD           *float64
	additionalDirectories  []string
	strictMCPConfig        *bool
	autoMode               *bool
	questionTimeoutMs      *int
	excludeDynamicSections *bool
	toolHints              map[string]ToolHint
}

func startSettingsFrom(settings Settings) startSettings {
	return startSettings{
		skillOverrides: settings.SkillOverrides, maxBudgetUSD: settings.MaxBudgetUSD,
		additionalDirectories: settings.AdditionalDirectories,
		strictMCPConfig:       settings.StrictMCPConfig, autoMode: settings.AutoMode, questionTimeoutMs: settings.QuestionTimeoutMs,
		excludeDynamicSections: settings.ExcludeDynamicSections, toolHints: settings.ToolHints,
	}
}

type session struct {
	opts sessionOptions

	mu                sync.Mutex
	stopped           bool
	pendingResumeFlag bool
	finishAttachment  func()
	lastSessionID     string
	// destroyed is closed when the first DoDestroy finishes its teardown.
	destroyed chan struct{}
	// rerunContinue is the live copy of opts.rerunContinue: true until the
	// single recovery start has been sent. Mirrors TS `rerunContinue`.
	rerunContinue bool
	// activeStartID is the start of the current (or last) turn, persisted on
	// detach / suspend. Mirrors TS `activeStartId`.
	activeStartID string
}

func newSession(opts sessionOptions) *session {
	return &session{opts: opts, pendingResumeFlag: opts.continueOnFirstPrompt, lastSessionID: opts.resumeSessionID, rerunContinue: opts.rerunContinue, finishAttachment: opts.finishListenerAttachment, activeStartID: opts.startID}
}

func (s *session) SessionID() string { return s.opts.sessionID }
func (s *session) IsResume() bool    { return s.opts.isResume }

func (s *session) prepareTurn(ctx context.Context, skills []harness.Skill, responseFormat *harness.ResponseFormat) error {
	if responseFormat != nil && responseFormat.Type == harness.ResponseFormatJSON && responseFormat.Schema == nil {
		return harness.NewCapabilityUnsupportedError("Harness 'claude-code' requires a JSON schema for structured output.", HarnessID, nil)
	}
	_, err := harnessutil.WriteSkills(ctx, harnessutil.WriteSkillsOptions{
		Sandbox: s.opts.sandbox, HomePath: s.opts.sandboxHomeDir, SkillsDir: ".claude/skills", Skills: skills,
		InvalidSkillNameMessage: func(name string) string { return fmt.Sprintf("Invalid Claude Code skill name: %s", name) },
		InvalidSkillFilePathMessage: func(skillName, filePath string) string {
			return fmt.Sprintf("Invalid Claude Code skill file path for %s: %s", skillName, filePath)
		},
		TrailingNewline: true,
	})
	return err
}

func (s *session) DoPromptTurn(ctx context.Context, opts harness.PromptTurnOptions) (harness.PromptControl, error) {
	if err := s.prepareTurn(ctx, opts.Skills, opts.ResponseFormat); err != nil {
		return nil, err
	}
	// An unsupported prompt is rejected before the turn is wired, so the
	// failure leaves no listeners or abort watcher behind (an already-aborted
	// call never builds the start message, like TS).
	var content harnessutil.PromptContent
	if ctx.Err() == nil {
		var err error
		if content, err = harnessutil.ExtractPromptContent(opts.Prompt); err != nil {
			return nil, err
		}
	}
	control := s.wireTurn(ctx, opts.Emit, newStartID())
	if ctx.Err() != nil {
		return control, nil
	}

	frame := s.buildStartFrame(content, opts.TurnSettings, opts.ResponseFormat)
	s.mu.Lock()
	frame.Continue, frame.ResumeSessionID = s.resumeFields()
	s.pendingResumeFlag = false
	// Recovery starts a native turn once. Later continuations attach to it.
	s.rerunContinue = false
	s.mu.Unlock()
	if err := control.sendStart(frame); err != nil {
		return nil, err
	}
	return control, nil
}

func (s *session) DoContinueTurn(ctx context.Context, opts harness.ContinueTurnOptions) (harness.PromptControl, error) {
	if err := s.prepareTurn(ctx, opts.Skills, opts.ResponseFormat); err != nil {
		return nil, err
	}
	// TS `startId: rerunContinue ? generateId() : activeStartId`: an attached
	// or replayed turn keeps its own start.
	s.mu.Lock()
	startID := s.activeStartID
	if s.rerunContinue {
		startID = newStartID()
	}
	s.mu.Unlock()
	control := s.wireTurn(ctx, opts.Emit, startID)
	s.mu.Lock()
	rerun := s.rerunContinue && ctx.Err() == nil
	if rerun {
		s.rerunContinue = false
	}
	s.mu.Unlock()
	if rerun {
		frame := s.buildStartFrame(harnessutil.PromptContent{Text: "Continue."}, opts.TurnSettings, opts.ResponseFormat)
		s.mu.Lock()
		// Unlike a prompt turn, a rerun continuation always rehydrates: the
		// exact conversation when known, else `continue: true`.
		if s.lastSessionID != "" {
			frame.ResumeSessionID = s.lastSessionID
		} else {
			frame.Continue = true
		}
		frame.DeferredToolUseID = s.opts.deferredToolUseID
		s.pendingResumeFlag = false
		s.mu.Unlock()
		if err := control.sendStart(frame); err != nil {
			return nil, err
		}
	}
	return control, nil
}

// resumeFields mirrors TS's `lastClaudeSessionId ? {resumeSessionId} :
// pendingResumeFlag ? {continue:true} : {}`. s.mu must be held.
func (s *session) resumeFields() (continueFlag bool, resumeSessionID string) {
	if s.lastSessionID != "" {
		return false, s.lastSessionID
	}
	if s.pendingResumeFlag {
		return true, ""
	}
	return false, ""
}

func (s *session) buildStartFrame(prompt harnessutil.PromptContent, ts harness.TurnSettings, rf *harness.ResponseFormat) *StartFrame {
	frame := &StartFrame{
		StartBase: bridge.StartBase{
			Prompt: prompt.Text, Tools: ts.Tools, Model: ts.Model, ResponseFormat: rf,
			PermissionMode: s.opts.permissionMode, BuiltinToolFiltering: s.opts.builtinToolFiltering,
		},
		Instructions: ts.Instructions,
		Thinking:     &s.opts.thinking,
		Effort:       s.opts.effort,
	}
	if s.opts.maxTurns > 0 {
		frame.MaxTurns = &s.opts.maxTurns
	}
	extra := s.opts.startSettings
	frame.SkillOverrides = extra.skillOverrides
	frame.MaxBudgetUSD = extra.maxBudgetUSD
	if extra.additionalDirectories != nil {
		dirs := append([]string{}, extra.additionalDirectories...)
		frame.AdditionalDirectories = &dirs
	}
	frame.StrictMCPConfig = extra.strictMCPConfig
	frame.AutoMode = extra.autoMode
	frame.QuestionTimeoutMs = extra.questionTimeoutMs
	frame.ExcludeDynamicSections = extra.excludeDynamicSections
	frame.ToolHints = extra.toolHints
	if !prompt.IsText() {
		frame.PromptContent = &prompt
	}
	frame.AgentProgressSummaries = s.opts.agentProgressSummaries
	frame.ForwardSubagentText = s.opts.forwardSubagentText
	if len(s.opts.env) > 0 {
		frame.Env = s.opts.env
	}
	for _, sk := range ts.Skills {
		frame.Skills = append(frame.Skills, sk.Name)
		// The bridge trusts reads under each skill's directory. Built like
		// TS (`${sandboxHomeDir}/.claude/skills/${name}`, not path-cleaned).
		frame.ReadableSkillRoots = append(frame.ReadableSkillRoots, s.opts.sandboxHomeDir+"/.claude/skills/"+sk.Name)
	}
	frame.MCPServers = s.opts.mcpServers
	frame.Debug = s.opts.debug
	return frame
}

// DoCompact rides the `/compact` slash command over the user-message rail.
// Mirrors TS `doCompact`.
func (s *session) DoCompact(ctx context.Context, customInstructions string) error {
	text := "/compact"
	if trimmed := providerutils.JSTrim(customInstructions); trimmed != "" {
		text = "/compact " + trimmed
	}
	return s.opts.channel.Send(bridge.UserMessageCommand{Text: text})
}

func (s *session) DoDetach(ctx context.Context) (*harness.ResumeSessionState, error) {
	s.mu.Lock()
	if s.stopped {
		s.mu.Unlock()
		return nil, fmt.Errorf("claude-code session %s is already stopped; cannot detach.", s.opts.sessionID) //nolint:staticcheck // matches TS SDK's exact error text
	}
	s.stopped = true
	s.mu.Unlock()

	lastSeenEventID := <-s.opts.channel.Suspend()
	return harness.NewResumeSessionState(HarnessID, s.resumeData(lastSeenEventID))
}

func (s *session) DoSuspendTurn(ctx context.Context) (*harness.ContinueTurnState, error) {
	s.mu.Lock()
	if s.stopped {
		s.mu.Unlock()
		return nil, fmt.Errorf("claude-code session %s is stopped; cannot suspend.", s.opts.sessionID) //nolint:staticcheck // matches TS SDK's exact error text
	}
	s.stopped = true
	s.mu.Unlock()

	lastSeenEventID := <-s.opts.channel.Suspend()
	return harness.NewContinueTurnState(HarnessID, s.resumeData(lastSeenEventID))
}

func (s *session) resumeData(lastSeenEventID float64) resumeStateData {
	s.mu.Lock()
	defer s.mu.Unlock()
	data := resumeStateData{
		SandboxCredentialEnvironment: s.opts.sandboxCredentialEnvironment,
		ClaudeSessionID:              s.lastSessionID,
	}
	if lastSeenEventID >= 0 {
		data.Bridge = &bridgeCoords{Port: s.opts.bridgePort, PrivateKey: s.opts.bridgePrivateKey, LastSeenEventID: lastSeenEventID, StartID: s.activeStartID, SandboxID: s.opts.sandboxID}
	}
	return data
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

	s.opts.channel.BeginClose()
	if !s.opts.channel.IsClosed() {
		_ = s.opts.channel.Send(bridge.DestroyCommand{})
	}
	waitForProcOrTimeout(s.opts.proc, 5*time.Second)
	if s.opts.proc != nil {
		_ = s.opts.proc.Kill()
	}
	s.opts.channel.Close()
	return nil
}

func (s *session) DoStop(ctx context.Context) (*harness.ResumeSessionState, error) {
	s.mu.Lock()
	if s.stopped {
		s.mu.Unlock()
		return nil, fmt.Errorf("claude-code session %s is already stopped; cannot stop.", s.opts.sessionID) //nolint:staticcheck // matches TS SDK's exact error text
	}
	s.stopped = true
	s.mu.Unlock()

	s.opts.channel.BeginClose()
	var data = json.RawMessage("{}")
	if !s.opts.channel.IsClosed() {
		replied := make(chan json.RawMessage, 1)
		unsub := s.opts.channel.On("bridge-stop", func(e bridge.Event) {
			if stop, ok := e.Message.(*bridge.Stop); ok {
				select {
				case replied <- stop.Data:
				default:
				}
			}
		})
		if err := s.opts.channel.Send(bridge.StopCommand{}); err != nil {
			unsub()
			s.abandonStop()
			return nil, err
		}
		select {
		case d := <-replied:
			unsub()
			if len(d) > 0 {
				data = d
			}
		case <-time.After(stopReplyTimeout):
			unsub()
			s.abandonStop()
			return nil, fmt.Errorf("claude-code session %s did not reply to stop within 5s.", s.opts.sessionID) //nolint:staticcheck // matches TS SDK's exact error text
		}
	}

	waitForProcOrTimeout(s.opts.proc, 5*time.Second)
	if s.opts.proc != nil {
		_ = s.opts.proc.Kill()
	}
	s.opts.channel.Close()

	var lifecycleData map[string]any
	_ = json.Unmarshal(data, &lifecycleData)
	if lifecycleData == nil {
		lifecycleData = map[string]any{}
	}
	s.mu.Lock()
	if s.lastSessionID != "" {
		if _, ok := lifecycleData["claudeSessionId"]; !ok {
			lifecycleData["claudeSessionId"] = s.lastSessionID
		}
	}
	if s.opts.sandboxCredentialEnvironment != nil {
		lifecycleData["sandboxCredentialEnvironment"] = s.opts.sandboxCredentialEnvironment
	}
	s.mu.Unlock()
	return harness.NewResumeSessionState(HarnessID, lifecycleData)
}

// stopReplyTimeout is how long DoStop waits for the bridge's stop reply.
var stopReplyTimeout = 5 * time.Second

// abandonStop releases what a stop that failed would otherwise leave behind:
// DoStop has already marked the session stopped, so DoDestroy no longer
// tears anything down, and nobody else would kill the bridge process or close
// the channel.
func (s *session) abandonStop() {
	if s.opts.proc != nil {
		_ = s.opts.proc.Kill()
	}
	s.opts.channel.Close()
}

func waitForProcOrTimeout(proc providerutils.SandboxProcess, d time.Duration) {
	if proc == nil {
		return
	}
	done := make(chan struct{})
	// the process is the caller's: a Wait that panics or ends the goroutine is "exited"
	// (round 119); done closes the channel after the fault is known (round 120)
	guard.Go("process Wait", func() { _, _ = proc.Wait() }, func(*guard.Fault) { close(done) })
	select {
	case <-done:
	case <-time.After(d):
	}
}

// wireTurn subscribes to one turn's worth of bridge events and returns the
// control surface. startID is the turn's start ("" adopts the first one an
// event carries). Mirrors TS `wireTurn`.
func (s *session) wireTurn(ctx context.Context, emit harness.EmitFunc, startID string) *promptControl {
	pc := &promptControl{channel: s.opts.channel, d: bridge.NewDelivery(s.opts.channel), done: make(chan struct{}), bridgeHello: s.opts.bridgeHello, turnStartTimeout: s.opts.turnStartTimeout, expectedStartID: startID}
	s.mu.Lock()
	s.activeStartID = startID
	s.mu.Unlock()
	// belongsToTurn drops late events of another (aborted) turn and every
	// event after this turn settled. An event without a startId (an older
	// bridge) belongs; so does a frame that failed to decode without a readable
	// startId (nothing ties it to another turn: it surfaces as the turn's
	// protocol error). A frame that failed to decode but names another turn's
	// startId is dropped like any frame of that turn (stricter than TS, whose
	// schema check runs before the startId check). Mirrors TS `belongsToTurn`
	// (5a05735ed0).
	belongsToTurn := func(f bridge.StreamPartFrame) bool {
		pc.mu.Lock()
		defer pc.mu.Unlock()
		if pc.settled || pc.cancelled {
			return false
		}
		if f.StartID == "" {
			return true
		}
		if pc.expectedStartID == "" {
			pc.expectedStartID = f.StartID
			s.mu.Lock()
			s.activeStartID = f.StartID
			s.mu.Unlock()
		}
		if f.StartID != pc.expectedStartID {
			// another turn's frame, whether or not its body decoded (a frame
			// that failed to decode still carries its startId)
			s.opts.channel.NoteStaleFrame()
			return false
		}
		return true
	}
	pc.checkpoint = bridge.NewCheckpointRecorder(s.opts.channel)
	forward := func(part harness.StreamPart) {
		pc.clearPendingStart()
		pc.d.Part(emit, part) // dropped once Done closed: no part after the turn settled
	}

	// Registered before the user-message submitter's own reconnect handler,
	// so a lost turn start is retried before pending steering is replayed.
	pc.subs.Add(s.opts.channel.OnReconnect(pc.retryStartAfterReconnect))

	// Mid-turn steering: only when the bridge advertised acknowledged user
	// messages on its hello (captured once at DoStart time — see
	// sessionOptions.supportsUserMessages). Mirrors TS `wireTurn`'s
	// `supportsUserMessageResponses() ? experimental_createBridgeUserMessageSubmitter(...) : undefined`.
	// The submitter owns replay after the turn start has been retried, so
	// its requests are not queued while disconnected (TS
	// `queueIfDisconnected: false`).
	if s.opts.supportsUserMessages != nil && s.opts.supportsUserMessages() {
		channel := s.opts.channel
		noQueue := false
		pc.userMessages = bridge.NewExperimentalUserMessageSubmitter(bridge.ExperimentalUserMessageSubmitterOptions{
			Send: func(cmd bridge.UserMessageCommand) error {
				return channel.SendWithOptions(cmd, bridge.SendOptions{QueueIfDisconnected: &noQueue})
			},
			OnResponse: func(fn func(*bridge.UserMessageResponse)) func() {
				return channel.On(bridge.TypeUserMessageResponse, func(ev bridge.Event) {
					if r, ok := ev.Message.(*bridge.UserMessageResponse); ok {
						fn(r)
					}
				})
			},
			OnReconnect: channel.OnReconnect,
		})
	}

	eventTypes := []string{
		harness.PartTypeStreamStart, harness.PartTypeTextStart, harness.PartTypeTextDelta, harness.PartTypeTextEnd,
		harness.PartTypeReasoningStart, harness.PartTypeReasoningDelta, harness.PartTypeReasoningEnd,
		harness.PartTypeToolInputStart, harness.PartTypeToolInputDelta, harness.PartTypeToolInputEnd,
		harness.PartTypeToolCall, harness.PartTypeToolApprovalRequest, harness.PartTypeToolResult,
		harness.PartTypeFinishStep, harness.PartTypeCompaction, harness.PartTypeRaw,
	}
	for _, t := range eventTypes {
		t := t
		pc.subs.Add(s.opts.channel.On(t, func(e bridge.Event) {
			f, ok := e.Message.(bridge.StreamPartFrame)
			if !ok || !belongsToTurn(f) {
				return
			}
			if t == harness.PartTypeFinishStep {
				pc.checkpoint.Record(e)
			}
			if rp, ok := f.Part.(*harness.RawPart); ok {
				// The bridge's reduced `init` raw event carries the session ID
				// of the turn, so a turn that ends before `finish` still
				// records it for a later detach or suspend (TS 31120c50b0).
				if raw, ok := rp.RawValue.(map[string]any); ok {
					if id, ok := raw["sessionId"].(string); ok && id != "" && raw["type"] == "system" && raw["subtype"] == "init" {
						s.mu.Lock()
						s.lastSessionID = id
						s.mu.Unlock()
					}
				}
			}
			forward(f.Part)
		}))
	}
	pc.subs.Add(s.opts.channel.On(harness.PartTypeFinish, func(e bridge.Event) {
		f, ok := e.Message.(bridge.StreamPartFrame)
		if !ok || !belongsToTurn(f) {
			return
		}
		if fp, ok := f.Part.(*harness.FinishPart); ok {
			if cc, ok := fp.HarnessMetadata[HarnessID]; ok {
				if id, ok := cc["sessionId"].(string); ok && id != "" {
					s.mu.Lock()
					s.lastSessionID = id
					s.mu.Unlock()
				}
			}
		}
		forward(f.Part)
		pc.settleSuccess()
	}))
	// A buffered finish or error can settle the turn while its listeners are
	// still being registered (the channel replays it from On): Subscriptions
	// then removes each later listener as soon as it is added.
	pc.subs.Add(s.opts.channel.On(harness.PartTypeError, func(e bridge.Event) {
		f, ok := e.Message.(bridge.StreamPartFrame)
		if !ok || !belongsToTurn(f) {
			return
		}
		forward(f.Part)
		var cause = errors.New("claude-code bridge reported an error")
		if ep, ok := f.Part.(*harness.ErrorPart); ok && ep.Error != nil {
			cause = ep.AsError()
		}
		pc.settleError(cause)
	}))
	// Listeners are registered: release events the channel buffered while an
	// attach/replay was in flight (first turn only).
	s.mu.Lock()
	finish := s.finishAttachment
	s.finishAttachment = nil
	s.mu.Unlock()
	if finish != nil {
		finish()
	}

	pc.subs.Add(s.opts.channel.OnClose(func(_ int, reason string) {
		if reason == bridge.CloseReasonSuspended {
			pc.settleSuccess()
			return
		}
		pc.settleError(errors.New("claude-code bridge closed before the turn finished.")) //nolint:staticcheck // matches TS SDK's exact error text
	}))

	go bridge.WatchAbort(ctx, pc.done, func() {
		// From here on the turn is the caller's cancelled turn: a frame the
		// bridge sends in answer to the abort (its finish or error) must not
		// settle it before the cancel does (TS rejects in the same step as it
		// sends the abort).
		pc.markCancelled()
		pc.gate.Abort(func() { _ = s.opts.channel.Send(bridge.AbortCommand{}) })
		if testHookAbortSent != nil {
			testHookAbortSent()
		}
		pc.settleError(context.Cause(ctx))
	})

	return pc
}

// promptControl implements harness.PromptControl + ToolApprovalSubmitter +
// UserMessageSubmitter (when the bridge advertises support).
type promptControl struct {
	channel      *bridge.Channel
	userMessages *bridge.ExperimentalUserMessageSubmitter
	checkpoint   *bridge.CheckpointRecorder
	d            *bridge.Delivery

	bridgeHello      func() *bridge.Hello
	turnStartTimeout time.Duration

	// subs holds the turn's bridge listener unsubscribes; settle runs them.
	subs harnessutil.Subscriptions

	// gate orders the start before / after the abort (see sendPendingStart).
	gate startgate.Gate

	// mu guards the fields below.
	mu      sync.Mutex
	settled bool
	// cancelled is set when the caller's cancel began: later frames are not
	// the turn's (see markCancelled).
	cancelled bool
	// pendingStart is the start frame until the turn's first event (or its
	// settlement); startCursor is the event cursor when it was first sent.
	// startWritten / startGen record, synchronously in the send
	// path (SendOptions.OnWritten, under the channel's send lock), where the
	// start went last: written to the connection of generation startGen; not written when it was
	// never sent or is queued for the next flush. TS keeps a flag that the
	// send's callback clears; on one thread that cannot interleave with a
	// reconnect, here it can, so the decision rests on the recorded facts.
	pendingStart *StartFrame
	startWritten bool
	startGen     uint64
	// expectedStartID is the start this turn's events must carry (TS
	// `expectedStartId`); "" until the first tagged event when unknown.
	expectedStartID string
	startCursor     float64
	startTimer      *time.Timer

	once sync.Once
	done chan struct{}
	err  error
}

// markCancelled makes the turn ignore every later frame: the caller cancelled
// it and its outcome is the cancel cause.
func (c *promptControl) markCancelled() {
	c.mu.Lock()
	c.cancelled = true
	c.mu.Unlock()
}

func (c *promptControl) settleSuccess() { c.settle(nil) }

func (c *promptControl) settleError(err error) { c.settle(err) }

func (c *promptControl) settle(err error) {
	c.once.Do(func() {
		c.mu.Lock()
		c.settled = true
		c.clearPendingStartLocked()
		c.mu.Unlock()
		c.err = err
		c.subs.UnsubscribeAll()
		if c.userMessages != nil {
			c.userMessages.Close(err)
		}
		c.d.Seal(func(bool, func(harness.EmitFunc, harness.StreamPart)) { close(c.done) }) // no part begins after Done
	})
}

// clearPendingStart forgets the start frame and stops its deadline: the
// bridge emitted a turn event, so the start arrived. Mirrors TS
// `clearPendingStart`.
func (c *promptControl) clearPendingStart() {
	c.mu.Lock()
	c.clearPendingStartLocked()
	c.mu.Unlock()
}

func (c *promptControl) clearPendingStartLocked() {
	c.pendingStart = nil
	if c.startTimer != nil {
		c.startTimer.Stop()
		c.startTimer = nil
	}
}

// sendStart sends the turn's start frame with the turn's StartID (TS
// `startId: expectedStartId`) and arms the first-event deadline. A send error settles the turn and is returned.
// Mirrors TS `sendStart`.
func (c *promptControl) sendStart(frame *StartFrame) error {
	cursor := c.channel.LastSeenEventID()
	if hello := c.hello(); hello != nil && hello.LastSeq != nil && *hello.LastSeq > cursor {
		cursor = *hello.LastSeq
	}
	c.mu.Lock()
	if c.settled {
		c.mu.Unlock()
		return nil
	}
	c.startCursor = cursor
	if c.expectedStartID == "" {
		c.expectedStartID = newStartID()
	}
	frame.StartID = c.expectedStartID
	c.pendingStart = frame
	if timeout := c.turnStartTimeout; timeout != 0 {
		// Node's setTimeout runs a delay below 1 ms (negative included) after
		// 1 ms, so the start is sent before the deadline can fire.
		delay := timeout
		if delay < time.Millisecond {
			delay = time.Millisecond
		}
		// TS `within ${turnStartTimeoutMs}ms`: the configured milliseconds
		// as a JS number.
		ms := providerutils.JSNumberString(float64(timeout) / float64(time.Millisecond))
		c.startTimer = time.AfterFunc(delay, func() {
			c.mu.Lock()
			fire := !c.settled && c.pendingStart != nil
			c.mu.Unlock()
			if fire {
				c.failStart(fmt.Errorf("claude-code bridge did not emit a turn event within %sms.", ms)) //nolint:staticcheck // matches TS SDK's exact error text
			}
		})
	}
	c.mu.Unlock()
	if testHookStartPending != nil {
		testHookStartPending()
	}
	if err := c.sendPendingStart(); err != nil {
		c.settleError(err)
		return err
	}
	return nil
}

// testHookAbortSent is a test seam: called after a caller cancel wrote the
// abort frame and before the turn settles (nil in production).
var testHookAbortSent func()

// testHookStartPending is a test seam: called by sendStart after the start is
// recorded as pending and before it is sent (nil in production).
var testHookStartPending func()

// sendPendingStart (re)sends the pending start frame and records where it went
// (see the fields of promptControl). Mirrors TS `sendPendingStart`.
func (c *promptControl) sendPendingStart() error {
	c.mu.Lock()
	frame := c.pendingStart
	c.mu.Unlock()
	if frame == nil {
		return nil
	}
	if f := chanseam.StartRead.Get(); f != nil {
		f()
	}
	// "Is this turn still wanted?" and "write the start" are one step with respect
	// to the abort (startgate): after the abort ran, no start is written; a start
	// that began first is written before the abort.
	_, err := c.gate.Start(func() error {
		c.mu.Lock()
		wanted := c.pendingStart != nil && !c.settled
		c.mu.Unlock()
		if !wanted {
			return nil
		}
		return chanseam.SendWithWriteInfo(c.channel, frame, c.recordStartWrite)
	})
	return err
}

// recordStartWrite records, under the channel's send lock, where the start went.
func (c *promptControl) recordStartWrite(w chanseam.WriteInfo) {
	if f := chanseam.StartRecord.Get(); f != nil {
		f(w)
	}
	c.mu.Lock()
	// a queued start is flushed by the reconnect: not written yet
	c.startWritten = !w.Queued
	if !w.Queued {
		c.startGen = w.Generation
	}
	c.mu.Unlock()
}

// retryStartAfterReconnect resends a start the bridge may never have received:
// only a start that is still pending, not settled, and was last written to a
// connection older than the current one (a start that is queued is flushed by
// the reconnect, one never sent is sent by its sender, one written to the
// current connection already arrived there). An idempotent bridge drops a
// repeated startId; one without that capability goes through the waiting /
// cursor check and then fails the turn instead. Mirrors the TS
// `channel.onReconnect` handler in `wireTurn`.
func (c *promptControl) retryStartAfterReconnect() {
	var outcome string
	decided := func(reason string) { // test seam: how the handler decided, before it acts
		outcome = reason
		if f := chanseam.RetryExit.Get(); f != nil {
			f(reason)
		}
	}
	defer func() { // test seam: the handler has acted and returns
		if f := chanseam.RetryDone.Get(); f != nil {
			f(outcome)
		}
	}()
	gen := chanseam.ConnectionGeneration(c.channel)
	c.mu.Lock()
	if c.pendingStart == nil || c.settled || !c.startWritten || c.startGen >= gen {
		if chanseam.RetryExit.Get() != nil {
			decided(fmt.Sprintf("early: pending=%v settled=%v written=%v startGen=%d gen=%d", c.pendingStart != nil, c.settled, c.startWritten, c.startGen, gen))
		}
		c.mu.Unlock()
		return
	}
	cursor := c.startCursor
	c.mu.Unlock()
	hello := c.hello()
	if hello != nil && hello.SupportsIdempotentStart() {
		decided("resent")
		if f := chanseam.RetryBeforeSend.Get(); f != nil {
			f()
		}
		_ = c.sendPendingStart()
		return
	}
	if hello == nil || hello.State != "waiting" || hello.LastSeq == nil || *hello.LastSeq > cursor {
		decided("no-resend (not idempotent, not waiting)")
		return
	}
	decided("failStart")
	c.failStart(errors.New("claude-code bridge is waiting for a start after reconnect and does not support safe start retries.")) //nolint:staticcheck // matches TS SDK's exact error text
}

// failStart fails the turn and tears the bridge connection down. Mirrors TS
// `failStart`.
func (c *promptControl) failStart(err error) {
	c.settleError(err)
	c.channel.BeginClose()
	c.gate.Abort(func() { _ = c.channel.Send(bridge.AbortCommand{}) })
	c.channel.Close()
}

func (c *promptControl) hello() *bridge.Hello {
	if c.bridgeHello == nil {
		return nil
	}
	return c.bridgeHello()
}

// newStartID returns a random turn start identifier (TS `generateId()`).
func newStartID() string {
	var b [8]byte
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

func (c *promptControl) SubmitToolResult(ctx context.Context, result harness.ToolResultSubmission) error {
	return c.channel.Send(bridge.ToolResultCommand{
		ToolCallID: result.ToolCallID, Output: result.Output, IsError: result.IsError, ToolResult: result.ToolResult,
	})
}

func (c *promptControl) SubmitToolApproval(ctx context.Context, approval harness.ToolApprovalSubmission) error {
	return c.channel.Send(bridge.ToolApprovalResponseCommand{
		ApprovalID: approval.ApprovalID, Approved: approval.Approved, Reason: approval.Reason, ReasonSet: approval.ReasonSet,
	})
}

func (c *promptControl) Done() <-chan struct{} { return c.done }
func (c *promptControl) Err() error            { return c.err }

// PinCheckpoint implements harness.CheckpointPinner by pinning the bridge
// channel's replay checkpoint to the finish-step event's own seq, recorded
// synchronously in wireTurn's listener (WG13: run_prompt.go's StopWhen
// early-stop path pins this while deciding whether to suspend, but only
// after that finish-step's StreamPart has already crossed run_prompt.go's
// buffered parts channel — the live cursor may have moved on by then, so
// this must not pin "now").
func (c *promptControl) PinCheckpoint() (release func()) { return c.checkpoint.Pin() }

// SubmitUserMessage steers the in-flight turn with an acknowledged mid-turn
// user message. It is only reachable when the bridge advertised
// experimental_userMessageResponses on hello (see wireTurn); c.userMessages
// is nil otherwise, and this type does not satisfy
// harness.UserMessageSubmitter for that turn (the interface is checked with
// a type assertion by callers, mirroring TS's `submitUserMessage` being
// absent from the returned object rather than throwing).
func (c *promptControl) SubmitUserMessage(ctx context.Context, text string) error {
	if c.userMessages == nil {
		return errors.New("claude-code: the connected bridge does not support mid-turn user messages.") //nolint:staticcheck // matches TS SDK's exact error text
	}
	return c.userMessages.Submit(ctx, text)
}
