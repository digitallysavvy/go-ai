package providers_test

// W5 WebSocket kinds: canned WebSocket servers for the streaming transcription,
// streaming speech, speech translation and realtime cells. One raw server per
// cell (net.Listener, hand-written handshake and frames) so a mode can do what
// a library server cannot: complete the handshake and then stop reading, never
// answer the handshake, send a malformed or oversize frame, or reset the
// connection. A "wire family" supplies the greeting and the replies of the
// ok mode (the part of a provider protocol a client waits for before it returns).

import (
	"bufio"
	"crypto/sha1" //nolint:gosec // RFC 6455 handshake, not security
	"encoding/base64"
	"encoding/binary"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
)

type confWSMode string

const (
	// wsOK: handshake, family greeting, replies, reads everything.
	wsOK confWSMode = "ok"
	// wsNoHandshake: accepts the TCP connection, reads the request, never answers.
	wsNoHandshake confWSMode = "noHandshake"
	// wsNoRead: completes the handshake (and the family greeting), then stops reading.
	wsNoRead confWSMode = "noRead"
	// wsMalformedFrame: handshake, then a frame with a reserved opcode.
	wsMalformedFrame confWSMode = "malformedFrame"
	// wsMalformedJSON: handshake, then text frames that are not JSON.
	wsMalformedJSON confWSMode = "malformedJSON"
	// wsOversize: handshake, then a frame header announcing a 1 TiB payload.
	wsOversize confWSMode = "oversize"
	// wsErrorMsg: handshake, then error messages in the common provider shapes.
	wsErrorMsg confWSMode = "errorMessage"
	// wsCloseEarly: handshake, then a normal close frame (1000) and TCP close.
	wsCloseEarly confWSMode = "closeEarly"
	// wsCloseAbnormal: handshake, then a TCP reset with no close frame.
	wsCloseAbnormal confWSMode = "closeAbnormal"
)

// confWSFamily is the protocol part of the ok mode.
type confWSFamily struct {
	name string
	// greet frames sent right after the handshake (text payloads).
	greet []string
	// reply returns text frames to send after a client text frame.
	reply func(text string) []string
	// readyFrames is how many client text frames the noRead mode still reads
	// (and replies to) before it stops: the setup handshake of the family.
	readyFrames int
	// http answers a non-upgrade request (token endpoints); nil = 404.
	http func(path string) (status int, body string)
}

type confWSServer struct {
	ln   net.Listener
	mode confWSMode
	fam  confWSFamily

	mu         sync.Mutex
	handshakes []http.Header
	uris       []string
	httpURIs   []string
	httpHdrs   []http.Header
	texts      [][]byte // client text frames in order (round 118; capped)
	live       map[net.Conn]struct{}
	closed     bool
	done       chan struct{}

	accepted  atomic.Int32 // TCP connections of any kind
	upgraded  atomic.Int32 // handshakes started (request read)
	clientMsg atomic.Int64 // frames read from the client
	wg        sync.WaitGroup
}

func confStartWS(mode confWSMode, fam confWSFamily) (*confWSServer, error) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	s := &confWSServer{ln: ln, mode: mode, fam: fam, live: map[net.Conn]struct{}{}, done: make(chan struct{})}
	s.wg.Add(1)
	go s.acceptLoop()
	return s, nil
}

// Texts returns the text frames the client sent so far.
func (s *confWSServer) Texts() [][]byte {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([][]byte(nil), s.texts...)
}

func (s *confWSServer) URL() string { return "http://" + s.ln.Addr().String() }

// Close stops the listener, closes every connection and waits for the goroutines.
func (s *confWSServer) Close() {
	s.mu.Lock()
	if !s.closed {
		close(s.done)
	}
	s.closed = true
	for c := range s.live {
		_ = c.Close()
	}
	s.mu.Unlock()
	_ = s.ln.Close()
	s.wg.Wait()
}

func (s *confWSServer) track(c net.Conn) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return false
	}
	s.live[c] = struct{}{}
	return true
}

func (s *confWSServer) acceptLoop() {
	defer s.wg.Done()
	for {
		c, err := s.ln.Accept()
		if err != nil {
			return
		}
		s.accepted.Add(1)
		if !s.track(c) {
			_ = c.Close()
			continue
		}
		s.wg.Add(1)
		go func() {
			defer s.wg.Done()
			defer func() { _ = c.Close() }()
			s.serve(c)
		}()
	}
}

