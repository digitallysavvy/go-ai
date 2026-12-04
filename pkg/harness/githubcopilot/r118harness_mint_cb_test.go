package githubcopilot

import (
	"context"
	"fmt"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/harness"
	"github.com/digitallysavvy/go-ai/pkg/internal/cbcell"
	"github.com/digitallysavvy/go-ai/pkg/providerutils"
)

// Round 118 harness: Settings.MintBridgeToken is deprecated and IGNORED, as in
// TS (TS keeps the setting, warns once at creation and never calls it; see
// bridge.WarnMintBridgeTokenIgnored and pkg/harness
// TestR117crharnessMintBridgeTokenCellsEveryAdapter, which also proves it for
// every callback behaviour: returns, empty, panics, Goexit, blocks). This is
// the panic cell the callback lint wants: a panicking MintBridgeToken is
// plugged into Settings, the harness is created and a session start is
// attempted; the process survives and nothing calls it.

type r118mintNoSandbox struct{ providerutils.SandboxSession }

func (r118mintNoSandbox) Description() string { return "r118 no sandbox" }

func r118mintCatch(fn func() string) (out string) {
	defer func() {
		if r := recover(); r != nil {
			out = fmt.Sprint("recovered in the caller: ", r)
		}
	}()
	return fn()
}

var r118mintTable = cbcell.Table{
	"Settings": {Zero: Settings{}, Run: func(_ *testing.T, plug func(interface{})) string {
		return r118mintCatch(func() string {
			s := Settings{}
			plug(&s)
			h, err := CreateGitHubCopilot(s)
			if err != nil {
				return fmt.Sprint("create error: ", err)
			}
			sess, err := h.DoStart(context.Background(), harness.StartOptions{SessionID: "s", SessionWorkDir: "/w", SandboxSession: r118mintNoSandbox{}})
			if err == nil {
				_ = sess.DoDestroy(context.Background())
			}
			return fmt.Sprint("returned, err=", err)
		})
	}},
}

func TestR118harnessMintCellChild(t *testing.T) { cbcell.Child(t, r118mintTable) }

func TestR118harnessMintCells(t *testing.T) {
	cbcell.Parent(t, r118mintTable, "TestR118harnessMintCellChild")
}

// r116gcMerged is the round-116 table plus the Settings cell.
func r116gcMerged() cbcell.Table {
	t := cbcell.Table{}
	for k, v := range r116gcTable {
		t[k] = v
	}
	for k, v := range r118mintTable {
		t[k] = v
	}
	return t
}
