package websocket

import (
	"context"
	"time"

	"golang.org/x/net/websocket"

	"github.com/digitallysavvy/go-ai/pkg/internal/guard"
)

// Frame is one received data message from ReceiveFrames, or the terminal
// error that ended it. Err is set only on the last frame, and Data is nil then.
type Frame struct {
	// Data is the message payload. For a text message (Binary false) it is the
	// UTF-8 text with a leading BOM dropped, exactly what ReceiveLoop's
	// Message.Text holds. For a binary message (Binary true) it is the raw
	// bytes, undecoded (TS onMessageBinary, connect-to-websocket.ts: a
	// non-string frame goes to onMessageBinary as Uint8Array when set).
	// Data is freshly allocated per frame and owned by the receiver.
	Data   []byte
	Binary bool
	Err    error
}

// ReceiveFrames is the binary-aware twin of ReceiveLoop. It reads whole
// messages from conn (ReceiveMessage) and sends each on out, text and binary
// frames interleaved in wire order, until a read error occurs or ctx is done.
//
// Contract:
//   - Order: frames arrive on out in exactly the order the peer sent them
//     (TS promise tail, connect-to-websocket.ts "tail").
//   - Terminal frame: a read error is sent as one last Frame{Err: err} and the
//     function returns. A clean peer close is io.EOF (see IsCleanClose); any
//     other error is abnormal: socket failure, ErrInvalidUTF8Text,
//     ErrMessageTooLarge (conn.MaxPayloadBytes, default
//     websocket.DefaultMaxPayloadBytes), ErrFragmentation, ErrInvalidOpcode.
//   - Backpressure: the send on out blocks, so no frame is ever dropped; a
//     slow consumer slows the read loop.
//   - Cancellation: when ctx is done the function returns without sending
//     anything more, even if blocked in a read or in a send to a consumer
//     that stopped reading, so the goroutine never leaks. To unblock the read
//     it sets a read deadline in the past on conn: the connection is unusable
//     for reading afterwards and the caller should close it.
//   - out is owned by the caller: ReceiveFrames never closes it. The caller
//     may close it after ReceiveFrames returns (run it in a goroutine and
//     close out after it, or watch for the terminal Err frame).
//   - ReceiveFrames must not run concurrently with another receive on conn.
func ReceiveFrames(ctx context.Context, conn *websocket.Conn, out chan<- Frame) {
	// Unblock a read that is waiting for the peer once ctx is done.
	// SetReadDeadline reaches the connection a DialOptions.WrapConn hook may
	// have wrapped (caller code): the AfterFunc goroutine only starts the
	// guarded one, so a panic or runtime.Goexit of the hook's SetReadDeadline
	// does not end the process. On a fault the connection is closed in done, so the
	// pending read still ends (see Cancellation above).
	stop := context.AfterFunc(ctx, func() {
		guard.Go("WebSocket read deadline", func() {
			_ = conn.SetReadDeadline(time.Unix(1, 0))
		}, func(f *guard.Fault) {
			if f != nil {
				// the deadline was not set: end the pending read by closing
				_ = conn.Close()
			}
		})
	})
	defer stop()
	for {
		data, binary, err := ReceiveMessage(conn)
		if ctx.Err() != nil {
			return
		}
		f := Frame{Data: data, Binary: binary, Err: err}
		if err == nil && !binary {
			f.Data = []byte(frameText(string(data)))
		}
		select {
		case out <- f:
		case <-ctx.Done():
			return
		}
		if err != nil {
			return
		}
	}
}
