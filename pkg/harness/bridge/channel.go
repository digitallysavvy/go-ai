package bridge

import (
	"context"
	"errors"
	"fmt"
	"runtime"
	"sync"
	"sync/atomic"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/harness"
	"github.com/digitallysavvy/go-ai/pkg/harness/internal/chanseam"
	"github.com/digitallysavvy/go-ai/pkg/internal/guard"
)

// ConnectFunc opens a fresh connection to the bridge and returns once it is
// ready to carry frames (after any adapter handshake such as waiting for
// bridge-hello). Channel calls it once from Open and again on every transient
// reconnect. ctx (the TS abortSignal, d975097) is canceled when the attempt
// is aborted (Close, BeginClose, Suspend, reconnect deadline) and also once
// ConnectFunc has returned, so it must only scope connection establishment,
// never the lifetime of the returned Conn.
type ConnectFunc func(ctx context.Context) (Conn, error)

// ReconnectOptions configures reconnection after an established connection
// drops (c0e5d1d). Zero fields use the defaults.
type ReconnectOptions struct {
	// MaxElapsed is the total reconnect budget, including connection
	// establishment and backoff delays. Default 30s.
	MaxElapsed time.Duration
	// InitialDelay is the first backoff delay. Default 50ms.
	InitialDelay time.Duration
	// MaxDelay is the backoff ceiling. Default 2s.
	MaxDelay time.Duration
}

// Channel debug event names.
const (
	DebugReconnectAttempt = "reconnect-attempt"
	DebugReconnected      = "reconnected"
	DebugReconnectFailed  = "reconnect-failed"
)

// ChannelDebugEvent is a connection lifecycle diagnostic (TS
// `SandboxChannelDebugEvent`). Attempt is set for reconnect-attempt and
// reconnected; Attempts and Cause for reconnect-failed.
type ChannelDebugEvent struct {
	Event           string
	Attempt         int
	Attempts        int
	LastSeenEventID float64
	Cause           error
}

// Close reasons passed to OnClose handlers.
const (
	CloseReasonClosed          = "closed"
	CloseReasonSuspended       = "suspended"
	CloseReasonReconnectFailed = "reconnect failed"
)

// DefaultKeepAlive is the default WebSocket ping interval (TS 20_000 ms).
const DefaultKeepAlive = 20 * time.Second

// DefaultSelectiveFlushGrace is how long buffered events of a type nobody
// listens to may hold back later, subscribed events. See ChannelOptions.
const DefaultSelectiveFlushGrace = 5 * time.Millisecond

// ChannelOptions configures NewChannel.
type ChannelOptions struct {
	// Connect opens a connection (required).
	Connect ConnectFunc
	// Decode parses one inbound frame (default DecodeOutbound). Adapters with
	// extra outbound frames wrap DecodeOutbound.
	Decode func(data []byte) (OutboundMessage, *float64, error)
	// Reconnect tunes the reconnect budget and backoff.
	Reconnect ReconnectOptions
	// KeepAlive is the interval between WebSocket pings (TS `keepAliveMs`).
	// It keeps idle connections alive and terminates an unresponsive socket
	// after two unanswered pings so reconnection can begin; inbound bytes also
	// count as a sign of life, so a large frame still transferring on a slow
	// link is not cut off (TS 3334b4d34b). TS `keepAliveMs` undefined is zero
	// here (DefaultKeepAlive); TS 0, a negative number or NaN (TS keeps only a
	// value greater than 0) is a negative duration here and disables the
	// heartbeat; a positive N ms is N*time.Millisecond. Connections without
	// ping support are left unchanged.
	KeepAlive time.Duration
	// OnDebug receives connection lifecycle events.
	OnDebug func(ChannelDebugEvent)
	// OnDiagnostic receives `sandbox-log` and `debug-event` frames. They are
	// never delivered to type listeners, so they stay off the consumer stream.
	OnDiagnostic func(OutboundMessage)
	// OnBridgeError observes `error` frames (including malformed frames);
	// they are still delivered to `error` listeners.
	OnBridgeError func(*harness.ErrorPart)
	// InitialLastSeenEventID seeds the cursor, e.g. with the value persisted
	// by a prior process, so Open(ctx, true) replays only later events (the
	// cross-process attach handshake).
	InitialLastSeenEventID float64
	// SelectiveFlushGrace replaces the TS "current task" window: after a
	// listener is registered, buffered events of types with no listener keep
	// their place in the ordered buffer for this long (re-armed on every
	// registration) before they are set aside so they cannot block subscribed
	// types. Default DefaultSelectiveFlushGrace. For a strict guarantee across
	// a set of registrations use BeginListenerAttachment.
	SelectiveFlushGrace time.Duration
}

// Event is one frame delivered to a Channel listener.
type Event struct {
	Message OutboundMessage
	// Seq is the bridge event cursor; HasSeq is false for control frames.
	Seq    float64
	HasSeq bool

	ch *Channel

	// typ is the frame discriminator, read once under the channel's guard when
	// the frame is accepted (a Decode of the caller returns the caller's own
	// message type, whose FrameType must not run again on a goroutine of the
	// channel: the selective-flush timer, a listener registration).
	typ    string
	hasTyp bool
}

// Type returns the frame discriminator.
func (e Event) Type() string {
	if e.hasTyp {
		return e.typ
	}
	return e.Message.FrameType()
}

// PinCheckpoint pins the suspension cursor to this event: a later Suspend
// returns this event's seq even if later events were already dispatched, so
// the next process replays them. The returned release function unpins it
// (only if no newer pin replaced it). Returns nil for events without a seq.
// Mirrors TS `pinSandboxChannelEventCheckpoint`.
func (e Event) PinCheckpoint() (release func()) {
	if !e.HasSeq || e.ch == nil {
		return nil
	}
	return e.ch.PinCheckpointAt(e.Seq)
}

// PinEventCheckpoint is the free-function form of Event.PinCheckpoint.
func PinEventCheckpoint(e Event) func() { return e.PinCheckpoint() }

// PinCheckpoint pins the suspension cursor to the channel's most recently
// observed event (LastSeenEventID), without requiring the caller to hold a
// specific Event value.
//
// Callers that need to pin a *specific* event — in particular, one already
// dispatched some time ago, possibly with further events dispatched (and
// LastSeenEventID advanced) since — must capture that event's own Seq
// synchronously in the On() listener that first observes it (Event.HasSeq /
// Event.Seq, or Event.PinCheckpoint() itself) and later call
// PinCheckpointAt(seq) with that captured value instead of this method. This
// method reads whatever LastSeenEventID happens to be *right now*, which is
// wrong for a decision deferred past any buffering (e.g. a
// harness.CheckpointPinner invoked from consumeLoop only after a StreamPart
// has crossed the adapter's buffered parts channel) — see each bridge
// adapter's session.go PinCheckpoint, which records finish-step's Seq at
// dispatch time for exactly this reason and does not call this method.
func (c *Channel) PinCheckpoint() (release func()) {
	c.mu.Lock()
	seq := c.lastSeen
	c.mu.Unlock()
	return c.PinCheckpointAt(seq)
}

