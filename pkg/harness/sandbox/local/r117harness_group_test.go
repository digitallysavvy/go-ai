//go:build unix

package local

import (
	"context"
	"io"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/providerutils"
)

// Round 117 harness: what local.process promises about process groups.
//
// Promised: while the shell (the group leader) is running, every way the
// session ends it (process Kill, Stop, Destroy, the Spawn context) kills the
// whole group, whatever the nesting of the shell's descendants, as long as
// they stay in the group.
//
// NOT promised (the residual, documented on the package): (1) once the leader
// has exited the session forgets the group, so a background child that
// outlives its shell survives Stop and Destroy (signalling -pgid after the
// leader was reaped could hit an unrelated group that reused the number);
// (2) a descendant that leaves the group (setsid, setpgid, a daemon) is out of
// reach of a process-group kill; (3) on a non-Unix host only the shell is
// killed, not its tree (os.Process.Kill; the Windows path has no job object).
// Cells (1) is run below as a log of the limit; (2) and (3) have no
// portable cell.
func TestR117harnessLocalGroupKillCells(t *testing.T) {
	// HOLD is the cell's r116hold script: a stand-in for `sleep 30` that ends
	// at the test's release, so the cell never signals a pid it read back.
	shapes := map[string]string{
		"direct":    "HOLD & echo $!; wait",
		"subshell":  "( HOLD & echo $!; wait ) & wait",
		"nested-sh": "sh -c 'HOLD & echo $!; wait'",
		"two-deep":  "sh -c 'sh -c \"HOLD & echo \\$!; wait\"; wait'",
		"pipeline":  "{ HOLD & echo $!; wait; } | cat",
	}
	enders := []string{"kill", "stop", "destroy", "context"}
	for name, command := range shapes {
		for _, ender := range enders {
			t.Run(name+"/"+ender, func(t *testing.T) {
				s := r116lNew(t)
				hold, record := r116hold(t)
				ctx, cancel := context.WithCancel(context.Background())
				defer cancel()
				p, err := s.Spawn(ctx, providerutils.SandboxProcessOptions{Command: strings.ReplaceAll(command, "HOLD", hold)})
				if err != nil {
					t.Fatal(err)
				}
				line := make([]byte, 64)
				n, _ := p.Stdout().Read(line)
				pid, _ := strconv.Atoi(strings.TrimSpace(strings.SplitN(string(line[:n]), "\n", 2)[0]))
				if pid <= 0 {
					t.Fatalf("no descendant pid in %q", line[:n])
				}
				record(pid)
				switch ender {
				case "kill":
					_ = p.Kill()
				case "stop":
					_ = s.Stop(context.Background())
				case "destroy":
					_ = s.Destroy(context.Background())
				case "context":
					cancel()
				}
				go func() { _, _ = io.Copy(io.Discard, p.Stdout()) }()
				r116lWithin(t, 10*time.Second, "Wait", func() { _, _ = p.Wait() })
				deadline := time.Now().Add(10 * time.Second) // failure net only
				for r116running(t, pid) && time.Now().Before(deadline) {
					time.Sleep(10 * time.Millisecond)
				}
				if r116running(t, pid) {
					t.Errorf("descendant %d survived %s of its process (shape %s)", pid, ender, name)
				}
			})
		}
	}
}
