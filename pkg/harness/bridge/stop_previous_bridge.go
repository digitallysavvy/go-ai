package bridge

import (
	"context"
	"errors"
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/harness"
	"github.com/digitallysavvy/go-ai/pkg/harness/internal/pidguard"
	"github.com/digitallysavvy/go-ai/pkg/internal/guard"
	"github.com/digitallysavvy/go-ai/pkg/providerutils"
)

const stopPollInterval = 100 * time.Millisecond

const (
	// maxCmdlineOutputLength bounds the command-line probe output (TS
	// MAX_CMDLINE_OUTPUT_LENGTH, 974e80ec5a).
	maxCmdlineOutputLength = 64 * 1024
	// maxProcessListOutputLength bounds the process listing output (TS
	// MAX_PROCESS_LIST_OUTPUT_LENGTH).
	maxProcessListOutputLength = 512 * 1024
	// maxProcessCount bounds the parsed process count (TS MAX_PROCESS_COUNT).
	maxProcessCount = 10_000
	// killBatchSize is the most pids one signal command (and the identify
	// command before it) carries (TS KILL_BATCH_SIZE).
	killBatchSize = 500
)

// DefaultStopGracePeriod is how long StopPreviousBridge waits after each
// signal (TS `gracePeriodMs`, 5 seconds).
const DefaultStopGracePeriod = 5 * time.Second

// listProcessesCommand prints one line per process: pid, parent pid, state
// and start time. On Linux, shell builtins read /proc, so procps is not
// needed; other systems use `ps` (TS LIST_PROCESSES).
//
// The loop turns glob expansion off (`set -f`) and skips rows that lack the
// `) ` separator or the start-time field, so a crafted process name or file
// cannot inject rows (TS 974e80ec5a).
const listProcessesCommand = `if [ -r /proc/self/stat ]; then
  for f in /proc/[0-9]*/stat; do
    set -f
    read -r s < "$f" || continue
    case "$s" in *') '*) ;; *) continue ;; esac
    set -- ${s##*') '}
    [ -n "${20}" ] || continue
    p=${f#/proc/}
    echo "${p%/stat} $2 $1 ${20}"
  done
else
  ps -A -o pid= -o ppid= -o stat= -o lstart=
fi 2>/dev/null`

// StopPreviousBridgeOptions configures StopPreviousBridge.
type StopPreviousBridgeOptions struct {
	Sandbox        providerutils.SandboxSession
	BridgeStateDir string
	BridgeType     string
	// GracePeriod is the wait after each signal. Zero uses
	// DefaultStopGracePeriod; a negative value waits for nothing (TS
	// `gracePeriodMs: 0`: one check after each signal, no polling). On the
	// host (see StopPreviousBridge) the wait for the bridge to exit is twice
	// GracePeriod, the TS total of its two waits.
	GracePeriod time.Duration
	// RequestStop, when set, asks the previous bridge to exit through its own
	// authenticated channel (for example a `destroy` frame). Go-only. It is
	// used only on the host, only while the recorded bridge still runs, and
	// only when the sandbox holds no handle to it. Its error is ignored: the
	// wait that follows decides.
	RequestStop func(ctx context.Context) error
}

// ErrPreviousBridgeRunning is matched (errors.Is) by the
// *PreviousBridgeRunningError StopPreviousBridge returns on the host.
var ErrPreviousBridgeRunning = errors.New("previous bridge is still running")

// PreviousBridgeRunningError reports a previous bridge, on a sandbox that runs
// on the host, that still ran after it was asked to stop (or that could not be
// asked). Go-only: TS kills it by its recorded pid, which on the host could
// name an unrelated process of the user.
type PreviousBridgeRunningError struct {
	BridgeType     string
	BridgeStateDir string
	PID            int
}