// PinCheckpointAt pins the suspension cursor to an explicit event seq,
// typically one captured earlier (see PinCheckpoint's doc). Mirrors
// Event.PinCheckpoint's pinning semantics: last pin wins, and the returned
// release only clears the cursor if no newer pin has replaced it.
func (c *Channel) PinCheckpointAt(seq float64) (release func()) {
	pin := &pinnedCursor{eventID: seq}
	c.mu.Lock()
	c.pinned = pin
	c.mu.Unlock()
	return func() {
		c.mu.Lock()
		if c.pinned == pin {
			c.pinned = nil
		}
		c.mu.Unlock()
	}
}

type pinnedCursor struct{ eventID float64 }

// CheckpointRecorder records a checkpoint-worthy bridge event's own Seq as it
// is dispatched — synchronously, in the same On() listener callback that
// first observes it — so a caller can later pin the channel's suspension
// cursor to that historical point even after further events have advanced
// the channel's live cursor in the meantime.
//
// This exists because a harness.CheckpointPinner (e.g. run_prompt.go's
// pendingStopBoundary) is invoked only after its corresponding StreamPart has
// crossed the adapter's buffered parts channel — by which point
// Channel.PinCheckpoint's "current" LastSeenEventID may already have moved
// past the event actually being decided on. Record must be called from the
// On() listener itself (before the event is forwarded through any
// buffering); Pin must be called later, once a caller decides it actually
// wants to pin. Safe for concurrent use.
type CheckpointRecorder struct {
	ch *Channel

	mu  sync.Mutex
	seq float64
	has bool
}

// NewCheckpointRecorder returns a recorder bound to ch.
func NewCheckpointRecorder(ch *Channel) *CheckpointRecorder {
	return &CheckpointRecorder{ch: ch}
}

// Record captures e's own Seq, overwriting any previously recorded value.
// A no-op for events without a seq (e.g. control frames).
func (r *CheckpointRecorder) Record(e Event) {
	if !e.HasSeq {
		return
	}
	r.mu.Lock()
	r.seq, r.has = e.Seq, true
	r.mu.Unlock()
}

// Pin pins the channel's suspension cursor to the most recently recorded
// Seq — the historical point Record last captured, not whatever the channel's
// live cursor has advanced to since. Falls back to Channel.PinCheckpoint
// (the current cursor) if Record was never called. Mirrors TS
// `pinSandboxChannelEventCheckpoint`, whose per-event symbol is attached at
// decode time for the same reason this records at dispatch time.
func (r *CheckpointRecorder) Pin() (release func()) {
	r.mu.Lock()
	seq, has := r.seq, r.has
	r.mu.Unlock()
	if !has {
		return r.ch.PinCheckpoint()
	}
	return r.ch.PinCheckpointAt(seq)
}

type listener struct{ fn func(Event) }

type bufferedEvent struct {
	ev        Event
	listeners []*listener // nil: resolve at delivery time
}

type reconnectHandler struct{ fn func() }

// pendingSend is a frame queued while disconnected, with its optional
// SendOptions.OnSent notification. Mirrors TS `PendingSend`.
type pendingSend struct {
	data      []byte
	onSent    func()
	onWritten func(chanseam.WriteInfo)
}

// SendOptions tunes one SendWithOptions call. Mirrors the TS
// `send(message, {onSent, queueIfDisconnected})` options.
type SendOptions struct {
	// OnSent runs once the frame has been handed to the socket (not after
	// the bridge acknowledged it). For a frame flushed after a reconnect it
	// runs after the OnReconnect handlers of that connection. It never runs
	// for a frame that was discarded.
	OnSent func()
	// QueueIfDisconnected controls what happens to a frame sent while the
	// channel is disconnected (nil means true): queue it and flush it after
	// the next reconnect, or discard it when the caller owns reconnect
	// replay (false).
	QueueIfDisconnected *bool
	// onWritten is the internal write record (see pkg/harness/internal/chanseam):
	// not part of the public API.
	onWritten func(chanseam.WriteInfo)
}

type cancelHandle struct{ cancel context.CancelCauseFunc }

// ErrChannelAborted is the abort reason used when the channel tears down an
// in-flight connection attempt.
var ErrChannelAborted = errors.New("SandboxChannel connection aborted")

// errReconnectDeadline is the cause of an exhausted reconnect budget.
var errReconnectDeadline = errors.New("Reconnect deadline expired") //nolint:staticcheck // matches TS SDK's exact error text

// Channel is the host-side typed wrapper around the bridge connection (TS
// `SandboxChannel`).
//
// It buffers inbound frames in arrival order while listeners attach, so
// callers neither miss nor reorder early frames; registering a listener
// replays the ordered buffered prefix. Buffered events of a type nobody
// listens to are set aside after SelectiveFlushGrace so they cannot block
// subscribed types indefinitely (7115a3f); they are replayed when a listener
// for their type registers. Listeners are never invoked concurrently, but may
// run on any goroutine (the dispatch goroutine, or the goroutine registering a
// listener). Inbound processing is serialized, so a close that follows the
// final frame is handled after that frame is dispatched.
//
// The channel survives transient disconnects: the bridge keeps running and
// logs events under a monotonic seq; on an unexpected drop the channel calls
// Connect again with backoff and sends `resume{lastSeenEventId}` so the
// bridge replays everything newer. OnClose fires only after a host-initiated
// close, a suspend, or once the reconnect budget is exhausted.
type Channel struct {
	connect      ConnectFunc
	decode       func([]byte) (OutboundMessage, *float64, error)
	onDebug      func(ChannelDebugEvent)
	onDiagnostic func(OutboundMessage)
	onBridgeErr  func(*harness.ErrorPart)
	maxElapsed   time.Duration
	initialDelay time.Duration
	maxDelay     time.Duration
	grace        time.Duration
	keepAlive    time.Duration // <= 0: heartbeat disabled
	// newTicker makes a connection's heartbeat ticker (nil: time.NewTicker);
	// tickSettled, when set, runs after each tick has been handled. Tests
	// only: they drive the heartbeat tick by tick instead of waiting for it.
	newTicker   func(time.Duration) (<-chan time.Time, func())
	tickSettled func()

	runners runnerPool // runner goroutines of guard (stopped when the channel ends)

	staleFrames atomic.Int64 // frames dropped as another turn's (NoteStaleFrame)
	turnDrain   TurnDrain    // the owed terminal frame of a cancelled turn

	mu sync.Mutex
	// listeners
	listeners      map[string][]*listener
	listenerTypes  []string
	buffered       []*bufferedEvent
	bufferedByType map[string][]Event
	attachDepth    int
	flushing       bool
	reqTypes       []string
	reqOrdered     bool
	reqSelective   bool
	selScheduled   bool
	selTimer       *time.Timer
	// lifecycle
	closeHandlers     []*closeHandler
	reconnectHandlers []*reconnectHandler
	// connGen counts the connections published (guarded by mu).
	connGen uint64
	// faults are caller faults recorded while sendMu was held; flushFaults
	// reports them after it is released (guarded by faultMu).
	faultMu        sync.Mutex
	faults         []error
	ws             Conn
	connected      bool
	closing        bool
	suspended      bool
	terminal       bool
	pinned         *pinnedCursor
	lastSeen       float64
	pendingSends   []pendingSend
	activeConnect  *cancelHandle
	stopKeepAlive  func() // stops the current connection's heartbeat
	reconnectAbort *cancelHandle
	done           chan struct{}

	sendMu sync.Mutex

	qmu      sync.Mutex
	queue    []func()
	qRunning bool
}

