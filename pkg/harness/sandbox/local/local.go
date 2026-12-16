// Package local is a Go-only harness sandbox provider that runs commands
// directly on the host, inside a per-session directory, with localhost ports.
//
// It has no TypeScript counterpart (TS ships `sandbox-vercel` and the
// in-memory `sandbox-just-bash`). It exists so Go harnesses can be run and
// tested without a remote sandbox: bridges bind 0.0.0.0/127.0.0.1 on the host
// and GetPortEndpoint returns `ws://127.0.0.1:<port>`.
//
// WARNING: it provides NO isolation and is NOT a security boundary. Use it
// for development and tests only.
//   - Commands run as the current user with full host network and filesystem
//     access; file paths are not confined to the session directory (absolute
//     and ".." paths are accepted).
//   - Commands inherit the FULL host environment, including API keys and
//     other secrets. To restrict it, set Options.HostEnv to the names of the
//     host variables to pass through (for example PATH); everything else is
//     dropped. Options.Env adds variables on top either way.
//   - Stop kills the process group of every command that is still running,
//     but background children that outlive their shell are not tracked and
//     can survive Stop/Destroy.
//
// Layout per session (under Options.RootDir):
//
//	<root>/<encoded session id>/work   default working directory
//	<root>/<encoded session id>/home   HOME (unless Options.HomeDir is set)
package local

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/harness"
	"github.com/digitallysavvy/go-ai/pkg/internal/guardlaunch"
	"github.com/digitallysavvy/go-ai/pkg/internal/procgroup"
	"github.com/digitallysavvy/go-ai/pkg/providerutils"
)

// ProviderID is the provider identifier.
const ProviderID = "local"

// Options configures the local sandbox provider.
type Options struct {
	// RootDir holds one directory per session. Defaults to
	// <os.TempDir()>/ai-sdk-harness-local.
	RootDir string

	// HomeDir, when set, is used as HOME for every session (for example the
	// real user home to reuse caches and native subscriptions). When empty,
	// each session gets an isolated HOME under its session directory.
	HomeDir string

	// Shell runs ordinary commands and defaults to /bin/sh.
	// Protected-path checks require /bin/sh or /bin/bash as the configured shell.
	Shell string

	// HostEnv limits which host environment variables commands inherit. Nil
	// (the default) inherits the entire host environment, including secrets
	// such as API keys. A non-nil slice (even empty) inherits only the named
	// variables; HOME is always set to the session home.
	HostEnv []string

	// Env is added to every command's environment (after the host
	// environment and HOME, before per-command env).
	Env map[string]string

	// Ports lists the ports reported by Ports(); all localhost ports are
	// reachable regardless.
	Ports []int

	// Host used in port endpoints. Defaults to 127.0.0.1.
	Host string

	// KeepFiles keeps the session directory on Destroy.
	KeepFiles bool
}

// Provider implements harness.SandboxProvider and harness.SandboxSessionResumer.
type Provider struct {
	opts Options
}

var (
	_ harness.SandboxProvider       = (*Provider)(nil)
	_ harness.SandboxSessionResumer = (*Provider)(nil)
	_ harness.NetworkSandboxSession = (*Session)(nil)
	_ harness.PortsSetter           = (*Session)(nil)
)

// NewProvider returns a local sandbox provider.
func NewProvider(opts Options) *Provider {
	if opts.RootDir == "" {
		opts.RootDir = filepath.Join(os.TempDir(), "ai-sdk-harness-local")
	}
	if opts.Shell == "" {
		opts.Shell = "/bin/sh"
	}
	if opts.Host == "" {
		opts.Host = "127.0.0.1"
	}
	return &Provider{opts: opts}
}

// SpecificationVersion returns "harness-sandbox-v1".
func (p *Provider) SpecificationVersion() string { return harness.SandboxSpecificationVersion }

// ProviderID returns "local".
func (p *Provider) ProviderID() string { return ProviderID }

