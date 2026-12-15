package deepagents

import (
	"context"
	"errors"
	"fmt"
	"github.com/digitallysavvy/go-ai/pkg/harness/internal/chanseam"
	"github.com/digitallysavvy/go-ai/pkg/harness/internal/startgate"
	"regexp"
	"sync"
	"sync/atomic"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/harness"
	"github.com/digitallysavvy/go-ai/pkg/harness/bridge"
	"github.com/digitallysavvy/go-ai/pkg/harness/harnessutil"
	"github.com/digitallysavvy/go-ai/pkg/internal/guard"
	"github.com/digitallysavvy/go-ai/pkg/providerutils"
)

// sessionParams collects every value createSession/attach need. Mirrors the
// parameter object of TS `createSession`.
type sessionParams struct {
	sessionID                    string
	channel                      *bridge.Channel
	proc                         providerutils.SandboxProcess // nil on attach
	thinking                     *ThinkingConfig
	effort                       string
	bridgePort                   int
	bridgePrivateKey             string
	sandboxID                    string
	sandboxCredentialEnvironment map[string]string
	isResume                     bool
	sandbox                      providerutils.SandboxSession
	homeDir                      string
	skillsPaths                  []string
	permissionMode               harness.PermissionMode
	builtinToolFiltering         *harness.BuiltinToolFiltering
	recursionLimit               *int
	mcpServers                   map[string]any
	headers                      map[string]string
	reconnect                    bridge.ReconnectOptions
}

// abortedTurnGrace bounds how long a prompt waits for the bridge to finish a
// turn the caller cancelled. A variable so tests can shorten it.
var abortedTurnGrace = bridge.DefaultTurnDrainGrace

type session struct {
	p sessionParams

	mu      sync.Mutex
	stopped bool
}

func newSession(p sessionParams) *session { return &session{p: p} }

func (s *session) SessionID() string { return s.p.sessionID }
func (s *session) IsResume() bool    { return s.p.isResume }

// eventTypes are the harness stream-part types the deepagents bridge emits.
// Mirrors TS `wireTurn`'s `eventTypes` array.
var eventTypes = []string{
	harness.PartTypeStreamStart,
	harness.PartTypeTextStart, harness.PartTypeTextDelta, harness.PartTypeTextEnd,
	harness.PartTypeReasoningStart, harness.PartTypeReasoningDelta, harness.PartTypeReasoningEnd,
	harness.PartTypeToolCall, harness.PartTypeToolApprovalRequest, harness.PartTypeToolResult,
	harness.PartTypeFileChange, harness.PartTypeFinishStep, harness.PartTypeRaw,
}

// promptControl implements harness.PromptControl and harness.ToolApprovalSubmitter,
// wired to one live bridge channel/turn. Mirrors TS `wireTurn`'s returned
// HarnessV1PromptControl.
type promptControl struct {
	// gate orders the start before / after the abort (startgate).
	gate       startgate.Gate
	channel    *bridge.Channel
	checkpoint *bridge.CheckpointRecorder
	d          *bridge.Delivery

	// bridgeTurn is set once the bridge may be running this turn (its start was
	// written, or it attached to a running one): a cancel then owes a terminal.
	bridgeTurn atomic.Bool

	mu      sync.Mutex
	settled bool
	err     error
	done    chan struct{}
	subs    harnessutil.Subscriptions
	// owedTerminal pays the terminal debt this turn's abort recorded (nil: none).
	owedTerminal func()
}

// payOwedTerminal settles the terminal debt this turn's abort recorded, if any.
func (c *promptControl) payOwedTerminal() {
	c.mu.Lock()
	pay := c.owedTerminal
	c.mu.Unlock()
	if pay != nil {
		pay()
	}
}

// settleSuccess settles the turn and reports whether this call did (false: the
// turn had already settled).
func (c *promptControl) settleSuccess() bool {
	c.mu.Lock()
	if c.settled {
		c.mu.Unlock()
		return false
	}
	c.settled = true
	c.mu.Unlock()
	c.subs.UnsubscribeAll()
	c.d.Seal(func(bool, func(harness.EmitFunc, harness.StreamPart)) { close(c.done) }) // no part begins after Done
	return true
}

// settleError settles the turn with err and reports whether this call did (false:
// the turn had already settled).
func (c *promptControl) settleError(err error) bool {
	c.mu.Lock()
	if c.settled {
		c.mu.Unlock()
		return false
	}
	c.settled = true
	c.err = err
	c.mu.Unlock()
	c.subs.UnsubscribeAll()
	c.d.Seal(func(bool, func(harness.EmitFunc, harness.StreamPart)) { close(c.done) }) // no part begins after Done
	return true
}