// NewChannel creates an unopened channel.
func NewChannel(opts ChannelOptions) *Channel {
	c := &Channel{
		connect:        opts.Connect,
		decode:         opts.Decode,
		onDebug:        opts.OnDebug,
		onDiagnostic:   opts.OnDiagnostic,
		onBridgeErr:    opts.OnBridgeError,
		maxElapsed:     opts.Reconnect.MaxElapsed,
		initialDelay:   opts.Reconnect.InitialDelay,
		maxDelay:       opts.Reconnect.MaxDelay,
		grace:          opts.SelectiveFlushGrace,
		listeners:      map[string][]*listener{},
		bufferedByType: map[string][]Event{},
		lastSeen:       opts.InitialLastSeenEventID,
		done:           make(chan struct{}),
	}
	runtime.SetFinalizer(c, func(c *Channel) { c.runners.stop() })
	if c.decode == nil {
		c.decode = DecodeOutbound
	}
	if c.maxElapsed <= 0 {
		c.maxElapsed = 30 * time.Second
	}
	if c.initialDelay <= 0 {
		c.initialDelay = 50 * time.Millisecond
	}
	if c.maxDelay <= 0 {
		c.maxDelay = 2 * time.Second
	}
	if c.grace <= 0 {
		c.grace = DefaultSelectiveFlushGrace
	}
	c.keepAlive = opts.KeepAlive
	if c.keepAlive == 0 {
		c.keepAlive = DefaultKeepAlive
	} else if c.keepAlive < 0 {
		c.keepAlive = 0
	}
	return c
}

// LastSeenEventID is the highest bridge event seq observed. Persist it so a
// future process can seed InitialLastSeenEventID and attach.
func (c *Channel) LastSeenEventID() float64 {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.lastSeen
}

// TurnDrain is the channel's owed-terminal record for sessions whose frames
// carry no turn id (one bridge stream has at most one cancelled turn in flight).
func (c *Channel) TurnDrain() *TurnDrain { return &c.turnDrain }

// NoteStaleFrame counts one frame a session dropped because it belongs to an
// earlier turn or connection (see StaleFrames).
func (c *Channel) NoteStaleFrame() { c.staleFrames.Add(1) }

// StaleFrames is the number of frames sessions dropped on this channel because
// they were tied to an earlier turn (by startId or by seq) instead of the live
// one. A dropped frame is never forwarded and never settles a turn.
func (c *Channel) StaleFrames() int64 { return c.staleFrames.Load() }

// KeepAlive returns the channel's resolved heartbeat interval (the default
// filled in; zero or negative means disabled). Test-only, like
// ReconnectOptions.
func (c *Channel) KeepAlive() time.Duration { return c.keepAlive }

// ReconnectOptions returns the channel's resolved reconnect budget/backoff
// (defaults filled in by NewChannel). Test-only: exists so adapter tests can
// assert that the identical `reconnect` configuration a caller passed is
// reused, unchanged, across a spawn and a later attach/reattach — the Go
// equivalent of the TS test doubles' `channelMocks.reconnects` /
// `harnessUtilsMocks.channels[...].options.reconnect` capture, which Go's
// real (non-mock) Channel does not otherwise expose.
func (c *Channel) ReconnectOptions() ReconnectOptions {
	return ReconnectOptions{MaxElapsed: c.maxElapsed, InitialDelay: c.initialDelay, MaxDelay: c.maxDelay}
}

// Open establishes the initial connection with a single attempt; startup
// failures are returned so the caller can fail cleanly. Reconnect retries
// apply only to drops after a successful Open. With resume, the channel sends
// `resume{lastSeenEventId}` right after connecting so a bridge that is
// already mid-session replays everything past the seeded cursor.
func (c *Channel) Open(ctx context.Context, resume bool) error {
	c.mu.Lock()
	if c.terminal {
		c.mu.Unlock()
		return errors.New("SandboxChannel: cannot open a closed channel.") //nolint:staticcheck // matches TS SDK's exact error text
	}
	connectCtx, cancel := context.WithCancelCause(ctx)
	handle := &cancelHandle{cancel: cancel}
	c.activeConnect = handle
	c.mu.Unlock()

	conn, err := c.connectOnce(WithConnectReason(connectCtx, ConnectReasonOpen))
	if err == nil && conn != nil {
		conn = &onceConn{Conn: conn} // its Close runs once per connection
	}

	c.mu.Lock()
	if c.activeConnect == handle {
		c.activeConnect = nil
	}
	if err != nil {
		c.mu.Unlock()
		cancel(nil)
		return err
	}
	if c.terminal || c.closing {
		// Close / Suspend / BeginClose ran between the connect succeeding and
		// here: it did not see this socket, so close it and fail Open instead
		// of wiring a reader onto a channel that has already ended.
		c.mu.Unlock()
		cancel(nil)
		c.closeConn(conn)
		return errors.New("SandboxChannel: closed while opening.") //nolint:staticcheck // matches the TS SDK's error style
	}
	c.ws = conn
	c.connGen++
	c.connected = true
	c.wire(conn)
	var seed = c.lastSeen
	c.mu.Unlock()
	cancel(nil)

	if resume {
		c.rawSend(mustMarshalInbound(ResumeCommand{LastSeenEventID: seed}))
	}
	// Matches TS `open()`: pendingSends is only flushed by reconnectLoop, never
	// here. A Send() issued before Open() completes stays queued until the
	// first reconnect (a quirk inherited from TS, not fixed here per the 1:1
	// parity rule).
	return nil
}

// On registers a listener for one frame type and returns its unsubscribe
// function. Frames of that type already buffered in order are delivered
// before On returns unless another goroutine is delivering (then that
// goroutine delivers them, still in order).
func (c *Channel) On(frameType string, fn func(Event)) (unsubscribe func()) {
	l := &listener{fn: fn}
	c.mu.Lock()
	if _, ok := c.listeners[frameType]; !ok {
		c.listenerTypes = append(c.listenerTypes, frameType)
	}
	c.listeners[frameType] = append(c.listeners[frameType], l)
	c.captureBufferedListeners(frameType)
	attaching := c.attachDepth > 0
	c.mu.Unlock()

	unsubscribe = func() {
		c.mu.Lock()
		defer c.mu.Unlock()
		set := c.listeners[frameType]
		for i, v := range set {
			if v == l {
				c.listeners[frameType] = append(set[:i:i], set[i+1:]...)
				return
			}
		}
	}
	if attaching {
		return unsubscribe
	}
	c.drain([]string{frameType}, true, false)
	c.scheduleSelectiveFlush(true)
	return unsubscribe
}

