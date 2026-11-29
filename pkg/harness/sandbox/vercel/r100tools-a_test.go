package vercel

import (
	"context"
	"reflect"
	"strings"
	"testing"
	"time"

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
