package bridgetest

import (
	"bufio"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"time"

	"golang.org/x/net/websocket"

	"github.com/digitallysavvy/go-ai/pkg/harness"
	"github.com/digitallysavvy/go-ai/pkg/harness/bridge"
	"github.com/digitallysavvy/go-ai/pkg/providerutils/jsonstr"
)

// handshake records one accepted connection's inbound HTTP request headers,
// in the order connections were accepted (including reconnects/reattaches).
type handshake struct{ headers http.Header }

// Options configures a Server.
type Options struct {
	// PublicKey, when set, makes the server authenticate hosts like the
	// current TS runBridge (bridge-auth.ts): every connection gets a fresh
	// challenge, the first inbound frame must be a valid proof signed by
	// this BridgeAuthKeyPair.PublicKey's private key (otherwise the
	// connection is closed with 1008 "unauthorized"), and bridge-hello
	// follows the proof. Token and AnyToken are then ignored, and URL()
	// carries no token.
	PublicKey string
	// AuthTimeout bounds the wait for the proof (default bridge.AuthTimeout);
	// the connection is dropped without a close frame when it passes.
	AuthTimeout time.Duration
	// Token is the required `agent_bridge_token` query parameter value
	// (legacy token bridges).
	Token string
	// AnyToken accepts every `agent_bridge_token` value, for tests where the
	// host mints a random token the test cannot know.
	AnyToken bool
	// HelloDelay delays sending bridge-hello after a connection is accepted,
	// for hello-race tests. Zero sends it immediately.
	HelloDelay time.Duration
	// SkipHello never sends bridge-hello, for hello-timeout tests.
	SkipHello bool
	// OnStart is invoked on its own goroutine for every `start` frame with a
	// Turn the test can Emit events on and the decoded frame fields.
	OnStart func(turn *Turn, start map[string]any)
	// OnStop returns the `data` payload for the `bridge-stop` reply to a
	// `stop` frame. Defaults to nil (encoded as `{}`).
	OnStop func() any
	// OnUserMessage answers a `user-message` frame. Defaults to accepting
	// every message.
	OnUserMessage func(messageID, text string) (accepted bool, errMessage string)
	// OnToolResult, when set, receives the decoded body of every inbound
	// `tool-result` frame, so tests can assert what the host forwarded.
	OnToolResult func(frame map[string]any)
	// OnToolApproval, when set, receives the decoded body of every inbound
	// `tool-approval-response` frame.
	OnToolApproval func(frame map[string]any)
	// OnFrame, when set, is called synchronously from the connection's read
	// loop with the type of every inbound frame, before it is dispatched.
	// Unlike OnStart (which runs on its own goroutine) it is ordered with
	// respect to later frames on the same connection, so a test can wait for
	// a later frame and know every earlier one has been observed.
	OnFrame func(frameType string)
	// OnConnection, when set, hands every authenticated connection (a "leg")
	// to the test instead of the built-in bridge behaviour: no automatic
	// bridge-hello and no start/resume/user-message handling. The test sends
	// every frame itself (Leg.Send, including the hello) and receives every
	// inbound frame through Leg.OnMessage, like the TS start.integration
	// WebSocketServer. It is called synchronously after the proof was
	// verified, before the read loop starts.
	OnConnection func(leg *Leg)
	// RefuseConn, when set, is asked for every connection attempt (n is
	// 1-based, counting refused attempts); true answers the HTTP upgrade
	// with 503, so the host sees a failed connection (a TS socket "error").
	RefuseConn func(n int) bool
}

// ConnInfo describes one connection attempt the server saw.
type ConnInfo struct {
	URL           string
	Header        http.Header
	Refused       bool
	Authenticated bool
	// Frames are the types of the frames received after authentication.
	Frames []string
	// Closed is true once the host closed the connection (or it dropped).
	Closed bool
}