// BeginListenerAttachment holds buffered delivery while a related set of
// listeners is registered, including across asynchronous work. Call the
// returned function when registration is complete: buffered events are then
// replayed in arrival order. Mirrors TS `beginListenerAttachment`.
func (c *Channel) BeginListenerAttachment() (finish func()) {
	c.mu.Lock()
	c.attachDepth++
	c.mu.Unlock()
	var once sync.Once
	return func() {
		once.Do(func() {
			c.mu.Lock()
			c.attachDepth--
			if c.attachDepth > 0 {
				c.mu.Unlock()
				return
			}
			types := append([]string(nil), c.listenerTypes...)
			c.mu.Unlock()
			c.drain(types, true, false)
			c.scheduleSelectiveFlush(false)
		})
	}
}

// OnClose registers a handler for the terminal close. Code/reason: 1000
// "closed" (Close), 1000 "suspended" (Suspend), 1006 "reconnect failed", or
// the socket's close after BeginClose.
func (c *Channel) OnClose(handler func(code int, reason string)) (unsubscribe func()) {
	h := &closeHandler{fn: handler}
	c.mu.Lock()
	c.closeHandlers = append(c.closeHandlers, h)
	c.mu.Unlock()
	return func() {
		c.mu.Lock()
		defer c.mu.Unlock()
		for i, v := range c.closeHandlers {
			if v == h {
				c.closeHandlers = append(c.closeHandlers[:i:i], c.closeHandlers[i+1:]...)
				return
			}
		}
	}
}

// CloseHandlerCount returns how many OnClose handlers are registered.
// Test-only: lifecycle tests assert that a finished turn removed its handler.
func (c *Channel) CloseHandlerCount() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.closeHandlers)
}

// closeHandler is one OnClose registration (a pointer, so it can be removed).
type closeHandler struct{ fn func(code int, reason string) }

// OnReconnect registers a handler run after each successful reconnect (after
// the resume frame and queued sends went out). Returns an unsubscribe func.
func (c *Channel) OnReconnect(handler func()) (unsubscribe func()) {
	h := &reconnectHandler{fn: handler}
	c.mu.Lock()
	c.reconnectHandlers = append(c.reconnectHandlers, h)
	c.mu.Unlock()
	return func() {
		c.mu.Lock()
		defer c.mu.Unlock()
		for i, v := range c.reconnectHandlers {
			if v == h {
				c.reconnectHandlers = append(c.reconnectHandlers[:i:i], c.reconnectHandlers[i+1:]...)
				return
			}
		}
	}
}

// Send serializes and sends a host->bridge frame. While disconnected the
// frame is queued and flushed after the next reconnect. It fails only once
// the channel is closed.
func (c *Channel) Send(cmd InboundCommand) error {
	return c.SendWithOptions(cmd, SendOptions{})
}

// SendWithOptions is Send with per-frame options: an OnSent notification
// and whether a frame sent while disconnected is queued (the default) or
// discarded because the caller replays it after a reconnect.
func (c *Channel) SendWithOptions(cmd InboundCommand, opts SendOptions) error {
	c.mu.Lock()
	terminal := c.terminal
	c.mu.Unlock()
	if terminal {
		return fmt.Errorf("SandboxChannel: cannot send %s — channel is closed.", cmd.FrameType()) //nolint:staticcheck // matches TS SDK's exact error text
	}
	data, err := MarshalInbound(cmd)
	if err != nil {
		return err
	}
	queue := opts.QueueIfDisconnected == nil || *opts.QueueIfDisconnected
	sent := c.rawSendFrame(pendingSend{data: data, onSent: opts.OnSent, onWritten: opts.onWritten}, queue)
	if f := chanseam.AfterWrite.Get(); f != nil {
		f()
	}
	if sent && opts.OnSent != nil {
		c.safe(opts.OnSent)
	}
	return nil
}

func init() {
	chanseam.SendWithWriteInfo = func(ch any, cmd any, onWritten func(chanseam.WriteInfo)) error {
		return ch.(*Channel).SendWithOptions(cmd.(InboundCommand), SendOptions{onWritten: onWritten})
	}
	chanseam.ConnectionGeneration = func(ch any) uint64 { return ch.(*Channel).connectionGeneration() }
}

// BeginClose marks that the host is tearing the session down: the next
// socket close is terminal rather than triggering a reconnect. Call it before
// sending `stop` / `destroy`.
func (c *Channel) BeginClose() {
	c.mu.Lock()
	c.closing = true
	c.stopKeepAliveLocked()
	c.mu.Unlock()
	c.abortActiveConnect()
}

// Close closes the channel (terminal; OnClose fires with 1000 "closed").
func (c *Channel) Close() {
	c.mu.Lock()
	if c.terminal {
		c.mu.Unlock()
		return
	}
	c.closing = true
	c.stopKeepAliveLocked()
	conn := c.ws
	c.mu.Unlock()
	c.abortActiveConnect()
	c.enqueue(func() { c.finalizeClose(1000, CloseReasonClosed) })
	if conn != nil {
		c.closeConn(conn)
	}
}

// Suspend gracefully suspends at a slice boundary: inbound frames are
// ignored from now on (the cursor freezes at the last delivered event),
// frames already queued are dispatched, then the socket closes and OnClose
// fires with reason "suspended". The returned channel yields the final
// cursor: the pinned checkpoint if one is set, else LastSeenEventID. The
// bridge keeps the turn running and replays the tail to the next process.
// The result is delivered asynchronously, so Suspend may be called from a
// listener.
func (c *Channel) Suspend() <-chan float64 {
	result := make(chan float64, 1)
	c.mu.Lock()
	pinned := c.pinned
	cursor := func() float64 {
		if pinned != nil {
			return pinned.eventID
		}
		return c.lastSeen
	}
	if c.terminal {
		result <- cursor()
		c.mu.Unlock()
		return result
	}
	c.suspended = true
	c.closing = true
	c.stopKeepAliveLocked()
	var once sync.Once
	c.closeHandlers = append(c.closeHandlers, &closeHandler{fn: func(int, string) {
		once.Do(func() {
			c.mu.Lock()
			v := cursor()
			c.mu.Unlock()
			result <- v
		})
	}})
	c.mu.Unlock()
	c.abortActiveConnect()
	c.enqueue(func() {
		c.mu.Lock()
		conn := c.ws
		c.mu.Unlock()
		if conn != nil {
			// The bridge reads the reason to tell a suspend from a drop, so a
			// --host-disconnect-timeout-ms bridge does not abort the
			// suspended turn (TS `ws.close(1000, 'suspended')`, a54f0fd8c6).
			if rc, ok := underlyingConn(conn).(reasonCloser); ok {
				c.closeConnWithReason(conn, rc, 1000, CloseReasonSuspended)
			} else {
				c.closeConn(conn)
			}
		}
		c.finalizeClose(1000, CloseReasonSuspended)
	})
	return result
}