func (e *PreviousBridgeRunningError) Error() string {
	return fmt.Sprintf("the previous %s bridge (pid %d, --bridge-state-dir %s) is still running on this machine and did not stop when asked. "+
		"It was not killed: on the host a process id read from a file or a process listing can name an unrelated process. "+
		"Stop that bridge yourself (check that the process still runs with --bridge-state-dir %s), then start the session again.",
		e.BridgeType, e.PID, e.BridgeStateDir, e.BridgeStateDir)
}

// Is matches ErrPreviousBridgeRunning.
func (e *PreviousBridgeRunningError) Is(target error) bool { return target == ErrPreviousBridgeRunning }

// StopPreviousBridge stops the bridge process recorded in bridge-meta.json
// while it still runs, so a replacement bridge can bind the port it holds.
// Call it before MarkBridgeStarting overwrites the record.
//
// The recorded pid can be stale (a sandbox resumed from a snapshot, a reboot),
// so only a process whose command line contains BridgeStateDir counts as the
// bridge. Without a recorded pid, or without such a process, nothing is
// stopped and nil is returned (the record is overwritten by
// MarkBridgeStarting).
//
// How a running bridge is stopped depends on where the sandbox runs its
// processes (harness.ProcessIsolationReporter):
//
//   - Isolated sandbox (a VM or container of the session; TS
//     `stopPreviousBridge`, d84bf245a0): the bridge and the processes it
//     started (the runtime running its turn and that runtime's tool commands)
//     get SIGTERM. Any that still run after GracePeriod get SIGKILL, and the
//     call waits up to GracePeriod again. If a process outlives both waits,
//     the call returns anyway and the replacement reports the port conflict.
//     Go-only hardening: each signal is sent by a shell command that first
//     re-checks, in the same invocation and right before that pid's `kill`,
//     that the pid still has the start time and command line it was identified
//     with (package pidguard); pid 1, 0 and negative ids are never signalled.
//   - Host (the local sandbox, or any session that does not report isolation):
//     no signal is ever sent to a pid read from bridge-meta.json or a process
//     listing. If the sandbox spawned the bridge and still holds its handle
//     (harness.SpawnedProcessStopper), it is stopped through that handle;
//     otherwise RequestStop, when set, asks the bridge to exit. The call then
//     waits up to twice GracePeriod, checking only (by command line) whether
//     the bridge still runs. If it does, the call returns a
//     *PreviousBridgeRunningError and kills nothing.
func StopPreviousBridge(ctx context.Context, opts StopPreviousBridgeOptions) error {
	grace := opts.GracePeriod
	switch {
	case grace == 0:
		grace = DefaultStopGracePeriod
	case grace < 0:
		grace = 0
	}
	meta := ReadBridgeMeta(ctx, opts.Sandbox, opts.BridgeStateDir, opts.BridgeType)
	if meta == nil || meta.PID == nil {
		return nil
	}
	// `kill` reads 0 and negative ids as process groups, so only accept a pid.
	f := *meta.PID
	if f != math.Trunc(f) || f <= 0 || f > 1<<53-1 || f > math.MaxInt {
		return nil
	}
	pid := int(f)

	running, err := bridgeRuns(ctx, opts, pid)
	if err != nil || !running {
		return err
	}
	if !harness.SandboxProcessesIsolatedFromHost(ctx, opts.Sandbox) {
		return stopHostBridge(ctx, opts, pid, grace)
	}
	return stopIsolatedBridge(ctx, opts, pid, grace)
}

// bridgeRuns reports whether pid runs a command line that contains the bridge
// state directory. It only reads; it signals nothing.
func bridgeRuns(ctx context.Context, opts StopPreviousBridgeOptions, pid int) (bool, error) {
	cmdline, err := opts.Sandbox.Run(ctx, providerutils.SandboxProcessOptions{
		// Linux exposes the command line in /proc; `ps` covers other systems.
		Command:         fmt.Sprintf(`{ tr '\0' ' ' < /proc/%d/cmdline || ps -ww -o args= -p %d; } 2>/dev/null`, pid, pid),
		MaxOutputLength: maxCmdlineOutputLength,
	})
	if err != nil {
		return false, err
	}
	return opts.BridgeStateDir != "" && strings.Contains(cmdline.Stdout, opts.BridgeStateDir), nil
}