func (s *confWSServer) serve(c net.Conn) {
	if tc, ok := c.(*net.TCPConn); ok {
		_ = tc.SetReadBuffer(4096) // a client that keeps writing fills the buffers fast
	}
	br := bufio.NewReader(c)
	req, err := http.ReadRequest(br)
	if err != nil {
		return
	}
	_, _ = io.Copy(io.Discard, req.Body)
	if !strings.EqualFold(req.Header.Get("Upgrade"), "websocket") {
		s.mu.Lock()
		s.httpURIs = append(s.httpURIs, req.Method+" "+req.URL.RequestURI())
		s.httpHdrs = append(s.httpHdrs, req.Header.Clone())
		s.mu.Unlock()
		status, body := 404, "{}"
		if s.fam.http != nil {
			status, body = s.fam.http(req.URL.Path)
		}
		_, _ = io.WriteString(c, fmt.Sprintf("HTTP/1.1 %d %s\r\nContent-Type: application/json\r\nContent-Length: %d\r\nConnection: close\r\n\r\n%s",
			status, http.StatusText(status), len(body), body))
		return
	}
	s.upgraded.Add(1)
	s.mu.Lock()
	s.handshakes = append(s.handshakes, req.Header.Clone())
	s.uris = append(s.uris, req.URL.RequestURI())
	s.mu.Unlock()
	if s.mode == wsNoHandshake {
		// Hold the connection until the cell ends (Close closes it).
		<-s.done // hold the connection, never answer
		return
	}
	sum := sha1.Sum([]byte(req.Header.Get("Sec-WebSocket-Key") + "258EAFA5-E914-47DA-95CA-C5AB0DC85B11")) //nolint:gosec // RFC 6455 requires SHA-1 for Sec-WebSocket-Accept
	resp := "HTTP/1.1 101 Switching Protocols\r\nUpgrade: websocket\r\nConnection: Upgrade\r\nSec-WebSocket-Accept: " +
		base64.StdEncoding.EncodeToString(sum[:]) + "\r\n"
	if p := req.Header.Get("Sec-WebSocket-Protocol"); p != "" {
		resp += "Sec-WebSocket-Protocol: " + strings.TrimSpace(strings.Split(p, ",")[0]) + "\r\n"
	}
	if _, err := io.WriteString(c, resp+"\r\n"); err != nil {
		return
	}
	switch s.mode {
	case wsMalformedFrame:
		_, _ = c.Write([]byte{0x83, 0x02, 'h', 'i'}) // opcode 3 is reserved
	case wsMalformedJSON:
		writeWSFrame(c, 0x1, []byte("{not json"))
		writeWSFrame(c, 0x1, []byte("\x00\x01 garbage"))
	case wsOversize:
		hdr := []byte{0x81, 127, 0, 0, 1, 0, 0, 0, 0, 0} // length 1<<40
		_, _ = c.Write(hdr)
	case wsErrorMsg:
		for _, m := range confWSErrorMessages {
			writeWSFrame(c, 0x1, []byte(m))
		}
	case wsCloseEarly:
		writeWSFrame(c, 0x8, []byte{0x03, 0xe8})
		return
	case wsCloseAbnormal:
		if tc, ok := c.(*net.TCPConn); ok {
			_ = tc.SetLinger(0)
		}
		return
	}
	if s.mode != wsOK && s.mode != wsNoRead {
		_, _ = io.Copy(io.Discard, br)
		return
	}
	for _, g := range s.fam.greet {
		writeWSFrame(c, 0x1, []byte(g))
	}
	ready := 0
	for {
		if s.mode == wsNoRead && ready >= s.fam.readyFrames {
			<-s.done // the family's setup is answered: never read again; the cell's Close ends this
			return
		}
		op, payload, err := readWSFrame(br)
		if err != nil {
			return
		}
		s.clientMsg.Add(1)
		switch op {
		case 0x8:
			writeWSFrame(c, 0x8, payload)
			return
		case 0x9:
			writeWSFrame(c, 0xA, payload)
		case 0x1:
			ready++
			s.mu.Lock()
			if len(s.texts) < 1000 {
				s.texts = append(s.texts, append([]byte(nil), payload...))
			}
			s.mu.Unlock()
			if s.fam.reply != nil {
				for _, r := range s.fam.reply(string(payload)) {
					writeWSFrame(c, 0x1, []byte(r))
				}
			}
		}
	}
}

