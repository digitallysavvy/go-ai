package vercel

import (
	"context"
	"errors"
	"fmt"
	"io"
	"path"
	"strings"
	"sync"

	"github.com/digitallysavvy/go-ai/pkg/internal/fileutil"
	"github.com/digitallysavvy/go-ai/pkg/internal/guard"
)

// RunResult is the outcome of a blocking Sandbox.RunCommand call.
type RunResult struct {
	Stdout   string
	Stderr   string
	ExitCode int
}

// RunCommand runs cmd to completion, mirroring TS `Session.runCommand`'s
// non-detached (wait=true, logs=true) path: stdout/stderr are accumulated
// client-side from the interleaved log stream.
//
// On error, result still carries whatever stdout/stderr RunCommandWait had
// already accumulated before the stream failed (ExitCode -1, since the
// command never reported one) rather than being zeroed out — see
// RunCommandWait's doc comment.
func (s *Sandbox) RunCommand(ctx context.Context, cmd string, args []string, cwd string, env map[string]string) (RunResult, error) {
	return s.runCommand(ctx, cmd, args, fixedCWD(cwd), env)
}

// runCommand is RunCommand with the working directory resolved against the
// cwd of the session that serves the request.
func (s *Sandbox) runCommand(ctx context.Context, cmd string, args []string, cwd cwdResolver, env map[string]string) (RunResult, error) {
	var result *RunCommandWaitResult
	err := s.withSession(ctx, func(id, sessionCWD string) (bool, error) {
		var err error
		result, err = s.client.RunCommandWait(ctx, id, runCommandRequest{
			Command: cmd,
			Args:    args,
			CWD:     cwd(sessionCWD),
			Env:     env,
		})
		// Only a refused start may be retried; a command that started
		// must not run twice.
		return err != nil && !result.Started, err
	})
	if err != nil {
		if result != nil {
			return RunResult{Stdout: result.Stdout, Stderr: result.Stderr, ExitCode: -1}, err
		}
		return RunResult{ExitCode: -1}, err
	}
	exitCode := 0
	if result.Command.ExitCode != nil {
		exitCode = *result.Command.ExitCode
	}
	return RunResult{Stdout: result.Stdout, Stderr: result.Stderr, ExitCode: exitCode}, nil
}

// RemoteProcess is a detached command started with SpawnCommand. It streams
// stdout/stderr live via GetLogs and supports Wait/Kill, mirroring the
// `Command`/`createSandboxProcess` pair in
// packages/sandbox-vercel/src/vercel-sandbox-session.ts.
type RemoteProcess struct {
	client    *APIClient
	sessionID string
	cmdID     string

	stdout, stderr *streamBuffer
	stdin          *commandStdin

	logsDone chan struct{}
	logsErr  error
	// cancelLogs aborts the log request without touching the command (TS
	// bounded run: `reads.abort()` in its finally block).
	cancelLogs context.CancelFunc

	mu       sync.Mutex
	exitCode int
	exited   bool
}

// SpawnCommand starts cmd detached, mirroring TS `VercelSandboxSession.spawn`
// (`sandbox.runCommand({..., detached: true})` followed by independent
// `command.logs()` consumption).
func (s *Sandbox) SpawnCommand(ctx context.Context, cmd string, args []string, cwd string, env map[string]string) (*RemoteProcess, error) {
	return s.spawnCommand(ctx, cmd, args, fixedCWD(cwd), env, false)
}

// SpawnCommandWithStdin is SpawnCommand with a writable stdin (TS
// `runCommand({..., stdin: true, detached: true})`, which sends
// `attachStdin: true`). The returned process's Stdin writes through
// @vercel/sandbox 3.9.0 writeStdin / closeStdin with ctx.
func (s *Sandbox) SpawnCommandWithStdin(ctx context.Context, cmd string, args []string, cwd string, env map[string]string) (*RemoteProcess, error) {
	return s.spawnCommand(ctx, cmd, args, fixedCWD(cwd), env, true)
}