// stopHostBridge stops a bridge whose sandbox runs on the host without a
// signal to any pid it read: through the sandbox's own handle, or by asking
// the bridge. It then waits, reading only, for the bridge to be gone.
func stopHostBridge(ctx context.Context, opts StopPreviousBridgeOptions, pid int, grace time.Duration) error {
	asked := false
	if st, ok := opts.Sandbox.(harness.SpawnedProcessStopper); ok && st.StopSpawnedProcesses(ctx, opts.BridgeStateDir) > 0 {
		asked = true
	}
	if !asked && opts.RequestStop != nil {
		_ = opts.RequestStop(ctx)
		asked = true
	}
	if ctx.Err() != nil {
		return abortError(ctx)
	}
	if asked {
		deadline := time.Now().Add(2 * grace)
		for {
			running, err := bridgeRuns(ctx, opts, pid)
			if err != nil {
				return err
			}
			if !running {
				return nil
			}
			if !time.Now().Before(deadline) {
				break
			}
			Sleep(ctx, stopPollInterval)
			if ctx.Err() != nil {
				return abortError(ctx)
			}
		}
	}
	return &PreviousBridgeRunningError{BridgeType: opts.BridgeType, BridgeStateDir: opts.BridgeStateDir, PID: pid}
}

// stopIsolatedBridge is TS stopPreviousBridge for a sandbox whose processes
// are isolated from the host, with every signal guarded by pidguard.
func stopIsolatedBridge(ctx context.Context, opts StopPreviousBridgeOptions, pid int, grace time.Duration) error {
	list := func() (*processList, error) {
		res, err := opts.Sandbox.Run(ctx, providerutils.SandboxProcessOptions{
			Command:         listProcessesCommand,
			MaxOutputLength: maxProcessListOutputLength,
		})
		if err != nil {
			return nil, err
		}
		// StdoutLength zero means omitted (TS `stdoutLength === undefined`).
		truncated := res.StdoutLength > 0 && res.StdoutLength > int64(utf16Length(res.Stdout))
		return parseProcesses(res.Stdout, truncated), nil
	}
	started, err := list()
	if err != nil {
		return err
	}
	// A pid counts as running only while it keeps the start time it has now,
	// so a pid that another process has reused is dropped, not signalled.
	stillRunning := func(pids []int) ([]int, error) {
		current, err := list()
		if err != nil {
			return nil, err
		}
		var out []int
		for _, id := range pids {
			c, cok := current.byPID[id]
			s, sok := started.byPID[id]
			if cok == sok && (!cok || c.start == s.start) {
				out = append(out, id)
			}
		}
		return out, nil
	}

	// The bridge comes first, so it is signalled before its children exit.
	remaining := processTree(pid, started)
	// Each pid is identified once, before the first signal; both signals
	// require that same identity. A pid that changed its command line since
	// (or that another process took) is not signalled again.
	identities := map[int]string{}
	for i := 0; i < len(remaining); i += killBatchSize {
		batch, err := identify(ctx, opts, pid, remaining[i:min(i+killBatchSize, len(remaining))], started)
		if err != nil {
			return err
		}
		for _, t := range batch {
			identities[t.PID] = t.Identity
		}
	}
	// A pid that could not be identified is neither signalled nor waited for.
	identified := remaining[:0:0]
	for _, id := range remaining {
		if _, ok := identities[id]; ok {
			identified = append(identified, id)
		}
	}
	remaining = identified
	for _, signal := range []string{"TERM", "KILL"} {
		if len(remaining) == 0 {
			return nil
		}
		var targets []pidguard.Target
		for _, id := range remaining {
			if identity, ok := identities[id]; ok {
				targets = append(targets, pidguard.Target{PID: id, Identity: identity})
			}
		}
		// Batches keep each command under the argument-size limit.
		for i := 0; i < len(targets); i += killBatchSize {
			command, err := pidguard.Signal(signal, targets[i:min(i+killBatchSize, len(targets))])
			if err != nil {
				return err
			}
			if _, err := opts.Sandbox.Run(ctx, providerutils.SandboxProcessOptions{Command: command}); err != nil {
				return err
			}
		}
		deadline := time.Now().Add(grace)
		if remaining, err = stillRunning(remaining); err != nil {
			return err
		}
		for len(remaining) > 0 && time.Now().Before(deadline) {
			Sleep(ctx, stopPollInterval)
			if ctx.Err() != nil {
				return abortError(ctx)
			}
			if remaining, err = stillRunning(remaining); err != nil {
				return err
			}
		}
	}
	return nil
}

