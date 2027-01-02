package toolwebfetch

import (
	"context"
	"errors"
	"io"
	"net/http"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// TS web-fetch-tool.test.ts: controller.abort(new Error('Cancelled')) makes the
// call reject with the caller's reason, not a generic abort error.
func TestCancellationKeepsTheCallersCause(t *testing.T) {
	cause := errors.New("Cancelled")
	blockingBody := &fakeTransport{handler: func(req *http.Request) (*http.Response, error) {
		pr, pw := io.Pipe()
		go func() {
			<-req.Context().Done()
			_ = pw.CloseWithError(req.Context().Err())
		}()
		h := http.Header{}
		h.Set("Content-Type", "text/plain")
		return &http.Response{StatusCode: 200, Header: h, Body: pr, Request: req}, nil
	}}
	for name, tr := range map[string]*fakeTransport{
		"request": blockingTransport(),
		"body":    blockingBody,
	} {
		t.Run(name, func(t *testing.T) {
			tool := newTool(t, Options{Transport: tr})
			ctx, cancel := context.WithCancelCause(context.Background())
			time.AfterFunc(20*time.Millisecond, func() { cancel(cause) })
			_, err := tool.Execute(ctx, map[string]interface{}{"url": "https://example.com/"}, types.ToolExecutionOptions{})
			if !errors.Is(err, cause) {
				t.Fatalf("err = %v, want the caller's cause", err)
			}
		})
	}
}