// IsClosed reports whether the channel is terminally closed.
func (c *Channel) IsClosed() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.terminal
}

// Done is closed once the channel is terminally closed.
func (c *Channel) Done() <-chan struct{} { return c.done }

// ─── internals ─────────────────────────────────────────────────────────

// wire starts the reader for conn and its heartbeat. c.mu must be held.
func (c *Channel) wire(conn Conn) {
	// The reader and the heartbeat both report a drop; only the first counts
	// (TS onDrop's `dropped` guard), so a heartbeat termination does not start
	// a second reconnect loop when the closed socket's read then fails.
	var dropped atomic.Bool
	done := make(chan struct{})
	var stopOnce sync.Once
	stop := func() { stopOnce.Do(func() { close(done) }) }
	drop := func(code int, reason string) {
		if dropped.Swap(true) {
			return
		}
		stop()
		c.onDrop(conn, code, reason)
	}
	c.stopKeepAliveLocked()
	c.startKeepAlive(conn, done, func() {
		c.closeConn(conn)
		drop(1006, "heartbeat timeout")
	})
	c.stopKeepAlive = stop
	// A Receive that panics or ends this goroutine (runtime.Goexit) is a failed
	// read: the socket is dropped and the fault is reported once (round 118: it
	// ended the process). The drop of a faulted run is published by done, after
	// the fault is reported (round 120).
	guard.Go("Conn.Receive", func() {
		for {
			data, err := conn.Receive()
			if err != nil {
				code, reason := 1006, "socket error"
				var ce *CloseError
				if errors.As(err, &ce) {
					code, reason = ce.Code, ce.Reason
				}
				drop(code, reason)
				return
			}
			c.mu.Lock()
			suspended := c.suspended
			c.mu.Unlock()
			if suspended {
				continue
			}
			c.enqueue(func() { c.handleIncoming(data) })
		}
	}, func(f *guard.Fault) {
		if f != nil {
			c.reportFault(faultErr("Conn.Receive", f))
			drop(1006, "socket error")
		}
	})
}

// stopKeepAliveLocked stops the current heartbeat. c.mu must be held.
func (c *Channel) stopKeepAliveLocked() {
	if c.stopKeepAlive != nil {
		c.stopKeepAlive()
		c.stopKeepAlive = nil
	}
}

// heartbeatConn is a Conn that can send WebSocket pings and report how many
// bytes it has read from the network (TS `ws.ping()` and the underlying
// socket's `bytesRead`). A pong is inbound bytes, so counting bytes covers
// both the pong and a frame still in transit.
type heartbeatConn interface {
	Ping() error
	BytesRead() int64
}

// startKeepAlive pings conn every c.keepAlive. A peer that stays silent for
// two unanswered pings, with no inbound bytes either, is reported through
// onTimeout (TS SandboxChannel.keepalive). Closing done stops the heartbeat.
func (c *Channel) startKeepAlive(conn Conn, done <-chan struct{}, onTimeout func()) {
	hb, ok := underlyingConn(conn).(heartbeatConn)
	if !ok || c.keepAlive <= 0 {
		return
	}
	var ticks <-chan time.Time
	var stopTicker func()
	if c.newTicker != nil {
		ticks, stopTicker = c.newTicker(c.keepAlive)
	} else {
		ticker := time.NewTicker(c.keepAlive)
		ticks, stopTicker = ticker.C, ticker.Stop
	}
	afterTick := c.tickSettled
	// A Ping / BytesRead that panics or ends this goroutine ends the heartbeat
	// like a failed ping: the socket is dropped (round 118). done reports the
	// fault, then drops (round 120).
	guard.Go("Conn heartbeat (Ping / BytesRead)", func() {
		defer stopTicker()
		unanswered := 0
		lastBytes := hb.BytesRead()
		// handle runs one tick and reports whether the heartbeat is over.
		handle := func() (over bool) {
			if afterTick != nil {
				defer afterTick()
			}
			if !connIsOpen(conn) {
				return false
			}
			// Pongs queue behind a large frame still transferring on a slow
			// link, so inbound bytes also count as a sign of life. Ending a
			// progressing transfer would only make the bridge replay the same
			// frame (TS 3334b4d34b).
			if n := hb.BytesRead(); n != lastBytes {
				lastBytes = n
				unanswered = 0
			}
			if unanswered >= 2 {
				onTimeout()
				return true
			}
			unanswered++
			if err := hb.Ping(); err != nil {
				onTimeout()
				return true
			}
			return false
		}
		for {
			select {
			case <-done:
				return
			case <-ticks:
			}
			if handle() {
				return
			}
		}
	}, func(f *guard.Fault) {
		if f != nil {
			c.reportFault(faultErr("Conn heartbeat (Ping / BytesRead)", f))
			onTimeout()
		}
	})
}

func (c *Channel) onDrop(conn Conn, code int, reason string) {
	c.mu.Lock()
	if conn != c.ws {
		c.mu.Unlock()
		return
	}
	c.connected = false
	closing := c.closing
	c.mu.Unlock()
	// A failed read ends this socket for good; release it so a transport that
	// keeps the descriptor open after a protocol or read error (x/net reports
	// every close as EOF without closing the TCP connection) cannot leak one
	// connection per reconnect. Close is idempotent.
	c.closeConn(conn)
	if closing {
		c.enqueue(func() { c.finalizeClose(code, reason) })
	} else {
		c.enqueue(c.reconnectLoop)
	}
}

