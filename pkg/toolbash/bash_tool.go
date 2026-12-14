package toolbash

import (
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"path"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/digitallysavvy/go-ai/pkg/internal/guard"
	"github.com/digitallysavvy/go-ai/pkg/internal/guardlaunch"
	providerrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/providerutils"
)

const (
	// ToolName is the name of the tool.
	ToolName = "bash"

	// DefaultMaxOutputLength is the default number of characters kept from
	// each output stream.
	DefaultMaxOutputLength = 30_000

	// MaxTimeoutMs is the largest accepted timeout (TS: 2_147_483_647).
	MaxTimeoutMs = 2_147_483_647

	// TimeoutExitCode is the exit code reported when a command is stopped by
	// the timeout (the `timeout(1)` convention).
	TimeoutExitCode = 124

	// ioGrace bounds how long the tool waits for a killed or exited process
	// and for its output pipes to drain.
	ioGrace = 2 * time.Second
)

// Options configures CreateBashTool.
type Options struct {
	// WorkingDirectory is an optional absolute starting directory for every
	// command, created if needed. When empty, the sandbox's default
	// directory is used.
	WorkingDirectory string

	// MaxOutputLength is the maximum number of characters kept from each
	// output stream before a truncation notice is appended. Nil uses
	// DefaultMaxOutputLength. Must be positive.
	MaxOutputLength *int

	// TimeoutMs is an optional timeout in milliseconds for each command
	// execution; it restarts for every command. Nil means no timeout. Must be
	// between 1 and MaxTimeoutMs. Cancellation of the call's context is
	// honored as well and returns the context's error.
	TimeoutMs *int
}

// Output is the tool's result.
type Output struct {
	Stdout   string `json:"stdout"`
	Stderr   string `json:"stderr"`
	ExitCode int    `json:"exitCode"`
}

// CreateBashTool creates a provider-independent bash tool. Each invocation
// uses ToolExecutionOptions.ExperimentalSandbox and creates opts.WorkingDirectory
// in that session when set. The caller owns the sandbox lifecycle.
//
// Pass ExperimentalSandbox to generation or direct tool execution instead of
// supplying a sandbox when creating the tool. Harness agents supply their
// restricted session automatically.
//
// It is the stable counterpart of TS `createBashTool` (@ai-sdk/tool-bash);
// the TS `experimental_createBashTool` alias is deprecated and has no Go
// equivalent.
func CreateBashTool(_ context.Context, opts Options) (types.Tool, error) {
	if opts.TimeoutMs != nil && (*opts.TimeoutMs < 1 || *opts.TimeoutMs > MaxTimeoutMs) {
		return types.Tool{}, &providerrors.InvalidArgumentError{
			Field:   "timeout",
			Value:   *opts.TimeoutMs,
			Message: "Must be an integer between 1 and 2147483647 milliseconds.",
		}
	}
	maxOutput := DefaultMaxOutputLength
	if opts.MaxOutputLength != nil {
		maxOutput = *opts.MaxOutputLength
		if maxOutput < 1 || int64(maxOutput) > maxSafeInteger {
			return types.Tool{}, &providerrors.InvalidArgumentError{Field: "maxOutputLength", Value: maxOutput, Message: "Must be a positive safe integer."}
		}
	}
	workingDirectory := opts.WorkingDirectory
	if workingDirectory != "" {
		if !strings.HasPrefix(workingDirectory, "/") {
			return types.Tool{}, &providerrors.InvalidArgumentError{Field: "workingDirectory", Value: workingDirectory, Message: "Must be an absolute path in the sandbox."}
		}
		workingDirectory = normalizePosix(workingDirectory)
	}

	var timeout time.Duration
	if opts.TimeoutMs != nil {
		timeout = time.Duration(*opts.TimeoutMs) * time.Millisecond
	}
	b := &bashTool{workingDirectory: workingDirectory, maxOutput: maxOutput, timeout: timeout}

	startsIn := "Commands run in the sandbox's default working directory. "
	if workingDirectory != "" {
		startsIn = "Every command starts in " + workingDirectory + ". "
	}
	description := "Run Bash commands in the sandbox. " + startsIn +
		"Use ls to discover files and commands such as cat, grep, sort, awk, " +
		"and jq to inspect and transform them. Pipes and redirections are supported. " +
		"Returns stdout, stderr, and exitCode; long output is truncated."
	return types.Tool{
		Name:        ToolName,
		Description: description,
		DescriptionFunc: func(_ context.Context, options types.ToolDescriptionOptions) string {
			if sandbox, ok := options.ExperimentalSandbox.(providerutils.SandboxSession); ok && guardlaunch.Present(sandbox) {
				return description + "\n" + sandbox.Description()
			}
			return description
		},
		Parameters: map[string]interface{}{
			"type": "object",
			"properties": map[string]interface{}{
				"command": map[string]interface{}{
					"type":        "string",
					"description": "The Bash command or script to execute.",
				},
			},
			"required":             []string{"command"},
			"additionalProperties": false,
		},
		OutputSchema: map[string]interface{}{
			"type": "object",
			"properties": map[string]interface{}{
				"stdout":   map[string]interface{}{"type": "string"},
				"stderr":   map[string]interface{}{"type": "string"},
				"exitCode": map[string]interface{}{"type": "number"},
			},
			"required":             []string{"stdout", "stderr", "exitCode"},
			"additionalProperties": false,
		},
		Execute: func(ctx context.Context, input map[string]interface{}, options types.ToolExecutionOptions) (interface{}, error) {
			command, ok := input["command"].(string)
			if !ok {
				return nil, fmt.Errorf("bash: input.command must be a string")
			}
			sandbox, ok := options.ExperimentalSandbox.(providerutils.SandboxSession)
			if !ok || !guardlaunch.Present(sandbox) {
				return nil, &providerrors.InvalidArgumentError{
					Field: "ExperimentalSandbox", Message: "Bash tool requires a sandbox. Pass ExperimentalSandbox to the agent or generation call.",
				}
			}
			return b.execute(ctx, sandbox, command)
		},
	}, nil
}