// Leg is one authenticated connection handed to Options.OnConnection.
type Leg struct {
	// N is the 1-based number of this leg among the accepted connections.
	N int

	c         *serverConn
	onMessage func(frame map[string]any)
}

// OnMessage registers the handler for every decoded inbound frame of this
// leg, called in arrival order from the read loop.
func (l *Leg) OnMessage(fn func(frame map[string]any)) { l.onMessage = fn }

// Send writes one JSON frame to the host.
func (l *Leg) Send(frame map[string]any) {
	data, err := jsonstr.StdMarshal(frame)
	if err == nil {
		_ = l.c.sendRaw(data)
	}
}

// Close closes the leg with a WebSocket close frame (TS socket.close(code,
// reason)).
func (l *Leg) Close(code int, reason string) {
	l.c.writeMu.Lock()
	l.c.ws.PayloadType = websocket.CloseFrame
	_, _ = l.c.ws.Write(append([]byte{byte(code >> 8), byte(code)}, reason...))
	l.c.writeMu.Unlock()
	_ = l.c.ws.Close()
}

type entry struct {
	seq  float64
	data []byte
}

// Turn lets a test emit bridge events as the active/attached connection's
// owner, mirroring the TS `BridgeTurn.emit`.
type Turn struct{ s *Server }

// Emit assigns the next seq, appends to the replay log, and best-effort sends
// to the currently active connection (silently dropped if none, or if the
// send fails — mirrors TS `emit`).
func (t *Turn) Emit(frame map[string]any) { t.s.emit(frame) }

// Server is a fake in-process bridge speaking enough of the harness-v1 wire
// protocol to exercise Channel reconnect/replay/resume and Launch against a
// real WebSocket, without the TS runtime.
type Server struct {
	opts Options
	ts   *httptest.Server

	mu         sync.Mutex
	seq        float64
	log        []entry
	active     *serverConn
	state      string   // "waiting" | "running"
	raw        sync.Map // *http.Request -> net.Conn (hijacked)
	connInfo   sync.Map // *http.Request -> *ConnInfo
	handshakes []handshake
	conns      []*ConnInfo
	legs       int
	// lastStartID is the startId of the last start accepted.
	lastStartID string
}

type serverConn struct {
	ws      *websocket.Conn
	writeMu sync.Mutex
}

// NewServer starts the fake bridge. Call Close when done.
func NewServer(opts Options) *Server {
	s := &Server{opts: opts, state: "waiting"}
	wss := websocket.Server{
		Handshake: func(*websocket.Config, *http.Request) error { return nil },
		Handler:   s.handle,
	}
	// The hijacked connection is kept per request so that terminate can end a
	// socket without a close frame, like the TS ws.terminate().
	s.ts = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		info := &ConnInfo{URL: r.URL.String(), Header: r.Header.Clone()}
		s.mu.Lock()
		s.conns = append(s.conns, info)
		n := len(s.conns)
		s.mu.Unlock()
		if s.opts.RefuseConn != nil && s.opts.RefuseConn(n) {
			s.mu.Lock()
			info.Refused = true
			s.mu.Unlock()
			http.Error(w, "refused", http.StatusServiceUnavailable)
			return
		}
		s.connInfo.Store(r, info)
		wss.ServeHTTP(&hijackCapture{ResponseWriter: w, req: r, srv: s}, r)
	}))
	return s
}

// hijackCapture records the connection a WebSocket upgrade hijacks.
type hijackCapture struct {
	http.ResponseWriter
	req *http.Request
	srv *Server
}

func (h *hijackCapture) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	c, rw, err := h.ResponseWriter.(http.Hijacker).Hijack()
	if err == nil {
		h.srv.raw.Store(h.req, c)
	}
	return c, rw, err
}

// terminate closes the socket without a close frame (TS ws.terminate()).
func (s *Server) terminate(ws *websocket.Conn) {
	if c, ok := s.raw.LoadAndDelete(ws.Request()); ok {
		_ = c.(net.Conn).Close()
		return
	}
	_ = ws.Close()
}

