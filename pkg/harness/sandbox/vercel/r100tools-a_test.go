package vercel

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"reflect"
	"strings"
	"testing"
	"time"

	httpinternal "github.com/digitallysavvy/go-ai/pkg/internal/http"
	"github.com/digitallysavvy/go-ai/pkg/providerutils"
)

// @vercel/sandbox 3.9.0 Sandbox.getOrCreate tests `!params?.name`: an explicit
// empty name takes the create path (no get-by-"" request), and create still
// sends "name":"" on the wire.
func TestR100toolsaGetOrCreateEmptyNameCreatesWithoutGet(t *testing.T) {
	f := newFakeServer()
	defer f.Close()
	client := NewAPIClient(f.URL(), testCreds())
	created := 0
	_, err := GetOrCreateSandbox(context.Background(), client,
		CreateParams{Runtime: "node24", Name: "", NameSet: true},
		func(context.Context, *Sandbox) error { created++; return nil })
	if err != nil {
		t.Fatal(err)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.getRequests) != 0 {
		t.Fatalf("get requests = %v, want none for an empty name", f.getRequests)
	}
	if created != 1 || len(f.createRequests) != 1 || !f.createRequests[0].NameSet || f.createRequests[0].Name != "" {
		t.Fatalf("created=%d requests=%+v, want one create with name \"\" on the wire", created, f.createRequests)
	}
}

// @vercel/sandbox 3.9.0 updateSandbox sends `timeout: params.timeout` and
// `ports: params.ports` whenever they are defined: an explicit 0 timeout and
// an explicit empty port list reach the PATCH body, while absent ones do not.
func TestR100toolsaUpdateSendsExplicitZeroTimeoutAndEmptyPorts(t *testing.T) {
	f := newFakeServer()
	defer f.Close()
	sbx := newTestSandbox(t, f, "sbx_update_zero")
	zero := int64(0)
	if err := sbx.Update(context.Background(), UpdateParams{TimeoutMs: &zero, Ports: []int{}}); err != nil {
		t.Fatal(err)
	}
	if err := sbx.Update(context.Background(), UpdateParams{}); err != nil {
		t.Fatal(err)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.updateRequests) != 2 {
		t.Fatalf("update requests = %d, want 2", len(f.updateRequests))
	}
	first, second := f.updateRequests[0].Req, f.updateRequests[1].Req
	if first.Timeout == nil || *first.Timeout != 0 || first.Ports == nil || len(first.Ports) != 0 {
		t.Fatalf("explicit zero/empty not sent: %+v", first)
	}
	if second.Timeout != nil || second.Ports != nil {
		t.Fatalf("absent timeout/ports were sent: %+v", second)
	}
}

// TS vercel-sandbox-session.test.ts "drains capped output to completion ...":
// the command runs with the working directory and env, and a completed capped
// run never kills the command, not even when the caller cancels afterwards
// ("forwards cancellation to waiting and log streaming with a cap").
func TestR100toolsaBoundedRunForwardsCwdEnvAndNeverKillsOnSuccess(t *testing.T) {
	f := newFakeServer()
	defer f.Close()
	var gotCWD string
	var gotEnv map[string]string
	f.CommandFn = func(_, _ string, _ []string, cwd string, env map[string]string) CommandScript {
		gotCWD, gotEnv = cwd, env
		return CommandScript{Stdout: "ab", Stderr: "error!", ExitCode: 7}
	}
	sbx := newTestSandbox(t, f, "sbx_bounded_cwd")
	ctx, cancel := context.WithCancel(context.Background())
	result, err := NewSession(sbx).Run(ctx, providerutils.SandboxProcessOptions{
		Command: "noisy command; save-results; exit 7", WorkingDirectory: "/work", Env: map[string]string{"NAME": "value"}, MaxOutputLength: 4,
	})
	cancel()
	if err != nil {
		t.Fatal(err)
	}
	if result.ExitCode != 7 || result.Stdout != "ab" || result.Stderr != "erro" || result.StdoutLength != 2 || result.StderrLength != 6 {
		t.Fatalf("result = %+v", result)
	}
	if gotCWD != "/work" || !reflect.DeepEqual(gotEnv, map[string]string{"NAME": "value"}) {
		t.Fatalf("cwd=%q env=%v", gotCWD, gotEnv)
	}
	time.Sleep(100 * time.Millisecond) // a kill after the late cancel would be a POST by now
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.kills != 0 {
		t.Fatalf("kills = %d, want 0", f.kills)
	}
}

