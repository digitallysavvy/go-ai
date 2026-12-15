package bridge_test

import (
	"context"
	"fmt"
	"github.com/digitallysavvy/go-ai/pkg/internal/testwait"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/harness"
	"github.com/digitallysavvy/go-ai/pkg/harness/bridge"
	"github.com/digitallysavvy/go-ai/pkg/harness/bridge/bridgetest"
	"github.com/digitallysavvy/go-ai/pkg/internal/cbcell"
	"github.com/digitallysavvy/go-ai/pkg/providerutils"
)

// Round 116 sweep-lifecycle2b: every func-typed exported field of the bridge
// option structs, made to panic (cbcell): the process survives and the entry
// point returns, reports an error, or lets the caller recover the panic.

func r116cbCatch(fn func() string) (out string) {
	defer func() {
		if r := recover(); r != nil {
			out = fmt.Sprint("recovered in the caller: ", r)
		}
	}()
	return fn()
}

func r116cbEndpoint() (harness.PortEndpoint, func()) {
	srv := bridgetest.NewServer(bridgetest.Options{Token: "tok"})
	return srv.Endpoint(), srv.Close
}

func r116cbLaunch(plug func(*bridge.LaunchOptions)) string {
	return r116cbCatch(func() string {
		sandbox := bridgetest.NewSandbox()
		proc := bridgetest.NewProcess()
		sandbox.SetSpawn(func(context.Context, providerutils.SandboxProcessOptions) (providerutils.SandboxProcess, error) {
			return proc, nil
		})
		go func() {
			time.Sleep(10 * time.Millisecond)
			proc.WriteStderr("some stderr\n")
			proc.WriteStdout("{\"type\":\"bridge-ready\",\"port\":4319}\n")
		}()
		opts := bridge.LaunchOptions{Label: "x", Source: "x", Sandbox: sandbox, Command: "c", Port: 4319, Token: "t", BridgeStateDir: "/s", BridgeType: "x", StartupTimeout: 3 * time.Second,
			ResolveEndpoint: func(_ context.Context, port int) (harness.PortEndpoint, error) {
				return harness.PortEndpoint{URL: "ws://127.0.0.1:" + strconv.Itoa(port) + "/"}, nil
			}, StderrWrite: func(string) {}}
		plug(&opts)
		_, err := bridge.Launch(context.Background(), opts)
		time.Sleep(50 * time.Millisecond) // the stderr forwarder runs on its own goroutine
		proc.Exit(0)
		if err != nil {
			return "error: " + err.Error()
		}
		return "completed"
	})
}

// r116cbHostSandbox is a fake host sandbox (it does not report isolated
// processes) whose bridge-meta.json records pid 4242 and whose probe reports
// that pid running the bridge, so StopPreviousBridge reaches RequestStop. It
// runs nothing and signals nothing.
type r116cbHostSandbox struct{ providerutils.SandboxSession }

func (r116cbHostSandbox) ReadTextFile(_ context.Context, o providerutils.SandboxReadTextFileOptions) (*string, error) {
	if o.Path != bridge.BridgeMetaPath("/s") {
		return nil, nil
	}
	meta := `{"type":"x","pid":4242}`
	return &meta, nil
}

func (r116cbHostSandbox) Run(_ context.Context, o providerutils.SandboxProcessOptions) (providerutils.SandboxRunResult, error) {
	if strings.Contains(o.Command, "/proc/4242/cmdline") {
		return providerutils.SandboxRunResult{Stdout: "node bridge.js --bridge-state-dir /s"}, nil
	}
	return providerutils.SandboxRunResult{}, nil
}

