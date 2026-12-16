// Package websocket is the Go equivalent of the TypeScript AI SDK's
// connectToWebSocket helper (packages/provider-utils/src/connect-to-websocket.ts):
// a small, transport-generic layer over golang.org/x/net/websocket that every
// WebSocket-backed provider stream (streaming transcription, realtime
// sessions) builds on, instead of each provider re-implementing dial/send/
// receive plumbing.
//
// Unlike the JS WebSocket API (event callbacks), Go providers drive a
// goroutine + channel loop, so this package exposes the equivalent primitives
// directly rather than an event-driven connection object:
//
//   - Dial opens the connection (DialContext, headers, subprotocols, and the
//     Origin handshake header x/net/websocket requires).
//   - ReceiveLoop continuously reads text frames into a channel until an
//     error occurs or ctx is done, mirroring onMessageText/onSocketError/
//     onClose.
//   - Send writes a frame, honoring ctx cancellation.
//   - IsCleanClose distinguishes a clean WebSocket close (TS onClose) from an
//     abnormal disconnection (TS onSocketError): golang.org/x/net/websocket
//     surfaces both as a plain error from Message.Receive, with a clean close
//     reported as io.EOF.
package websocket

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"github.com/digitallysavvy/go-ai/pkg/internal/errwalk"
	"github.com/digitallysavvy/go-ai/pkg/internal/urlnorm"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/digitallysavvy/go-ai/pkg/internal/guard"
	"golang.org/x/net/websocket"

	"github.com/digitallysavvy/go-ai/pkg/internal/testseam"
	"github.com/digitallysavvy/go-ai/pkg/internal/textdecode"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
)

// DialOptions configures Dial. Both fields are optional.
type DialOptions struct {
	// Headers are additional headers sent with the WebSocket opening
	// handshake (e.g. Authorization, x-api-key). Empty values are omitted,
	// mirroring TS connectToWebSocket's removeUndefinedEntries.
	Headers map[string]string

	// Protocols are the WebSocket subprotocols offered in the handshake
	// (Sec-WebSocket-Protocol), mirroring TS's `protocols` option.
	Protocols []string

	// WrapConn, when set, wraps the raw network connection (after TLS for
	// wss) before the WebSocket handshake. It lets a caller observe bytes
	// x/net/websocket does not expose, such as a close frame's status code.
	// Reads on the wrapper happen on the connection's reading goroutine.
	WrapConn func(net.Conn) net.Conn
}

// Dial opens a client WebSocket connection to rawURL, mirroring TS
// connectToWebSocket's constructor step: DialContext (rather than
// websocket.Dial/DialConfig, which always dial against
// context.Background()) so a cancelled ctx fails a pending handshake and
// cleans up the socket, instead of leaving an unread, unclosed connection
// behind if the dial completes after the caller has already given up on it.
//
// golang.org/x/net/websocket requires an Origin handshake header (unlike a
// browser or Node WebSocket client, which TS's connectToWebSocket never sets
// itself). Absent a documented origin for these server-to-server provider
// connections, the target URL's own origin is used — a same-origin handshake
// header rather than the historical hardcoded "http://localhost/" every
// caller used to duplicate.
func Dial(ctx context.Context, rawURL string, opts DialOptions) (*websocket.Conn, error) {
	origin, err := deriveOrigin(rawURL)
	if err != nil {
		return nil, err
	}

	wsConfig, err := websocket.NewConfig(rawURL, origin)
	if err != nil {
		return nil, err
	}
	if len(opts.Protocols) > 0 {
		wsConfig.Protocol = opts.Protocols
	}
	if len(opts.Headers) > 0 {
		wsConfig.Header = http.Header{}
		for k, v := range opts.Headers {
			if v != "" {
				wsConfig.Header.Set(k, v)
			}
		}
	}

	var conn *websocket.Conn
	if opts.WrapConn != nil || testseam.DialConnHook() != nil {
		wrap := opts.WrapConn
		if wrap == nil {
			wrap = func(c net.Conn) net.Conn { return c }
		}
		conn, err = dialWrapped(ctx, wsConfig, wrap)
	} else {
		conn, err = wsConfig.DialContext(ctx)
	}
	if err != nil {
		err = redactDialError(rawURL, err)
		// TS onAbort(abortSignal.reason): a context that was ended WITH a cause
		// reports that cause, errors.Is-able, on top of the dial failure.
		if cause := context.Cause(ctx); ctx.Err() != nil && cause != nil && cause != ctx.Err() { //nolint:errorlint // identity of the context's own error
			err = &dialAbortError{err: err, cause: cause}
		}
		return nil, err
	}
	return conn, nil
}