// Addr returns the fake bridge's host:port.
func (s *Server) Addr() string { return strings.TrimPrefix(s.ts.URL, "http://") }

// URL returns a ws:// endpoint URL carrying the configured token, or the
// plain endpoint for a public-key server.
func (s *Server) URL() string {
	if s.opts.PublicKey != "" {
		return "ws://" + s.Addr() + "/"
	}
	return "ws://" + s.Addr() + "/?" + bridge.TokenQueryParam + "=" + s.opts.Token //nolint:staticcheck // legacy token bridges
}

// Endpoint returns a harness.PortEndpoint for URL().
func (s *Server) Endpoint() harness.PortEndpoint { return harness.PortEndpoint{URL: s.URL()} }

// Close shuts the fake bridge down.
func (s *Server) Close() { s.ts.Close() }

// HandshakeHeaders returns the inbound HTTP request headers observed on each
// accepted WebSocket connection, in acceptance order (one entry per spawn,
// attach, or reconnect). Unauthorized connections (rejected on token
// mismatch) are not recorded, mirroring the TS test doubles' `webSocketMocks`
// which only capture calls that construct a WebSocket, not server-side
// rejections. Test-only: exists to assert TS's "passes endpoint headers when
// attaching" (deepagents/acp/opencode-harness.test.ts).
func (s *Server) HandshakeHeaders() []http.Header {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]http.Header, len(s.handshakes))
	for i, h := range s.handshakes {
		out[i] = h.headers
	}
	return out
}

// Conns returns a snapshot of every connection attempt, in arrival order.
func (s *Server) Conns() []ConnInfo {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]ConnInfo, len(s.conns))
	for i, c := range s.conns {
		out[i] = *c
		out[i].Frames = append([]string(nil), c.Frames...)
	}
	return out
}

func (s *Server) updateConn(ws *websocket.Conn, fn func(*ConnInfo)) {
	if v, ok := s.connInfo.Load(ws.Request()); ok {
		s.mu.Lock()
		fn(v.(*ConnInfo))
		s.mu.Unlock()
	}
}

// DropActive abruptly closes the current active connection (the one that
// last sent `start` or `resume`), simulating a transient network drop. It is
// a no-op if no connection is active.
func (s *Server) DropActive() {
	s.mu.Lock()
	c := s.active
	s.mu.Unlock()
	if c != nil {
		_ = c.ws.Close()
	}
}

// authFrameCodec receives one frame with its opcode.
var authFrameCodec = websocket.Codec{
	Unmarshal: func(data []byte, payloadType byte, v interface{}) error {
		f := v.(*authFrame)
		f.data, f.binary = data, payloadType == websocket.BinaryFrame
		return nil
	},
}

type authFrame struct {
	data   []byte
	binary bool
}

// authenticate runs the bridge side of the public-key handshake (TS
// authenticateBridgeConnection) and reports whether the host proved it holds
// the private key.
func (s *Server) authenticate(ws *websocket.Conn) bool {
	publicKey, err := bridge.ParseBridgeAuthPublicKey(s.opts.PublicKey)
	if err != nil {
		_ = ws.Close()
		return false
	}
	timeout := s.opts.AuthTimeout
	if timeout <= 0 {
		timeout = bridge.AuthTimeout
	}
	challenge := bridge.NewBridgeAuthChallenge()
	if err := websocket.Message.Send(ws, bridge.SerializeBridgeAuthChallengeFrame(challenge)); err != nil {
		_ = ws.Close()
		return false
	}
	_ = ws.SetReadDeadline(time.Now().Add(timeout))
	var f authFrame
	if err := authFrameCodec.Receive(ws, &f); err != nil {
		if errors.Is(err, websocket.ErrFrameTooLarge) {
			closeUnauthorized(ws)
			return false
		}
		s.terminate(ws) // timeout or disconnect: TS ws.terminate()
		return false
	}
	_ = ws.SetReadDeadline(time.Time{})
	if !bridge.VerifyBridgeAuthProof(publicKey, challenge, f.data, f.binary) {
		closeUnauthorized(ws)
		return false
	}
	return true
}