func (c *Channel) reconnectLoop() {
	c.mu.Lock()
	if c.connected && c.ws != nil {
		// An earlier loop already reconnected after this drop was queued.
		c.mu.Unlock()
		return
	}
	if c.terminal || c.closing {
		c.mu.Unlock()
		return
	}
	rctx, rcancel := context.WithCancelCause(context.Background())
	rhandle := &cancelHandle{cancel: rcancel}
	c.reconnectAbort = rhandle
	c.mu.Unlock()
	defer func() {
		c.mu.Lock()
		if c.reconnectAbort == rhandle {
			c.reconnectAbort = nil
		}
		c.mu.Unlock()
		rcancel(nil)
	}()

	deadline := time.Now().Add(c.maxElapsed)
	attempt := 0
	delay := c.initialDelay
	for {
		if c.stopping() {
			return
		}
		remaining := time.Until(deadline)
		if remaining <= 0 {
			c.failReconnect(attempt, errReconnectDeadline)
			return
		}
		attempt++
		c.debug(ChannelDebugEvent{Event: DebugReconnectAttempt, Attempt: attempt, LastSeenEventID: c.LastSeenEventID()})

		actx, acancel := context.WithCancelCause(rctx)
		ahandle := &cancelHandle{cancel: acancel}
		timer := time.AfterFunc(remaining, func() { acancel(errReconnectDeadline) })
		c.mu.Lock()
		c.activeConnect = ahandle
		c.mu.Unlock()

		conn, err := c.connectOnce(WithConnectReason(actx, ConnectReasonReconnect))
		if err == nil && conn != nil {
			conn = &onceConn{Conn: conn} // its Close runs once per connection
		}

		timer.Stop()
		if err == nil {
			// Hold sendMu from the moment the socket is published until the
			// queue is flushed, so a concurrent Send cannot overtake the
			// resume or the frames queued while disconnected (TS runs this
			// synchronously).
			c.sendMu.Lock()
		}
		c.mu.Lock()
		if c.activeConnect == ahandle {
			c.activeConnect = nil
		}
		if err == nil {
			if c.terminal || c.closing {
				c.mu.Unlock()
				c.sendMu.Unlock()
				c.flushFaults()
				acancel(nil)
				c.closeConn(conn)
				return
			}
			c.ws = conn
			c.connGen++
			c.connected = true
			c.wire(conn)
			seed := c.lastSeen
			c.mu.Unlock()
			acancel(nil)
			// Replay everything not yet seen, then flush frames produced while
			// disconnected.
			var failed Conn
			if connIsOpen(conn) {
				if err = c.sendConn(conn, mustMarshalInbound(ResumeCommand{LastSeenEventID: seed})); err != nil {
					markConnClosed(conn)
					failed = conn
				}
			}
			var flushed []func()
			if failed == nil {
				failed, flushed = c.flushPendingLocked()
			}
			c.sendMu.Unlock()
			c.flushFaults()
			if failed == nil {
				c.mu.Lock()
				handlers := append([]*reconnectHandler(nil), c.reconnectHandlers...)
				c.mu.Unlock()
				for _, h := range handlers {
					c.safe(h.fn)
				}
				// TS queues each flushed frame's onSent as a microtask, so
				// they run after the synchronous reconnect handlers.
				c.runOnSent(flushed)
				c.debug(ChannelDebugEvent{Event: DebugReconnected, Attempt: attempt, LastSeenEventID: c.LastSeenEventID()})
				return
			}
			c.runOnSent(flushed)
			// A write failed during the flush: like a TS flush that throws,
			// this attempt failed. The unsent frames stay queued for the next
			// connection; the failed socket is retired before it is closed so
			// its reader does not start a second reconnect loop.
			c.mu.Lock()
			if c.ws == failed {
				c.ws = nil
				c.connected = false
			}
			c.mu.Unlock()
			c.closeConn(failed)
			if err == nil {
				err = errReconnectFlush
			}
		} else {
			c.mu.Unlock()
		}
		acancel(nil)
		if c.stopping() || rctx.Err() != nil {
			return
		}
		remainingAfter := time.Until(deadline)
		if remainingAfter <= 0 {
			c.failReconnect(attempt, err)
			return
		}
		Sleep(rctx, min(delay, remainingAfter))
		delay = min(time.Duration(float64(delay)*1.5), c.maxDelay)
	}
}

func (c *Channel) stopping() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.terminal || c.closing
}

// connectOnce runs ConnectFunc bounded by ctx. A connection that arrives
// after ctx was aborted is closed. Connect is the caller's: it runs isolated
// (a panic or runtime.Goexit is the error Open returns), and when ctx ends first
// the call is abandoned and the connection it returns later is closed by the
// call itself.
func (c *Channel) connectOnce(ctx context.Context) (Conn, error) {
	if ctx.Err() != nil {
		return nil, context.Cause(ctx)
	}
	var mu sync.Mutex
	var conn Conn
	var err error
	finished, abandoned := false, false
	// A fault of Connect after the open gave up has no waiter: it goes to the
	// channel's error route (late is called once, on the helper goroutine).
	f := guard.CallIsolated(ctx, "connect", func() {
		cn, cerr := c.connect(ctx)
		mu.Lock()
		if abandoned {
			mu.Unlock()
			if cn != nil {
				c.closeConn(cn) // arrived after the open gave up
			}
			return
		}
		conn, err, finished = cn, cerr, true
		mu.Unlock()
	}, func(lf *guard.Fault) { c.reportFault(faultErr("connect", lf)) })
	mu.Lock()
	if f != nil && !finished {
		abandoned = true // ctx ended first, or Connect faulted
	}
	cn, cerr, fin := conn, err, finished
	mu.Unlock()
	if f != nil && f.Kind != guard.Canceled {
		return nil, faultErr("connect", f)
	}
	if ctx.Err() != nil {
		if fin && cn != nil {
			c.closeConn(cn)
		}
		return nil, context.Cause(ctx)
	}
	if f != nil { // canceled by something other than ctx: cannot happen (ctx is the only stop)
		return nil, faultErr("connect", f)
	}
	if cerr == nil && cn == nil {
		return nil, errors.New("SandboxChannel: connect returned no connection")
	}
	return cn, cerr
}

func (c *Channel) abortActiveConnect() {
	c.mu.Lock()
	active := c.activeConnect
	c.activeConnect = nil
	reconnect := c.reconnectAbort
	c.mu.Unlock()
	if active != nil {
		active.cancel(ErrChannelAborted)
	}
	if reconnect != nil {
		reconnect.cancel(ErrChannelAborted)
	}
}

func (c *Channel) failReconnect(attempts int, cause error) {
	c.finalizeClose(1006, CloseReasonReconnectFailed)
	c.debug(ChannelDebugEvent{Event: DebugReconnectFailed, Attempts: attempts, LastSeenEventID: c.LastSeenEventID(), Cause: cause})
}

// errReconnectFlush is the reconnect failure cause when a queued frame could
// not be written to the new socket.
var errReconnectFlush = errors.New("SandboxChannel: could not flush queued frames after reconnecting")

func (c *Channel) debug(ev ChannelDebugEvent) {
	if c.onDebug != nil {
		c.safe(func() { c.onDebug(ev) })
	}
}

// rawSend mirrors TS `rawSend` (2c12e256d2): a frame is written only while
// the channel is connected and the socket is still open; otherwise it is
// queued and flushed in order after the next reconnect. A socket whose peer
// already closed it (TS readyState CLOSING/CLOSED before the close event)
// therefore queues instead of losing the frame. A write that fails marks the
// socket closed, requeues the frame and closes the socket, so the reader
// sees the drop and reconnects (TS `ws` destroys a socket whose write
// failed); the frame goes out again after the resume.
func (c *Channel) rawSend(data []byte) {
	c.rawSendFrame(pendingSend{data: data}, true)
}

// rawSendFrame is rawSend for one frame with its OnSent callback. With
// queue false (TS `queueIfDisconnected: false`) a frame that cannot be
// written now is discarded instead of queued. It reports whether the frame
// was written; the caller then runs its OnSent (queued frames run theirs
// when they are flushed).
func (c *Channel) rawSendFrame(frame pendingSend, queue bool) bool {
	c.sendMu.Lock()
	sent, failed := c.rawSendLocked(frame, queue)
	if failed != nil {
		// The failed socket is unusable from here on, under the lock: a sender
		// that takes sendMu next queues its frame (as it did while the close
		// ran under the lock). A custom Conn has no open-state check of its own,
		// so without this a second frame would be written to a socket that is
		// about to be closed and lost. c.ws stays: the reader's drop of this
		// socket starts the reconnect only for the current socket.
		c.mu.Lock()
		if c.ws == failed {
			c.connected = false
		}
		c.mu.Unlock()
	}
	c.sendMu.Unlock()
	if failed != nil {
		// after the unlock: Conn.Close is caller code, and a fault of it goes to
		// OnBridgeError, which may send
		c.closeConn(failed)
	}
	c.flushFaults()
	return sent
}