// dialAbortError is a dial failure of a context ended with a cause. Its text
// is the dial failure's (the cause is the caller's value, never formatted
// here); errors.Is / As reach both.
type dialAbortError struct{ err, cause error }

func (e *dialAbortError) Error() string   { return e.err.Error() }
func (e *dialAbortError) Unwrap() []error { return []error{e.err, e.cause} }

// redactDialError strips the query string and any embedded userinfo
// (user:password@ or a bare token before the @) from rawURL before folding
// it into a dial failure's error message. Some providers (e.g. Cartesia's
// streaming transcription) place a bearer/access token directly in the
// WebSocket URL's query string, since the handshake has no header-based
// alternative, and a URL can just as easily carry credentials as userinfo
// (wss://user:token@host/...); x/net/websocket's *websocket.DialError.Error()
// includes the full dial URL verbatim (query string, userinfo and all), so
// an unredacted dial error would put a live secret into an error that
// calling code commonly logs or surfaces. The underlying cause (e.g. "dial
// tcp ...: connection refused") is preserved via %w so errors.Is still
// matches it.
func redactDialError(rawURL string, err error) error {
	redacted := redactURL(rawURL)
	var dialErr *websocket.DialError
	if errwalk.AsTarget(err, &dialErr) && dialErr.Err != nil {
		return fmt.Errorf("websocket dial %s: %w", redacted, dialErr.Err)
	}
	return fmt.Errorf("websocket dial %s: %w", redacted, err)
}

// redactURL returns rawURL with its query string and any userinfo removed.
// Falls back to returning rawURL unchanged if it fails to parse (defense in
// depth only -- Dial itself already parses rawURL successfully before this
// is reached).
func redactURL(rawURL string) string {
	u, err := url.Parse(rawURL)
	if err != nil {
		return rawURL
	}
	u.RawQuery = ""
	u.User = nil
	return u.String()
}

// deriveOrigin returns the http(s) origin (scheme + host, root path) for a
// ws(s) target URL, e.g. "wss://api.example.com/v1/stream?x=1" ->
// "https://api.example.com/".
func deriveOrigin(rawURL string) (string, error) {
	target, err := url.Parse(rawURL)
	if err != nil {
		return "", err
	}
	origin := *target
	switch origin.Scheme {
	case "wss":
		origin.Scheme = "https"
	case "ws":
		origin.Scheme = "http"
	}
	origin.User = nil // an origin has no userinfo (never echo credentials)
	origin.Path = "/"
	origin.RawPath = ""
	origin.RawQuery = ""
	origin.Fragment = ""
	return origin.String(), nil
}

// Message is one received text frame, or the terminal error that ended the
// receive loop.
type Message struct {
	Text string
	Err  error
}

// ReceiveLoop continuously reads text frames from conn and forwards each one
// (or the terminal error) on out, until a read error occurs or ctx is done.
// It mirrors TS connectToWebSocket's onmessage/onerror/onclose wiring, run on
// a dedicated goroutine since Go has no event-driven WebSocket API to hang
// callbacks off of.
func ReceiveLoop(ctx context.Context, conn *websocket.Conn, out chan<- Message) {
	for {
		msg, err := receiveText(conn)
		select {
		case out <- Message{Text: msg, Err: err}:
		case <-ctx.Done():
			return
		}
		if err != nil {
			return
		}
	}
}

