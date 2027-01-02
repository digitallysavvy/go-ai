package ai

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"sort"
	"strings"
	"sync"

	"github.com/digitallysavvy/go-ai/pkg/internal/errwalk"
	"github.com/digitallysavvy/go-ai/pkg/internal/guard"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/providerutils"
	wsutil "github.com/digitallysavvy/go-ai/pkg/providerutils/websocket"
	"golang.org/x/net/websocket"
)

type RealtimeWebSocketConn interface {
	Send(ctx context.Context, message []byte) error
	Receive(ctx context.Context) ([]byte, error)
	Close() error
}

// RealtimeBinaryConn is an optional RealtimeWebSocketConn capability for a
// transport that can distinguish and send/receive binary WS frames
// (WebSocket has always had text/binary opcodes; this surfaces that
// distinction to RealtimeSession). A conn that doesn't implement it is
// treated exactly as before: every Send is a text frame and Receive's
// result is treated as text (audit row 8f89c25 / WG-MISC).
type RealtimeBinaryConn interface {
	SendBinary(ctx context.Context, message []byte) error
	// ReceiveFrame returns the frame payload and whether it arrived as a
	// binary frame.
	ReceiveFrame(ctx context.Context) (data []byte, binary bool, err error)
}

type RealtimeDialer interface {
	Dial(ctx context.Context, config provider.WebSocketConfig) (RealtimeWebSocketConn, error)
}

type RealtimeSessionOptions struct {
	ClientSecret  *provider.ClientSecretResult
	SessionConfig *provider.RealtimeSessionConfig
	Dialer        RealtimeDialer

	// Intent, when set, connects server-side to the endpoint variant for
	// that intent through the model's provider.RealtimeServerConnectionProvider
	// (the long-lived provider credential, never a client secret; meant for
	// trusted servers) and serializes client events with its
	// provider.RealtimeIntentCodec when it has one. ClientSecret is then
	// ignored. Empty (the default) keeps the existing connection flow, so
	// existing callers never switch to the long-lived key. Mirrors the TS
	// getServerWebSocketConfig({ intent }) / serializeClientEvent(event,
	// { intent }) server flow (892af4dab7).
	Intent RealtimeSessionIntent
}

// RealtimeSessionIntent selects the realtime endpoint variant (TS
// Experimental_RealtimeSessionIntent).
type RealtimeSessionIntent = provider.RealtimeSessionIntent

// Realtime session intents (TS 'conversation' | 'transcription').
const (
	RealtimeSessionIntentConversation  = provider.RealtimeSessionIntentConversation
	RealtimeSessionIntentTranscription = provider.RealtimeSessionIntentTranscription
)

// Realtime connection kinds a model can declare through
// RealtimeConnectionsProvider (TS capabilities.connections).
const (
	// RealtimeConnectionClientSecretWebSocket connects with a short-lived
	// client secret (DoCreateClientSecret + GetWebSocketConfig).
	RealtimeConnectionClientSecretWebSocket = "client-secret-websocket"
	// RealtimeConnectionServerWebSocket connects server-side with the
	// provider credential in request headers.
	RealtimeConnectionServerWebSocket = "server-websocket"
)

// RealtimeConversationContinuous is the RealtimeConversationProvider value
// of a continuous (PCM audio-chunk) model; any other value is turn-based
// (TS capabilities.conversation).
const RealtimeConversationContinuous = "continuous"

// RealtimeConnectionsProvider is an optional realtime model capability that
// declares the connection kinds the model supports (TS
// capabilities.connections). ConnectRealtime rejects a connection kind the
// model did not declare. A model that does not implement it is not checked,
// so existing models keep their behavior.
type RealtimeConnectionsProvider interface {
	RealtimeConnections() []string
}

// RealtimeConversationProvider is an optional realtime model capability that
// reports the conversation kind (TS capabilities.conversation): "continuous"
// or "turn-based". A continuous model connects with a client secret only
// when it explicitly declares RealtimeConnectionClientSecretWebSocket in
// RealtimeConnectionsProvider; the turn-based default does not count.
type RealtimeConversationProvider interface {
	RealtimeConversation() string
}

type RealtimeSession struct {
	model     provider.Experimental_RealtimeModelV4
	conn      RealtimeWebSocketConn
	mu        sync.Mutex
	done      chan struct{}
	closeOnce sync.Once
	parser    func(raw json.RawMessage) ([]provider.RealtimeServerEvent, error)
	lifecycle provider.RealtimeLifecycle
	intent    RealtimeSessionIntent
}