// deferFault records a caller fault found while c.sendMu is held.
func (c *Channel) deferFault(err error) {
	c.faultMu.Lock()
	c.faults = append(c.faults, err)
	c.faultMu.Unlock()
}

// flushFaults reports the faults recorded under c.sendMu; call it after the
// lock is released (an OnBridgeError that sends would deadlock on it).
func (c *Channel) flushFaults() {
	c.faultMu.Lock()
	faults := c.faults
	c.faults = nil
	c.faultMu.Unlock()
	for _, err := range faults {
		c.reportFault(err)
	}
}

// rawSendLocked is rawSendFrame with c.sendMu held. It reports whether the
// frame was written and returns the socket whose write failed (to be closed
// by the caller), or nil.
func (c *Channel) rawSendLocked(frame pendingSend, queue bool) (sent bool, failed Conn) {
	c.mu.Lock()
	conn := c.ws
	gen := c.connGen
	if !c.connected || conn == nil || !connIsOpen(conn) {
		if queue {
			c.pendingSends = append(c.pendingSends, frame)
		}
		c.mu.Unlock()
		if queue {
			c.written(frame, chanseam.WriteInfo{Queued: true})
		}
		return false, nil
	}
	c.mu.Unlock()
	if err := c.sendConn(conn, frame.data); err != nil {
		markConnClosed(conn)
		if queue {
			c.mu.Lock()
			c.pendingSends = append(c.pendingSends, frame)
			c.mu.Unlock()
			c.written(frame, chanseam.WriteInfo{Queued: true})
		}
		return false, conn
	}
	c.written(frame, chanseam.WriteInfo{Generation: gen})
	return true, nil
}

// written reports where a frame went to its OnWritten (c.sendMu held).
func (c *Channel) written(frame pendingSend, info chanseam.WriteInfo) {
	if frame.onWritten != nil {
		// c.sendMu is held: the fault is recorded now and reported after the lock
		// is released (a callback that sends would deadlock on it).
		if gerr := c.guard("a callback", func() { frame.onWritten(info) }); gerr != nil {
			c.deferFault(gerr)
		}
	}
}

// connectionGeneration is the number of connections the channel has published
// (Open and every reconnect): the generation the write record reports.
func (c *Channel) connectionGeneration() uint64 {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.connGen
}

// flushPendingLocked mirrors TS `flushPending`: it sends the queued frames
// one at a time while the socket stays open and removes only the frames it
// sent, so frames left when the socket stops being open (or a write fails)
// stay queued, in order. c.sendMu must be held, c.mu must not. It returns
// the socket whose write failed (to be closed by the caller), or nil, and
// the OnSent callbacks of the frames it wrote, in order.
func (c *Channel) flushPendingLocked() (failed Conn, onSent []func()) {
	for {
		c.mu.Lock()
		conn := c.ws
		gen := c.connGen
		if !c.connected || conn == nil || !connIsOpen(conn) || len(c.pendingSends) == 0 {
			c.mu.Unlock()
			return nil, onSent
		}
		frame := c.pendingSends[0]
		c.mu.Unlock()
		if err := c.sendConn(conn, frame.data); err != nil {
			markConnClosed(conn)
			return conn, onSent
		}
		c.written(frame, chanseam.WriteInfo{Generation: gen})
		if frame.onSent != nil {
			onSent = append(onSent, frame.onSent)
		}
		c.mu.Lock()
		// Only this goroutine (holding sendMu) removes from the front.
		c.pendingSends = c.pendingSends[1:]
		if len(c.pendingSends) == 0 {
			c.pendingSends = nil
		}
		c.mu.Unlock()
	}
}

func (c *Channel) runOnSent(fns []func()) {
	for _, fn := range fns {
		c.safe(fn)
	}
}

// openStateConn is implemented by sockets that know whether they are still
// open (wsConn). A Conn without it counts as open while the channel is
// connected, as before.
type openStateConn interface {
	isOpen() bool
	markClosed()
}

func connIsOpen(conn Conn) bool {
	if o, ok := underlyingConn(conn).(openStateConn); ok {
		return o.isOpen()
	}
	return true
}

func markConnClosed(conn Conn) {
	if o, ok := underlyingConn(conn).(openStateConn); ok {
		o.markClosed()
	}
}

func (c *Channel) enqueue(work func()) {
	c.qmu.Lock()
	c.queue = append(c.queue, work)
	if c.qRunning {
		c.qmu.Unlock()
		return
	}
	c.qRunning = true
	c.qmu.Unlock()
	guard.Go("the channel queue", c.runQueue, c.queueDone)
}

// queueDone ends a run of the queue. A normal end already cleared qRunning
// under the lock (runQueue does it when it finds the queue empty). A fault can
// only come from the SDK's own bookkeeping (every work item runs under the
// pool's Worker in c.safe): it is reported, and the queue goes on with a new run
// when work is waiting, so nothing queued is stranded.
func (c *Channel) queueDone(f *guard.Fault) {
	if f == nil {
		return
	}
	c.reportFault(faultErr("the channel queue", f))
	c.qmu.Lock()
	if len(c.queue) == 0 {
		c.qRunning = false
		c.qmu.Unlock()
		return
	}
	c.qmu.Unlock()
	guard.Go("the channel queue", c.runQueue, c.queueDone) // qRunning stays true
}

func (c *Channel) runQueue() {
	for {
		c.qmu.Lock()
		if len(c.queue) == 0 {
			c.qRunning = false
			c.qmu.Unlock()
			return
		}
		work := c.queue[0]
		c.queue[0] = nil
		c.queue = c.queue[1:]
		c.qmu.Unlock()
		c.safe(work)
	}
}

func (c *Channel) handleIncoming(data []byte) {
	var msg OutboundMessage
	var seq *float64
	var err error
	if gerr := c.guard("decoding a frame", func() { msg, seq, err = c.decode(data) }); gerr != nil {
		err = gerr
	}
	var ev Event
	if err == nil {
		// The type of the caller's message is read here, once, guarded.
		var typ string
		if gerr := c.guard("reading the type of a frame", func() { typ = msg.FrameType() }); gerr != nil {
			err = gerr
		} else {
			ev = Event{Message: msg, ch: c, typ: typ, hasTyp: true}
			if seq != nil {
				ev.Seq, ev.HasSeq = *seq, true
			}
		}
	}
	if err != nil {
		// A frame that cannot be decoded keeps what its envelope says about the
		// turn it belongs to (its startId and seq, read without the body), so a
		// session can tell a malformed frame of an earlier turn from one of the
		// live turn and drop it like any other frame of that turn.
		ev = Event{Message: StreamPartFrame{Part: &harness.ErrorPart{Error: err}, StartID: frameStartID(data)}, ch: c, typ: harness.PartTypeError, hasTyp: true}
		if seq != nil {
			ev.Seq, ev.HasSeq = *seq, true
		}
	}
	c.dispatch(ev)
	if seq != nil {
		c.mu.Lock()
		if *seq > c.lastSeen {
			c.lastSeen = *seq
		}
		c.mu.Unlock()
	}
}

