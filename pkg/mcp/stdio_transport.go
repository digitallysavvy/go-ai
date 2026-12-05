package mcp

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/internal/guard"
	"github.com/digitallysavvy/go-ai/pkg/providerutils/jsonstr"
)

// StdioTransport implements the Transport interface for stdio-based communication
// This transport launches a command and communicates via stdin/stdout
type StdioTransport struct {
	// Command to execute
	command    string
	args       []string
	env        []string
	workingDir string
	shell      bool
	shellPath  string

	// Process
	cmd    *exec.Cmd
	proc   *stdioProcess
	stdin  io.WriteCloser
	stdout io.ReadCloser
	stderr io.ReadCloser

	// Reader/Writer
	reader *bufio.Scanner
	writer *bufio.Writer

	// State. mu guards connected/reader/writer; writeMu serializes writes so
	// a Send blocked on a full pipe never holds mu (Close must stay able to
	// take it, close stdin and kill the child).
	connected  bool
	mu         sync.Mutex
	writeMu    sync.Mutex // guards writeSemCh creation
	writeSemCh chan struct{}

	// scan is the read of the next message while one is in flight (guarded
	// by mu): Receive waits on it or on its ctx, and a read abandoned by a
	// cancelled ctx is picked up by the next Receive, so no message is lost
	// and no two reads of the scanner overlap.
	scan *stdioRead

	onError func(error)
	stderrW io.Writer

	// Configuration
	config TransportConfig
}

// stdioProcess is one started child: wait runs cmd.Wait exactly once, from
// Close or from the exit watcher, whichever comes first.
type stdioProcess struct {
	cmd       *exec.Cmd
	waitOnce  sync.Once
	watchOnce sync.Once

	// mu orders the raw group kill against the reap: a raw kill (a pgid or pid
	// syscall) is only issued while the child is provably not reaped (see
	// killTree), so it can never reach a reused pid.
	mu     sync.Mutex
	reaped bool
	// noRawKill is set, under mu and BEFORE cmd.Wait is called, by the waiter
	// that cannot wait without reaping (Windows, a platform without a
	// non-reaping wait, a failed kqueue / waitid call): from then on the
	// reap can happen at any moment, so Close may only use the os.Process
	// handle (stdioHandleKill), never a raw pid or pgid.
	noRawKill bool
}

// Test hooks: assigned only by tests (TestR118transportHooksAssignedOnlyByTests
// fails on an assignment in production code), so the fallback branch of wait
// can be forced on a platform that has the non-reaping wait, and the kills
// observed.
var (
	stdioWaitUnreaped = waitStdioExitUnreaped
	stdioRawKillTree  = killStdioProcessTree
	stdioHandleKill   = func(cmd *exec.Cmd) { _ = cmd.Process.Kill() }
)

// wait reaps the child exactly once. When the child exits by itself, whatever it
// left in its process group is killed first, while the exited child is still
// unreaped (its zombie reserves the group id). Where the exit cannot be awaited
// without reaping, nothing is killed here (the child may still be running) and
// the waiter marks noRawKill before it calls cmd.Wait.
func (p *stdioProcess) wait() {
	p.waitOnce.Do(func() {
		if p.cmd.Process != nil && stdioWaitUnreaped(p.cmd.Process.Pid) {
			p.mu.Lock()
			killStdioProcessGroupLeftovers(p.cmd)
			_ = p.cmd.Wait()
			p.reaped = true
			p.mu.Unlock()
			return
		}
		p.mu.Lock()
		p.noRawKill = true
		p.mu.Unlock()
		_ = p.cmd.Wait()
		p.mu.Lock()
		p.reaped = true
		p.mu.Unlock()
	})
}

// killTree ends the child and its group unless the child was already reaped;
// once a fallback waiter is (or may be) reaping, only the os.Process handle is
// used.
func (p *stdioProcess) killTree() {
	p.mu.Lock()
	defer p.mu.Unlock()
	switch {
	case p.reaped:
	case p.noRawKill:
		stdioHandleKill(p.cmd)
	default:
		stdioRawKillTree(p.cmd)
	}
}

