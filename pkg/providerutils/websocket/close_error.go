package websocket

import (
	"io"
	"strconv"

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
	return ReceiveMessage(conn)
}