// CreateSession creates (or reuses, for an existing SessionID) a session
// directory. OnFirstCreate runs only when the directory is freshly created.
// Identity is not used: the bootstrap marker under HOME makes re-applying a
// recipe a no-op.
func (p *Provider) CreateSession(ctx context.Context, opts harness.CreateSandboxSessionOptions) (harness.NetworkSandboxSession, error) {
	id := opts.SessionID
	if id == "" {
		id = "local-" + randomHex(8)
	}
	session, fresh, err := p.open(id, true)
	if err != nil {
		return nil, err
	}
	if fresh && opts.OnFirstCreate != nil {
		if err := opts.OnFirstCreate(ctx, session); err != nil {
			_ = session.Destroy(context.WithoutCancel(ctx))
			return nil, err
		}
	}
	return session, nil
}

// ResumeSession reattaches to an existing session directory.
func (p *Provider) ResumeSession(_ context.Context, sessionID string) (harness.NetworkSandboxSession, error) {
	session, _, err := p.open(sessionID, false)
	return session, err
}

func (p *Provider) open(id string, create bool) (*Session, bool, error) {
	dir := filepath.Join(p.opts.RootDir, harness.EncodePathSegment(id))
	workDir := filepath.Join(dir, "work")
	homeDir := p.opts.HomeDir
	if homeDir == "" {
		homeDir = filepath.Join(dir, "home")
	}
	_, statErr := os.Stat(workDir)
	fresh := errors.Is(statErr, os.ErrNotExist)
	if fresh && !create {
		return nil, false, fmt.Errorf("local sandbox %q does not exist", id)
	}
	if statErr != nil && !fresh {
		return nil, false, statErr
	}
	// The session directory holds HOME (credentials written by adapters) and
	// is usually under a shared temp dir, so keep it owner-only.
	if err := os.MkdirAll(p.opts.RootDir, 0o700); err != nil {
		return nil, false, err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, false, err
	}
	if fresh {
		if err := os.Chmod(dir, 0o700); err != nil {
			return nil, false, err
		}
	}
	for _, d := range []string{workDir, homeDir} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			return nil, false, err
		}
	}
	absWork, err := filepath.Abs(workDir)
	if err != nil {
		return nil, false, err
	}
	absHome, err := filepath.Abs(homeDir)
	if err != nil {
		return nil, false, err
	}
	return &Session{
		id:        id,
		dir:       dir,
		workDir:   filepath.ToSlash(absWork),
		homeDir:   filepath.ToSlash(absHome),
		shell:     p.opts.Shell,
		env:       p.opts.Env,
		hostEnv:   p.opts.HostEnv,
		host:      p.opts.Host,
		ports:     append([]int(nil), p.opts.Ports...),
		keepFiles: p.opts.KeepFiles,
		procs:     map[*process]struct{}{},
	}, fresh, nil
}

// Session is a local network sandbox session.
type Session struct {
	id        string
	dir       string
	workDir   string
	homeDir   string
	shell     string
	env       map[string]string
	hostEnv   []string
	host      string
	keepFiles bool

	mu      sync.Mutex
	ports   []int
	procs   map[*process]struct{}
	stopped bool
}

// ID returns the session id.
func (s *Session) ID() string { return s.id }

// HomeDir returns the HOME used for commands.
func (s *Session) HomeDir() string { return s.homeDir }

// Description tells the model where it works (TS just-bash: the current working
// directory is part of the description).
func (s *Session) Description() string {
	return "Local sandbox: commands run as processes of the host in this session's work directory.\n" +
		"Filesystem changes and spawned processes share the same files.\n" +
		"Current working directory: " + s.workDir
}

// DefaultWorkingDirectory returns the session work directory.
func (s *Session) DefaultWorkingDirectory() string { return s.workDir }

// Ports returns the configured ports.
func (s *Session) Ports() []int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]int(nil), s.ports...)
}