func ConnectRealtime(ctx context.Context, model provider.Experimental_RealtimeModelV4, opts RealtimeSessionOptions) (*RealtimeSession, error) {
	if model == nil {
		return nil, errors.New("realtime model is required")
	}
	dialer := opts.Dialer
	if dialer == nil {
		dialer = WebSocketRealtimeDialer{}
	}

	if err := checkRealtimeConnection(model, opts); err != nil {
		return nil, err
	}
	if err := checkRealtimeSessionOptions(opts.SessionConfig); err != nil {
		return nil, err
	}

	// A server-websocket-config model (e.g. OpenAI Live) authenticates the
	// connection itself with request headers instead of a per-connection
	// token minted via DoCreateClientSecret, matching TS
	// getServerWebSocketConfig().
	var cfg provider.WebSocketConfig
	if opts.Intent != "" {
		connector, ok := model.(provider.RealtimeServerConnectionProvider)
		if !ok {
			return nil, fmt.Errorf("realtime model does not support server connections for the '%s' session intent (RealtimeServerConnectionProvider)", opts.Intent)
		}
		built, err := connector.GetServerConnection(ctx, provider.RealtimeServerConnectionOptions{Intent: opts.Intent})
		if err != nil {
			return nil, err
		}
		cfg = built
	} else if serverModel, ok := model.(provider.RealtimeServerWebSocketConfigProvider); ok {
		built, err := serverModel.GetServerWebSocketConfig()
		if err != nil {
			return nil, err
		}
		cfg = built
	} else {
		secret := opts.ClientSecret
		if secret == nil {
			creator, ok := model.(provider.RealtimeClientSecretCreator)
			if !ok {
				return nil, errors.New("realtime model does not support minting a client secret (RealtimeClientSecretCreator); pass ClientSecret explicitly instead")
			}
			created, err := creator.DoCreateClientSecret(ctx, provider.ClientSecretOptions{SessionConfig: opts.SessionConfig})
			if err != nil {
				return nil, err
			}
			secret = &created
		}
		wsConfigProvider, ok := model.(provider.RealtimeWebSocketConfigProvider)
		if !ok {
			return nil, errors.New("Realtime model does not support client-secret WebSocket configuration") //nolint:staticcheck // matches TS SDK's exact error text
		}
		if err := checkRealtimeClientSecret(*secret); err != nil {
			return nil, err
		}
		cfg = wsConfigProvider.GetWebSocketConfig(secret.Token, secret.URL)
	}

	// TS connect() re-checks current() after the token request: a session
	// disconnected (here: ctx done) while the setup was in flight opens no
	// socket, even when the request itself succeeded.
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	conn, err := dialer.Dial(ctx, cfg)
	if err != nil {
		return nil, err
	}

	s := &RealtimeSession{model: model, conn: conn, done: make(chan struct{}), intent: opts.Intent}
	if factory, ok := model.(provider.RealtimeServerEventParserFactory); ok {
		s.parser = factory.NewServerEventParser()
	}
	if lp, ok := model.(provider.RealtimeLifecycleProvider); ok {
		s.lifecycle = lp.RealtimeLifecycle()
	}

	startupType := s.lifecycle.StartupEventType
	if startupType == "" {
		startupType = "session-update"
	}
	sessionConfig := opts.SessionConfig
	// A non-default startup event (e.g. OpenAI Live's "session-start")
	// starts the session itself, so it must always be sent, even with an
	// empty config; the default "session-update" is only sent when the
	// caller supplied a config.
	if sessionConfig != nil || s.lifecycle.StartupEventType != "" {
		cfgValue := provider.RealtimeSessionConfig{}
		if sessionConfig != nil {
			cfgValue = *sessionConfig
		}
		if err := s.Send(ctx, provider.RealtimeClientEvent{Type: startupType, Config: cfgValue}); err != nil {
			_ = conn.Close()
			return nil, err
		}
	}
	// Also select on s.done so this watcher goroutine is reaped as soon as
	// the session is closed directly (e.g. `defer session.Close()`), not
	// only when ctx is itself cancelled -- otherwise it leaks for the
	// lifetime of ctx (forever for context.Background()), one per session
	// (R1-3).
	// Close calls the caller's connection on this SDK goroutine: a panic there
	// must not end the process. The error of Close is discarded here, and so is
	// a fault (a failure of the same kind).
	guard.Go("realtime session Close", func() {
		select {
		case <-ctx.Done():
			_ = s.Close()
		case <-s.done:
		}
	}, func(*guard.Fault) {})
	return s, nil
}