func (c *Channel) dispatch(ev Event) {
	typ := ev.Type()
	if typ == TypeSandboxLog || typ == TypeDebugEvent {
		if c.onDiagnostic != nil {
			c.safe(func() { c.onDiagnostic(ev.Message) })
		}
		return
	}
	if typ == harness.PartTypeError && c.onBridgeErr != nil {
		if f, ok := ev.Message.(StreamPartFrame); ok {
			if p, ok := f.Part.(*harness.ErrorPart); ok {
				callSafe(func() { c.onBridgeErr(p) })
			}
		}
	}
	c.mu.Lock()
	b := &bufferedEvent{ev: ev}
	if set := c.listeners[typ]; len(set) > 0 {
		b.listeners = append([]*listener(nil), set...)
	}
	c.buffered = append(c.buffered, b)
	c.mu.Unlock()
	c.drain(nil, true, false)
	c.scheduleSelectiveFlush(false)
}

// captureBufferedListeners pins the current listeners of typ onto buffered
// events of that type that have none yet. c.mu must be held.
func (c *Channel) captureBufferedListeners(typ string) {
	set := c.listeners[typ]
	if len(set) == 0 {
		return
	}
	for _, b := range c.buffered {
		if b.listeners == nil && b.ev.Type() == typ {
			b.listeners = append([]*listener(nil), set...)
		}
	}
}

// drain delivers buffered events. Only one goroutine delivers at a time; a
// call made while another delivery is in progress (including a re-entrant
// call from a listener) records its request for the active deliverer.
func (c *Channel) drain(types []string, ordered, selective bool) {
	c.mu.Lock()
	for _, t := range types {
		c.addTypeRequest(t)
	}
	c.reqOrdered = c.reqOrdered || ordered
	c.reqSelective = c.reqSelective || selective
	if c.flushing {
		c.mu.Unlock()
		return
	}
	c.flushing = true
	defer func() {
		c.flushing = false
		c.mu.Unlock()
	}()

	deliver := func(ls []*listener, ev Event) {
		c.mu.Unlock()
		defer c.mu.Lock()
		for _, l := range ls {
			c.safe(func() { l.fn(ev) })
		}
	}

	for {
		if c.attachDepth > 0 {
			// Attachment end re-requests everything.
			c.reqTypes, c.reqOrdered, c.reqSelective = nil, false, false
			return
		}
		// Events of a type previously set aside go first: they are older
		// than anything still in the ordered buffer.
		if len(c.reqTypes) > 0 {
			t := c.reqTypes[0]
			queued := c.bufferedByType[t]
			set := c.listeners[t]
			if len(queued) == 0 || len(set) == 0 {
				c.reqTypes = c.reqTypes[1:]
				continue
			}
			ev := queued[0]
			if len(queued) == 1 {
				delete(c.bufferedByType, t)
			} else {
				c.bufferedByType[t] = queued[1:]
			}
			deliver(append([]*listener(nil), set...), ev)
			continue
		}
		if c.reqOrdered || c.reqSelective {
			if len(c.buffered) == 0 {
				c.reqOrdered, c.reqSelective = false, false
				continue
			}
			head := c.buffered[0]
			ls := head.listeners
			if ls == nil {
				ls = append([]*listener(nil), c.listeners[head.ev.Type()]...)
			}
			if len(ls) == 0 {
				if !c.reqSelective {
					c.reqOrdered = false
					continue
				}
				c.buffered = c.buffered[1:]
				t := head.ev.Type()
				c.bufferedByType[t] = append(c.bufferedByType[t], head.ev)
				continue
			}
			c.buffered = c.buffered[1:]
			deliver(ls, head.ev)
			continue
		}
		return
	}
}

func (c *Channel) addTypeRequest(t string) {
	for _, v := range c.reqTypes {
		if v == t {
			return
		}
	}
	c.reqTypes = append(c.reqTypes, t)
}

// scheduleSelectiveFlush arms the grace timer after which unhandled buffered
// types are set aside. rearm restarts a pending timer (listener
// registration), approximating the TS "same task" window.
func (c *Channel) scheduleSelectiveFlush(rearm bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.buffered) == 0 || !c.hasListeners() || c.attachDepth > 0 {
		return
	}
	if c.selScheduled {
		if rearm && c.selTimer != nil {
			c.selTimer.Reset(c.grace)
		}
		return
	}
	c.selScheduled = true
	c.selTimer = time.AfterFunc(c.grace, func() {
		c.mu.Lock()
		c.selScheduled = false
		attaching := c.attachDepth > 0
		c.mu.Unlock()
		if attaching {
			return
		}
		c.drain(nil, false, true)
	})
}

func (c *Channel) hasListeners() bool {
	for _, set := range c.listeners {
		if len(set) > 0 {
			return true
		}
	}
	return false
}

func (c *Channel) finalizeClose(code int, reason string) {
	c.abortActiveConnect()
	c.mu.Lock()
	if c.terminal {
		c.mu.Unlock()
		return
	}
	c.terminal = true
	c.connected = false
	c.stopKeepAliveLocked()
	handlers := append([]*closeHandler(nil), c.closeHandlers...)
	close(c.done)
	c.mu.Unlock()
	for _, h := range handlers {
		c.safe(func() { h.fn(code, reason) })
	}
	c.runners.stop()
}

// DebugCallbackPanic is the OnDebug event of a recovered callback panic (Cause
// holds the error), used when no OnBridgeError handler is set.
const DebugCallbackPanic = "callback-panic"

// safe runs a caller-supplied callback; a panic is reported, not swallowed:
// as an error part to OnBridgeError, else as a DebugCallbackPanic event to
// OnDebug. A panic in that reporting callback is the only one dropped.
func (c *Channel) safe(fn func()) {
	c.reportFault(c.guard("a callback", fn))
}

// callSafe runs a caller-supplied callback and drops a panic or Goexit (only
// for the error callback itself and the process-stream sink path): the channel
// runs callbacks on its own goroutines (the ordered queue, the reconnect loop,
// the selective-flush timer), where either would end the process or leave the
// queue half run.
func callSafe(fn func()) {
	// Error route only, never per frame; ctx never ends, nothing to abandon.
	_ = guard.CallIsolated(context.Background(), "the error callback", fn, nil)
}

func mustMarshalInbound(cmd InboundCommand) []byte {
	data, err := MarshalInbound(cmd)
	if err != nil {
		panic(fmt.Sprintf("harness bridge: marshal %s: %v", cmd.FrameType(), err))
	}
	return data
}