// closeUnauthorized mirrors runBridge: accept the WebSocket, then close it
// with code 1008 "unauthorized", rather than rejecting the HTTP upgrade.
func closeUnauthorized(ws *websocket.Conn) {
	ws.PayloadType = websocket.CloseFrame
	_, _ = ws.Write(append([]byte{0x03, 0xf0}, "unauthorized"...))
	_ = ws.Close()
}

func (s *Server) handle(ws *websocket.Conn) {
	if s.opts.PublicKey != "" {
		ws.MaxPayloadBytes = bridge.AuthMaxFrameBytes
		if !s.authenticate(ws) {
			return
		}
		ws.MaxPayloadBytes = 0
	} else if token := ws.Request().URL.Query().Get(bridge.TokenQueryParam); !s.opts.AnyToken && token != s.opts.Token { //nolint:staticcheck // legacy token bridges
		// Mirrors runBridge: accept the WebSocket, then close it with code
		// 1008 "unauthorized", rather than rejecting the HTTP upgrade.
		ws.PayloadType = websocket.CloseFrame
		_, _ = ws.Write(append([]byte{0x03, 0xf0}, "unauthorized"...))
		_ = ws.Close()
		return
	}

	s.updateConn(ws, func(i *ConnInfo) { i.Authenticated = true })
	defer s.updateConn(ws, func(i *ConnInfo) { i.Closed = true })

	c := &serverConn{ws: ws}
	if s.opts.OnConnection != nil {
		s.mu.Lock()
		s.legs++
		leg := &Leg{N: s.legs, c: c}
		s.handshakes = append(s.handshakes, handshake{headers: ws.Request().Header})
		s.mu.Unlock()
		s.opts.OnConnection(leg)
		for {
			var raw string
			if err := websocket.Message.Receive(ws, &raw); err != nil {
				return
			}
			var frame map[string]any
			if json.Unmarshal([]byte(raw), &frame) != nil {
				continue
			}
			ft, _ := frame["type"].(string)
			s.updateConn(ws, func(i *ConnInfo) { i.Frames = append(i.Frames, ft) })
			if leg.onMessage != nil {
				leg.onMessage(frame)
			}
		}
	}
	s.mu.Lock()
	lastSeq := s.seq
	state := s.state
	s.handshakes = append(s.handshakes, handshake{headers: ws.Request().Header})
	s.mu.Unlock()

	if !s.opts.SkipHello {
		if s.opts.HelloDelay > 0 {
			time.Sleep(s.opts.HelloDelay)
		}
		supported := true
		_ = c.send(&bridge.Hello{
			State:        state,
			LastSeq:      &lastSeq,
			Capabilities: &bridge.HelloCapabilities{IdempotentStart: &supported, ExperimentalUserMessageResponses: &supported},
		})
	}

	for {
		var raw string
		if err := websocket.Message.Receive(ws, &raw); err != nil {
			s.mu.Lock()
			if s.active == c {
				s.active = nil
			}
			s.mu.Unlock()
			return
		}
		s.handleInbound(c, []byte(raw))
	}
}