// StdioTransportConfig contains configuration for stdio transport
type StdioTransportConfig struct {
	// Command is the command to execute
	Command string

	// Args are the arguments to pass to the command
	Args []string

	// Env are additional environment variables to set, in "KEY=VALUE" form
	// (the os.Environ()/exec.Cmd.Env convention). The child process does not
	// inherit the full parent environment: only Env plus a small safe
	// allowlist of inherited vars (PATH, HOME, etc. — see getEnvironment)
	// are passed through, mirroring TS mcp-stdio/get-environment.ts.
	Env []string

	// WorkingDir is the working directory for the command
	WorkingDir string

	// Config is the base transport configuration
	Config TransportConfig

	// Shell runs the command through the platform shell (TS StdioConfig.shell
	// = true): `sh -c` on Unix, ComSpec (`cmd.exe /d /s /c`) on Windows. This
	// lets command shims and shell wrappers run, but Command and Args are
	// joined with spaces and are NOT escaped, so never build them from
	// untrusted input. Default false: the command is executed directly.
	Shell bool

	// ShellPath selects a specific shell executable (TS StdioConfig.shell =
	// "<path>") and implies Shell. Unix shells are invoked as `<path> -c`.
	ShellPath string

	// Stderr receives the child's stderr (TS StdioConfig.stderr). Nil
	// inherits the parent's stderr (os.Stderr), TS's default 'inherit'. Use
	// io.Discard to drop it. When Config.EnableLogging is set and Stderr is
	// nil, stderr lines are logged as "MCP stderr: ..." instead.
	Stderr io.Writer `json:"-"`

	// OnError, when set, receives non-fatal diagnostics such as a stdout line
	// that is not a valid JSON-RPC message (TS onerror). Such lines are
	// skipped instead of ending the connection.
	OnError func(error) `json:"-"`
}

// stdioCloseWaitDelay bounds how long Close waits for the child's I/O after
// killing it (exec.Cmd.WaitDelay).
const stdioCloseWaitDelay = time.Second

// stdioWindowsLineBreakMessage is TS createChildProcess's TypeError text.
const stdioWindowsLineBreakMessage = "Stdio MCP commands and arguments must not contain line breaks on Windows."

// validateStdioCommandForWindows rejects stdio commands/args containing CR or
// LF on Windows, mirroring TS createChildProcess (mcp-stdio/create-child-process.ts,
// hash b352a6a): a line break in the command or an argument can be used to
// smuggle extra shell command shim (e.g. npx.cmd) invocations on Windows.
func validateStdioCommandForWindows(command string, args []string) error {
	return validateStdioCommandForGOOS(runtime.GOOS, command, args)
}

// validateStdioCommandForGOOS is validateStdioCommandForWindows parameterized
// by GOOS so tests can exercise the Windows branch on any platform.
func validateStdioCommandForGOOS(goos, command string, args []string) error {
	if goos != "windows" {
		return nil
	}
	values := append([]string{command}, args...)
	for _, value := range values {
		if strings.ContainsAny(value, "\r\n") {
			return errors.New(stdioWindowsLineBreakMessage) //nolint:staticcheck // matches TS TypeError text
		}
	}
	return nil
}

// NewStdioTransport creates a new stdio transport
func NewStdioTransport(config StdioTransportConfig) *StdioTransport {
	return &StdioTransport{
		command:    config.Command,
		args:       config.Args,
		env:        config.Env,
		workingDir: config.WorkingDir,
		shell:      config.Shell || config.ShellPath != "",
		shellPath:  config.ShellPath,
		config:     config.Config,
		onError:    guardOnError(config.OnError),
		stderrW:    config.Stderr,
	}
}