// confWSErrorMessages are error events in the shapes the providers parse.
var confWSErrorMessages = []string{
	`{"type":"error","error":{"type":"server_error","code":"boom","message":"canned server error"}}`,
	`{"type":"Error","message":"canned server error","error":"canned server error"}`,
	`{"error":{"code":500,"message":"canned server error","status":"INTERNAL"}}`,
	`{"message_type":"error","message":"canned server error","error":"canned server error"}`,
	`{"type":"error","code":"boom","message":"canned server error"}`,
}

func writeWSFrame(w io.Writer, op byte, payload []byte) {
	hdr := []byte{0x80 | op}
	switch n := len(payload); {
	case n < 126:
		hdr = append(hdr, byte(n))
	case n < 65536:
		hdr = append(hdr, 126, byte(n>>8), byte(n))
	default:
		hdr = append(hdr, 127, 0, 0, 0, 0, byte(n>>24), byte(n>>16), byte(n>>8), byte(n))
	}
	_, _ = w.Write(append(hdr, payload...))
}

func readWSFrame(r *bufio.Reader) (op byte, payload []byte, err error) {
	var h [2]byte
	if _, err = io.ReadFull(r, h[:]); err != nil {
		return 0, nil, err
	}
	op = h[0] & 0x0f
	n := uint64(h[1] & 0x7f)
	switch n {
	case 126:
		var b [2]byte
		if _, err = io.ReadFull(r, b[:]); err != nil {
			return 0, nil, err
		}
		n = uint64(binary.BigEndian.Uint16(b[:]))
	case 127:
		var b [8]byte
		if _, err = io.ReadFull(r, b[:]); err != nil {
			return 0, nil, err
		}
		n = binary.BigEndian.Uint64(b[:])
	}
	var mask [4]byte
	if h[1]&0x80 != 0 {
		if _, err = io.ReadFull(r, mask[:]); err != nil {
			return 0, nil, err
		}
	}
	if n > 1<<26 {
		return 0, nil, io.ErrUnexpectedEOF
	}
	payload = make([]byte, n)
	if _, err = io.ReadFull(r, payload); err != nil {
		return 0, nil, err
	}
	if h[1]&0x80 != 0 {
		for i := range payload {
			payload[i] ^= mask[i%4]
		}
	}
	return op, payload, nil
}

// confWSFamilies are the wire families: the greeting a client of that provider
// waits for and the non-upgrade (token) endpoints it calls first. Families that
// need neither share the silent family.
var confWSFamilies = map[string]confWSFamily{
	// silent: the client returns without waiting for the server (deepgram,
	// flux, google live, mistral, openai realtime, azure MAI, gateway).
	"silent": {name: "silent"},
	// elevenlabs realtime: session_started first.
	"elevenlabs": {name: "elevenlabs", greet: []string{`{"message_type":"session_started","session_id":"conf"}`}},
	// assemblyai v3: Begin first.
	"assemblyai": {name: "assemblyai", greet: []string{`{"type":"Begin","id":"conf","expires_at":0}`}},
	// xai: transcript.created first.
	"xai": {name: "xai", greet: []string{`{"type":"transcript.created"}`}},
	// OpenAI-style realtime sessions (mistral, azure MAI): session.created first,
	// session.updated after the client's session.update.
	"realtime-session": {name: "realtime-session", readyFrames: 1, greet: []string{`{"type":"session.created","session":{"id":"conf"}}`}, reply: func(text string) []string {
		if strings.Contains(text, `"session.update"`) {
			return []string{`{"type":"session.updated","session":{"id":"conf"}}`}
		}
		return nil
	}},
	// google live: setupComplete after the client's setup message.
	"google": {name: "google", readyFrames: 1, reply: func(text string) []string {
		if strings.Contains(text, `"setup"`) {
			return []string{`{"setupComplete":{}}`}
		}
		return nil
	}},
	// cartesia: POST /access-token before the socket.
	"cartesia": {name: "cartesia", http: func(path string) (int, string) {
		if strings.HasSuffix(path, "/access-token") {
			return 200, `{"token":"conf-access-token"}`
		}
		return 404, "{}"
	}},
}