func (s *Sandbox) spawnCommand(ctx context.Context, cmd string, args []string, cwd cwdResolver, env map[string]string, attachStdin bool) (*RemoteProcess, error) {
	var created *commandWire
	var sessionID string
	err := s.withSession(ctx, func(id, sessionCWD string) (bool, error) {
		var err error
		sessionID = id
		created, err = s.client.RunCommandDetached(ctx, id, runCommandRequest{
			Command: cmd, Args: args, CWD: cwd(sessionCWD), Env: env, AttachStdin: attachStdin,
		})
		return true, err
	})
	if err != nil {
		return nil, err
	}
	p := &RemoteProcess{
		client: s.client, sessionID: sessionID, cmdID: created.ID,
		stdout: newStreamBuffer(), stderr: newStreamBuffer(),
		logsDone: make(chan struct{}), exitCode: -1,
	}
	if attachStdin {
		p.stdin = &commandStdin{ctx: ctx, client: s.client, sessionID: sessionID, cmdID: created.ID}
	}
	logsCtx, cancelLogs := context.WithCancel(ctx)
	p.cancelLogs = cancelLogs
	// The log stream talks to the Vercel API through a transport that can reach a
	// caller's http.Client (OIDCRefresh.HTTPClient refreshes the token inside
	// it): a panic or runtime.Goexit there must not end the process or leave
	// Wait on logsDone for good. The end of the stream (the buffers' close,
	// logsDone) is published by the guard's done, after the fault is known.
	guard.Go("vercel sandbox command logs", func() { p.consumeLogs(logsCtx) }, func(f *guard.Fault) {
		if f != nil {
			p.logsErr = f
		}
		p.stdout.Close(p.logsErr)
		p.stderr.Close(p.logsErr)
		close(p.logsDone)
		cancelLogs()
	})
	return p, nil
}

// Stdin is the command's writable standard input, or nil when it was not
// started with SpawnCommandWithStdin. Closing it delivers EOF.
func (p *RemoteProcess) Stdin() io.WriteCloser {
	if p.stdin == nil {
		return nil
	}
	return p.stdin
}

func (p *RemoteProcess) consumeLogs(ctx context.Context) {
	err := p.client.GetLogs(ctx, p.sessionID, p.cmdID, func(entry LogEntry) {
		switch entry.Stream {
		case "stdout":
			_, _ = p.stdout.Write([]byte(entry.Data))
		case "stderr":
			_, _ = p.stderr.Write([]byte(entry.Data))
		}
	})
	p.logsErr = err
}

// PID is unavailable via the Vercel Sandbox HTTP API.
func (p *RemoteProcess) PID() int { return 0 }

// Stdout streams the process's standard output. Reading it does not block
// stderr delivery or vice versa (see streamBuffer).
func (p *RemoteProcess) Stdout() io.Reader { return p.stdout }

// Stderr streams the process's standard error.
func (p *RemoteProcess) Stderr() io.Reader { return p.stderr }

// Wait blocks until the command exits (GET .../cmd/{id}?wait=true), then
// waits for the log stream to drain so all output has been delivered before
// returning. Both waits honor ctx: the log stream was started by
// SpawnCommand against its own (typically longer-lived) context, so draining
// it can outlast — or simply outlive a cancellation of — whatever ctx this
// particular Wait call was given. Without the select below, a cancelled or
// expired ctx here would still block until the independent log-draining
// goroutine finishes, instead of returning ctx.Err() promptly as callers
// expect from a context-aware blocking call.
func (p *RemoteProcess) Wait(ctx context.Context) (int, error) {
	command, err := p.client.GetCommand(ctx, p.sessionID, p.cmdID, true)
	if err != nil {
		return 0, err
	}
	select {
	case <-p.logsDone:
	case <-ctx.Done():
		return 0, ctx.Err()
	}
	if ctxErr := ctx.Err(); ctxErr != nil {
		return 0, ctxErr
	}
	exitCode := 0
	if command.ExitCode != nil {
		exitCode = *command.ExitCode
	}
	p.mu.Lock()
	p.exitCode, p.exited = exitCode, true
	p.mu.Unlock()
	return exitCode, nil
}

