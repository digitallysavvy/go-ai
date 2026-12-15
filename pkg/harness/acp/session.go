package acp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/harness"
	"github.com/digitallysavvy/go-ai/pkg/harness/bridge"
	"github.com/digitallysavvy/go-ai/pkg/harness/harnessutil"
	"github.com/digitallysavvy/go-ai/pkg/internal/guard"
	"github.com/digitallysavvy/go-ai/pkg/internal/jsonexact"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/providerutils"
)

type sessionParams struct {
	sessionID                    string
	harnessID                    string
	channel                      *bridge.Channel
	proc                         providerutils.SandboxProcess // nil on attach
	modelMapping                 ModelMapping
	streamStartFallbackModelID   string
	sessionMeta                  map[string]any
	instructionMapping           *InstructionMapping
	outputSchemaMapping          *OutputSchemaMapping
	askUserQuestions             *AskUserQuestionsSettings
	agentIdentity                string
	authenticationProfile        authenticationProfileIdentity
	builtinTools                 []BuiltinToolMapping
	permissionMode               harness.PermissionMode
	permissionModeMapping        *PermissionModeMapping
	mcpServers                   map[string]any
	isMcpToolCall                func(ToolCall) bool
	resolveHostToolCall          ResolveHostToolCallFunc
	sandbox                      providerutils.SandboxSession
	homePath                     string
	skillsDir                    string
	skillsDirectory              string
	sandboxID                    string
	sandboxCredentialEnvironment map[string]string
	reconnect                    bridge.ReconnectOptions
	bridgeStateDir               string
	debug                        *harness.DebugConfig
	// initialGuidanceApplied / instructionsFingerprint seed the prompt
	// guidance bookkeeping from the lifecycle state. Mirrors TS
	// `resolveACPInitialGuidanceApplied` + `instructionsFingerprint`.
	initialGuidanceApplied  bool
	instructionsFingerprint string

	bridgePort       int
	bridgePrivateKey string
	isResume         bool
	turnInFlight     bool
	acpSessionID     string           // lifecycleData.acpSessionId at start, regardless of tier
	turnStartConfig  *TurnStartConfig // persisted config to resume from, for lossy-rerun/cold-restore
	recoveryStatus   *recoveryInfo
	restoration      *restorationInfo
	replayOnly       bool
	lossyRerun       bool
}

type bufferedQuestionResult struct {
	Output     any
	IsError    *bool
	ToolResult *types.ToolResultContent
}

type session struct {
	p sessionParams

	mu           sync.Mutex
	stopped      bool
	turnInFlight bool
	// abandonDrain exists while a cancelled turn has released its caller but
	// the bridge's finish (or exit) is still owed (the owed terminal itself is
	// the channel's bridge.TurnDrain, cancelled when the in-flight flag
	// clears): it removes the old turn's listeners when a later prompt stops
	// waiting.
	abandonDrain            func()
	latestACPSessionID      string
	bufferedQuestions       map[string]bufferedQuestionResult
	instructionsFingerprint string
	initialGuidanceApplied  bool
	turnStartConfig         *TurnStartConfig // latest config a "start" frame was actually sent with
	recoveryStatus          *recoveryInfo
	restoration             *restorationInfo
	replayOnly              bool
	lossyRerun              bool
}

// clearInFlight clears the in-flight flag and cancels the owed terminal of a
// cancelled turn (the flag clearing is the terminal), which wakes a prompt
// waiting for it. s.mu must not be held: the channel's drain is touched
// outside it.
func (s *session) clearInFlight() {
	s.mu.Lock()
	s.turnInFlight = false
	s.abandonDrain = nil
	s.mu.Unlock()
	s.p.channel.TurnDrain().Cancel()
}

// abortedTurnGrace bounds how long a prompt waits for the bridge to finish a
// turn that was cancelled (TS waits without a bound: a bridge that is alive
// but never answers the abort would wedge the session). A variable so tests
// can shorten it.
var abortedTurnGrace = bridge.DefaultTurnDrainGrace

// waitForAbortedTurn holds a new prompt back while a cancelled turn's finish
// is owed, so that finish cannot end the new turn. It returns when the finish
// or the bridge's exit cleared the flag, after abortedTurnGrace (the old
// turn's listeners are then removed and its late events are no longer
// awaited), or with the context's error.
func (s *session) waitForAbortedTurn(ctx context.Context) error {
	outcome, err := s.p.channel.TurnDrain().WaitFor(ctx, s.p.channel, abortedTurnGrace)
	if err != nil || outcome != bridge.DrainGraceExpired {
		return err
	}
	// The grace ran out: the old turn's late events are no longer awaited.
	s.mu.Lock()
	abandon := s.abandonDrain
	s.mu.Unlock()
	s.clearInFlight()
	if abandon != nil {
		abandon()
	}
	return nil
}

func newSession(p sessionParams) *session {
	s := &session{
		p: p, turnInFlight: p.turnInFlight, bufferedQuestions: map[string]bufferedQuestionResult{},
		latestACPSessionID: p.acpSessionID, turnStartConfig: p.turnStartConfig,
		recoveryStatus: p.recoveryStatus, restoration: p.restoration,
		replayOnly: p.replayOnly, lossyRerun: p.lossyRerun,
		initialGuidanceApplied: p.initialGuidanceApplied, instructionsFingerprint: p.instructionsFingerprint,
	}
	s.p.channel.On("bridge-thread", func(e bridge.Event) {
		if t, ok := e.Message.(*bridge.Thread); ok {
			s.mu.Lock()
			s.latestACPSessionID = t.ThreadID
			s.mu.Unlock()
		}
	})
	// Mirrors TS `markTurnFinished`: outside a resumed in-flight continuation
	// (whose replayed events are consumed by wireTurn), a terminal event
	// clears the in-flight flag even when no wireTurn is subscribed any more,
	// e.g. a turn that settled early on a callback error and then finished on
	// the bridge after its abort.
	if !p.turnInFlight {
		markTurnFinished := func() {
			s.clearInFlight()
		}
		s.p.channel.On(harness.PartTypeFinish, func(bridge.Event) { markTurnFinished() })
		s.p.channel.On(harness.PartTypeError, func(bridge.Event) { markTurnFinished() })
		s.p.channel.OnClose(func(int, string) { markTurnFinished() })
	}
	return s
}

// recoveryInfo mirrors TS `ACPLifecycleData['recovery']`.
type recoveryInfo struct {
	Mode   string `json:"mode"` // "disk-replay" | "lossy-rerun"
	Reason string `json:"reason"`
}

// restorationInfo mirrors TS `ACPLifecycleData['restoration']`.
type restorationInfo struct {
	Method string `json:"method"` // "resume" | "load"
}

func (s *session) SessionID() string { return s.p.sessionID }
func (s *session) IsResume() bool    { return s.p.isResume }