var r116cbBridgeTable = cbcell.Table{
	// RequestStop runs on the caller's goroutine, so its panic reaches the
	// caller of StopPreviousBridge.
	"StopPreviousBridgeOptions": {Zero: bridge.StopPreviousBridgeOptions{}, Run: func(_ *testing.T, plug func(interface{})) string {
		return r116cbCatch(func() string {
			o := bridge.StopPreviousBridgeOptions{Sandbox: r116cbHostSandbox{}, BridgeStateDir: "/s", BridgeType: "x", GracePeriod: -1}
			plug(&o)
			err := bridge.StopPreviousBridge(context.Background(), o)
			return fmt.Sprint("returned, err=", err)
		})
	}},
	"DialOptions": {Zero: bridge.DialOptions{}, Run: func(_ *testing.T, plug func(interface{})) string {
		return r116cbCatch(func() string {
			ep, closeSrv := r116cbEndpoint()
			defer closeSrv()
			o := bridge.DialOptions{WaitForHello: true, HelloTimeout: time.Second}
			plug(&o)
			c, err := bridge.Dial(context.Background(), ep, o)
			if c != nil {
				_ = c.Close()
			}
			return fmt.Sprint("returned, err=", err)
		})
	}},
	"OpenOptions": {Zero: bridge.OpenOptions{}, Run: func(_ *testing.T, plug func(interface{})) string {
		return r116cbCatch(func() string {
			ep, closeSrv := r116cbEndpoint()
			defer closeSrv()
			o := bridge.OpenOptions{}
			plug(&o)
			c, err := bridge.OpenBridgeWebSocket(context.Background(), ep, o)
			if c != nil {
				_ = c.Close()
			}
			return fmt.Sprint("returned, err=", err)
		})
	}},
	"BridgeConnectOptions": {Zero: bridge.BridgeConnectOptions{}, Run: func(_ *testing.T, plug func(interface{})) string {
		return r116cbCatch(func() string {
			ep, closeSrv := r116cbEndpoint()
			defer closeSrv()
			o := bridge.BridgeConnectOptions{}
			plug(&o)
			c, err := bridge.NewBridgeConnectFunc(ep, o)(context.Background())
			if c != nil {
				_ = c.Close()
			}
			return fmt.Sprint("returned, err=", err)
		})
	}},
	"ExperimentalUserMessageSubmitterOptions": {Zero: bridge.ExperimentalUserMessageSubmitterOptions{}, Run: func(_ *testing.T, plug func(interface{})) string {
		return r116cbCatch(func() string {
			o := bridge.ExperimentalUserMessageSubmitterOptions{
				Send:        func(bridge.UserMessageCommand) error { return nil },
				OnResponse:  func(func(*bridge.UserMessageResponse)) func() { return func() {} },
				OnReconnect: func(func()) func() { return func() {} },
			}
			plug(&o)
			s := bridge.NewExperimentalUserMessageSubmitter(o)
			ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
			defer cancel()
			err := s.Submit(ctx, "hi")
			s.Close(nil)
			return fmt.Sprint("returned, err=", err)
		})
	}},
	"ForwardOptions": {Zero: bridge.ForwardOptions{}, Run: func(t *testing.T, plug func(interface{})) string {
		proc := bridgetest.NewProcess()
		o := bridge.ForwardOptions{StreamName: "stderr", Source: "x", Tail: bridge.NewLineTail(4)}
		plug(&o)
		done := bridge.ForwardBridgeProcessStream(proc.Stderr(), o)
		proc.WriteStderr("a\nb\n")
		proc.Exit(0)
		testwait.Recv(t, done)
		return "completed"
	}},
	"LaunchOptions": {Zero: bridge.LaunchOptions{}, Run: func(_ *testing.T, plug func(interface{})) string {
		return r116cbLaunch(func(o *bridge.LaunchOptions) { plug(o) })
	}},
	"WaitForBridgeReadyOptions": {Zero: bridge.WaitForBridgeReadyOptions{}, Run: func(_ *testing.T, plug func(interface{})) string {
		return r116cbCatch(func() string {
			proc := bridgetest.NewProcess()
			o := bridge.WaitForBridgeReadyOptions{Proc: proc, Sandbox: bridgetest.NewSandbox(), BridgeStateDir: "/s", BridgeType: "x", Timeout: 150 * time.Millisecond}
			plug(&o)
			// both outcomes: the process exits first, or the deadline passes
			go func() { time.Sleep(30 * time.Millisecond); proc.Exit(1) }()
			_, err := bridge.WaitForBridgeReady(context.Background(), o)
			// the second path (timeout) with a process that stays up
			proc2 := bridgetest.NewProcess()
			o.Proc = proc2
			_, err2 := bridge.WaitForBridgeReady(context.Background(), o)
			return fmt.Sprint("returned, err=", err, " / ", err2)
		})
	}},
}

func TestR116Sweep2bBridgeCallbackCellChild(t *testing.T) { cbcell.Child(t, r116cbBridgeTable) }

func TestR116Sweep2bBridgeCallbackCells(t *testing.T) {
	cbcell.Parent(t, r116cbBridgeTable, "TestR116Sweep2bBridgeCallbackCellChild")
}

// every func-typed exported field of the package is in the table or covered by
// another named test; a new callback cannot skip the table.
func TestR116Sweep2bBridgeCallbackLint(t *testing.T) {
	cbcell.Lint(t, ".", r116cbBridgeTable, map[string]string{
		"ChannelOptions":        "TestR116Sweep2bChannelCallbackPanic (reflection over the fields)",
		"SendOptions":           "TestR116Sweep2bChannelCallbackPanic (OnSent)",
		"ConnectFunc":           "type, not a struct",
		"Event":                 "no caller-supplied func",
		"LogBridgeErrorOptions": "alias of harness.LogBridgeErrorOptions (harness table)",
	})
}