// normalizePosix is path.posix.normalize: Clean, but a trailing slash is kept
// (except for the root).
func normalizePosix(p string) string {
	cleaned := path.Clean(p)
	if strings.HasSuffix(p, "/") && cleaned != "/" {
		return cleaned + "/"
	}
	return cleaned
}

type bashTool struct {
	workingDirectory string
	maxOutput        int
	timeout          time.Duration
}

func (b *bashTool) execute(ctx context.Context, sandbox providerutils.SandboxSession, command string) (Output, error) {
	// TS passes the abort signal to sandbox.run, which rejects with the
	// abort reason (throwIfAborted, or the aborted command).
	if ctx.Err() != nil {
		return Output{}, context.Cause(ctx)
	}
	if b.workingDirectory != "" {
		result, err := sandbox.Run(ctx, providerutils.SandboxProcessOptions{
			Command: "mkdir -p -- '" + strings.ReplaceAll(b.workingDirectory, "'", `'\''`) + "'",
		})
		if ctx.Err() != nil {
			return Output{}, context.Cause(ctx)
		}
		if err != nil {
			return Output{}, err
		}
		if result.ExitCode != 0 {
			return Output{}, fmt.Errorf("Failed to create working directory: %s", result.Stderr) //nolint:staticcheck // matches TS SDK's exact error text
		}
	}
	runCtx := ctx
	if b.timeout > 0 {
		var cancel context.CancelFunc
		runCtx, cancel = context.WithTimeout(ctx, b.timeout)
		defer cancel()
	}

	proc, err := sandbox.Spawn(runCtx, providerutils.SandboxProcessOptions{
		Command:          command,
		WorkingDirectory: b.workingDirectory,
	})
	if err != nil {
		if ctx.Err() != nil {
			return Output{}, context.Cause(ctx)
		}
		return Output{}, err
	}

	stdout, stderr := newBoundedOutput(b.maxOutput), newBoundedOutput(b.maxOutput)
	// The process belongs to the caller's sandbox: its readers and its Wait are
	// caller code. They run under the guard, and a fault of either is the tool's
	// error (the first one wins), not the end of the process.
	var readers sync.WaitGroup
	var faultMu sync.Mutex
	var fault *guard.Fault
	faulted := make(chan struct{}) // closed by the first reader fault
	record := func(f *guard.Fault) {
		if f != nil {
			faultMu.Lock()
			if fault == nil {
				fault = f
				close(faulted)
			}
			faultMu.Unlock()
		}
	}
	drain := func(what string, r io.Reader, dst *boundedOutput) {
		guard.Go(what, func() { _, _ = io.Copy(dst, r) }, func(f *guard.Fault) {
			record(f)
			readers.Done()
		})
	}
	readers.Add(2)
	drain("sandbox stdout read", proc.Stdout(), stdout)
	drain("sandbox stderr read", proc.Stderr(), stderr)

	type waitResult struct {
		res providerutils.SandboxProcessResult
		err error
	}
	waited := make(chan waitResult, 1)
	guard.Go("sandbox process Wait", func() {
		res, werr := proc.Wait()
		waited <- waitResult{res, werr}
	}, func(f *guard.Fault) {
		if f != nil {
			waited <- waitResult{err: f}
		}
	})

	var result waitResult
	timedOut := false
	select {
	case result = <-waited:
	case <-faulted:
		// a reader of the sandbox's output died: nobody drains the pipe any more,
		// so the process could block on a full pipe for ever: stop it and report
		// the fault
		_ = proc.Kill()
		faultMu.Lock()
		f := fault
		faultMu.Unlock()
		return Output{}, f
	case <-runCtx.Done():
		// Kill the process (its whole group on sandboxes that use one)
		// instead of relying on the sandbox to notice the cancellation.
		_ = proc.Kill()
		select {
		case result = <-waited:
		case <-time.After(ioGrace):
		}
		if ctx.Err() == nil {
			timedOut = true
		}
	}
	// The Wait error is the caller sandbox's: reading it (As, Is, Unwrap) runs
	// caller code, so it is read once, here (before the wait for the readers: a
	// cancel in that window must not turn an ordinary error into an unreadable
	// one), isolated. A fault of the read is read as a Wait that faulted: the
	// process is stopped and the error is fixed text.
	waitFault, unreadable, benign := readWaitError(ctx, result.err)
	if waitFault || unreadable {
		_ = proc.Kill()
	}
	if ctx.Err() != nil {
		_ = proc.Kill()
		return Output{}, context.Cause(ctx)
	}

	// Output pipes can stay open when a background child inherited them:
	// give the readers a moment, then close the pipes if the sandbox allows.
	drained := make(chan struct{})
	go func() { readers.Wait(); close(drained) }()
	select {
	case <-drained:
	case <-time.After(ioGrace):
		closeIfCloser(proc.Stdout())
		closeIfCloser(proc.Stderr())
	}

	faultMu.Lock()
	readFault := fault
	faultMu.Unlock()
	if readFault != nil {
		return Output{}, readFault
	}

	exitCode := result.res.ExitCode
	switch {
	case timedOut:
		exitCode = TimeoutExitCode
	case result.err != nil:
		if unreadable {
			return Output{}, errWaitErrorUnreadable
		}
		if !benign {
			return Output{}, result.err
		}
	}
	return Output{Stdout: stdout.String(), Stderr: stderr.String(), ExitCode: exitCode}, nil
}