var acpEventTypes = []string{
	harness.PartTypeStreamStart,
	harness.PartTypeTextStart, harness.PartTypeTextDelta, harness.PartTypeTextEnd,
	harness.PartTypeReasoningStart, harness.PartTypeReasoningDelta, harness.PartTypeReasoningEnd,
	harness.PartTypeToolApprovalRequest, harness.PartTypeFileChange, harness.PartTypeFinishStep, harness.PartTypeRaw,
}

type promptControl struct {
	s          *session
	channel    *bridge.Channel
	checkpoint *bridge.CheckpointRecorder
	d          *bridge.Delivery // nil: Done closes at once

	mu      sync.Mutex
	settled bool
	err     error
	done    chan struct{}

	dynamicToolCalls          map[string]bool
	toolCallClassificationErr map[string]error
	activeQuestions           map[string]activeQuestion
	questionToolCallByRequest map[string]string
}

type activeQuestion struct {
	RequestID     string
	NativeRequest json.RawMessage
}

func (c *promptControl) settle(err error) {
	if c.d != nil { // Done closes after every part queued before it reached Emit
		c.d.Seal(func(bool, func(harness.EmitFunc, harness.StreamPart)) { c.settleNow(err) }) // nothing begins after Done
		return
	}
	c.settleNow(err)
}

func (c *promptControl) settleNow(err error) {
	c.mu.Lock()
	if c.settled {
		c.mu.Unlock()
		return
	}
	c.settled = true
	c.err = err
	c.mu.Unlock()
	close(c.done)
}

func (c *promptControl) SubmitToolApproval(_ context.Context, a harness.ToolApprovalSubmission) error {
	return c.channel.Send(bridge.ToolApprovalResponseCommand{ApprovalID: a.ApprovalID, Approved: a.Approved, Reason: a.Reason, ReasonSet: a.ReasonSet})
}

func (c *promptControl) SubmitToolResult(_ context.Context, r harness.ToolResultSubmission) error {
	toolResult, _ := r.ToolResult.(*types.ToolResultContent)
	if c.s.p.askUserQuestions != nil && toolResult != nil && toolResult.ToolName == string(harness.BuiltinToolAskUserQuestions) {
		c.mu.Lock()
		active, ok := c.activeQuestions[r.ToolCallID]
		c.mu.Unlock()
		if !ok {
			previousNativeRequest, hasPrevious := nativeRequestOption(toolResult, c.s.p.harnessID)
			// A lossy rerun's fresh process has no memory of the old native
			// request object, so its answer must be buffered instead of
			// sent immediately: the rerun will issue a new question-request
			// for the same question, at which point the buffered answer is
			// picked up like any other not-yet-active one. Mirrors TS's
			// `!lossyRerun && previousNativeRequest !== undefined` guard.
			c.s.mu.Lock()
			lossyRerun := c.s.lossyRerun
			c.s.mu.Unlock()
			if !lossyRerun && hasPrevious {
				output, err := c.toNativeResponse(previousNativeRequest, *toolResult)
				if err != nil {
					return err
				}
				return c.channel.Send(bridge.ToolResultCommand{ToolCallID: r.ToolCallID, Output: output, IsError: r.IsError, ToolResult: toolResult})
			}
			c.s.mu.Lock()
			var isErr *bool
			if r.IsError {
				v := true
				isErr = &v
			}
			c.s.bufferedQuestions[r.ToolCallID] = bufferedQuestionResult{Output: r.Output, IsError: isErr, ToolResult: toolResult}
			c.s.mu.Unlock()
			return nil
		}
		output, err := c.toNativeResponse(rawJSONToAny(active.NativeRequest), *toolResult)
		if err != nil {
			return err
		}
		return c.channel.Send(bridge.ToolResultCommand{ToolCallID: r.ToolCallID, Output: output, IsError: r.IsError, ToolResult: toolResult})
	}
	return c.channel.Send(bridge.ToolResultCommand{ToolCallID: r.ToolCallID, Output: r.Output, IsError: r.IsError, ToolResult: r.ToolResult})
}

