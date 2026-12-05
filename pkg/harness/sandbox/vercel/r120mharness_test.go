package vercel

import (
	"context"
	"io"
	"net/http"
	"runtime"
	"strings"
	"testing"
	"time"

	httpinternal "github.com/digitallysavvy/go-ai/pkg/internal/http"
	"github.com/digitallysavvy/go-ai/pkg/providerutils"
)

type r120mharnessTransport func(*http.Request) (*http.Response, error)

func (f r120mharnessTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// Round 120 (typed scan: the log goroutine reaches a transport that can be a
// caller's http.Client, OIDCRefresh.HTTPClient refreshes inside it): a panic or a
// runtime.Goexit of that transport must not end the process or leave Wait and the
// readers on logsDone for good. The streams end with the fault as their error
// (never a clean EOF) and Wait returns.
func TestR120mharnessLogStreamFaultEndsTheStreamsWithAnError(t *testing.T) {
	for name, fault := range map[string]func(){"panic": func() { panic("r120 transport boom") }, "goexit": runtime.Goexit} {
		t.Run(name, func(t *testing.T) {
			f := newFakeServer()
			t.Cleanup(f.Close)
			f.CommandFn = func(_, _ string, _ []string, _ string, _ map[string]string) CommandScript {
				return CommandScript{Stdout: "out", ExitCode: 0}
			}
			sbx := newTestSandbox(t, f, "sbx_r120")
			sbx.client.http = httpinternal.NewClient(httpinternal.Config{
				BaseURL: f.URL(),
				HTTPClient: &http.Client{Transport: r120mharnessTransport(func(r *http.Request) (*http.Response, error) {
					if strings.HasSuffix(r.URL.Path, "/logs") {
						fault()
					}
					return http.DefaultTransport.RoundTrip(r)
				})},
			})
			bg := context.Background()
			p, err := sbx.SpawnCommand(bg, "cmd", nil, "", nil)
			if err != nil {
				t.Fatal(err)
			}
			read := make(chan error, 1)
			go func() { _, rerr := io.ReadAll(p.Stdout()); read <- rerr }()
			waited := make(chan struct{})
			go func() { defer close(waited); _, _ = p.Wait(bg) }()
			select {
			case rerr := <-read:
				if rerr == nil {
					t.Fatal("the stdout reader got a clean EOF although the log stream faulted")
				}
				if name == "panic" && !strings.Contains(rerr.Error(), "r120 transport boom") {
					t.Fatalf("reader error = %v, want the transport panic", rerr)
				}
				if name == "goexit" && !strings.Contains(rerr.Error(), "ended its goroutine") {
					t.Fatalf("reader error = %v, want the Goexit", rerr)
				}
			case <-time.After(30 * time.Second): // failure net only
				t.Fatal("HANG: the stdout reader was never released")
			}
			select {
			case <-waited:
			case <-time.After(30 * time.Second): // failure net only
				t.Fatal("HANG: Wait never returned")
			}
		})
	}
}

// The kill-on-cancel hook runs the kill request on a goroutine the runtime
// starts (context.AfterFunc), through the same transport: a fault of it is
// dropped like the kill's own error and never ends the process (round 120).
func TestR120mharnessKillOnCancelTransportFaultIsDropped(t *testing.T) {
	for name, fault := range map[string]func(){"panic": func() { panic("r120 kill boom") }, "goexit": runtime.Goexit} {
		t.Run(name, func(t *testing.T) {
			f := newFakeServer()
			t.Cleanup(f.Close)
			f.CommandFn = func(_, _ string, _ []string, _ string, _ map[string]string) CommandScript {
				return CommandScript{Stdout: "out", ExitCode: 0}
			}
			sbx := newTestSandbox(t, f, "sbx_r120k")
			killed := make(chan struct{}, 1)
			sbx.client.http = httpinternal.NewClient(httpinternal.Config{
				BaseURL: f.URL(),
				HTTPClient: &http.Client{Transport: r120mharnessTransport(func(r *http.Request) (*http.Response, error) {
					if strings.HasSuffix(r.URL.Path, "/kill") {
						select {
						case killed <- struct{}{}:
						default:
						}
						fault()
					}
					return http.DefaultTransport.RoundTrip(r)
				})},
			})
			ctx, cancel := context.WithCancel(context.Background())
			if _, err := NewSession(sbx).Spawn(ctx, providerutils.SandboxProcessOptions{Command: "cmd"}); err != nil {
				t.Fatal(err)
			}
			cancel()
			select {
			case <-killed: // the hook ran the kill request and the transport faulted
			case <-time.After(30 * time.Second): // failure net only
				t.Fatal("the kill-on-cancel hook never ran")
			}
		})
	}
}