// Connect establishes a connection by starting the command
func (t *StdioTransport) Connect(ctx context.Context) error {
	t.mu.Lock()
	defer t.mu.Unlock()

	if t.connected {
		// TS StdioMCPTransport.start()'s error.
		return NewMCPClientError(0, "StdioMCPTransport already started.", nil)
	}

	if err := validateStdioCommandForWindows(t.command, t.args); err != nil {
		return err
	}

	// Create command. Deliberately not exec.CommandContext: the child's
	// lifetime is the transport's (Close), not that of the context passed to
	// Connect, which callers routinely cancel once setup is done (TS start()
	// has no such signal).
	t.cmd = newStdioCommand(t.command, t.args, t.shell, t.shellPath)
	// Mirrors TS createChildProcess: the child's env is the caller-supplied
	// Env merged with a safe allowlist of inherited parent env vars, not a
	// blind inherit of the whole parent environment.
	t.cmd.Env = getEnvironment(t.env)
	// Mirrors TS createChildProcess's `cwd: config.cwd`: an empty
	// workingDir leaves cmd.Dir unset, which os/exec treats the same way
	// Node's spawn treats an undefined cwd -- the child starts in the
	// parent process's current working directory.
	t.cmd.Dir = t.workingDir
	// Own process group on Unix: Close ends the child's whole tree (a server
	// behind npx or a shell wrapper runs in a grandchild).
	setStdioProcessGroup(t.cmd)
	// TS close() does not wait for the child. Close here waits, so bound the
	// wait for the stderr copy: a grandchild that inherited the stderr pipe
	// would otherwise hold Close (and t.mu) until it exits.
	t.cmd.WaitDelay = stdioCloseWaitDelay

	// Get stdin, stdout, stderr pipes
	var err error
	t.stdin, err = t.cmd.StdinPipe()
	if err != nil {
		return NewTransportError("failed to create stdin pipe", err)
	}

	t.stdout, err = t.cmd.StdoutPipe()
	if err != nil {
		return NewTransportError("failed to create stdout pipe", err)
	}

	// stderr: an explicit writer or the inherited os.Stderr is wired straight
	// to the process (exec drains it); only logging mode needs a pipe.
	t.stderr = nil
	logStderr := t.stderrW == nil && t.config.EnableLogging
	if logStderr {
		t.stderr, err = t.cmd.StderrPipe()
		if err != nil {
			return NewTransportError("failed to create stderr pipe", err)
		}
	} else if t.stderrW != nil {
		t.cmd.Stderr = t.stderrW
	} else {
		t.cmd.Stderr = os.Stderr
	}

	// Start the command
	if err := t.cmd.Start(); err != nil {
		return NewTransportError("failed to start command", err)
	}

	// Create reader and writer
	t.reader = bufio.NewScanner(t.stdout)
	// Increase buffer size for large messages
	buf := make([]byte, 0, 64*1024)
	t.reader.Buffer(buf, mcpMaxResponseBodyBytes) // tool results (images) can be large
	t.reader.Split(scanCompleteLines)

	t.writer = bufio.NewWriter(t.stdin)

	if logStderr {
		go t.logStderr()
	}

	t.proc = &stdioProcess{cmd: t.cmd}
	t.scan = nil
	t.connected = true
	return nil
}

// watchExit is TS's child `close` event (the process exited and its stdio
// streams closed): once stdout has ended, it waits for the process and then
// marks the transport disconnected, so a later Send fails with
// "StdioClientTransport not connected" and Connect starts a new process.
// Waiting only after stdout ended keeps cmd.Wait from closing the pipe
// while unread lines remain.
func (t *StdioTransport) watchExit(proc *stdioProcess) {
	proc.watchOnce.Do(func() {
		go func() {
			proc.wait()
			t.mu.Lock()
			if t.proc == proc && t.connected {
				t.connected = false
			}
			t.mu.Unlock()
		}()
	})
}

