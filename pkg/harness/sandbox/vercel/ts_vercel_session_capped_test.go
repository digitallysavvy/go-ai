package vercel

// Ports of the capped run (maxOutputLength) and readBinaryFile cases of
// vercel-sandbox-session.test.ts that the older bounded-run tests only
// approximate.

import (
	"context"
	"errors"
	"net/http"
	"reflect"
	"strings"
	"testing"
	"time"

	httpinternal "github.com/digitallysavvy/go-ai/pkg/internal/http"
	"github.com/digitallysavvy/go-ai/pkg/providerutils"
)

func TestTSVercelSessionCappedRun(t *testing.T) {
	// TS: packages/sandbox-vercel/src/vercel-sandbox-session.test.ts :: VercelSandboxSession > run > drains capped output to completion without using native output buffers
	t.Run("drains capped output to completion without using native output buffers", func(t *testing.T) {
		f := newFakeServer()
		defer f.Close()
		chunks := make([]string, 512)
		for i := range chunks {
			chunks[i] = strings.Repeat("x", 64*1024)
		}
		var calls int
		var gotArgs []string
		var gotCWD string
		var gotEnv map[string]string
		f.CommandFn = func(_, cmd string, args []string, cwd string, env map[string]string) CommandScript {
			calls++
			gotArgs, gotCWD, gotEnv = append([]string{cmd}, args...), cwd, env
			return CommandScript{Stdout: "ab", Stderr: "error!", StdoutChunks: chunks, ExitCode: 7}
		}
		sbx := newTestSandbox(t, f, "sbx_capped_drain")
		got, err := NewSession(sbx).Run(context.Background(), providerutils.SandboxProcessOptions{
			Command: "noisy command; save-results; exit 7", WorkingDirectory: "/work", Env: map[string]string{"NAME": "value"}, MaxOutputLength: 4,
		})
		if err != nil {
			t.Fatal(err)
		}
		want := providerutils.SandboxRunResult{ExitCode: 7, Stdout: "abxx", Stderr: "erro", StdoutLength: 2 + 32*1024*1024, StderrLength: 6}
		if got != want {
			t.Fatalf("result = %+v, want %+v", got, want)
		}
		f.mu.Lock()
		defer f.mu.Unlock()
		// The stream was read to the end (the length counts all 512 chunks),
		// the command was started once, detached, and never killed. TS also
		// asserts the native stdout()/stderr() buffers are not used: Go has
		// no such buffers, so that assertion is not made.
		if calls != 1 || !reflect.DeepEqual(f.runWaits, []bool{false}) || f.kills != 0 {
			t.Fatalf("starts=%d waitFlags=%v kills=%d, want one detached start and no kill", calls, f.runWaits, f.kills)
		}
		if !reflect.DeepEqual(gotArgs, []string{"bash", "-c", "noisy command; save-results; exit 7"}) || gotCWD != "/work" || !reflect.DeepEqual(gotEnv, map[string]string{"NAME": "value"}) {
			t.Fatalf("command = %v cwd=%q env=%v", gotArgs, gotCWD, gotEnv)
		}
	})

	// TS: packages/sandbox-vercel/src/vercel-sandbox-session.test.ts :: VercelSandboxSession > run > preserves Unicode code units and empty output with a cap
	t.Run("preserves Unicode code units and empty output with a cap", func(t *testing.T) {
		// TS input is "a😀b\ud800" (a lone surrogate, 5 UTF-16 units) with
		// cap 2 and expects "a\ud83d" (the high surrogate of the pair) and
		// stdoutLength 5. A Go string cannot hold a lone surrogate: the
		// nearest input replaces it with U+FFFD (what Go's JSON decoding of
		// the wire line gives), which is also 5 UTF-16 units. A Go string
		// cannot hold the half pair either, so the assertion that the kept
		// text is "a\ud83d" is not made: the cut pair is dropped whole ("a").
		f := newFakeServer()
		defer f.Close()
		f.CommandFn = func(_, _ string, _ []string, _ string, _ map[string]string) CommandScript {
			return CommandScript{Stdout: "a😀b�"}
		}
		got, err := NewSession(newTestSandbox(t, f, "sbx_capped_unicode")).Run(context.Background(), providerutils.SandboxProcessOptions{Command: "unicode", MaxOutputLength: 2})
		if err != nil {
			t.Fatal(err)
		}
		want := providerutils.SandboxRunResult{ExitCode: 0, Stdout: "a", Stderr: "", StdoutLength: 5, StderrLength: 0}
		if got != want {
			t.Fatalf("result = %+v, want %+v", got, want)
		}
	})

	// TS: packages/sandbox-vercel/src/vercel-sandbox-session.test.ts :: VercelSandboxSession > run > forwards cancellation to waiting and log streaming with a cap
	t.Run("forwards cancellation to waiting and log streaming with a cap", func(t *testing.T) {
		reason := errors.New("cancelled")
		// The caller's context reaches the start request: cancelling it while
		// the command is starting aborts that request.
		t.Run("start request", func(t *testing.T) {
			f := newFakeServer()
			defer f.Close()
			f.blockStart = true
			f.startEnded = make(chan struct{}, 2)
			ctx, cancel := context.WithCancelCause(context.Background())
			defer cancel(nil)
			done := make(chan error, 1)
			go func() {
				_, err := NewSession(newTestSandbox(t, f, "sbx_capped_start")).Run(ctx, providerutils.SandboxProcessOptions{Command: "command", MaxOutputLength: 4})
				done <- err
			}()
			time.Sleep(100 * time.Millisecond)
			cancel(reason)
			select {
			case err := <-done:
				if !errors.Is(err, reason) {
					t.Fatalf("Run = %v, want the abort reason", err)
				}
			case <-time.After(5 * time.Second):
				t.Fatal("Run did not return")
			}
			select {
			case <-f.startEnded:
			case <-time.After(5 * time.Second):
				t.Fatal("the start request was not aborted")
			}
		})
		// The wait request and the log stream are both aborted, and the
		// in-flight command is killed once.
		t.Run("wait and logs", func(t *testing.T) {
			f := newFakeServer()
			defer f.Close()
			f.blockWait, f.blockLogs = true, true
			f.waitEnded = make(chan struct{}, 2)
			f.logsStarted = make(chan struct{})
			f.logsEnded = make(chan struct{}, 2)
			ctx, cancel := context.WithCancelCause(context.Background())
			defer cancel(nil)
			done := make(chan error, 1)
			go func() {
				_, err := NewSession(newTestSandbox(t, f, "sbx_capped_wait")).Run(ctx, providerutils.SandboxProcessOptions{Command: "command", MaxOutputLength: 4})
				done <- err
			}()
			select {
			case <-f.logsStarted:
			case <-time.After(5 * time.Second):
				t.Fatal("log stream never started")
			}
			time.Sleep(100 * time.Millisecond)
			cancel(reason)
			select {
			case err := <-done:
				if !errors.Is(err, reason) {
					t.Fatalf("Run = %v, want the abort reason", err)
				}
			case <-time.After(5 * time.Second):
				t.Fatal("Run did not return")
			}
			for name, ch := range map[string]chan struct{}{"wait": f.waitEnded, "logs": f.logsEnded} {
				select {
				case <-ch:
				case <-time.After(5 * time.Second):
					t.Fatalf("the %s request was not aborted", name)
				}
			}
		})
		// A finished capped run is not killed by a later abort.
		t.Run("late abort after completion", func(t *testing.T) {
			f := newFakeServer()
			defer f.Close()
			ctx, cancel := context.WithCancelCause(context.Background())
			if _, err := NewSession(newTestSandbox(t, f, "sbx_capped_late")).Run(ctx, providerutils.SandboxProcessOptions{Command: "command", MaxOutputLength: 4}); err != nil {
				t.Fatal(err)
			}
			cancel(reason)
			time.Sleep(100 * time.Millisecond)
			f.mu.Lock()
			defer f.mu.Unlock()
			if f.kills != 0 {
				t.Fatalf("kills = %d, want 0", f.kills)
			}
		})
	})

	// TS: packages/sandbox-vercel/src/vercel-sandbox-session.test.ts :: VercelSandboxSession > file I/O > readBinaryFile maps ENOENT-shaped errors to null
	t.Run("readBinaryFile maps ENOENT-shaped errors to null", func(t *testing.T) {
		// TS rejects readFileToBuffer with Error('ENOENT: no such file') whose
		// code is 'ENOENT'. Go has no error code field on a transport error:
		// the failure is a transport error whose message is the same text
		// (the product matches on the message, as TS isFileNotFoundError also
		// does), so the code-only branch is not asserted.
		f := newFakeServer()
		defer f.Close()
		orig := httpinternal.DefaultHTTPClient.Transport
		httpinternal.DefaultHTTPClient.Transport = enoentTransport{}
		client := NewAPIClient(f.URL(), Credentials{Token: "t", TeamID: "team", ProjectID: "proj"})
		httpinternal.DefaultHTTPClient.Transport = orig
		sbx := newTestSandbox(t, f, "sbx_enoent")
		sbx.client = client
		got, err := NewSession(sbx).ReadBinaryFile(context.Background(), "/missing")
		if err != nil || got != nil {
			t.Fatalf("ReadBinaryFile = %v, %v; want nil, nil", got, err)
		}
	})
}

// enoentTransport fails the file read request like a failed local read would.
type enoentTransport struct{}

func (enoentTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if strings.HasSuffix(req.URL.Path, "/fs/read") {
		return nil, errors.New("ENOENT: no such file")
	}
	return http.DefaultTransport.RoundTrip(req)
}