func (s *RealtimeSession) Send(ctx context.Context, event provider.RealtimeClientEvent) error {
	if s == nil || s.conn == nil {
		return errors.New("realtime session is not connected")
	}
	// The event is serialized and written under one lock, so concurrent
	// Sends reach the wire in the order they took it (TS
	// RealtimeEventChannel.send chains each codec run on the previous one).
	s.mu.Lock()
	defer s.mu.Unlock()
	// A model may want to bypass the default JSON-object serialization for
	// this event (e.g. a raw string payload sent as-is, or binary audio
	// sent as a binary WS frame) — mirrors TS encodeRealtimeFrame (audit
	// row 8f89c25 / WG-MISC).
	if rawSerializer, ok := s.model.(provider.RealtimeRawEventSerializer); ok {
		data, binary, handled, err := rawSerializer.SerializeClientEventRaw(event)
		if err != nil {
			return err
		}
		if handled {
			if len(data) == 0 {
				return nil
			}
			return s.writeFrameLocked(ctx, data, binary)
		}
	}
	var raw json.RawMessage
	var err error
	if codec, ok := s.model.(provider.RealtimeIntentCodec); ok && s.intent != "" {
		raw, err = codec.SerializeClientEventForIntent(event, s.intent)
	} else {
		raw, err = s.model.SerializeClientEvent(event)
	}
	if err != nil {
		return err
	}
	if len(raw) == 0 || string(raw) == "null" {
		return nil
	}
	return s.writeFrameLocked(ctx, raw, false)
}

// sendLocked writes a text frame under the session's send lock, so a
// health-check response written from Read never overlaps a Send from another
// goroutine (a RealtimeWebSocketConn is not required to be write-safe).
func (s *RealtimeSession) sendLocked(ctx context.Context, data []byte) error {
	return s.writeFrame(ctx, data, false)
}

// Realtime wire budgets of a continuous (Live) model, in bytes (TS
// REALTIME_MAX_FRAME_BYTES / REALTIME_MAX_BUFFERED_BYTES). A frame larger than
// RealtimeMaxFrameBytes is never sent; nor is one that would take the
// connection's unsent backlog (RealtimeBufferedConn) past
// RealtimeMaxBufferedBytes. Turn-based models are not limited, as in TS.
const (
	RealtimeMaxFrameBytes    = 128 * 1024
	RealtimeMaxBufferedBytes = 128 * 1024
)

// RealtimeBufferedConn is an optional RealtimeWebSocketConn capability that
// reports the bytes accepted by Send but not yet written to the network (the
// browser WebSocket bufferedAmount). A conn without it has no backlog: its
// Send returns once the frame is written.
type RealtimeBufferedConn interface {
	BufferedAmount() int
}

// writeFrame sends one encoded frame under the session's send lock, after the
// wire budget check of a continuous model (TS sendRaw +
// assertRealtimeFrameBudget). A rejected frame is not sent and the session
// stays open: the error is the caller's to handle, as TS rejects the send and
// reports it through onError without failing the connection.
func (s *RealtimeSession) writeFrame(ctx context.Context, data []byte, binary bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.writeFrameLocked(ctx, data, binary)
}

// writeFrameLocked is writeFrame for a caller that holds the send lock.
func (s *RealtimeSession) writeFrameLocked(ctx context.Context, data []byte, binary bool) error {
	if s.continuous() {
		buffered := 0
		if bc, ok := s.conn.(RealtimeBufferedConn); ok {
			buffered = bc.BufferedAmount()
		}
		if err := checkRealtimeFrameBudget(len(data), buffered); err != nil {
			return err
		}
	}
	if binary {
		if binConn, ok := s.conn.(RealtimeBinaryConn); ok {
			return binConn.SendBinary(ctx, data)
		}
	}
	return s.conn.Send(ctx, data)
}

// continuous reports whether the session's model is a continuous (Live) one,
// whose frames the wire budgets apply to (TS capabilities.conversation ===
// 'continuous').
func (s *RealtimeSession) continuous() bool {
	conv, ok := s.model.(RealtimeConversationProvider)
	return ok && conv.RealtimeConversation() == RealtimeConversationContinuous
}