// identify reads the identity (start time and command-line checksum) of each
// pid of batch in one command and keeps the pids whose start time is still the
// one of the first listing: a pid another process took since is dropped. The
// root bridge pid is kept only while its command line names the state
// directory. Pids of 1 or less are never included.
func identify(ctx context.Context, opts StopPreviousBridgeOptions, root int, batch []int, started *processList) ([]pidguard.Target, error) {
	res, err := opts.Sandbox.Run(ctx, providerutils.SandboxProcessOptions{
		Command:         pidguard.Identify(root, opts.BridgeStateDir, batch),
		MaxOutputLength: maxProcessListOutputLength,
	})
	if err != nil {
		return nil, err
	}
	ids := pidguard.ParseIdentities(res.Stdout)
	var targets []pidguard.Target
	for _, id := range batch {
		identity, ok := ids[id]
		entry, listed := started.byPID[id]
		if !ok || !listed || id <= 1 || entry.start == "" || !strings.HasPrefix(identity, entry.start+" ") {
			continue
		}
		targets = append(targets, pidguard.Target{PID: id, Identity: identity})
	}
	return targets, nil
}

type processEntry struct {
	parent int
	start  string
}

// processList is the parsed listing: the entries by pid and the pids in
// first-seen order (a JS Map keeps insertion order; a re-listed pid keeps its
// first position and takes the later value).
type processList struct {
	byPID map[int]processEntry
	order []int
	// steps counts the units of work done on this list (one per line parsed,
	// one per entry indexed, one per tree node expanded and per child edge
	// examined). A test compares it for N and 2N entries to prove the work is
	// linear without a wall clock.
	steps int
}

// utf16Length is the JS `string.length` of s.
func utf16Length(s string) int {
	n := 0
	for _, r := range s {
		if r >= 0x10000 {
			n += 2
		} else {
			n++
		}
	}
	return n
}

// jsPID is JS `Number(text)` kept only when it is a safe integer that fits an
// int (TS `Number.isSafeInteger`; `Number` also reads "1e3" and "0x1A").
func jsPID(text string) (int, bool) {
	f, ok := providerutils.JSNumber(text)
	if !ok || f != math.Trunc(f) || math.Abs(f) > 1<<53-1 || f > math.MaxInt || f < math.MinInt {
		return 0, false
	}
	return int(f), true
}

func jsPositivePID(text string) (int, bool) {
	pid, ok := jsPID(text)
	return pid, ok && pid > 0
}