// Close closes the connection and terminates the command
func (t *StdioTransport) Close() error {
	t.mu.Lock()
	defer t.mu.Unlock()

	if !t.connected {
		return nil
	}

	// Close pipes
	if t.stdin != nil {
		_ = t.stdin.Close()
	}
	if t.stdout != nil {
		_ = t.stdout.Close()
	}
	if t.stderr != nil {
		_ = t.stderr.Close()
	}

	// Kill process
	if t.cmd != nil && t.cmd.Process != nil {
		if t.proc != nil {
			t.proc.killTree()
			t.proc.wait()
		} else {
			killStdioProcessTree(t.cmd)
		}
	}

	t.connected = false
	return nil
}

// Send sends a message to the MCP server
func (t *StdioTransport) Send(ctx context.Context, message *MCPMessage) error {
	t.mu.Lock()
	connected := t.connected
	writer := t.writer
	stdin := t.stdin
	t.mu.Unlock()

	if !connected {
		// TS send() throws MCPClientError("StdioClientTransport not
		// connected"); *TransportError stays reachable through Cause.
		err := NewMCPClientError(0, "StdioClientTransport not connected", nil)
		err.Cause = NewTransportError("not connected", nil)
		return err
	}

	// Marshal message to JSON
	data, err := jsonstr.Marshal(message)
	if err != nil {
		return NewTransportError("failed to marshal message", err)
	}

	if t.config.EnableLogging {
		fmt.Printf("MCP Send: %s\n", string(data))
	}

	// A write into a full stdin pipe blocks until the child drains it. Honor
	// ctx (TS aborts the send via AbortSignal): acquire the write slot and
	// perform the write while watching ctx. An abandoned write may have
	// left a partial line in the pipe, so the stdin pipe is closed to unblock
	// the writer and fail later sends rather than interleave frames.
	select {
	case t.writeSem() <- struct{}{}:
	case <-ctx.Done():
		return NewTransportError("send cancelled", ctx.Err())
	}
	done := make(chan error, 1)
	go func() {
		defer func() { <-t.writeSem() }()
		done <- func() error {
			if _, err := writer.Write(data); err != nil {
				return NewTransportError("failed to write message", err)
			}
			if err := writer.WriteByte('\n'); err != nil {
				return NewTransportError("failed to write newline", err)
			}
			if err := writer.Flush(); err != nil {
				return NewTransportError("failed to flush", err)
			}
			return nil
		}()
	}()
	select {
	case err := <-done:
		return err
	case <-ctx.Done():
		if stdin != nil {
			_ = stdin.Close()
		}
		return NewTransportError("send cancelled", ctx.Err())
	}
}

// stdioScan is the result of one read of the child's stdout.
type stdioScan struct {
	msg *MCPMessage
	err error
}

// stdioRead is one read in flight: res is valid once done is closed.
type stdioRead struct {
	done chan struct{}
	res  stdioScan
}