// Kill sends SIGTERM to the running command.
func (p *RemoteProcess) Kill(ctx context.Context) error {
	return p.client.KillCommand(ctx, p.sessionID, p.cmdID, "SIGTERM")
}

// ExitCode returns the exit code once Wait has completed.
func (p *RemoteProcess) ExitCode() (int, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.exitCode, p.exited
}

// maxSandboxFileReadBytes bounds ReadFileToBuffer. The file arrives as an
// HTTP response stream from the Vercel API, so it gets the SDK's download
// limit (2 GiB) like every other response body the SDK buffers.
var maxSandboxFileReadBytes int64 = fileutil.DefaultMaxDownloadSize

// ReadFileToBuffer reads path (resolved against cwd when relative) fully
// into memory. Returns nil, nil when the file does not exist.
func (s *Sandbox) ReadFileToBuffer(ctx context.Context, filePath, cwd string) ([]byte, error) {
	var rc io.ReadCloser
	err := s.withSession(ctx, func(id, _ string) (bool, error) {
		var err error
		rc, err = s.client.ReadFile(ctx, id, filePath, cwd)
		return true, err
	})
	if err != nil {
		return nil, err
	}
	if rc == nil {
		return nil, nil
	}
	defer rc.Close() //nolint:errcheck
	limit := maxSandboxFileReadBytes
	data, err := io.ReadAll(io.LimitReader(rc, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > limit {
		return nil, fmt.Errorf("Sandbox file %s exceeded maximum size of %d bytes.", filePath, limit) //nolint:staticcheck // sentence-style, like the SDK's download limit error
	}
	return data, nil
}

// WriteFileInput is one file to write via WriteFiles.
type WriteFileInput struct {
	Path    string
	Content []byte
	Mode    int64
}

// WriteFiles gzip+tars files and writes them, defaulting to the sandbox root
// as the extraction directory (mirrors TS `Session.writeFiles`, which always
// passes `extractDir: '/'`).
func (s *Sandbox) WriteFiles(ctx context.Context, files []WriteFileInput, cwd string) error {
	return s.writeFiles(ctx, files, fixedCWD(cwd))
}

// writeFiles is WriteFiles with relative paths resolved against the cwd of the
// session that serves the request (after any resume).
func (s *Sandbox) writeFiles(ctx context.Context, files []WriteFileInput, cwd cwdResolver) error {
	return s.withSession(ctx, func(id, sessionCWD string) (bool, error) {
		toWrite := make([]FileToWrite, len(files))
		for i, f := range files {
			name, err := normalizePath(f.Path, cwd(sessionCWD), "/")
			if err != nil {
				return false, err
			}
			toWrite[i] = FileToWrite{Name: name, Content: f.Content, Mode: f.Mode}
		}
		err := s.client.WriteFiles(ctx, id, "/", toWrite)
		return true, err
	})
}

// normalizePath ports TS `normalizePath`: relative paths resolve against cwd;
// absolute paths are normalized as-is; the result is always relative to
// extractDir.
func normalizePath(filePath, cwd, extractDir string) (string, error) {
	if !path.IsAbs(cwd) {
		return "", errors.New("cwd dir must be absolute")
	}
	if !path.IsAbs(extractDir) {
		return "", errors.New("extractDir must be absolute")
	}
	var basePath string
	if path.IsAbs(filePath) {
		basePath = path.Clean(filePath)
	} else {
		basePath = path.Join(cwd, filePath)
	}
	rel, err := relPosix(extractDir, basePath)
	if err != nil {
		return "", err
	}
	return rel, nil
}

// relPosix is a minimal posix path.Rel (Go's path/filepath.Rel is OS-specific
// and rejects slash-separated input on Windows); extractDir is always "/" for
// every call site, which makes this exact: the relative path from "/" to any
// absolute path is just that path without its leading slash.
func relPosix(base, target string) (string, error) {
	if base != "/" {
		return "", errors.New("relPosix: only base \"/\" is supported")
	}
	return strings.TrimPrefix(target, "/"), nil
}
