//go:build unix

package toolbash

import (
	"context"
	"sync/atomic"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/providerutils"
)

// r120confDWaitFaultProcess: Wait panics at once while the process runs on;
// Kill is counted.
type r120confDWaitFaultProcess struct {
	providerutils.SandboxProcess
	kills *atomic.Int32
}

func (p r120confDWaitFaultProcess) Wait() (providerutils.SandboxProcessResult, error) {
	panic("sandbox Wait broke")
}

func (p r120confDWaitFaultProcess) Kill() error {
	p.kills.Add(1)
	return p.SandboxProcess.Kill()
}

type r120confDWaitFaultSandbox struct {
	providerutils.SandboxSession
	kills *atomic.Int32
}

func (s r120confDWaitFaultSandbox) Spawn(ctx context.Context, o providerutils.SandboxProcessOptions) (providerutils.SandboxProcess, error) {
	p, err := s.SandboxSession.Spawn(ctx, o)
	if err != nil {
		return nil, err
	}
	return r120confDWaitFaultProcess{p, s.kills}, nil
}

// confD: a Wait that faults while the process still runs must not leave the
// process running: the tool kills it before it reports the fault.
func TestR120confDWaitFaultKillsTheRunningProcess(t *testing.T) {
	sb, _ := newSandbox(t)
	var kills atomic.Int32
	tool, err := CreateBashTool(context.Background(), Options{})
	if err != nil {
		t.Fatal(err)
	}
	_, err = tool.Execute(context.Background(), map[string]interface{}{"command": "sleep 30"}, types.ToolExecutionOptions{ToolCallID: "c", ExperimentalSandbox: r120confDWaitFaultSandbox{sb, &kills}})
	if err == nil {
		t.Fatal("no error")
	}
	if kills.Load() == 0 {
		t.Fatal("the process of a faulted Wait was never killed")
	}
}