func (s *Server) handleInbound(c *serverConn, raw []byte) {
	var probe struct {
		Type string `json:"type"`
	}
	if json.Unmarshal(raw, &probe) != nil {
		return
	}
	s.mu.Lock()
	onFrame := s.opts.OnFrame
	s.mu.Unlock()
	s.updateConn(c.ws, func(i *ConnInfo) { i.Frames = append(i.Frames, probe.Type) })
	if onFrame != nil {
		onFrame(probe.Type)
	}
	switch probe.Type {
	case bridge.TypeStart:
		var payload map[string]any
		_ = json.Unmarshal(raw, &payload)
		s.mu.Lock()
		// Like runBridge (3bf70f83bc), a start that repeats the last
		// startId is a retry of a start already accepted: drop it.
		if startID, ok := payload["startId"].(string); ok {
			if startID == s.lastStartID {
				s.mu.Unlock()
				return
			}
			s.lastStartID = startID
		}
		s.active = c
		s.state = "running"
		onStart := s.opts.OnStart
		s.mu.Unlock()
		if onStart != nil {
			go onStart(&Turn{s: s}, payload)
		}
	case bridge.TypeResume:
		var cmd bridge.ResumeCommand
		_ = json.Unmarshal(raw, &cmd)
		s.mu.Lock()
		s.active = c
		s.state = "running"
		var replay []entry
		for _, e := range s.log {
			if e.seq > cmd.LastSeenEventID {
				replay = append(replay, e)
			}
		}
		s.mu.Unlock()
		// Synchronous, so no later live event can slip out ahead of the
		// replayed tail (mirrors TS `resume` handling).
		for _, e := range replay {
			_ = c.sendRaw(e.data)
		}
	case bridge.TypeUserMessage:
		var cmd bridge.UserMessageCommand
		_ = json.Unmarshal(raw, &cmd)
		accepted, errMsg := true, ""
		s.mu.Lock()
		handler := s.opts.OnUserMessage
		s.mu.Unlock()
		if handler != nil {
			accepted, errMsg = handler(cmd.MessageID, cmd.Text)
		}
		if accepted {
			s.emit(map[string]any{
				"type":      bridge.TypeUserMessageResponse,
				"messageId": cmd.MessageID,
				"accepted":  true,
			})
			return
		}
		if errMsg == "" {
			errMsg = "The runtime rejected the user message."
		}
		_ = c.send(&bridge.UserMessageResponse{
			MessageID: cmd.MessageID,
			Accepted:  false,
			Error:     &bridge.UserMessageResponseError{Message: errMsg},
		})
	case bridge.TypeToolResult:
		s.mu.Lock()
		onToolResult := s.opts.OnToolResult
		s.mu.Unlock()
		if onToolResult != nil {
			var payload map[string]any
			_ = json.Unmarshal(raw, &payload)
			onToolResult(payload)
		}
	case "tool-approval-response":
		s.mu.Lock()
		onApproval := s.opts.OnToolApproval
		s.mu.Unlock()
		if onApproval != nil {
			var payload map[string]any
			_ = json.Unmarshal(raw, &payload)
			onApproval(payload)
		}
	case bridge.TypeStopCommand:
		s.mu.Lock()
		onStop := s.opts.OnStop
		s.mu.Unlock()
		var data any
		if onStop != nil {
			data = onStop()
		}
		body, _ := jsonstr.StdMarshal(data)
		if len(body) == 0 || string(body) == "null" {
			body = []byte("{}")
		}
		_ = c.send(&bridge.Stop{Data: body})
		_ = c.ws.Close()
	case bridge.TypeDestroyCommand:
		// The real bridge exits after `destroy`, closing the socket.
		_ = c.ws.Close()
	case bridge.TypeAbort:
		// Not needed by current tests; the fake bridge just keeps running.
	}
}

func (s *Server) emit(frame map[string]any) {
	s.mu.Lock()
	s.seq++
	seq := s.seq
	frame["seq"] = seq
	data, err := jsonstr.StdMarshal(frame)
	if err != nil {
		s.mu.Unlock()
		return
	}
	s.log = append(s.log, entry{seq: seq, data: data})
	active := s.active
	s.mu.Unlock()
	if active != nil {
		_ = active.sendRaw(data)
	}
}

func (c *serverConn) send(msg bridge.OutboundMessage) error {
	data, err := bridge.MarshalOutbound(msg)
	if err != nil {
		return err
	}
	return c.sendRaw(data)
}

func (c *serverConn) sendRaw(data []byte) error {
	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	return websocket.Message.Send(c.ws, string(data))
}