// errWaitErrorUnreadable is the tool's error when the error of the sandbox's
// Wait could not be read (its As, Is or Unwrap panicked or ended its goroutine).
var errWaitErrorUnreadable = errors.New("bash: the sandbox's Wait error could not be inspected")

// readWaitError reads the sandbox's Wait error, which is caller code's, through
// guard.Inspect on the tool ctx: whether it is the SDK's own guard fault
// (waitFault), and whether it is a context end (benign). readFault says the read
// itself faulted (any fault, Abandoned included: an Abandoned read means ctx is
// done, and execute returns the context's cause before it looks at this).
func readWaitError(ctx context.Context, err error) (waitFault, readFault, benign bool) {
	type waitRead struct{ waitFault, benign bool }
	r, f := guard.Inspect(ctx, "sandbox Wait error", err, func(e error) waitRead {
		var g *guard.Fault
		return waitRead{errors.As(e, &g), errors.Is(e, context.DeadlineExceeded) || errors.Is(e, context.Canceled)}
	})
	if f != nil {
		return false, true, false
	}
	return r.waitFault, false, r.benign
}

func closeIfCloser(r io.Reader) {
	if c, ok := r.(io.Closer); ok {
		_ = c.Close()
	}
}

// boundedOutput keeps the first maxChars characters written to it and counts
// the rest, discarding them as they stream. String appends TS's truncation
// notice when characters were dropped.
type boundedOutput struct {
	mu       sync.Mutex
	maxChars int
	maxBytes int
	buf      []byte
	// total counts the characters seen as JS string length does: UTF-16
	// code units, one per UTF-8 sequence start and two for a 4-byte
	// sequence (a character outside the BMP; tools-03). int64 so it cannot
	// wrap where int is 32 bits.
	total int64
}

// maxSafeInteger is JavaScript's Number.MAX_SAFE_INTEGER; TS rejects a larger
// maxOutputLength (Number.isSafeInteger). It is an int64 so the package builds
// where int is 32 bits.
const maxSafeInteger int64 = 1<<53 - 1

// maxScaledChars is the largest maxChars whose byte budget is
// maxChars*utf8.UTFMax: 2^60 on 64-bit, and math.MaxInt/utf8.UTFMax where int
// is 32 bits so the product cannot overflow. Larger limits use maxChars bytes.
const maxScaledChars = min(int64(1<<62)/utf8.UTFMax, math.MaxInt/utf8.UTFMax)

func newBoundedOutput(maxChars int) *boundedOutput {
	maxBytes := maxChars
	if int64(maxChars) <= maxScaledChars {
		maxBytes = maxChars * utf8.UTFMax
	}
	return &boundedOutput{maxChars: maxChars, maxBytes: maxBytes}
}

func (o *boundedOutput) Write(p []byte) (int, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	for _, c := range p {
		switch {
		case c >= 0xF0 && c <= 0xF4:
			o.total += 2
		case c&0xC0 != 0x80:
			o.total++
		}
	}
	if room := o.maxBytes - len(o.buf); room > 0 {
		if len(p) < room {
			room = len(p)
		}
		o.buf = append(o.buf, p[:room]...)
	}
	return len(p), nil
}

func (o *boundedOutput) String() string {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.total <= int64(o.maxChars) {
		return string(o.buf)
	}
	// TS output.slice(0, maxLength) counts UTF-16 code units. A surrogate
	// pair the cut would split is dropped whole (UTF-8 cannot carry the lone
	// half), as toolwebfetch's truncateUTF16 does.
	text, seen := string(o.buf), 0
	end := len(text)
	for i, r := range text {
		units := 1
		if r >= 0x10000 {
			units = 2
		}
		if seen+units > o.maxChars {
			end = i
			break
		}
		seen += units
	}
	return fmt.Sprintf("%s\n[Output truncated: %d characters omitted.]", text[:end], o.total-int64(o.maxChars))
}
