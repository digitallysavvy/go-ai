package bridge

import (
	"context"
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"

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
	// killBatchSize is the most pids one kill command carries (TS
	// KILL_BATCH_SIZE).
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
	// `gracePeriodMs: 0`: one check after each signal, no polling).
	GracePeriod time.Duration
}

// StopPreviousBridge stops the bridge process recorded in bridge-meta.json
// while it still runs, so a replacement bridge can bind the port it holds.
// Call it before MarkBridgeStarting overwrites the record.
//
// The bridge and the processes it started (the runtime running its turn and
// that runtime's tool commands) get SIGTERM. Any that still run after
// GracePeriod get SIGKILL, and the call waits up to GracePeriod again. If a
// process outlives both waits, the call returns anyway and the replacement
// reports the port conflict.
//
// The recorded pid can be stale (a sandbox resumed from a snapshot), so only
// a process whose command line contains BridgeStateDir counts as the bridge.
// Without a recorded pid, or without such a process, nothing is signalled.
// Mirrors TS `stopPreviousBridge` (d84bf245a0).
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

	cmdline, err := opts.Sandbox.Run(ctx, providerutils.SandboxProcessOptions{
		// Linux exposes the command line in /proc; `ps` covers other systems.
		Command:         fmt.Sprintf(`{ tr '\0' ' ' < /proc/%d/cmdline || ps -ww -o args= -p %d; } 2>/dev/null`, pid, pid),
		MaxOutputLength: maxCmdlineOutputLength,
	})
	if err != nil {
		return err
	}
	if !strings.Contains(cmdline.Stdout, opts.BridgeStateDir) {
		return nil
	}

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
	for _, signal := range []string{"TERM", "KILL"} {
		if len(remaining) == 0 {
			return nil
		}
		// Batches keep each command under the argument-size limit.
		for i := 0; i < len(remaining); i += killBatchSize {
			batch := remaining[i:min(i+killBatchSize, len(remaining))]
			ids := make([]string, len(batch))
			for j, id := range batch {
				ids[j] = strconv.Itoa(id)
			}
			if _, err := opts.Sandbox.Run(ctx, providerutils.SandboxProcessOptions{
				Command: fmt.Sprintf("kill -%s %s", signal, strings.Join(ids, " ")),
			}); err != nil {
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
		parent := processes.byPID[child].parent
		childrenByParent[parent] = append(childrenByParent[parent], child)
	}
	tree := []int{pid}
	visited := map[int]bool{pid: true}
	for i := 0; i < len(tree); i++ {
		for _, child := range childrenByParent[tree[i]] {
			if !visited[child] {
				visited[child] = true
				tree = append(tree, child)
			}
		}
	}
	return tree
}