// TS "cancels bounded log reads when waiting fails": the pending log request is
// aborted when the wait rejects, and the wait error is returned (the command is
// not killed: only the caller's abort kills).
// TS: packages/sandbox-vercel/src/vercel-sandbox-session.test.ts :: VercelSandboxSession > run > cancels bounded log reads when waiting fails
func TestR100toolsaBoundedRunCancelsLogReadsWhenWaitFails(t *testing.T) {
	f := newFakeServer()
	defer f.Close()
	f.blockLogs = true
	f.failWait = true
	f.logsStarted = make(chan struct{})
	f.logsEnded = make(chan struct{}, 4)
	f.CommandFn = func(_, _ string, _ []string, _ string, _ map[string]string) CommandScript {
		return CommandScript{Stdout: "x"}
	}
	sbx := newTestSandbox(t, f, "sbx_bounded_waitfail")
	done := make(chan error, 1)
	go func() {
		_, err := NewSession(sbx).Run(context.Background(), providerutils.SandboxProcessOptions{Command: "command", MaxOutputLength: 4})
		done <- err
	}()
	select {
	case err := <-done:
		if err == nil || !strings.Contains(err.Error(), "wait failed") {
			t.Fatalf("err = %v, want the wait failure", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Run did not return after the wait failed")
	}
	select {
	case <-f.logsEnded:
	case <-time.After(5 * time.Second):
		t.Fatal("the pending log request was not aborted when the wait failed")
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.kills != 0 {
		t.Fatalf("kills = %d, want 0", f.kills)
	}
}

// r100toolsaCancelAfterBody wraps the transport underneath the API client: when
// the body of the detached-command POST is closed (the response is fully
// consumed and Spawn is about to register its kill hook) the caller's context
// is cancelled. That is TS's "runCommand resolved although the signal aborted
// during startup" state.
type r100toolsaCancelAfterBody struct {
	base   http.RoundTripper
	cancel context.CancelCauseFunc
	reason error
}

type r100toolsaCancelOnClose struct {
	io.ReadCloser
	fire func()
}

func (b r100toolsaCancelOnClose) Close() error {
	err := b.ReadCloser.Close()
	b.fire()
	return err
}

func (r r100toolsaCancelAfterBody) RoundTrip(req *http.Request) (*http.Response, error) {
	resp, err := r.base.RoundTrip(req)
	if err == nil && req.Method == http.MethodPost && strings.HasSuffix(req.URL.Path, "/cmd") {
		resp.Body = r100toolsaCancelOnClose{resp.Body, func() { r.cancel(r.reason) }}
	}
	return resp, err
}

// TS "kills capped commands aborted during startup and preserves the reason".
// TS: packages/sandbox-vercel/src/vercel-sandbox-session.test.ts :: VercelSandboxSession > run > kills capped commands aborted during startup and preserves the reason
func TestR100toolsaBoundedRunKillsCommandAbortedDuringStartup(t *testing.T) {
	f := newFakeServer()
	defer f.Close()
	f.CommandFn = func(_, _ string, _ []string, _ string, _ map[string]string) CommandScript {
		return CommandScript{Stdout: "x"}
	}
	sbx := newTestSandbox(t, f, "sbx_bounded_startup_abort")
	reason := errors.New("cancelled during startup")
	ctx, cancel := context.WithCancelCause(context.Background())
	defer cancel(nil)

	orig := httpinternal.DefaultHTTPClient.Transport
	httpinternal.DefaultHTTPClient.Transport = r100toolsaCancelAfterBody{base: http.DefaultTransport, cancel: cancel, reason: reason}
	client := NewAPIClient(f.URL(), Credentials{Token: "tok", TeamID: "team", ProjectID: "proj"})
	httpinternal.DefaultHTTPClient.Transport = orig
	sbx.client = client

	_, err := NewSession(sbx).Run(ctx, providerutils.SandboxProcessOptions{Command: "command", MaxOutputLength: 4})
	if !errors.Is(err, reason) {
		t.Fatalf("err = %v, want the abort reason", err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		f.mu.Lock()
		kills := f.kills
		f.mu.Unlock()
		if kills == 1 {
			break
		}
		if kills > 1 || time.Now().After(deadline) {
			t.Fatalf("kills = %d, want exactly 1", kills)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// TS "preserves Unicode code units and empty output with a cap" with the lone
// surrogate: the log line carries "a😀b\ud800" (5 UTF-16 units, cap 2). A Go
// string cannot hold the lone surrogate \ud800 (it decodes to U+FFFD) nor the
// half "\ud83d" TS keeps as the 2-unit prefix, so the capped text is "a" (the
// cut pair is dropped whole) with the full length 5.
func TestR100toolsaCapKeepsUTF16LengthWithLoneSurrogate(t *testing.T) {
	var line struct {
		Data string `json:"data"`
	}
	if err := json.Unmarshal([]byte(`{"stream":"stdout","data":"a😀b\ud800"}`), &line); err != nil {
		t.Fatal(err)
	}
	capture, err := providerutils.NewTextOutputCapture(2)
	if err != nil {
		t.Fatal(err)
	}
	capture.Append(line.Data)
	if capture.Text() != "a" || capture.Length() != 5 {
		t.Fatalf("text=%q length=%d, want %q and 5", capture.Text(), capture.Length(), "a")
	}
}