// Receive reads a single text frame from conn, honoring ctx cancellation.
// Callers that pump messages continuously should prefer ReceiveLoop, run on
// its own goroutine; Receive is for callers that pull one message per call
// (e.g. a caller-driven duplex session rather than a push-based stream).
func Receive(ctx context.Context, conn *websocket.Conn) (string, error) {
	done := recvResults.Get().(chan Message)
	// the connection may wrap the caller's net.Conn (DialOptions.WrapConn):
	// a fault there is the call's error (round 118). Exactly one result is sent:
	// by the body when it returns, by the guard's done when it faulted.
	guard.Go("WebSocket read", func() {
		msg, err := receiveText(conn)
		done <- Message{Text: msg, Err: err}
	}, func(f *guard.Fault) {
		if f != nil {
			done <- Message{Err: f}
		}
	})
	select {
	case <-ctx.Done():
		return "", context.Cause(ctx) // TS onAbort(abortSignal.reason); the channel is not reused: the goroutine still sends
	case res := <-done:
		recvResults.Put(done)
		return res.Text, res.Err
	}
}

// recvResults and sendResults recycle the one-slot result channel of a call
// (Send runs once per audio chunk of a stream: a channel per call was an
// allocation the guard's two closures would have added to; round 120). A
// channel goes back only once its one result was received.
var (
	recvResults = sync.Pool{New: func() any { return make(chan Message, 1) }}
	sendResults = sync.Pool{New: func() any { return make(chan error, 1) }}
)

// Send writes v (a string for a text frame, or []byte for a binary frame) to
// conn, mirroring golang.org/x/net/websocket.Message's type-based framing so
// callers get the same wire behavior as TS's `socket.send(value)`. The write
// runs on its own goroutine so a cancelled ctx unblocks the caller even if
// the underlying write is hung.
func Send(ctx context.Context, conn *websocket.Conn, v interface{}) error {
	done := sendResults.Get().(chan error)
	// Exactly one result is sent: by the body when the write returns, by the
	// guard's done when it faulted.
	guard.Go("WebSocket write", func() { done <- websocket.Message.Send(conn, v) }, func(f *guard.Fault) {
		if f != nil {
			done <- f
		}
	})
	select {
	case <-ctx.Done():
		return context.Cause(ctx) // TS onAbort(abortSignal.reason); the channel is not reused: the goroutine still sends
	case err := <-done:
		sendResults.Put(done)
		return err
	}
}

// ErrInvalidUTF8Text is the receive error for a text frame that is not valid
// UTF-8. Node's WebSocket (undici) fails the connection: it sends a close
// frame with status 1007 and reason "Received invalid UTF-8 in text frame."
// and reports a socket error (TS connectToWebSocket onSocketError). Receive
// and ReceiveLoop do the same: the close frame is sent and this error (not a
// clean close) ends the loop. The caller still closes the connection.
var ErrInvalidUTF8Text = errors.New("Received invalid UTF-8 in text frame.") //nolint:staticcheck // Node (undici) reason text

// frame is one received data frame and its opcode.
type frame struct {
	data       []byte
	binaryType bool
}

// frameCodec receives a frame with its opcode, which websocket.Message hides.
var frameCodec = websocket.Codec{
	Marshal: func(v interface{}) ([]byte, byte, error) {
		b, _ := v.([]byte)
		return b, websocket.CloseFrame, nil
	},
	Unmarshal: func(data []byte, payloadType byte, v interface{}) error {
		f := v.(*frame)
		f.data, f.binaryType = data, payloadType == websocket.BinaryFrame
		return nil
	},
}

// receiveText reads one whole message (ReceiveMessage: continuation frames
// joined, as Node delivers event.data) as TS readWebSocketMessageText
// (websocket.ts 49) sees it: a text message's leading BOM is dropped and
// invalid UTF-8 in the whole message fails the connection (close 1007,
// ErrInvalidUTF8Text); a binary message goes through TextDecoder (BOM
// dropped, one U+FFFD per maximal invalid subpart). One frame per message
// split a fragmented message and failed UTF-8 split across fragments.
func receiveText(conn *websocket.Conn) (string, error) {
	data, _, err := ReceiveMessage(conn)
	if err != nil {
		return "", err
	}
	return frameText(string(data)), nil
}