// parseProcesses parses the listing. When truncated is set and the output
// does not end in a newline, the last line may be cut short and is dropped.
// Parsing stops at maxProcessCount entries (TS parseProcesses, 974e80ec5a).
func parseProcesses(output string, truncated bool) *processList {
	out := &processList{byPID: map[int]processEntry{}}
	lines := strings.Split(output, "\n")
	if truncated && !strings.HasSuffix(output, "\n") {
		lines = lines[:len(lines)-1]
	}
	for _, line := range lines {
		if len(out.byPID) >= maxProcessCount {
			break
		}
		out.steps++
		fields := strings.Fields(line)
		if len(fields) == 0 {
			continue
		}
		pid, ok := jsPositivePID(fields[0])
		if !ok {
			continue
		}
		// A zombie has exited, so it holds no sockets and cannot be signalled.
		if len(fields) > 2 && strings.HasPrefix(fields[2], "Z") {
			continue
		}
		parent := 0 // TS Number(undefined) is NaN: matches no pid
		if len(fields) > 1 {
			if p, ok := jsPID(fields[1]); ok {
				parent = p
			}
		}
		start := ""
		if len(fields) > 3 {
			start = strings.Join(fields[3:], " ")
		}
		if _, seen := out.byPID[pid]; !seen {
			out.order = append(out.order, pid)
		}
		out.byPID[pid] = processEntry{parent: parent, start: start}
	}
	return out
}

// processTree returns the running pid and its descendants, parents before
// children, siblings in listing order. It indexes children once and tracks
// visited pids, so it is linear in the listing and ends on a parent cycle.
func processTree(pid int, processes *processList) []int {
	if _, ok := processes.byPID[pid]; !ok {
		return nil
	}
	childrenByParent := make(map[int][]int, len(processes.order))
	for _, child := range processes.order {
		processes.steps++
		parent := processes.byPID[child].parent
		childrenByParent[parent] = append(childrenByParent[parent], child)
	}
	tree := []int{pid}
	visited := map[int]bool{pid: true}
	for i := 0; i < len(tree); i++ {
		processes.steps++
		for _, child := range childrenByParent[tree[i]] {
			processes.steps++
			if !visited[child] {
				visited[child] = true
				tree = append(tree, child)
			}
		}
	}
	return tree
}

// DestroyRequester returns a StopPreviousBridgeOptions.RequestStop that asks
// a bridge to exit through its own authenticated WebSocket: it connects with
// privateKey (the key whose public half the bridge was started with), sends
// `destroy`, and waits until the bridge closes the connection, all within
// timeout. resolveEndpoint gives the bridge's endpoint. Go-only. Nil when
// privateKey is empty (no way to authenticate).
func DestroyRequester(name, privateKey string, timeout time.Duration, resolveEndpoint func(ctx context.Context) (harness.PortEndpoint, error)) func(ctx context.Context) error {
	if privateKey == "" || resolveEndpoint == nil {
		return nil
	}
	return func(ctx context.Context) error {
		if timeout > 0 {
			var cancel context.CancelFunc
			ctx, cancel = context.WithTimeout(ctx, timeout)
			defer cancel()
		}
		endpoint, err := resolveEndpoint(ctx)
		if err != nil {
			return err
		}
		conn, err := NewBridgeConnectFunc(endpoint, BridgeConnectOptions{Name: name, AuthPrivateKey: privateKey})(WithConnectReason(ctx, ConnectReasonOpen))
		if err != nil {
			return err
		}
		closed := make(chan struct{})
		defer func() {
			_ = conn.Close()
			<-closed
		}()
		// The read loop runs on its own goroutine under guard.Go: a Receive
		// that panics or ends its goroutine (runtime.Goexit) counts as the
		// connection closing (the wait below then ends), and closed is
		// published by done, which runs however the loop ended.
		guard.Go("Conn.Receive (destroy)", func() {
			for {
				if _, err := conn.Receive(); err != nil {
					return
				}
			}
		}, func(*guard.Fault) { close(closed) })
		data, err := MarshalInbound(DestroyCommand{})
		if err != nil {
			return err
		}
		if err := conn.Send(data); err != nil {
			return err
		}
		select {
		case <-closed:
		case <-ctx.Done():
		}
		return nil
	}
}