func (c *promptControl) SubmitToolResult(_ context.Context, r harness.ToolResultSubmission) error {
	return c.channel.Send(bridge.ToolResultCommand{ToolCallID: r.ToolCallID, Output: r.Output, IsError: r.IsError, ToolResult: r.ToolResult})
}

func (c *promptControl) SubmitToolApproval(_ context.Context, a harness.ToolApprovalSubmission) error {
	return c.channel.Send(bridge.ToolApprovalResponseCommand{ApprovalID: a.ApprovalID, Approved: a.Approved, Reason: a.Reason, ReasonSet: a.ReasonSet})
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

// wireTurn subscribes to one live turn's events, forwarding every
// harness.StreamPart to emit until `finish`/`error` settle the turn or the
// channel closes. Mirrors TS `wireTurn`.
func wireTurn(ctx context.Context, channel *bridge.Channel, emit harness.EmitFunc) *promptControl {
	return wireTurnAfter(ctx, channel, emit, 0)
}

// wireTurnAfter is wireTurn for a turn that began after the channel had read
// event skipThrough: events up to it belong to an earlier turn.
func wireTurnAfter(ctx context.Context, channel *bridge.Channel, emit harness.EmitFunc, skipThrough float64) *promptControl {
	c := &promptControl{channel: channel, d: bridge.NewDelivery(channel), done: make(chan struct{})}
	c.checkpoint = bridge.NewCheckpointRecorder(channel)
	// An event the channel read before this turn began belongs to an earlier
	// turn (a late finish of an aborted one is replayed to new listeners).
	on := func(t string, fn func(bridge.Event)) func() {
		return channel.On(t, func(e bridge.Event) {
			if skipThrough > 0 && e.HasSeq && e.Seq <= skipThrough {
				channel.NoteStaleFrame()
				return
			}
			fn(e)
		})
	}

	forward := func(part harness.StreamPart) {
		c.d.Part(emit, part) // dropped once Done closed
	}

	for _, t := range eventTypes {
		t := t
		unsub := on(t, func(e bridge.Event) {
			if t == harness.PartTypeFinishStep {
				c.checkpoint.Record(e)
			}
			if f, ok := e.Message.(bridge.StreamPartFrame); ok {
				forward(f.Part)
			}
		})
		c.subs.Add(unsub)
	}
	c.subs.Add(on(harness.PartTypeFinish, func(e bridge.Event) {
		if f, ok := e.Message.(bridge.StreamPartFrame); ok {
			forward(f.Part)
		}
		if !c.settleSuccess() {
			c.payOwedTerminal() // the cancelled turn's own terminal, read before the abort
		}
	}))
	c.subs.Add(on(harness.PartTypeError, func(e bridge.Event) {
		f, ok := e.Message.(bridge.StreamPartFrame)
		if !ok {
			if !c.settleError(errors.New("deepagents: malformed error frame")) {
				c.payOwedTerminal()
			}
			return
		}
		forward(f.Part)
		errPart, _ := f.Part.(*harness.ErrorPart)
		var err error
		if errPart != nil {
			err = errPart.AsError()
		} else {
			err = errors.New("deepagents: bridge reported an error")
		}
		if !c.settleError(err) {
			c.payOwedTerminal() // the cancelled turn's own terminal, read before the abort
		}
	}))

	// A "suspended" close is a graceful slice-boundary freeze (suspend/detach
	// keep the bridge alive for continuation); end the turn cleanly. Any
	// other close is an unexpected bridge failure.
	c.subs.Add(channel.OnClose(func(_ int, reason string) {
		if reason == bridge.CloseReasonSuspended {
			c.settleSuccess()
			return
		}
		c.settleError(errors.New("deepagents bridge closed before the turn finished.")) //nolint:staticcheck // matches TS SDK's exact error text
	}))

	go bridge.WatchAbort(ctx, c.done, func() {
		c.gate.Abort(func() { _ = channel.Send(bridge.AbortCommand{}) })
		// The caller is released at once, but a turn the bridge was running
		// still owes its terminal frame: the next prompt waits for it.
		// The debt is recorded before the turn settles: a terminal the channel
		// read while the turn was live still reaches the turn's own listeners
		// (listeners are pinned per frame), which then pay it.
		if c.bridgeTurn.Load() {
			if pay, owed := channel.TurnDrain().OweTurn(channel); owed {
				c.mu.Lock()
				c.owedTerminal = pay
				c.mu.Unlock()
			}
		}
		if !c.settleError(context.Cause(ctx)) {
			c.payOwedTerminal() // the turn ended by its own terminal frame first
		}
	})

	return c
}

func (s *session) DoPromptTurn(ctx context.Context, opts harness.PromptTurnOptions) (harness.PromptControl, error) {
	if opts.ResponseFormat != nil && opts.ResponseFormat.Type == harness.ResponseFormatJSON && opts.ResponseFormat.Schema == nil {
		return nil, harness.NewCapabilityUnsupportedError(
			"Harness 'deepagents' requires a JSON schema for structured output.", HarnessID, nil)
	}
	skillResult, err := harnessutil.WriteSkills(ctx, harnessutil.WriteSkillsOptions{
		Sandbox: s.p.sandbox, HomePath: s.p.homeDir, SkillsDir: ".agents/skills", Skills: opts.Skills,
		SkillNamePattern:            skillNamePattern,
		InvalidSkillNameMessage:     invalidSkillNameMessage,
		FilePathMode:                harnessutil.SkillFilePathStripLeadingSlashes,
		InvalidSkillFilePathMessage: invalidSkillFilePathMessage,
	})
	if err != nil {
		return nil, err
	}
	// After the skill write, like TS (whose start message is built after it):
	// a prompt that fails extraction still writes skills, and a skill error
	// wins over a prompt error. Before wireTurn, so no listener is left behind.
	content, err := harnessutil.ExtractPromptContent(opts.Prompt)
	if err != nil {
		return nil, err
	}

	// A cancelled turn's terminal frame may still be on its way: the wire has no
	// turn id, so it is awaited (bounded) before this turn starts.
	if err := s.p.channel.TurnDrain().Wait(ctx, s.p.channel, abortedTurnGrace); err != nil {
		return nil, err
	}
	control := wireTurnAfter(ctx, s.p.channel, opts.Emit, s.p.channel.LastSeenEventID())

	msg := StartMessage{
		StartBase: bridge.StartBase{
			Prompt: content.Text, Tools: opts.Tools, Model: opts.Model,
			ResponseFormat: opts.ResponseFormat, PermissionMode: s.p.permissionMode,
			BuiltinToolFiltering: s.p.builtinToolFiltering,
		},
		Instructions: opts.Instructions, Thinking: s.p.thinking, Effort: s.p.effort,
		SkillsPaths: s.p.skillsPaths, SkillsChanged: skillResult.Changed,
		RecursionLimit: s.p.recursionLimit, MCPServers: s.p.mcpServers, Headers: s.p.headers,
	}
	// TS builds each root without path cleaning.
	for _, skill := range opts.Skills {
		msg.ReadableSkillRoots = append(msg.ReadableSkillRoots, s.p.homeDir+"/.agents/skills/"+skill.Name)
	}
	if !content.IsText() {
		msg.PromptContent = &content
	}
	// An already-cancelled turn settled in wireTurn: its start is never sent
	// (otherwise it races the abort and the bridge may run a turn nobody
	// wants, which then owes a terminal frame to the next prompt).
	if ctx.Err() != nil {
		return control, nil
	}
	// the write is one step with respect to the abort (startgate): a cancel that
	// ran first leaves no orphan start behind
	if f := chanseam.StartPending.Get(); f != nil {
		f()
	}
	if _, err := control.gate.Start(func() error {
		if ctx.Err() != nil {
			return nil
		}
		if f := chanseam.BeforeStartWrite.Get(); f != nil {
			f()
		}
		if err := s.p.channel.Send(msg); err != nil {
			return err
		}
		control.bridgeTurn.Store(true)
		return nil
	}); err != nil {
		control.settleError(err)
		return nil, err
	}
	return control, nil
}

func (s *session) DoContinueTurn(ctx context.Context, opts harness.ContinueTurnOptions) (harness.PromptControl, error) {
	if opts.ResponseFormat != nil && opts.ResponseFormat.Type == harness.ResponseFormatJSON && opts.ResponseFormat.Schema == nil {
		return nil, harness.NewCapabilityUnsupportedError(
			"Harness 'deepagents' requires a JSON schema for structured output.", HarnessID, nil)
	}
	// Attach/replay: DoStart opened with resume=true so the bridge replays
	// past the cursor; no `start` is sent (that would clear the replay log).
	control := wireTurn(ctx, s.p.channel, opts.Emit)
	control.bridgeTurn.Store(true) // attached to the bridge's turn
	return control, nil
}

func (s *session) DoCompact(context.Context, string) error { return unsupported("manual compaction") }

func (s *session) DoSuspendTurn(ctx context.Context) (*harness.ContinueTurnState, error) {
	s.mu.Lock()
	if s.stopped {
		s.mu.Unlock()
		return nil, fmt.Errorf("deepagents session %s is stopped; cannot suspend.", s.p.sessionID) //nolint:staticcheck // matches TS SDK's exact error text
	}
	s.stopped = true
	s.mu.Unlock()

	lastSeenEventID := <-s.p.channel.Suspend()
	data := resumeStateData{
		SandboxCredentialEnvironment: s.p.sandboxCredentialEnvironment,
		Bridge: &bridgeCoords{
			Port: s.p.bridgePort, PrivateKey: s.p.bridgePrivateKey, LastSeenEventID: lastSeenEventID, SandboxID: s.p.sandboxID,
		},
	}
	return harness.NewContinueTurnState(HarnessID, data)
}

func (s *session) DoDetach(ctx context.Context) (*harness.ResumeSessionState, error) {
	s.mu.Lock()
	if s.stopped {
		s.mu.Unlock()
		return nil, fmt.Errorf("deepagents session %s is already stopped; cannot detach.", s.p.sessionID) //nolint:staticcheck // matches TS SDK's exact error text
	}
	s.stopped = true
	s.mu.Unlock()

	lastSeenEventID := <-s.p.channel.Suspend()
	data := resumeStateData{
		SandboxCredentialEnvironment: s.p.sandboxCredentialEnvironment,
		Bridge: &bridgeCoords{
			Port: s.p.bridgePort, PrivateKey: s.p.bridgePrivateKey, LastSeenEventID: lastSeenEventID, SandboxID: s.p.sandboxID,
		},
	}
	return harness.NewResumeSessionState(HarnessID, data)
}

func (s *session) DoStop(ctx context.Context) (*harness.ResumeSessionState, error) {
	s.mu.Lock()
	if s.stopped {
		s.mu.Unlock()
		return nil, fmt.Errorf("deepagents session %s is already stopped; cannot stop.", s.p.sessionID) //nolint:staticcheck // matches TS SDK's exact error text
	}
	s.stopped = true
	s.mu.Unlock()

	teardown(s.p.channel, s.p.proc, bridge.TypeStopCommand)
	data := resumeStateData{SandboxCredentialEnvironment: s.p.sandboxCredentialEnvironment}
	return harness.NewResumeSessionState(HarnessID, data)
}

func (s *session) DoDestroy(ctx context.Context) error {
	s.mu.Lock()
	if s.stopped {
		s.mu.Unlock()
		return nil
	}
	s.stopped = true
	s.mu.Unlock()
	teardown(s.p.channel, s.p.proc, bridge.TypeDestroyCommand)
	return nil
}

// teardown mirrors TS `teardown`: begin-close, ask the bridge to stop/destroy,
// wait briefly for the process to exit, then kill it and close the channel.
func teardown(channel *bridge.Channel, proc providerutils.SandboxProcess, operation string) {
	channel.BeginClose()
	if !channel.IsClosed() {
		if operation == bridge.TypeStopCommand {
			_ = channel.Send(bridge.StopCommand{})
		} else {
			_ = channel.Send(bridge.DestroyCommand{})
		}
	}
	if proc != nil {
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
	channel.Close()
}

// attachToRunningBridge mirrors TS's `if (coords) { try { ... } catch {} }`
// block: it attaches to a still-running bridge at coords and, on success,
// returns the resulting session. On any failure it returns ok=false so the
// caller falls through to a fresh spawn.
func attachToRunningBridge(ctx context.Context, sandboxSession providerutils.SandboxSession, settings Settings, coords *bridgeCoords, isContinue bool, onBridgeErr func(*harness.ErrorPart), onDiagnostic func(bridge.OutboundMessage), p sessionParams) (*session, bool) {
	if coords.PrivateKey == "" {
		// Legacy token coordinates (rejected by ValidateLifecycleStateData):
		// a current bridge cannot be authenticated without the key.
		return nil, false
	}
	endpoint, err := bridge.ResolveBridgeEndpointOrUnsupported(ctx, sandboxSession, settings.PortEndpoint, coords.Port, HarnessID)
	if err != nil {
		return nil, false
	}
	channel := bridge.NewChannel(bridge.ChannelOptions{
		Connect:                bridge.NewBridgeConnectFunc(endpoint, bridge.BridgeConnectOptions{Name: "deepagents bridge", AuthPrivateKey: coords.PrivateKey}),
		InitialLastSeenEventID: coords.LastSeenEventID,
		OnBridgeError:          onBridgeErr,
		OnDiagnostic:           onDiagnostic,
		Reconnect:              settings.Reconnect,
		KeepAlive:              settings.KeepAlive,
	})
	if err := channel.Open(ctx, isContinue); err != nil {
		return nil, false
	}
	p.channel = channel
	p.proc = nil
	p.bridgePort = coords.Port
	p.bridgePrivateKey = coords.PrivateKey
	p.isResume = true
	return newSession(p), true
}

var skillNamePattern = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,62}[a-z0-9])?$`)

func invalidSkillNameMessage(name string) string {
	return fmt.Sprintf("Invalid deepagents skill name '%s': must be lowercase alphanumeric with hyphens, 1-64 chars.", name)
}

func invalidSkillFilePathMessage(skillName, filePath string) string {
	return fmt.Sprintf("Invalid skill file path for '%s': %s", skillName, filePath)
}