// checkRealtimeFrameBudget mirrors TS assertRealtimeFrameBudget, with its
// error text.
func checkRealtimeFrameBudget(frameBytes, bufferedBytes int) error {
	if frameBytes > RealtimeMaxFrameBytes {
		return fmt.Errorf("Realtime frame exceeds the %d-byte limit; reduce the event payload", RealtimeMaxFrameBytes) //nolint:staticcheck // matches TS SDK's exact error text
	}
	if bufferedBytes+frameBytes > RealtimeMaxBufferedBytes {
		return fmt.Errorf("Realtime send buffer is full (%d-byte limit); wait before retrying", RealtimeMaxBufferedBytes) //nolint:staticcheck // matches TS SDK's exact error text
	}
	return nil
}

func (s *RealtimeSession) Read(ctx context.Context) ([]provider.RealtimeServerEvent, error) {
	if s == nil || s.conn == nil {
		return nil, errors.New("realtime session is not connected")
	}
	rawParser, hasRawParser := s.model.(provider.RealtimeRawEventParser)
	for {
		var rawBytes []byte
		var binary bool
		var err error
		if binConn, ok := s.conn.(RealtimeBinaryConn); ok {
			rawBytes, binary, err = binConn.ReceiveFrame(ctx)
		} else {
			rawBytes, err = s.conn.Receive(ctx)
		}
		if err != nil {
			return nil, err
		}
		// A model that opts in via RealtimeRawEventParser receives every
		// frame — binary or text, valid JSON or not — instead of core
		// silently dropping anything that isn't valid JSON (audit row
		// 8f89c25 / WG-MISC: TS passes binary server frames straight to
		// the model's parser).
		if hasRawParser {
			// The health-check responder is still consulted for a text
			// frame that happens to be valid JSON, matching
			// RealtimeHealthCheckResponder's contract of running "before
			// parseServerEvent" regardless of which parser path is active.
			// A binary frame, or text that isn't JSON, can't carry a
			// health-check ping, so it's skipped.
			if !binary {
				if raw := json.RawMessage(rawBytes); json.Valid(raw) {
					if checker, ok := s.model.(provider.RealtimeHealthCheckResponder); ok {
						response, ok := checker.GetHealthCheckResponse(raw)
						if ok && len(response) > 0 && string(response) != "null" {
							if err := s.sendLocked(ctx, response); err != nil {
								return nil, err
							}
						}
					}
				}
			}
			events, err := rawParser.ParseRawServerEvent(append([]byte(nil), rawBytes...), binary)
			if err != nil {
				return nil, err
			}
			if len(events) == 0 {
				continue
			}
			return events, nil
		}
		raw := json.RawMessage(append([]byte(nil), rawBytes...))
		if err := checkRealtimeServerJSON(raw); err != nil {
			return nil, err
		}
		if checker, ok := s.model.(provider.RealtimeHealthCheckResponder); ok {
			response, ok := checker.GetHealthCheckResponse(raw)
			if ok && len(response) > 0 && string(response) != "null" {
				if err := s.sendLocked(ctx, response); err != nil {
					return nil, err
				}
			}
		}
		if s.parser != nil {
			return s.parser(raw)
		}
		return s.model.ParseServerEvent(raw)
	}
}

func (s *RealtimeSession) Close() error {
	if s == nil || s.conn == nil {
		return nil
	}
	// closeOnce makes Close idempotent and safe to call concurrently (e.g.
	// the caller's own `defer session.Close()` racing the ctx-cancellation
	// watcher goroutine started in ConnectRealtime): a plain
	// `select { case <-s.done: default: close(s.done) }` check-then-act is
	// not atomic across goroutines and can double-close s.done, panicking
	// with "close of closed channel".
	alreadyClosed := true
	s.closeOnce.Do(func() {
		alreadyClosed = false
		close(s.done)
	})
	if alreadyClosed {
		return nil
	}
	if s.lifecycle.FinalizationEventType != "" {
		// Best-effort: a graceful finalization event (e.g. OpenAI Live's
		// "session-close") lets the provider end the session cleanly. A
		// failure here must not prevent the socket from closing.
		// Bounded: a peer that stopped reading must not hold Close.
		// Send waits on the session's send lock (not ctx-aware), which a Send
		// stuck on such a peer holds: so it runs on its own goroutine, and
		// Close stops waiting for it at the bound; the connection close
		// below ends the stuck write and so the goroutine.
		finCtx, cancelFin := context.WithTimeout(context.Background(), wsutil.CloseTimeout)
		fin := make(chan struct{})
		// The model's serializer and the connection's Send are caller
		// functions on this SDK goroutine: a panic there is a failed
		// best-effort send, never the end of the process. Close stops waiting
		// at fin; done releases it, whatever ended the send.
		guard.Go("realtime finalization send", func() {
			_ = s.Send(finCtx, provider.RealtimeClientEvent{Type: s.lifecycle.FinalizationEventType})
		}, func(*guard.Fault) { close(fin) })
		select {
		case <-fin:
		case <-finCtx.Done():
		}
		cancelFin()
	}
	return s.conn.Close()
}