// SetPorts replaces the reported ports.
func (s *Session) SetPorts(_ context.Context, ports []int) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.ports = append([]int(nil), ports...)
	sort.Ints(s.ports)
	return nil
}

// GetPortEndpoint returns `<protocol>://<host>:<port>` (default http).
func (s *Session) GetPortEndpoint(_ context.Context, opts harness.PortEndpointOptions) (harness.PortEndpoint, error) {
	if opts.Port <= 0 || opts.Port > 65535 {
		return harness.PortEndpoint{}, fmt.Errorf("local sandbox: invalid port %d", opts.Port)
	}
	protocol := opts.Protocol
	if protocol == "" {
		protocol = harness.PortProtocolHTTP
	}
	return harness.PortEndpoint{URL: fmt.Sprintf("%s://%s:%d", protocol, s.host, opts.Port)}, nil
}

// GetPortURL returns the endpoint URL.
//
// Deprecated: use GetPortEndpoint.
func (s *Session) GetPortURL(ctx context.Context, opts harness.PortEndpointOptions) (string, error) {
	endpoint, err := s.GetPortEndpoint(ctx, opts)
	return endpoint.URL, err
}

// Stop kills every process spawned by this session (whole process groups).
// Idempotent.
func (s *Session) Stop(context.Context) error {
	s.mu.Lock()
	s.stopped = true
	procs := make([]*process, 0, len(s.procs))
	for p := range s.procs {
		procs = append(procs, p)
	}
	s.mu.Unlock()
	var errs []error
	for _, p := range procs {
		if err := p.Kill(); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

// ProcessesIsolatedFromHost is false: the local sandbox runs commands as
// processes of the host (harness.ProcessIsolationReporter).
func (s *Session) ProcessesIsolatedFromHost(context.Context) bool { return false }

// StopSpawnedProcesses kills, through their procgroup handles, the process
// groups of the processes this session spawned and still holds (not yet seen
// exit) whose command contains commandContains, and reports how many
// (harness.SpawnedProcessStopper). An empty marker stops nothing. No process
// id read from elsewhere is used: the handle's kill is issued only while its
// leader is unreaped.
func (s *Session) StopSpawnedProcesses(_ context.Context, commandContains string) int {
	if commandContains == "" {
		return 0
	}
	s.mu.Lock()
	var procs []*process
	for p := range s.procs {
		if strings.Contains(p.command, commandContains) {
			procs = append(procs, p)
		}
	}
	s.mu.Unlock()
	n := 0
	for _, p := range procs {
		if _, exited := p.ExitCode(); exited {
			continue
		}
		_ = p.Kill()
		n++
	}
	return n
}

// Destroy stops the session and removes its directory (unless KeepFiles).
func (s *Session) Destroy(ctx context.Context) error {
	stopErr := s.Stop(ctx)
	if s.keepFiles {
		return stopErr
	}
	return errors.Join(stopErr, os.RemoveAll(s.dir))
}

// Restricted returns a filesystem/process-only view of the same sandbox.
func (s *Session) Restricted() providerutils.SandboxSession { return restricted{s} }

func (s *Session) resolve(p string) string {
	if p == "" {
		return s.workDir
	}
	if filepath.IsAbs(p) {
		return p
	}
	return filepath.Join(s.workDir, p)
}

func (s *Session) environment(extra map[string]string) []string {
	env := os.Environ()
	if s.hostEnv != nil {
		allowed := make(map[string]struct{}, len(s.hostEnv))
		for _, name := range s.hostEnv {
			allowed[name] = struct{}{}
		}
		env = env[:0:0]
		for _, kv := range os.Environ() {
			name, _, _ := strings.Cut(kv, "=")
			if _, ok := allowed[name]; ok {
				env = append(env, kv)
			}
		}
	}
	env = append(env, "HOME="+s.homeDir)
	for k, v := range s.env {
		env = append(env, k+"="+v)
	}
	for k, v := range extra {
		env = append(env, k+"="+v)
	}
	return env
}

// Spawn starts a command in its own process group. Stopping it (Kill, Stop,
// Destroy, the end of ctx) kills the whole group while the shell is not reaped;
// the shell is reaped as soon as it exits, so a child that outlives it is out of
// reach (signalling -pgid after the reap could hit an unrelated group).
func (s *Session) Spawn(ctx context.Context, opts providerutils.SandboxProcessOptions) (providerutils.SandboxProcess, error) {
	return s.spawn(ctx, opts, nil, false)
}

// spawn is Spawn. A non-nil gate holds the reap of the shell (its zombie keeps
// the group id reserved and the group reachable) until gate is closed: Run
// closes it after it drained the output, so a stop that comes while a child the
// shell left behind holds the pipes still ends the whole group.
func (s *Session) spawn(ctx context.Context, opts providerutils.SandboxProcessOptions, gate <-chan struct{}, cleanGuard bool) (providerutils.SandboxProcess, error) {
	// A context that is already done starts nothing and reports its cause
	// (TS: a pre-aborted signal rejects with its reason before the command
	// starts).
	if ctx.Err() != nil {
		return nil, context.Cause(ctx)
	}
	s.mu.Lock()
	stopped := s.stopped
	s.mu.Unlock()
	if stopped {
		return nil, errors.New("local sandbox: session is stopped")
	}
	shell, args := s.shell, []string{"-c", opts.Command}
	var env []string
	if cleanGuard {
		shell, args = guardShell, []string{"--noprofile", "--norc", "-c", opts.Command}
		env = []string{"PATH=/usr/bin:/bin", "LC_ALL=C"}
	} else {
		env = s.environment(opts.Env)
	}
	cmd := exec.Command(shell, args...)
	cmd.Dir = s.resolve(opts.WorkingDirectory)
	cmd.Env = env
	// os.Pipe (not StdoutPipe): Wait runs concurrently with readers and must
	// not close the read ends before all output is consumed.
	stdoutR, stdoutW, err := os.Pipe()
	if err != nil {
		return nil, err
	}
	stderrR, stderrW, err := os.Pipe()
	if err != nil {
		_ = stdoutR.Close()
		_ = stdoutW.Close()
		return nil, err
	}
	cmd.Stdout, cmd.Stderr = stdoutW, stderrW
	// TS 95348b32c6: Stdin keeps standard input open behind
	// WritableSandboxProcess.Stdin; otherwise it stays closed (/dev/null).
	var stdin io.WriteCloser
	if opts.Stdin {
		w, err := cmd.StdinPipe()
		if err != nil {
			_ = stdoutR.Close()
			_ = stdoutW.Close()
			_ = stderrR.Close()
			_ = stderrW.Close()
			return nil, err
		}
		stdin = w
	}
	proc, startErr := procgroup.Start(cmd)
	_ = stdoutW.Close()
	_ = stderrW.Close()
	if startErr != nil {
		_ = stdoutR.Close()
		_ = stderrR.Close()
		return nil, startErr
	}
	stdout, stderr := io.Reader(stdoutR), io.Reader(stderrR)
	p := &process{cmd: cmd, command: opts.Command, proc: proc, stdout: stdout, stderr: stderr, done: make(chan struct{}), exitCode: 1}
	var handle providerutils.SandboxProcess = p
	if stdin != nil {
		handle = &writableProcess{process: p, stdin: stdin}
	}
	s.mu.Lock()
	s.procs[p] = struct{}{}
	raced := s.stopped
	s.mu.Unlock()
	if raced {
		// Stop ran between the stopped check and registration; it did not
		// see this process, so kill it here.
		_ = p.Kill()
	}
	proc.KillOnDone(ctx)
	go func() {
		<-p.done
		s.mu.Lock()
		delete(s.procs, p)
		s.mu.Unlock()
	}()
	go p.wait(ctx, gate)
	return handle, nil
}

// pipeGrace is how long Run waits, after its ctx is done or the process was
// killed, for the output pipes to reach EOF before it closes them: a process
// that left the group (setsid) can hold them for ever.
const pipeGrace = 500 * time.Millisecond

// Run runs a command to completion and collects its output.
func (s *Session) Run(ctx context.Context, opts providerutils.SandboxProcessOptions) (providerutils.SandboxRunResult, error) {
	return s.run(ctx, opts, false)
}

const guardShell = "/bin/bash"

// RunGuardCommand starts the prepared command with a trusted shell and tools
// from the system directories. A configured shell wrapper can impose policy
// on commands, so it makes clean guard execution unsupported.
func (s *Session) RunGuardCommand(ctx context.Context, command string) (providerutils.SandboxRunResult, error) {
	if s.shell != "/bin/sh" && s.shell != guardShell {
		return providerutils.SandboxRunResult{}, fmt.Errorf("%w: local session uses a custom shell", guardlaunch.ErrUnsupported)
	}
	if !filepath.IsAbs(guardShell) {
		return providerutils.SandboxRunResult{}, guardlaunch.ErrUnsupported
	}
	if _, err := os.Stat(guardShell); err != nil {
		return providerutils.SandboxRunResult{}, fmt.Errorf("%w: %w", guardlaunch.ErrUnsupported, err)
	}
	return s.run(ctx, providerutils.SandboxProcessOptions{Command: command}, true)
}

func (s *Session) run(ctx context.Context, opts providerutils.SandboxProcessOptions, cleanGuard bool) (providerutils.SandboxRunResult, error) {
	maxOutputLength := opts.MaxOutputLength
	if maxOutputLength != 0 {
		if _, err := providerutils.NewTextOutputCapture(maxOutputLength); err != nil {
			return providerutils.SandboxRunResult{}, err
		}
	}
	// Run ignores Stdin (SandboxProcessOptions): a kept-open stdin would
	// leave a command that reads it waiting forever.
	opts.Stdin = false
	gate := make(chan struct{})
	handle, err := s.spawn(ctx, opts, gate, cleanGuard)
	if err != nil {
		return providerutils.SandboxRunResult{}, err
	}
	proc := handle.(*process)
	if maxOutputLength != 0 {
		stdout, _ := providerutils.NewTextOutputCapture(maxOutputLength)
		stderr, _ := providerutils.NewTextOutputCapture(maxOutputLength)
		result, err := s.drain(ctx, proc, gate, stdout, stderr)
		return providerutils.SandboxRunResult{
			Stdout: stdout.Text(), Stderr: stderr.Text(), ExitCode: result.ExitCode,
			StdoutLength: stdout.Length(), StderrLength: stderr.Length(),
		}, err
	}
	var stdout, stderr bytes.Buffer
	result, err := s.drain(ctx, proc, gate, &stdout, &stderr)
	return providerutils.SandboxRunResult{Stdout: stdout.String(), Stderr: stderr.String(), ExitCode: result.ExitCode}, err
}

// drain copies the process's output until both pipes end, then waits for it.
// While the output is drained the exited shell stays unreaped (gate), so a stop
// (ctx done, Kill, Stop) still reaches the whole group, also a child that holds
// the pipes after the shell exited. Once ctx is done or the process was killed,
// pipes that a process outside the group still holds are closed after pipeGrace.
func (s *Session) drain(ctx context.Context, p *process, gate chan struct{}, stdout, stderr io.Writer) (providerutils.SandboxProcessResult, error) {
	var wg sync.WaitGroup
	wg.Add(2)
	go func() { defer wg.Done(); _, _ = io.Copy(stdout, p.stdout) }()
	go func() { defer wg.Done(); _, _ = io.Copy(stderr, p.stderr) }()
	copied := make(chan struct{})
	go func() {
		select {
		case <-copied:
			return
		case <-ctx.Done():
		case <-p.proc.Killed():
		}
		select {
		case <-copied:
			return
		case <-time.After(pipeGrace):
		}
		for _, r := range []io.Reader{p.stdout, p.stderr} {
			if c, ok := r.(io.Closer); ok {
				_ = c.Close()
			}
		}
	}()
	wg.Wait()
	close(copied)
	close(gate)
	return p.Wait()
}

// ReadFile opens a file; nil when it does not exist.
func (s *Session) ReadFile(_ context.Context, path string) (io.ReadCloser, error) {
	f, err := os.Open(s.resolve(path))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	return f, err
}

// ReadBinaryFile reads a file; nil when it does not exist.
func (s *Session) ReadBinaryFile(_ context.Context, path string) ([]byte, error) {
	data, err := os.ReadFile(s.resolve(path))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	return data, err
}

// ReadTextFile reads a UTF-8 file with optional 1-based line slicing; nil
// when it does not exist.
func (s *Session) ReadTextFile(ctx context.Context, opts providerutils.SandboxReadTextFileOptions) (*string, error) {
	data, err := s.ReadBinaryFile(ctx, opts.Path)
	if err != nil || data == nil {
		return nil, err
	}
	text, err := providerutils.DecodeSandboxText(data, opts.Encoding)
	if err != nil {
		return nil, err
	}
	text = providerutils.ExtractLines(text, opts.StartLine, opts.EndLine)
	return &text, nil
}

// WriteFile writes a file, creating parent directories.
func (s *Session) WriteFile(_ context.Context, path string, content io.Reader) error {
	target := s.resolve(path)
	if info, err := os.Stat(target); err == nil && info.IsDir() {
		return fmt.Errorf("Cannot write %s: it is a directory.", path) //nolint:staticcheck // TS error text
	}
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		return err
	}
	f, err := os.Create(target)
	if err != nil {
		return err
	}
	if _, err := io.Copy(f, content); err != nil {
		_ = f.Close()
		return err
	}
	return f.Close()
}

// WriteBinaryFile writes bytes to a file.
func (s *Session) WriteBinaryFile(ctx context.Context, path string, content []byte) error {
	return s.WriteFile(ctx, path, bytes.NewReader(content))
}

// WriteTextFile writes UTF-8 text to a file.
func (s *Session) WriteTextFile(ctx context.Context, opts providerutils.SandboxWriteTextFileOptions) error {
	data, err := providerutils.EncodeSandboxText(opts.Content, opts.Encoding)
	if err != nil {
		return err
	}
	return s.WriteFile(ctx, opts.Path, bytes.NewReader(data))
}

// restricted exposes only the providerutils.SandboxSession surface.
// Stat implements providerutils.SandboxStatter (TS SandboxSession.stat):
// symbolic links are followed; a missing path (or one under a file) is
// (nil, nil).
func (s *Session) Stat(ctx context.Context, path string) (*providerutils.SandboxFileStat, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	info, err := os.Stat(s.resolve(path))
	if isMissing(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	typ := providerutils.SandboxPathTypeOther
	switch {
	case info.Mode().IsRegular():
		typ = providerutils.SandboxPathTypeFile
	case info.IsDir():
		typ = providerutils.SandboxPathTypeDirectory
	}
	return &providerutils.SandboxFileStat{Type: typ, Size: info.Size()}, nil
}

// ListDirectory implements providerutils.SandboxDirectoryLister (TS
// SandboxSession.listDirectory): entries are not followed, so a symbolic
// link is reported as "symlink".
func (s *Session) ListDirectory(ctx context.Context, path string) ([]providerutils.SandboxDirectoryEntry, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	resolved := s.resolve(path)
	info, err := os.Stat(resolved)
	if isMissing(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("Failed to list %s: Not a directory", path) //nolint:staticcheck // TS error text
	}
	dirEntries, err := os.ReadDir(resolved)
	if err != nil {
		return nil, err
	}
	entries := make([]providerutils.SandboxDirectoryEntry, 0, len(dirEntries))
	for _, e := range dirEntries {
		typ := providerutils.SandboxPathTypeOther
		switch mode := e.Type(); {
		case mode&os.ModeSymlink != 0:
			typ = providerutils.SandboxPathTypeSymlink
		case mode.IsRegular():
			typ = providerutils.SandboxPathTypeFile
		case mode.IsDir():
			typ = providerutils.SandboxPathTypeDirectory
		}
		entries = append(entries, providerutils.SandboxDirectoryEntry{Name: e.Name(), Type: typ})
	}
	return entries, nil
}

// DeleteFile implements providerutils.SandboxFileDeleter (TS
// SandboxSession.deleteFile): a symbolic link is deleted itself; a
// directory is an error.
func (s *Session) DeleteFile(ctx context.Context, path string) (bool, error) {
	if err := ctx.Err(); err != nil {
		return false, err
	}
	resolved := s.resolve(path)
	// resolve cleans the path, which drops a trailing slash. A trailing slash
	// names a directory: a symbolic link to one is followed, so it is a
	// directory and is not deleted (the link is not removed either).
	if strings.HasSuffix(path, "/") {
		if info, err := os.Stat(resolved); err == nil && info.IsDir() {
			return false, fmt.Errorf("Cannot delete %s: it is a directory.", path) //nolint:staticcheck // TS error text
		}
	}
	info, err := os.Lstat(resolved)
	if isMissing(err) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if info.IsDir() {
		return false, fmt.Errorf("Cannot delete %s: it is a directory.", path) //nolint:staticcheck // TS error text
	}
	if err := os.Remove(resolved); err != nil {
		if isMissing(err) {
			return false, nil
		}
		return false, err
	}
	return true, nil
}

// isMissing reports a path that does not exist, including one under a
// regular file (ENOTDIR), which TS treats as missing too.
func isMissing(err error) bool {
	return errors.Is(err, os.ErrNotExist) || errors.Is(err, syscall.ENOTDIR)
}

type restricted struct{ s *Session }

func (r restricted) Description() string { return r.s.Description() }
func (r restricted) Run(ctx context.Context, o providerutils.SandboxProcessOptions) (providerutils.SandboxRunResult, error) {
	return r.s.Run(ctx, o)
}
func (r restricted) RunGuardCommand(ctx context.Context, command string) (providerutils.SandboxRunResult, error) {
	return guardlaunch.Run(ctx, r.s, command)
}
func (r restricted) Spawn(ctx context.Context, o providerutils.SandboxProcessOptions) (providerutils.SandboxProcess, error) {
	return r.s.Spawn(ctx, o)
}
func (r restricted) ReadFile(ctx context.Context, p string) (io.ReadCloser, error) {
	return r.s.ReadFile(ctx, p)
}
func (r restricted) ReadBinaryFile(ctx context.Context, p string) ([]byte, error) {
	return r.s.ReadBinaryFile(ctx, p)
}
func (r restricted) ReadTextFile(ctx context.Context, o providerutils.SandboxReadTextFileOptions) (*string, error) {
	return r.s.ReadTextFile(ctx, o)
}
func (r restricted) WriteFile(ctx context.Context, p string, c io.Reader) error {
	return r.s.WriteFile(ctx, p, c)
}
func (r restricted) WriteBinaryFile(ctx context.Context, p string, c []byte) error {
	return r.s.WriteBinaryFile(ctx, p, c)
}
func (r restricted) Stat(ctx context.Context, p string) (*providerutils.SandboxFileStat, error) {
	return r.s.Stat(ctx, p)
}
func (r restricted) ListDirectory(ctx context.Context, p string) ([]providerutils.SandboxDirectoryEntry, error) {
	return r.s.ListDirectory(ctx, p)
}
func (r restricted) DeleteFile(ctx context.Context, p string) (bool, error) {
	return r.s.DeleteFile(ctx, p)
}
func (r restricted) WriteTextFile(ctx context.Context, o providerutils.SandboxWriteTextFileOptions) error {
	return r.s.WriteTextFile(ctx, o)
}
func (r restricted) ProcessesIsolatedFromHost(ctx context.Context) bool {
	return r.s.ProcessesIsolatedFromHost(ctx)
}
func (r restricted) StopSpawnedProcesses(ctx context.Context, commandContains string) int {
	return r.s.StopSpawnedProcesses(ctx, commandContains)
}

type process struct {
	cmd *exec.Cmd
	// command is the command line as given to Spawn, for
	// StopSpawnedProcesses.
	command string
	proc    *procgroup.Proc
	stdout  io.Reader
	stderr  io.Reader

	done     chan struct{}
	mu       sync.Mutex
	exitCode int
	exited   bool
	waitErr  error
	killOnce sync.Once
	killErr  error
}

func (p *process) wait(ctx context.Context, gate <-chan struct{}) {
	err := p.proc.ReapAfter(false, gate)
	// Same mapping as the TS reference sandbox (local-sandbox.ts): the
	// process's own exit code; for a signal-killed process 128 + 1 (Node
	// reports the signal as a string, so its `typeof signal === 'number'`
	// check always falls back to 1); 1 when neither is known.
	code := 1
	if p.cmd.ProcessState != nil {
		if code = p.cmd.ProcessState.ExitCode(); code == -1 {
			code = 129
		}
	}
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		err = nil
	}
	if ctxErr := ctx.Err(); ctxErr != nil && code != 0 {
		err = ctxErr
	}
	p.mu.Lock()
	p.exitCode, p.exited, p.waitErr = code, true, err
	p.mu.Unlock()
	close(p.done)
}

// writableProcess is a process spawned with SandboxProcessOptions.Stdin.
type writableProcess struct {
	*process
	stdin io.WriteCloser
}

// Stdin implements providerutils.WritableSandboxProcess.
func (w *writableProcess) Stdin() io.WriteCloser { return w.stdin }

func (p *process) PID() int {
	if p.cmd.Process == nil {
		return 0
	}
	return p.cmd.Process.Pid
}

func (p *process) Stdout() io.Reader { return p.stdout }
func (p *process) Stderr() io.Reader { return p.stderr }

func (p *process) Wait() (providerutils.SandboxProcessResult, error) {
	<-p.done
	p.mu.Lock()
	defer p.mu.Unlock()
	return providerutils.SandboxProcessResult{ExitCode: p.exitCode}, p.waitErr
}

// Kill terminates the whole process group (while the shell is not reaped). Safe
// to call more than once.
func (p *process) Kill() error {
	p.killOnce.Do(func() {
		p.mu.Lock()
		exited := p.exited
		p.mu.Unlock()
		if exited || p.cmd.Process == nil {
			return
		}
		p.proc.Kill()
	})
	return p.killErr
}

func (p *process) ExitCode() (int, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.exitCode, p.exited
}

func randomHex(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

var (
	_ providerutils.SandboxStatter         = (*Session)(nil)
	_ providerutils.SandboxDirectoryLister = (*Session)(nil)
	_ providerutils.SandboxFileDeleter     = (*Session)(nil)
	_ providerutils.SandboxStatter         = restricted{}
	_ providerutils.SandboxDirectoryLister = restricted{}
	_ providerutils.SandboxFileDeleter     = restricted{}
	_ providerutils.WritableSandboxProcess = (*writableProcess)(nil)
	_ harness.ProcessIsolationReporter     = (*Session)(nil)
	_ harness.ProcessIsolationReporter     = restricted{}
	_ harness.SpawnedProcessStopper        = (*Session)(nil)
	_ harness.SpawnedProcessStopper        = restricted{}
)
