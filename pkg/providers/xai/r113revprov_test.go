package xai

import (
	"context"
	"errors"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	wsutil "github.com/digitallysavvy/go-ai/pkg/providerutils/websocket"
)

// r113revprovCtxErrAudio is an audio stream whose Next fails with the
// context's error, as a blocked read does when the stream is cancelled.
type r113revprovCtxErrAudio struct{}

func (r113revprovCtxErrAudio) Next(ctx context.Context) ([]byte, error) { return nil, ctx.Err() }
func (r113revprovCtxErrAudio) Cancel(error)                             {}

// A read that fails because the stream was cancelled is not reported on
// sendErrCh: run() would otherwise pick between that error and the
// cancellation cause at random, and the caller's cause could be replaced by
// context.Canceled (seen once in 1,500 runs of TestR94provbTranscriptionAbortCause).
func TestR113revprovPumpAudioDoesNotReportCancellation(t *testing.T) {
	for i := 0; i < 200; i++ {
		ctx, cancel := context.WithCancelCause(context.Background())
		cancel(errors.New("r113revprov cause"))
		s := &xaiTranscriptionStream{Session: wsutil.NewSession[provider.TranscriptionStreamPart](ctx)}
		errCh := make(chan error, 1)
		s.pumpAudio(nil, r113revprovCtxErrAudio{}, make(chan struct{}, 1), errCh)
		select {
		case err := <-errCh:
			t.Fatalf("run %d: cancellation reported as %v", i, err)
		default:
		}
	}
}