// WebSocketRealtimeDialer is the default RealtimeDialer, backed by
// golang.org/x/net/websocket. Origin is unused: dial derives the handshake's
// Origin header from the target URL itself (x/net/websocket requires one;
// TS's connectToWebSocket, dialing through a browser or Node WebSocket
// client, sets none). Kept as a field for backward compatibility with
// existing callers; a future release may remove it.
type WebSocketRealtimeDialer struct {
	Origin string
}

func (d WebSocketRealtimeDialer) Dial(ctx context.Context, config provider.WebSocketConfig) (RealtimeWebSocketConn, error) {
	conn, err := wsutil.Dial(ctx, config.URL, wsutil.DialOptions{Protocols: config.Protocols, Headers: config.Headers})
	if err != nil {
		return nil, err
	}
	return newXNetWebSocketConn(conn), nil
}

type xNetWebSocketConn struct {
	conn *websocket.Conn
	// sendSem is a buffered(1)-channel mutex substitute: unlike sync.Mutex,
	// acquiring it can be selected against ctx.Done(), so a Send/SendBinary
	// call with a short-deadline ctx observes its own timeout even while
	// another Send/SendBinary call is mid-flight and holding it (R1
	// Unverified item 1 -- previously c.mu.Lock() was taken unconditionally
	// before the ctx select, so a stalled concurrent send could block a
	// subsequent call's ctx cancellation indefinitely).
	sendSem chan struct{}

	// recvSem serializes receives; pending holds the single in-flight read
	// started by a receive whose ctx ended first, so the frame it eventually
	// reads goes to the next receive instead of being dropped.
	recvSem chan struct{}
	pending chan realtimeFrameResult
	// recvErr is the error that ended the receive side (a close frame, a
	// failed or malformed frame, a dropped socket). It is final, as a closed
	// ReadableStream stays closed: a later receive returns it at once instead
	// of starting a read on a connection the peer has finished with, which
	// would block until ctx ends. Guarded by recvSem.
	recvErr error
}

func newXNetWebSocketConn(conn *websocket.Conn) *xNetWebSocketConn {
	return &xNetWebSocketConn{conn: conn, sendSem: make(chan struct{}, 1), recvSem: make(chan struct{}, 1)}
}

