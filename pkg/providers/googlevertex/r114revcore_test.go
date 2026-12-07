package googlevertex

import (
	"context"
	"errors"
	"net/http/httptest"
	"strings"
	"testing"

	"golang.org/x/net/websocket"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	wsutil "github.com/digitallysavvy/go-ai/pkg/providerutils/websocket"
)

type r114revcoreNoAudio struct{}

func (r114revcoreNoAudio) Next(ctx context.Context) ([]byte, error) { return nil, ctx.Err() }
func (r114revcoreNoAudio) Cancel(error)                             {}

// With manual activity detection the first frame is activityStart. A send that
// fails because the stream was cancelled is not reported on the error channel:
// run() would pick between it and the cancellation cause at random.
func TestR114revcoreManualActivityStartDoesNotReportCancellation(t *testing.T) {
	srv := httptest.NewServer(websocket.Handler(func(c *websocket.Conn) { _ = c.Close() }))
	defer srv.Close()
	for i := 0; i < 100; i++ {
		conn, err := websocket.Dial("ws"+strings.TrimPrefix(srv.URL, "http"), "", srv.URL)
		if err != nil {
			t.Fatal(err)
		}
		_ = conn.Close() // every send fails
		ctx, cancel := context.WithCancelCause(context.Background())
		cancel(errors.New("r114revcore cause"))
		s := &geminiLiveTranscriptionStream{Session: wsutil.NewSession[provider.TranscriptionStreamPart](ctx)}
		setup := make(chan struct{})
		close(setup)
		errCh := make(chan error, 1)
		s.pumpAudio(conn, r114revcoreNoAudio{}, setup, 16000, true, make(chan struct{}, 1), errCh)
		select {
		case err := <-errCh:
			t.Fatalf("run %d: cancellation reported as %v", i, err)
		default:
		}
	}
}