// Receive receives a message from the MCP server. A cancelled ctx ends the
// wait (the blocking read cannot be interrupted, so it stays in flight and
// the next Receive takes its result); Close ends the read itself.
func (t *StdioTransport) Receive(ctx context.Context) (*MCPMessage, error) {
	// t.connected and t.reader are written under t.mu by Connect/Close;
	// read them under the same lock rather than touching the fields
	// directly, since Receive typically runs from a background receive
	// loop that races a caller's concurrent Close() (R2-2). The lock is
	// released before the blocking Scan() call below so a Close() that
	// closes the underlying pipe mid-read is never blocked on Receive.
	for {
		t.mu.Lock()
		connected := t.connected
		rd := t.scan
		if connected && rd == nil {
			rd = &stdioRead{done: make(chan struct{})}
			t.scan = rd
			reader, proc := t.reader, t.proc
			// A scan that never completes (runtime.Goexit in OnError) still
			// ends the read, so no waiter stays blocked on it: the guard's
			// done publishes the end of the read.
			guard.Go("MCP stdio read", func() {
				rd.res = t.scanMessage(reader, proc)
			}, func(f *guard.Fault) {
				if f != nil {
					rd.res = stdioScan{err: NewTransportError("read ended before a message", nil)}
				}
				close(rd.done)
			})
		}
		t.mu.Unlock()

		if !connected {
			return nil, NewTransportError("not connected", nil)
		}

		select {
		case <-rd.done:
			t.mu.Lock()
			first := t.scan == rd
			if first {
				t.scan = nil
			}
			t.mu.Unlock()
			// Several waiters can share one read: the first takes a message
			// (it is delivered once); an error (EOF, Close) ends every waiter
			// so none stays blocked on a read that will not come again.
			if first || rd.res.err != nil {
				return rd.res.msg, rd.res.err
			}
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
}

// scanMessage reads lines until one is a JSON-RPC message or the stream ends.
func (t *StdioTransport) scanMessage(reader *bufio.Scanner, proc *stdioProcess) stdioScan {
	for {
		// Read line
		if !reader.Scan() {
			err := reader.Err()
			if err == nil {
				err = io.EOF
				t.watchExit(proc)
			}
			return stdioScan{err: err}
		}

		line := reader.Bytes()

		if t.config.EnableLogging {
			fmt.Printf("MCP Receive: %s\n", string(line))
		}

		// Parse JSON. A line that is not a JSON-RPC message (servers often
		// print log output on stdout), including a blank one, is reported and
		// skipped, as TS does, rather than ending the connection.
		message, err := parseMCPMessage(line)
		if err != nil {
			if t.onError != nil {
				t.onError(NewTransportError("failed to unmarshal message", err))
			}
			continue
		}

		return stdioScan{msg: message}
	}
}

// SupportsProtocolVersionDiscovery reports that the stdio transport can carry
// the `server/discover` probe, matching TS StdioMCPTransport
// (supportsProtocolVersionDiscovery = true).
func (t *StdioTransport) SupportsProtocolVersionDiscovery() bool { return true }

// IsConnected returns true if the transport is connected
func (t *StdioTransport) IsConnected() bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.connected
}

// logStderr logs stderr output from the command
func (t *StdioTransport) logStderr() {
	scanner := bufio.NewScanner(t.stderr)
	// Match the main stdout reader's bound (see Connect) so a long stderr
	// line (e.g. a long stack trace) from the child process doesn't exceed
	// bufio.Scanner's default 64 KiB token limit and silently stop logging.
	buf := make([]byte, 0, 64*1024)
	scanner.Buffer(buf, 1024*1024)
	for scanner.Scan() {
		fmt.Printf("MCP stderr: %s\n", scanner.Text())
	}
	// The scanner stops on a line over the limit (bufio.ErrTooLong) or a
	// read error. Keep draining stderr anyway: if nothing reads the pipe,
	// the child blocks once the OS pipe buffer fills and the MCP server
	// hangs.
	_, _ = io.Copy(io.Discard, t.stderr)
}

// writeSem returns the single-slot channel that serializes writes while
// remaining cancellable (a sync.Mutex cannot be waited on with a context).
func (t *StdioTransport) writeSem() chan struct{} {
	t.writeMu.Lock()
	defer t.writeMu.Unlock()
	if t.writeSemCh == nil {
		t.writeSemCh = make(chan struct{}, 1)
	}
	return t.writeSemCh
}

// newStdioCommand builds the child command. With shell set it mirrors Node's
// spawn `shell` option: the command and args are joined with spaces (without
// escaping) and handed to the shell.
func newStdioCommand(command string, args []string, shell bool, shellPath string) *exec.Cmd {
	if !shell {
		return exec.Command(command, args...)
	}
	line := strings.Join(append([]string{command}, args...), " ")
	return shellCommand(shellPath, line)
}

// scanCompleteLines is bufio.ScanLines without its final-token rule: TS
// StdioMCPTransport's ReadBuffer only yields newline-terminated lines, so
// bytes left without a trailing "\n" when stdout closes are dropped rather
// than parsed as a message.
func scanCompleteLines(data []byte, atEOF bool) (advance int, token []byte, err error) {
	if i := bytes.IndexByte(data, '\n'); i >= 0 {
		return bufio.ScanLines(data[:i+1], false)
	}
	if atEOF {
		return len(data), nil, nil
	}
	return 0, nil, nil
}