// lockSend acquires the send semaphore, respecting ctx cancellation while
// waiting for a concurrent Send/SendBinary to finish.
func (c *xNetWebSocketConn) lockSend(ctx context.Context) error {
	select {
	case c.sendSem <- struct{}{}:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// unlockSend releases the send semaphore. Non-blocking: a double-release
// (which should never happen) is a no-op rather than a panic.
func (c *xNetWebSocketConn) unlockSend() {
	select {
	case <-c.sendSem:
	default:
	}
}

func (c *xNetWebSocketConn) Send(ctx context.Context, message []byte) error {
	if err := c.lockSend(ctx); err != nil {
		return err
	}
	defer c.unlockSend()
	return wsutil.Send(ctx, c.conn, string(message))
}

func (c *xNetWebSocketConn) Receive(ctx context.Context) ([]byte, error) {
	frame, err := c.receiveFrame(ctx)
	if err != nil {
		if errwalk.Is(err, io.EOF) || wsutil.IsCleanClose(err) {
			return nil, io.EOF
		}
		if ctx.Err() != nil && errwalk.Is(err, ctx.Err()) {
			return nil, err
		}
		return nil, fmt.Errorf("realtime websocket receive failed: %w", err)
	}
	return frame.data, nil
}

type realtimeFrameResult struct {
	frame realtimeFrame
	err   error
}

// receiveFrame returns the next frame. The read runs on its own goroutine so
// ctx can end the wait; when it does, that read stays pending and its frame
// is handed to the next call (a second concurrent reader would race it and
// drop or reorder frames).
func (c *xNetWebSocketConn) receiveFrame(ctx context.Context) (realtimeFrame, error) {
	select {
	case c.recvSem <- struct{}{}:
	case <-ctx.Done():
		return realtimeFrame{}, ctx.Err()
	}
	defer func() { <-c.recvSem }()
	if c.recvErr != nil {
		return realtimeFrame{}, c.recvErr
	}
	if c.pending == nil {
		ch := make(chan realtimeFrameResult, 1)
		c.pending = ch
		// The read reaches the connection a dial hook may have wrapped (caller
		// code): a panic or runtime.Goexit there is the receive error, sent
		// from done (exactly one result either way).
		guard.Go("realtime WebSocket read", func() {
			// One whole message: continuation frames are joined and the
			// UTF-8 check runs on the whole text, as the TS WebSocket
			// message event delivers it (core2-02).
			data, binary, err := wsutil.ReceiveMessage(c.conn)
			ch <- realtimeFrameResult{frame: realtimeFrame{data: data, binary: binary}, err: err}
		}, func(f *guard.Fault) {
			if f != nil {
				ch <- realtimeFrameResult{err: f}
			}
		})
	}
	select {
	case <-ctx.Done():
		return realtimeFrame{}, ctx.Err()
	case res := <-c.pending:
		c.pending = nil
		if res.err != nil {
			c.recvErr = res.err
		}
		return res.frame, res.err
	}
}

func (c *xNetWebSocketConn) Close() error {
	if c == nil || c.conn == nil {
		return nil
	}
	// CloseConn: a plain Close waits behind a write blocked on a peer that
	// stopped reading (it takes the frame write lock).
	return wsutil.CloseConn(c.conn)
}

// SendBinary sends message as a binary WS frame (RealtimeBinaryConn), unlike
// Send which always sends a text frame. golang.org/x/net/websocket's Message
// codec dispatches on the Go type given to Send: a string is a TextFrame, a
// []byte is a BinaryFrame (see its marshal function).
func (c *xNetWebSocketConn) SendBinary(ctx context.Context, message []byte) error {
	if err := c.lockSend(ctx); err != nil {
		return err
	}
	done := make(chan error, 1)
	// The write reaches the connection a dial hook may have wrapped (caller
	// code): a fault is the send error, and the semaphore is released in done,
	// after it.
	guard.Go("realtime WebSocket write", func() {
		done <- websocket.Message.Send(c.conn, message)
	}, func(f *guard.Fault) {
		if f != nil {
			done <- f
		}
		c.unlockSend()
	})
	select {
	case <-ctx.Done():
		return ctx.Err()
	case err := <-done:
		return err
	}
}

// realtimeFrameTypeCodec mirrors websocket.Message but additionally reports
// the frame's payload type. websocket.Message discards it: its Unmarshal
// only inspects the target's Go type (*string/*[]byte), never the frame's
// actual TextFrame/BinaryFrame opcode. It reads a single frame, so the
// session receives with wsutil.ReceiveMessage; the codec remains for the
// frame-level test servers.
var realtimeFrameTypeCodec = websocket.Codec{
	Marshal: func(v interface{}) (msg []byte, payloadType byte, err error) {
		switch data := v.(type) {
		case string:
			return []byte(data), websocket.TextFrame, nil
		case []byte:
			return data, websocket.BinaryFrame, nil
		}
		return nil, websocket.UnknownFrame, fmt.Errorf("realtime: unsupported send type %T", v)
	},
	Unmarshal: func(msg []byte, payloadType byte, v interface{}) error {
		out, ok := v.(*realtimeFrame)
		if !ok {
			return fmt.Errorf("realtime: unsupported receive type %T", v)
		}
		out.data = append([]byte(nil), msg...)
		out.binary = payloadType == websocket.BinaryFrame
		return nil
	},
}

type realtimeFrame struct {
	data   []byte
	binary bool
}

// ReceiveFrame implements RealtimeBinaryConn, reporting whether the received
// frame was a binary (vs. text) WS frame.
func (c *xNetWebSocketConn) ReceiveFrame(ctx context.Context) ([]byte, bool, error) {
	frame, err := c.receiveFrame(ctx)
	if err != nil {
		if ctx.Err() != nil && errwalk.Is(err, ctx.Err()) {
			return nil, false, err
		}
		if errwalk.Is(err, io.EOF) {
			return nil, false, io.EOF
		}
		return nil, false, fmt.Errorf("realtime websocket receive failed: %w", err)
	}
	return frame.data, frame.binary, nil
}

// checkRealtimeSessionOptions rejects a session provider option that contains
// itself before anything is dialed or requested: the session config is sent
// as the first frame after the dial, so without this check the socket (or the
// client-secret request) reached the server first and the cycle failed, or was
// dropped, only afterwards. Every key is checked, in sorted order, with the
// same CheckOptionCycle the HTTP model kinds call.
func checkRealtimeSessionOptions(config *provider.RealtimeSessionConfig) error {
	if config == nil || len(config.ProviderOptions) == 0 {
		return nil
	}
	keys := make([]string, 0, len(config.ProviderOptions))
	for k := range config.ProviderOptions {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		if err := providerutils.CheckOptionCycle(k, config.ProviderOptions[k]); err != nil {
			return err
		}
	}
	return nil
}

// checkRealtimeConnection mirrors TS validateConnection(): the connection
// kind ConnectRealtime is about to use must be one the model declares
// (RealtimeConnectionsProvider), and a continuous model must declare
// client-secret-websocket explicitly before it connects with a client secret
// (the legacy default does not count). It runs before any client secret is
// minted or socket dialed.
func checkRealtimeConnection(model provider.Experimental_RealtimeModelV4, opts RealtimeSessionOptions) error {
	connection := RealtimeConnectionClientSecretWebSocket
	if _, ok := model.(provider.RealtimeServerWebSocketConfigProvider); opts.Intent != "" || ok {
		connection = RealtimeConnectionServerWebSocket
	}
	var kinds []string
	declared := false
	if declarer, ok := model.(RealtimeConnectionsProvider); ok {
		kinds, declared = declarer.RealtimeConnections(), true
	}
	supported := !declared
	for _, kind := range kinds {
		if kind == connection {
			supported = true
		}
	}
	if connection == RealtimeConnectionClientSecretWebSocket {
		if conv, ok := model.(RealtimeConversationProvider); ok && conv.RealtimeConversation() == RealtimeConversationContinuous && !declared {
			supported = false
		}
	}
	if !supported {
		return fmt.Errorf("Realtime model does not support %s", connection) //nolint:staticcheck // matches TS SDK's exact error text
	}
	return nil
}

// checkRealtimeServerJSON reports a server text frame that is not JSON with
// the TS RealtimeEventChannel error, the parse error as its cause.
func checkRealtimeServerJSON(raw json.RawMessage) error {
	if json.Valid(raw) {
		return nil
	}
	// Unmarshal gives the parse error (a *json.SyntaxError) Valid does not.
	var v interface{}
	err := json.Unmarshal(raw, &v)
	return fmt.Errorf("Invalid JSON in realtime server message: %w", err) //nolint:staticcheck // matches TS SDK's exact error text
}

// realtimeMaxSafeInteger is the JS Number.MAX_SAFE_INTEGER bound of TS
// validateRealtimeSetup's expiresAt.
const realtimeMaxSafeInteger = 1<<53 - 1

// checkRealtimeClientSecret mirrors TS validateRealtimeSetup for the client
// secret a session connects with (the caller's or the minted one): a token
// that is not blank, an absolute ws:// or wss:// URL with a host, and a
// positive expiresAt when set. It runs before the WebSocket config is built
// and before anything is dialed; the error never holds the token.
func checkRealtimeClientSecret(secret provider.ClientSecretResult) error {
	valid := strings.TrimSpace(secret.Token) != ""
	if valid {
		u, err := url.Parse(secret.URL)
		valid = err == nil && (strings.EqualFold(u.Scheme, "ws") || strings.EqualFold(u.Scheme, "wss")) && u.Hostname() != ""
	}
	if valid && secret.ExpiresAt != nil {
		valid = *secret.ExpiresAt > 0 && *secret.ExpiresAt <= realtimeMaxSafeInteger
	}
	if !valid {
		return errors.New("Invalid realtime setup: expected a nonempty token, a ws(s) URL, and valid optional expiresAt/tools") //nolint:staticcheck // matches TS SDK's exact error text
	}
	return nil
}