// toNativeResponse runs the adapter's ToNativeResponse, which signals a
// malformed result by panicking (TS throws). From SubmitToolResult that TS
// throw is a rejected promise the host observes, so it is returned as an
// error instead of unwinding the host's goroutine.
func (c *promptControl) toNativeResponse(nativeRequest any, toolResult types.ToolResultContent) (output any, err error) {
	if f := guard.CallIsolated(context.Background(), "ACP askUserQuestions.ToNativeResponse", func() {
		output = c.s.p.askUserQuestions.ToNativeResponse(nativeRequest, toolResult)
	}, nil); f != nil {
		return nil, faultError(f)
	}
	return output, nil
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

// nativeRequestOption reads the native ask-user-questions request a buffered
// tool result was submitted against, from the provider metadata this
// session's askUserQuestions handler stamped onto the forwarded tool-call
// part. Mirrors TS's `toolResult.providerOptions?.[harnessId]?.nativeRequest`.
func nativeRequestOption(toolResult *types.ToolResultContent, harnessID string) (any, bool) {
	if toolResult == nil || toolResult.ProviderOptions == nil {
		return nil, false
	}
	m, ok := toolResult.ProviderOptions[harnessID].(map[string]any)
	if !ok {
		return nil, false
	}
	v, ok := m["nativeRequest"]
	return v, ok
}

// takeBufferedQuestionResult mirrors TS `takeBufferedQuestionResult`: an
// exact tool-call-id match wins; otherwise, when the adapter configured
// MatchesNativeRequest, it falls back to a fuzzy scan for a buffered result
// whose own native request the callback considers equivalent to this one
// (a client tool result submitted before the native question-request
// arrived, correlated some other way than by id). Go map iteration order is
// unspecified, unlike TS's insertion-ordered Map; this only matters if more
// than one buffered result matches, which callers are expected to avoid.
func (s *session) takeBufferedQuestionResult(toolCallID string, nativeRequest any) (bufferedQuestionResult, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if exact, ok := s.bufferedQuestions[toolCallID]; ok {
		delete(s.bufferedQuestions, toolCallID)
		return exact, true
	}
	if s.p.askUserQuestions == nil || s.p.askUserQuestions.MatchesNativeRequest == nil {
		return bufferedQuestionResult{}, false
	}
	matches := s.p.askUserQuestions.MatchesNativeRequest
	for id, buffered := range s.bufferedQuestions {
		previous, ok := nativeRequestOption(buffered.ToolResult, s.p.harnessID)
		if !ok {
			continue
		}
		if matches(previous, nativeRequest) {
			delete(s.bufferedQuestions, id)
			return buffered, true
		}
	}
	return bufferedQuestionResult{}, false
}

// classifyToolCallCandidate mirrors TS's `acp-tool-call-candidate` handler:
// it evaluates the two independent, caller-supplied classifiers and recovers
// a panic from either the way TS's try/catch recovers a thrown error,
// reporting it as a tool-call classification error (delivered to the
// consumer when the tool call itself is forwarded).
func classifyToolCallCandidate(askUserQuestions *AskUserQuestionsSettings, isMcpToolCall func(ToolCall) bool, toolCall ToolCall) (suppress, dynamic bool, err error) {
	if f := guard.CallIsolated(context.Background(), "ACP tool call classifier", func() {
		if askUserQuestions != nil && askUserQuestions.IsNativeToolCall != nil {
			suppress = askUserQuestions.IsNativeToolCall(toolCall)
		}
		if isMcpToolCall != nil {
			dynamic = isMcpToolCall(toolCall)
		}
	}, nil); f != nil {
		return suppress, dynamic, faultError(f)
	}
	return suppress, dynamic, nil
}

func rawJSONToAny(raw json.RawMessage) any {
	var v any
	_ = jsonexact.Unmarshal(raw, &v)
	return v
}

// wireTurn mirrors TS `wireTurn`: subscribes to one live turn, translating
// the ACP-specific tool-call-candidate / question-request / question-resolved
// negotiation frames into channel.Send(tool-result) replies, tagging
// MCP-routed tool calls as dynamic, and forwarding everything else.
func (s *session) wireTurn(ctx context.Context, emit harness.EmitFunc, start func() error) (harness.PromptControl, error) {
	c := &promptControl{
		s: s, channel: s.p.channel, done: make(chan struct{}),
		dynamicToolCalls: map[string]bool{}, toolCallClassificationErr: map[string]error{},
		activeQuestions: map[string]activeQuestion{}, questionToolCallByRequest: map[string]string{},
	}
	c.checkpoint = bridge.NewCheckpointRecorder(s.p.channel)

	var openBlockType, openBlockID string
	// Handlers can fire (a replayed terminal event) while later ones are
	// still being registered, so the subscription list is guarded and a
	// handler registered after the turn settled is removed at once.
	var unsubMu sync.Mutex
	var unsub []func()
	unsubscribed := false
	addUnsub := func(u func()) {
		unsubMu.Lock()
		if unsubscribed {
			unsubMu.Unlock()
			u()
			return
		}
		unsub = append(unsub, u)
		unsubMu.Unlock()
	}
	unsubscribeAll := func() {
		unsubMu.Lock()
		list := unsub
		unsub, unsubscribed = nil, true
		unsubMu.Unlock()
		for _, u := range list {
			u()
		}
	}
	// Every delivery to the caller goes through one ordered queue
	// (bridge.Delivery): a part is checked against the release when its turn
	// comes (never between a check and the Emit), a release or settle takes
	// effect at once without waiting for an Emit in flight, and an Emit that
	// cancels or closes the turn cannot deadlock it (round 119). blockMu guards
	// the open-block bookkeeping, which the drainer and the release both touch;
	// it is never held across Emit.
	var blockMu sync.Mutex
	before := func(part harness.StreamPart) {
		blockMu.Lock()
		defer blockMu.Unlock()
		switch p := part.(type) {
		case *harness.TextStartPart:
			openBlockType, openBlockID = "text", p.ID
		case *harness.ReasoningStartPart:
			openBlockType, openBlockID = "reasoning", p.ID
		case *harness.TextEndPart:
			if openBlockID == p.ID {
				openBlockType, openBlockID = "", ""
			}
		case *harness.ReasoningEndPart:
			if openBlockID == p.ID {
				openBlockType, openBlockID = "", ""
			}
		}
	}
	d := bridge.NewDeliveryWithBefore(s.p.channel, before)
	c.d = d
	forward := func(part harness.StreamPart) { d.Part(emit, part) } // dropped once the caller was released by its cancellation
	takeOpenBlock := func() harness.StreamPart {
		blockMu.Lock()
		id, typ := openBlockID, openBlockType
		openBlockType, openBlockID = "", ""
		blockMu.Unlock()
		switch {
		case id == "":
			return nil
		case typ == "text":
			return &harness.TextEndPart{ID: id}
		}
		return &harness.ReasoningEndPart{ID: id}
	}
	closeForwardedBlock := func() {
		d.Step(func() {
			if end := takeOpenBlock(); end != nil {
				d.Emit(emit, end)
			}
		})
	}
	// releaseCaller closes the block the caller still sees open, then drops
	// everything the turn emits from here on. While an Emit is in flight the
	// block cannot be closed in order: it is left open (the abort settles the
	// turn; the stream consumer closes its side at Done).
	releaseCaller := func() {
		d.Seal(func(idle bool, send func(harness.EmitFunc, harness.StreamPart)) {
			if end := takeOpenBlock(); end != nil && idle {
				send(emit, end)
			}
		})
	}

	// An abort asks the bridge to stop; the turn then settles with the abort
	// error when the bridge reports `finish` (or the channel closes), so the
	// terminal event is still forwarded and the session's in-flight state is
	// reset. Mirrors TS `abortRequested` / `abortError`.
	var abortMu sync.Mutex
	var abortRequested bool
	var abortErr error
	abortState := func() (bool, error) {
		abortMu.Lock()
		defer abortMu.Unlock()
		return abortRequested, abortErr
	}

	settle := func(err error) {
		unsubscribeAll()
		c.settle(err)
	}

	addUnsub(s.p.channel.On(TypeToolCallCandidate, func(e bridge.Event) {
		f, ok := e.Message.(ToolCallCandidateFrame)
		if !ok {
			return
		}
		// suppress and dynamic are independent classifications: suppress
		// hides a native tool call that is actually the implementation's
		// own ask-user-questions mechanism (it resurfaces via the separate
		// question-request flow instead), driven by
		// askUserQuestions.IsNativeToolCall; dynamic only tags an
		// MCP-routed call so it is still forwarded (just marked
		// Dynamic:true), driven by isMcpToolCall. Mirrors TS's
		// `acp-tool-call-candidate` handler (acp-v1-harness.ts).
		suppress, dynamic, classErr := classifyToolCallCandidate(s.p.askUserQuestions, s.p.isMcpToolCall, f.ToolCall)
		if classErr != nil {
			c.mu.Lock()
			c.toolCallClassificationErr[f.ToolCall.ToolCallID] = classErr
			c.mu.Unlock()
			_ = s.p.channel.Send(bridge.ToolResultCommand{ToolCallID: f.RequestID, Output: map[string]any{"suppress": false}})
			return
		}
		c.mu.Lock()
		c.dynamicToolCalls[f.ToolCall.ToolCallID] = dynamic
		c.mu.Unlock()
		_ = s.p.channel.Send(bridge.ToolResultCommand{ToolCallID: f.RequestID, Output: map[string]any{"suppress": suppress}})
	}))

	// The bridge asks the host to resolve a native tool call to a host tool
	// (TS 03dac28304, acp-v1-harness.ts 1229-1274). A resolver error (or a
	// result naming an unknown tool or lacking an object input) answers
	// `{hostToolCall: null}`, then fails the turn with an error part and an
	// abort command.
	addUnsub(s.p.channel.On(TypeHostToolCallResolutionRequest, func(e bridge.Event) {
		f, ok := e.Message.(HostToolCallResolutionRequestFrame)
		if !ok {
			return
		}
		resolved, err := resolveHostToolCall(s.p.harnessID, s.p.resolveHostToolCall, f)
		if err != nil {
			_ = s.p.channel.Send(bridge.ToolResultCommand{ToolCallID: f.RequestID, Output: hostToolCallResolutionOutput(nil)})
			closeForwardedBlock()
			forward(&harness.ErrorPart{Error: err})
			_ = s.p.channel.Send(bridge.AbortCommand{})
			settle(err)
			return
		}
		_ = s.p.channel.Send(bridge.ToolResultCommand{ToolCallID: f.RequestID, Output: hostToolCallResolutionOutput(resolved)})
	}))

	addUnsub(s.p.channel.On(TypeQuestionRequest, func(e bridge.Event) {
		f, ok := e.Message.(QuestionRequestFrame)
		if !ok {
			return
		}
		// Mirrors TS's try/catch around the whole handler: an error from
		// the adapter's callbacks (a panic in Go) or a misconfigured
		// fromNativeRequest settles the turn with an error part and an
		// abort command.
		handle := func() error {
			if s.p.askUserQuestions == nil {
				_ = s.p.channel.Send(bridge.ToolResultCommand{ToolCallID: f.RequestID, Output: map[string]any{"type": "unhandled"}})
				return nil
			}
			nativeRequest := rawJSONToAny(f.NativeRequest)
			toolCall := s.p.askUserQuestions.FromNativeRequest(nativeRequest, f.NativeToolCall)
			if toolCall == nil {
				_ = s.p.channel.Send(bridge.ToolResultCommand{ToolCallID: f.RequestID, Output: map[string]any{"type": "unhandled"}})
				return nil
			}
			if toolCall.ToolName != string(harness.BuiltinToolAskUserQuestions) || toolCall.ProviderExecuted || toolCall.ProviderExecutedOmitted {
				// ProviderExecuted must be an explicit false (client-executed; TS
				// checks `providerExecuted !== false`, so an undefined flag is
				// rejected too, which Go signals with ProviderExecutedOmitted).
				return fmt.Errorf("%s ACP askUserQuestions.fromNativeRequest must return a client-executed askUserQuestions tool call.", s.p.harnessID) //nolint:staticcheck // matches TS SDK exact error text
			}
			// Mirrors TS `withNativeQuestionRequest`, which spreads into new
			// objects: the adapter's returned metadata map must stay untouched.
			withNative := *toolCall
			metadata := harness.ProviderMetadata{}
			for k, v := range toolCall.ProviderMetadata {
				metadata[k] = v
			}
			meta := map[string]any{}
			for k, v := range toolCall.ProviderMetadata[s.p.harnessID] {
				meta[k] = v
			}
			meta["nativeRequest"] = nativeRequest
			metadata[s.p.harnessID] = meta
			withNative.ProviderMetadata = metadata

			buffered, hasBuffered := s.takeBufferedQuestionResult(withNative.ToolCallID, nativeRequest)

			c.mu.Lock()
			c.activeQuestions[withNative.ToolCallID] = activeQuestion{RequestID: f.RequestID, NativeRequest: f.NativeRequest}
			c.questionToolCallByRequest[f.RequestID] = withNative.ToolCallID
			c.mu.Unlock()
			_ = s.p.channel.Send(bridge.ToolResultCommand{ToolCallID: f.RequestID, Output: map[string]any{"type": "handled", "toolCallId": withNative.ToolCallID}})

			if !hasBuffered {
				forward(&withNative)
				return nil
			}
			var isErr bool
			if buffered.IsError != nil {
				isErr = *buffered.IsError
			}
			var tr types.ToolResultContent
			if buffered.ToolResult != nil {
				tr = *buffered.ToolResult
			}
			output := s.p.askUserQuestions.ToNativeResponse(nativeRequest, tr)
			_ = s.p.channel.Send(bridge.ToolResultCommand{ToolCallID: withNative.ToolCallID, Output: output, IsError: isErr, ToolResult: buffered.ToolResult})
			return nil
		}
		var err error
		if f := guard.CallIsolated(context.Background(), "ACP askUserQuestions", func() { err = handle() }, nil); f != nil {
			err = faultError(f)
		}
		if err != nil {
			closeForwardedBlock()
			forward(&harness.ErrorPart{Error: err})
			_ = s.p.channel.Send(bridge.AbortCommand{})
			settle(err)
		}
	}))

	addUnsub(s.p.channel.On(TypeQuestionResolved, func(e bridge.Event) {
		f, ok := e.Message.(QuestionResolvedFrame)
		if !ok {
			return
		}
		c.mu.Lock()
		if toolCallID, ok := c.questionToolCallByRequest[f.RequestID]; ok {
			delete(c.activeQuestions, toolCallID)
			delete(c.questionToolCallByRequest, f.RequestID)
		}
		c.mu.Unlock()
	}))

	addUnsub(s.p.channel.On(harness.PartTypeToolCall, func(e bridge.Event) {
		f, ok := e.Message.(bridge.StreamPartFrame)
		if !ok {
			return
		}
		tc, ok := f.Part.(*harness.ToolCallPart)
		if !ok {
			return
		}
		c.mu.Lock()
		classErr, hasErr := c.toolCallClassificationErr[tc.ToolCallID]
		dynamic := c.dynamicToolCalls[tc.ToolCallID]
		c.mu.Unlock()
		if hasErr {
			closeForwardedBlock()
			forward(&harness.ErrorPart{Error: classErr})
			_ = s.p.channel.Send(bridge.AbortCommand{})
			settle(classErr)
			return
		}
		if dynamic {
			copy := *tc
			copy.Dynamic = true
			forward(&copy)
			return
		}
		forward(tc)
	}))
	addUnsub(s.p.channel.On(harness.PartTypeToolResult, func(e bridge.Event) {
		f, ok := e.Message.(bridge.StreamPartFrame)
		if !ok {
			return
		}
		tr, ok := f.Part.(*harness.ToolResultPart)
		if !ok {
			return
		}
		c.mu.Lock()
		dynamic := c.dynamicToolCalls[tr.ToolCallID]
		delete(c.dynamicToolCalls, tr.ToolCallID)
		delete(c.toolCallClassificationErr, tr.ToolCallID)
		c.mu.Unlock()
		if dynamic {
			copy := *tr
			copy.Dynamic = true
			forward(&copy)
			return
		}
		forward(tr)
	}))

	for _, t := range acpEventTypes {
		t := t
		addUnsub(s.p.channel.On(t, func(e bridge.Event) {
			if t == harness.PartTypeFinishStep {
				c.checkpoint.Record(e)
			}
			if f, ok := e.Message.(bridge.StreamPartFrame); ok {
				forward(f.Part)
			}
		}))
	}
	addUnsub(s.p.channel.On(harness.PartTypeFinish, func(e bridge.Event) {
		s.clearInFlight()
		closeForwardedBlock()
		if f, ok := e.Message.(bridge.StreamPartFrame); ok {
			forward(f.Part)
		}
		if requested, err := abortState(); requested {
			settle(err)
			return
		}
		settle(nil)
	}))
	addUnsub(s.p.channel.On(harness.PartTypeError, func(e bridge.Event) {
		s.clearInFlight()
		closeForwardedBlock()
		f, ok := e.Message.(bridge.StreamPartFrame)
		if !ok {
			settle(errors.New("acp: malformed error frame"))
			return
		}
		errPart, _ := f.Part.(*harness.ErrorPart)
		var err error
		if errPart != nil {
			err = deserializeBridgePart(errPart, s.p.harnessID)
		} else {
			err = errors.New("acp: bridge reported an error")
		}
		// Mirrors TS `forward({ ...event, error })`: the forwarded error part
		// carries the deserialized error (e.g. the capability-unsupported
		// error), not the raw wire object.
		if errPart != nil {
			forward(&harness.ErrorPart{Error: err})
		} else {
			forward(f.Part)
		}
		settle(err)
	}))

	addUnsub(s.p.channel.OnClose(func(_ int, reason string) {
		s.clearInFlight()
		if reason == bridge.CloseReasonSuspended {
			settle(nil)
			return
		}
		closeForwardedBlock()
		if requested, err := abortState(); requested && err != nil {
			settle(err)
			return
		}
		settle(fmt.Errorf("%s ACP bridge closed before turn end.", s.p.harnessID)) //nolint:staticcheck // matches TS SDK exact error text
	}))

	if err := start(); err != nil {
		unsubscribeAll()
		return nil, err
	}

	go bridge.WatchAbort(ctx, c.done, func() {
		abortMu.Lock()
		abortRequested = true
		abortErr = context.Cause(ctx)
		abortMu.Unlock()
		if err := s.p.channel.Send(bridge.AbortCommand{}); err != nil {
			settle(context.Cause(ctx))
			return
		}
		// The abort is out. The caller is released at once; the turn's
		// listeners stay until the bridge's finish / error / exit (which
		// clears the in-flight flag), and a later prompt waits for that, up
		// to abortedTurnGrace.
		s.owePendingTerminal(unsubscribeAll)
		releaseCaller()
		c.settle(context.Cause(ctx))
	})

	return c, nil
}

// owePendingTerminal records that the turn just cancelled still owes its
// finish (or exit) when its start was sent and the in-flight flag has not
// cleared: the channel's TurnDrain holds the debt, abandon removes the old
// turn's listeners if a later prompt gives the wait up. A second cancel while
// a debt is pending changes nothing.
func (s *session) owePendingTerminal(abandon func()) {
	s.mu.Lock()
	inFlight := s.turnInFlight
	if inFlight && s.abandonDrain == nil {
		s.abandonDrain = abandon
	}
	s.mu.Unlock()
	if !inFlight || !s.p.channel.TurnDrain().Owe(s.p.channel) {
		return
	}
	// The terminal may have cleared the flag between the check and the Owe
	// (the old turn's own listeners saw it, the new ones did not).
	s.mu.Lock()
	cleared := !s.turnInFlight
	s.mu.Unlock()
	if cleared {
		s.p.channel.TurnDrain().Cancel()
	}
}

// instructionsFingerprint mirrors TS `fingerprintValue({ value:
// options.instructions ?? null })`. Go cannot tell absent instructions from
// "", so "" fingerprints as null, the value TS persists when no instructions
// are given.
func instructionsFingerprint(instructions string) (string, error) {
	if instructions == "" {
		return fingerprintValue(nil)
	}
	return fingerprintValue(instructions)
}

// deserializeBridgeError mirrors TS `deserializeBridgeError`: it only
// special-cases the "bridge capability unsupported" marker; every other
// error passes through unchanged.
func deserializeBridgeError(err any, harnessID string) error {
	return deserializeBridgePart(&harness.ErrorPart{Error: err}, harnessID)
}

// deserializeBridgePart is deserializeBridgeError for a decoded error part, so
// an object error keeps its wire key order in the message text.
func deserializeBridgePart(part *harness.ErrorPart, harnessID string) error {
	if m, ok := part.Error.(map[string]any); ok {
		if name, _ := m["name"].(string); name == "AI_HarnessBridgeCapabilityUnsupportedError" {
			message, _ := m["message"].(string)
			return unsupported(harnessID, message)
		}
	}
	return part.AsError()
}

// withStreamStartModel fills in the configured fallback model on stream-start
// parts that report none (Settings.StreamStartFallbackModelID).
func (s *session) withStreamStartModel(emit harness.EmitFunc) harness.EmitFunc {
	fallback := s.p.streamStartFallbackModelID
	if fallback == "" || emit == nil {
		return emit
	}
	return func(part harness.StreamPart) {
		if start, ok := part.(*harness.StreamStartPart); ok && start.ModelID == "" {
			filled := *start
			filled.ModelID = fallback
			part = &filled
		}
		emit(part)
	}
}

func (s *session) DoPromptTurn(ctx context.Context, opts harness.PromptTurnOptions) (harness.PromptControl, error) {
	opts.Emit = s.withStreamStartModel(opts.Emit)
	return s.doTurn(ctx, opts.Skills, opts.Instructions, opts.ResponseFormat, opts.Prompt, opts.Model, opts.Tools, opts.Emit, false)
}

func (s *session) DoContinueTurn(ctx context.Context, opts harness.ContinueTurnOptions) (harness.PromptControl, error) {
	opts.Emit = s.withStreamStartModel(opts.Emit)
	if err := validateSkills(opts.Skills); err != nil {
		return nil, err
	}
	if _, err := harnessutil.WriteSkills(ctx, harnessutil.WriteSkillsOptions{
		Sandbox: s.p.sandbox, HomePath: s.p.homePath, SkillsDir: s.p.skillsDir, Skills: opts.Skills,
		SkillNamePattern: SkillNamePattern,
		InvalidSkillNameMessage: func(name string) string {
			return fmt.Sprintf("Invalid ACP skill name %s: expected a kebab-case slug.", jsonString(name))
		},
		InvalidSkillFilePathMessage: func(skillName, filePath string) string {
			return fmt.Sprintf("Invalid ACP skill file path %s for skill %s: expected a relative POSIX path without traversal.", jsonString(filePath), jsonString(skillName))
		},
	}); err != nil {
		return nil, err
	}
	if s.p.instructionMapping != nil && s.p.instructionMapping.Type == InstructionMappingFilesystem {
		if _, err := harnessutil.WriteInstructions(ctx, harnessutil.WriteInstructionsOptions{
			Sandbox: s.p.sandbox, HomePath: s.p.homePath, InstructionsFile: s.p.instructionMapping.FilePath, Instructions: opts.Instructions,
		}); err != nil {
			return nil, err
		}
	}
	if opts.ResponseFormat != nil && opts.ResponseFormat.Type == harness.ResponseFormatJSON {
		if opts.ResponseFormat.Schema == nil {
			return nil, unsupported(s.p.harnessID, fmt.Sprintf("%s requires a JSON schema for structured output.", s.p.harnessID))
		}
		if s.p.outputSchemaMapping == nil {
			return nil, unsupported(s.p.harnessID, fmt.Sprintf("%s does not support structured output through ACP.", s.p.harnessID))
		}
	}
	s.mu.Lock()
	inFlight := s.turnInFlight
	lossyRerun := s.lossyRerun
	turnStartConfig := s.turnStartConfig
	acpSessionID := s.latestACPSessionID
	recoveryStatus := s.recoveryStatus
	s.mu.Unlock()
	if !inFlight {
		return nil, fmt.Errorf("%s has no in-flight ACP turn to continue.", s.p.harnessID) //nolint:staticcheck // matches TS SDK exact error text
	}
	if lossyRerun {
		if turnStartConfig == nil || acpSessionID == "" {
			return nil, fmt.Errorf("%s cannot perform lossy ACP rerun without persisted start configuration and an ACP session identifier.", s.p.harnessID) //nolint:staticcheck // matches TS SDK exact error text
		}
		if err := assertRecoveryToolCatalog(turnStartConfig.Tools, nonNilToolSpecs(opts.Tools)); err != nil {
			return nil, err
		}
	}
	// A non-lossy-rerun continuation (a live reconnect, or a disk-replay
	// respawn) resumes purely by replaying buffered bridge events, with no
	// new `start` sent: the original turn is already running (or its
	// terminal events are already logged) on the bridge side.
	return s.wireTurn(ctx, opts.Emit, func() error {
		if !lossyRerun {
			return nil
		}
		reason := "bridge process loss"
		if recoveryStatus != nil && recoveryStatus.Reason != "" {
			reason = recoveryStatus.Reason
		}
		msg := StartMessage{
			StartBase: bridge.StartBase{
				Tools: turnStartConfig.Tools, PermissionMode: turnStartConfig.PermissionMode,
				ResponseFormat: turnStartConfig.ResponseFormat, Debug: turnStartConfig.Debug,
			},
			Prompt: turnStartConfig.Prompt, BuiltinTools: turnStartConfig.BuiltinTools,
			PermissionModeMapping: turnStartConfig.PermissionModeMapping, TurnStartConfig: *turnStartConfig,
			RecoveryMode: &RecoveryMode{Type: "lossy-rerun", ACPSessionID: acpSessionID, Reason: reason},
		}
		if turnStartConfig.Model != "" {
			msg.Model = turnStartConfig.Model
		}
		// The bridge always receives the current model mapping, so it can read
		// the resolved model from the session state (TS #23940).
		mm := s.p.modelMapping
		msg.ModelMapping = &mm
		if s.p.instructionMapping != nil {
			msg.InstructionMapping = s.p.instructionMapping
			if opts.Instructions != "" {
				msg.Instructions = opts.Instructions
			}
		}
		if turnStartConfig.OutputSchemaMapping != nil {
			msg.OutputSchemaMapping = turnStartConfig.OutputSchemaMapping
		}
		if s.p.mcpServers != nil {
			msg.MCPServers = s.p.mcpServers
		}
		return s.p.channel.Send(msg)
	})
}

func (s *session) doTurn(ctx context.Context, skills []harness.Skill, instructions string, responseFormat *harness.ResponseFormat, prompt harness.Prompt, model string, tools []harness.ToolSpec, emit harness.EmitFunc, _ bool) (harness.PromptControl, error) {
	if err := validateSkills(skills); err != nil {
		return nil, err
	}
	if _, err := harnessutil.WriteSkills(ctx, harnessutil.WriteSkillsOptions{
		Sandbox: s.p.sandbox, HomePath: s.p.homePath, SkillsDir: s.p.skillsDir, Skills: skills,
		SkillNamePattern: SkillNamePattern,
		InvalidSkillNameMessage: func(name string) string {
			return fmt.Sprintf("Invalid ACP skill name %s: expected a kebab-case slug.", jsonString(name))
		},
		InvalidSkillFilePathMessage: func(skillName, filePath string) string {
			return fmt.Sprintf("Invalid ACP skill file path %s for skill %s: expected a relative POSIX path without traversal.", jsonString(filePath), jsonString(skillName))
		},
	}); err != nil {
		return nil, err
	}
	if s.p.instructionMapping != nil && s.p.instructionMapping.Type == InstructionMappingFilesystem {
		if _, err := harnessutil.WriteInstructions(ctx, harnessutil.WriteInstructionsOptions{
			Sandbox: s.p.sandbox, HomePath: s.p.homePath, InstructionsFile: s.p.instructionMapping.FilePath, Instructions: instructions,
		}); err != nil {
			return nil, err
		}
	}
	if responseFormat != nil && responseFormat.Type == harness.ResponseFormatJSON {
		if responseFormat.Schema == nil {
			return nil, unsupported(s.p.harnessID, fmt.Sprintf("%s requires a JSON schema for structured output.", s.p.harnessID))
		}
		if s.p.outputSchemaMapping == nil {
			return nil, unsupported(s.p.harnessID, fmt.Sprintf("%s does not support structured output through ACP.", s.p.harnessID))
		}
	}

	// TS checks replayOnly after skills, instructions and the response format.
	s.mu.Lock()
	replayOnly := s.replayOnly
	s.mu.Unlock()
	if replayOnly {
		return nil, fmt.Errorf("%s recovered this turn through disk replay only and has no restored ACP process for a subsequent prompt.", s.p.harnessID) //nolint:staticcheck // matches TS SDK exact error text
	}

	if ctx.Err() != nil {
		return nil, context.Cause(ctx)
	}
	if err := s.waitForAbortedTurn(ctx); err != nil {
		return nil, err
	}
	blocks, err := convertPromptToContentBlocks(prompt, s.p.harnessID)
	if err != nil {
		return nil, err
	}
	turnStartConfig, err := createTurnStartConfig(createTurnStartConfigInput{
		Prompt: blocks, Tools: tools, BuiltinTools: s.p.builtinTools, PermissionMode: s.p.permissionMode,
		PermissionModeMapping: s.p.permissionModeMapping, MCPServers: s.p.mcpServers,
		AuthenticationProfile: s.p.authenticationProfile, SessionMeta: s.p.sessionMeta,
		InstructionMapping: s.p.instructionMapping, ResponseFormat: responseFormat,
		OutputSchemaMapping: s.p.outputSchemaMapping, Model: model, ModelMapping: s.p.modelMapping,
		Debug: s.p.debug,
	})
	if err != nil {
		return nil, err
	}
	nextFingerprint, err := instructionsFingerprint(instructions)
	if err != nil {
		return nil, err
	}

	return s.wireTurn(ctx, emit, func() error {
		s.mu.Lock()
		if s.turnInFlight {
			s.mu.Unlock()
			return fmt.Errorf("%s cannot start a new ACP prompt while a turn is in flight.", s.p.harnessID) //nolint:staticcheck // matches TS SDK exact error text
		}
		s.turnInFlight = true
		mappingIsFilesystem := s.p.instructionMapping != nil && s.p.instructionMapping.Type == InstructionMappingFilesystem
		useGuidance := !mappingIsFilesystem && s.instructionsFingerprint != nextFingerprint &&
			(s.p.instructionMapping == nil || s.initialGuidanceApplied)
		s.mu.Unlock()

		wirePrompt := blocks
		if useGuidance {
			wirePrompt = prependInstructionGuidance(blocks, instructions)
		}
		msg := StartMessage{
			StartBase: bridge.StartBase{
				Tools: tools, PermissionMode: s.p.permissionMode, ResponseFormat: responseFormat, Debug: s.p.debug,
			},
			Prompt: wirePrompt, BuiltinTools: s.p.builtinTools, PermissionModeMapping: s.p.permissionModeMapping,
			MCPServers: s.p.mcpServers, TurnStartConfig: turnStartConfig,
			// TS: `tools: options.tools == null ? undefined : turnStartConfig.tools`.
			OmitTools: tools == nil,
		}
		if model != "" {
			msg.Model = model
		}
		mm := s.p.modelMapping
		msg.ModelMapping = &mm
		if s.p.instructionMapping != nil {
			msg.InstructionMapping = s.p.instructionMapping
			if instructions != "" {
				msg.Instructions = instructions
			}
		}
		if turnStartConfig.OutputSchemaMapping != nil {
			msg.OutputSchemaMapping = turnStartConfig.OutputSchemaMapping
		}
		if err := s.p.channel.Send(msg); err != nil {
			s.clearInFlight()
			return err
		}
		s.mu.Lock()
		s.initialGuidanceApplied = true
		s.instructionsFingerprint = nextFingerprint
		s.turnStartConfig = &turnStartConfig
		s.mu.Unlock()
		return nil
	})
}

func (s *session) DoCompact(context.Context, string) error {
	return unsupported(s.p.harnessID, "ACP v1 does not define manual session compaction.")
}

// createLifecycleData mirrors TS `createLifecycleData`. `coldSession` is
// always derived from the latest turn-start config that was actually sent
// (independent of includeTurnStartConfig), so a future plain "resume" can
// cold-restore even from a lifecycle snapshot that dropped the full
// `turnStartConfig` (as `doStop` does).
func (s *session) createLifecycleData(coords *bridgeCoords, includeTurnStartConfig bool) resumeStateData {
	s.mu.Lock()
	defer s.mu.Unlock()
	guidanceApplied := s.initialGuidanceApplied
	data := resumeStateData{
		AgentIdentity: s.p.agentIdentity, AuthenticationProfile: &s.p.authenticationProfile,
		SandboxCredentialEnvironment: s.p.sandboxCredentialEnvironment, ACPSessionID: s.latestACPSessionID,
		Bridge: coords, InitialGuidanceApplied: &guidanceApplied,
		InstructionsFingerprint: s.instructionsFingerprint, SkillsDirectory: s.p.skillsDirectory,
		Recovery: s.recoveryStatus, Restoration: s.restoration,
	}
	if s.turnStartConfig != nil {
		cold := createColdSessionState(*s.turnStartConfig)
		data.ColdSession = &cold
		if includeTurnStartConfig {
			data.TurnStartConfig = s.turnStartConfig
		}
	}
	return data
}

func (s *session) DoSuspendTurn(ctx context.Context) (*harness.ContinueTurnState, error) {
	s.mu.Lock()
	if s.stopped {
		s.mu.Unlock()
		return nil, fmt.Errorf("%s ACP session %s is stopped; cannot suspend.", s.p.harnessID, s.p.sessionID) //nolint:staticcheck // matches TS SDK exact error text
	}
	s.stopped = true
	s.mu.Unlock()

	lastSeenEventID := <-s.p.channel.Suspend()
	data := s.createLifecycleData(&bridgeCoords{
		Port: s.p.bridgePort, PrivateKey: s.p.bridgePrivateKey, LastSeenEventID: lastSeenEventID,
		SandboxID: s.p.sandboxID, StateDir: s.p.bridgeStateDir,
	}, true)
	return harness.NewContinueTurnState(s.p.harnessID, data)
}

func (s *session) DoDetach(ctx context.Context) (*harness.ResumeSessionState, error) {
	s.mu.Lock()
	if s.stopped {
		s.mu.Unlock()
		return nil, fmt.Errorf("%s ACP session %s is stopped; cannot detach.", s.p.harnessID, s.p.sessionID) //nolint:staticcheck // matches TS SDK exact error text
	}
	if s.turnInFlight {
		s.mu.Unlock()
		return nil, fmt.Errorf("%s ACP session %s has an in-flight turn; suspend it instead.", s.p.harnessID, s.p.sessionID) //nolint:staticcheck // matches TS SDK exact error text
	}
	s.stopped = true
	s.mu.Unlock()

	lastSeenEventID := <-s.p.channel.Suspend()
	data := s.createLifecycleData(&bridgeCoords{
		Port: s.p.bridgePort, PrivateKey: s.p.bridgePrivateKey, LastSeenEventID: lastSeenEventID,
		SandboxID: s.p.sandboxID, StateDir: s.p.bridgeStateDir,
	}, true)
	return harness.NewResumeSessionState(s.p.harnessID, data)
}

func (s *session) DoStop(ctx context.Context) (*harness.ResumeSessionState, error) {
	data := s.createLifecycleData(nil, false)
	if err := s.terminate(bridge.TypeStopCommand); err != nil {
		return nil, err
	}
	return harness.NewResumeSessionState(s.p.harnessID, data)
}

// stopGrace bounds how long Stop / Destroy waits for the bridge to end after
// the stop / destroy command was sent (a variable so tests need not wait it).
var stopGrace = 5 * time.Second

func (s *session) DoDestroy(ctx context.Context) error {
	return s.terminate(bridge.TypeDestroyCommand)
}

func (s *session) terminate(command string) error {
	s.mu.Lock()
	if s.stopped {
		s.mu.Unlock()
		return nil
	}
	s.stopped = true
	s.mu.Unlock()

	s.p.channel.BeginClose()
	if !s.p.channel.IsClosed() {
		if command == bridge.TypeStopCommand {
			_ = s.p.channel.Send(bridge.StopCommand{})
		} else {
			_ = s.p.channel.Send(bridge.DestroyCommand{})
		}
	}
	if s.p.proc != nil {
		done := make(chan struct{})
		// the process is the caller's: a Wait that panics or ends the goroutine is "exited"
		// (round 119); done closes the channel after the fault is known (round 120)
		guard.Go("process Wait", func() { _, _ = s.p.proc.Wait() }, func(*guard.Fault) { close(done) })
		select {
		case <-done:
		case <-time.After(stopGrace):
		}
		_ = s.p.proc.Kill()
	} else {
		// Attached to a bridge another process spawned: there is no process
		// handle to wait on, so wait for the bridge to close the channel.
		select {
		case <-s.p.channel.Done():
		case <-time.After(stopGrace):
		}
	}
	s.p.channel.Close()
	return nil
}

// restoreColdACPSession mirrors TS `restoreColdACPSession`: it sends a
// prompt-less `start` frame carrying `recoveryMode: {type: "cold-restore"}`
// on a freshly spawned bridge and waits for either a `raw` frame reporting
// which native mechanism the implementation used
// (`{type: "acp-session-restored", method: "resume" | "load"}`), the
// bridge's `finish`/`error`, or the channel closing — whichever comes
// first identifies (or fails) the restoration. This is a one-off
// synchronization step during DoStart, independent of the session's own
// wireTurn machinery (no session exists yet).
func restoreColdACPSession(ctx context.Context, channel *bridge.Channel, harnessID string, start StartMessage) (string, error) {
	type outcome struct {
		method string
		err    error
	}
	done := make(chan outcome, 1)
	var mu sync.Mutex
	var settled bool
	var method string
	var unsub []func()
	settle := func(o outcome) {
		mu.Lock()
		if settled {
			mu.Unlock()
			return
		}
		settled = true
		list := unsub
		unsub = nil
		mu.Unlock()
		for _, u := range list {
			u()
		}
		done <- o
	}
	// add registers a subscription under mu; once settled (a replayed
	// terminal event during registration) it is removed at once.
	add := func(u func()) {
		mu.Lock()
		if settled {
			mu.Unlock()
			u()
			return
		}
		unsub = append(unsub, u)
		mu.Unlock()
	}
	add(channel.On(harness.PartTypeRaw, func(e bridge.Event) {
		f, ok := e.Message.(bridge.StreamPartFrame)
		if !ok {
			return
		}
		raw, ok := f.Part.(*harness.RawPart)
		if !ok {
			return
		}
		m, ok := raw.RawValue.(map[string]any)
		if !ok {
			return
		}
		typ, _ := m["type"].(string)
		meth, _ := m["method"].(string)
		if typ == "acp-session-restored" && (meth == "resume" || meth == "load") {
			mu.Lock()
			method = meth
			mu.Unlock()
		}
	}))
	add(channel.On(harness.PartTypeFinish, func(bridge.Event) {
		mu.Lock()
		m := method
		mu.Unlock()
		settle(outcome{method: m})
	}))
	add(channel.On(harness.PartTypeError, func(e bridge.Event) {
		f, _ := e.Message.(bridge.StreamPartFrame)
		var errPart *harness.ErrorPart
		if f.Part != nil {
			errPart, _ = f.Part.(*harness.ErrorPart)
		}
		var err error
		if errPart != nil {
			err = deserializeBridgePart(errPart, harnessID)
		} else {
			err = errors.New("acp: bridge reported an error")
		}
		settle(outcome{err: err})
	}))
	add(channel.OnClose(func(_ int, reason string) {
		settle(outcome{err: fmt.Errorf("%s ACP bridge closed during cold restoration: %s", harnessID, reason)})
	}))
	// Whichever way this returns, the handlers are removed (a cancelled ctx
	// used to leave them registered on the channel).
	defer settle(outcome{err: ctx.Err()})
	if err := channel.Send(start); err != nil {
		settle(outcome{err: err})
	}

	select {
	case o := <-done:
		if o.err != nil {
			return "", o.err
		}
		if o.method == "" {
			return "", fmt.Errorf("%s ACP cold restoration completed without identifying the negotiated method.", harnessID) //nolint:staticcheck // matches TS SDK exact error text
		}
		return o.method, nil
	case <-ctx.Done():
		return "", ctx.Err()
	}
}

func attachToRunningBridge(ctx context.Context, sandboxSession providerutils.SandboxSession, settings Settings, coords *bridgeCoords, isContinue bool, resumeData resumeStateData, onBridgeErr func(*harness.ErrorPart), onDiagnostic func(bridge.OutboundMessage), p sessionParams) (*session, error) {
	if coords.PrivateKey == "" {
		// Legacy token coordinates (rejected by ValidateLifecycleStateData):
		// a current bridge cannot be authenticated without the key.
		return nil, errors.New("bridge coordinates carry no bridge authentication private key")
	}
	endpoint, err := bridge.ResolveBridgeEndpointOrUnsupported(ctx, sandboxSession, settings.PortEndpoint, coords.Port, settings.HarnessID)
	if err != nil {
		return nil, err
	}
	channel := bridge.NewChannel(bridge.ChannelOptions{
		Connect:                bridge.NewBridgeConnectFunc(endpoint, bridge.BridgeConnectOptions{Name: settings.HarnessID + " ACP bridge", AuthPrivateKey: coords.PrivateKey}),
		Decode:                 decodeOutbound,
		InitialLastSeenEventID: coords.LastSeenEventID, OnBridgeError: onBridgeErr, OnDiagnostic: onDiagnostic, Reconnect: settings.Reconnect,
		KeepAlive: settings.KeepAlive,
	})
	if err := channel.Open(ctx, isContinue); err != nil {
		return nil, err
	}
	p.channel = channel
	p.proc = nil
	p.bridgePort = coords.Port
	p.bridgePrivateKey = coords.PrivateKey
	p.isResume = true
	p.turnInFlight = isContinue
	p.acpSessionID = resumeData.ACPSessionID
	p.turnStartConfig = resumeData.TurnStartConfig
	p.recoveryStatus = nil
	if resumeData.Recovery != nil {
		p.recoveryStatus = &recoveryInfo{Mode: resumeData.Recovery.Mode, Reason: resumeData.Recovery.Reason}
	}
	p.restoration = nil
	if resumeData.Restoration != nil {
		p.restoration = &restorationInfo{Method: resumeData.Restoration.Method}
	}
	return newSession(p), nil
}

// faultError is the error a fault of an adapter callback (the askUserQuestions
// functions, the tool call classifiers, the host tool resolver) is reported as,
// like a TS throw: the panic value itself when it is an error (errors.As keeps
// working), else harness.ErrorFromValue of it. ErrorFromValue renders a value
// that is not an error by marshalling it, which can call the caller's own
// MarshalJSON, so it runs under a guard too; a value that cannot be rendered
// is the fault's own text.
func faultError(f *guard.Fault) error {
	if f.Kind != guard.Panic { // a Goexit has no value: the fault is the error
		return f
	}
	if err, ok := f.Value.(error); ok {
		return err
	}
	var err error
	if g := guard.CallIsolated(context.Background(), "ACP fault value", func() { err = harness.ErrorFromValue(f.Value) }, nil); g != nil || err == nil {
		return f
	}
	return err
}