// frameText drops a leading BOM and decodes invalid UTF-8 (binary frames)
// with TextDecoder replacement.
func frameText(msg string) string {
	if !utf8.ValidString(msg) || strings.HasPrefix(msg, "\ufeff") {
		return textdecode.UTF8([]byte(msg))
	}
	return msg
}

// IsCleanClose reports whether err represents a clean WebSocket close (TS
// connectToWebSocket's onClose) rather than an abnormal disconnection (TS's
// onSocketError). golang.org/x/net/websocket surfaces both as a plain error
// from Message.Receive with no close-code information to key on; a clean
// close is reported as io.EOF, so any other non-nil error is a socket-level
// error that must fail the stream rather than finish it silently.
func IsCleanClose(err error) bool {
	return errwalk.Is(err, io.EOF)
}

// dialWrapped mirrors websocket.Config.DialContext, but hands the raw
// connection to wrap before the handshake. Errors are *websocket.DialError,
// like DialContext's.
func dialWrapped(ctx context.Context, config *websocket.Config, wrap func(net.Conn) net.Conn) (*websocket.Conn, error) {
	if config.Location == nil {
		return nil, &websocket.DialError{Config: config, Err: websocket.ErrBadWebSocketLocation}
	}
	if config.Origin == nil {
		return nil, &websocket.DialError{Config: config, Err: websocket.ErrBadWebSocketOrigin}
	}
	dialer := config.Dialer
	if dialer == nil {
		dialer = &net.Dialer{}
	}
	var raw net.Conn
	var err error
	addr := config.Location.Host
	switch config.Location.Scheme {
	case "ws":
		if config.Location.Port() == "" {
			addr = net.JoinHostPort(config.Location.Hostname(), "80")
		}
		raw, err = dialer.DialContext(ctx, "tcp", addr)
	case "wss":
		if config.Location.Port() == "" {
			addr = net.JoinHostPort(config.Location.Hostname(), "443")
		}
		raw, err = (&tls.Dialer{NetDialer: dialer, Config: config.TlsConfig}).DialContext(ctx, "tcp", addr)
	default:
		err = websocket.ErrBadScheme
	}
	if err != nil {
		return nil, &websocket.DialError{Config: config, Err: err}
	}
	client := wrap(raw)
	if h := testseam.DialConnHook(); h != nil {
		client = h(client)
	}

	var ws *websocket.Conn
	var wsErr error
	done := make(chan struct{})
	// the handshake reads and writes the (possibly caller's) wrapped
	// connection: a fault there is the dial error (round 118)
	guard.Go("WebSocket handshake", func() {
		var e error
		ws, e = websocket.NewClient(config, client)
		if e != nil {
			wsErr = &websocket.DialError{Config: config, Err: e}
		}
	}, func(f *guard.Fault) {
		if f != nil {
			ws, wsErr = nil, &websocket.DialError{Config: config, Err: f}
		}
		close(done)
	})
	select {
	case <-ctx.Done():
		_ = client.SetDeadline(time.Now())
		<-done
		_ = client.Close()
		return nil, &websocket.DialError{Config: config, Err: context.Cause(ctx)}
	case <-done:
		if wsErr != nil {
			_ = client.Close()
			return nil, wsErr
		}
		return ws, nil
	}
}

// ToWebSocketURL converts http to ws and https to wss after WHATWG URL
// parsing. It accepts existing ws and wss URLs and requires a host.
// Other schemes or a missing host produce an InvalidArgumentError on baseURL.
// An input rejected by the parser returns "Invalid URL".
func ToWebSocketURL(rawURL string) (string, error) {
	u, err := urlnorm.Parse(rawURL)
	if err != nil {
		return "", err
	}
	switch u.Scheme {
	case "http":
		u.Scheme = "ws"
	case "https":
		u.Scheme = "wss"
	}
	// A websocket URL that is not ws(s) or names no host would be dialled as the
	// local machine (or not at all) with the caller's credentials in the headers.
	if (u.Scheme != "ws" && u.Scheme != "wss") || u.Host == "" {
		return "", providererrors.NewArgumentError("baseURL", "a websocket URL can only be built from an http, https, ws or wss base URL that names a host (for example https://api.example.com/v1)", nil)
	}
	return u.String(), nil
}
