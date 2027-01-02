package websocket

import (
	"io"
	"strconv"
	"unicode/utf8"

	"golang.org/x/net/websocket"
)

// CloseError is the ReceiveMessageOrClose error for a close frame from the
// peer: its status code (1005 when the frame carries none, as the TS `ws`
// close event) and its reason text. It matches io.EOF (errors.Is), so code
// that ends a stream on a close, IsCleanClose included, reads it as before.
type CloseError struct {
	Code   int
	Reason string
}

// Error names the code and reason: "websocket: connection closed (code N)"
// or "... (code N: reason)".
func (e *CloseError) Error() string {
	s := "websocket: connection closed (code " + strconv.Itoa(e.Code)
	if e.Reason != "" {
		s += ": " + e.Reason
	}
	return s + ")"
}

// Is reports io.EOF: a close frame ends the stream as ReceiveMessage's
// io.EOF does.
func (e *CloseError) Is(target error) bool { return target == io.EOF }

// ReceiveMessageOrClose is ReceiveMessage that reports a close frame from
// the peer as a *CloseError.
func ReceiveMessageOrClose(conn *websocket.Conn) (data []byte, binary bool, err error) {
	return receiveMessage(conn)
}

// maxClosePayload is the control frame payload limit (RFC 6455 5.5).
const maxClosePayload = 125

// readCloseFrame reads the payload of a close frame (at most
// maxClosePayload bytes) into a *CloseError.
func readCloseFrame(r io.Reader, payloadLen int) error {
	n := min(max(payloadLen, 0), maxClosePayload)
	payload := make([]byte, n)
	n, _ = io.ReadFull(r, payload)
	code, reason := parseClosePayload(payload[:n])
	return &CloseError{Code: code, Reason: reason}
}

// parseClosePayload reads a close frame payload as the TS `ws` close event
// does: the status code (1005 when there is none) and the reason, kept only
// when it is valid UTF-8.
func parseClosePayload(payload []byte) (code int, reason string) {
	code = 1005
	if len(payload) >= 2 {
		code = int(payload[0])<<8 | int(payload[1])
		if r := payload[2:]; utf8.Valid(r) {
			reason = string(r)
		}
	}
	return code, reason
}
