//go:build !windows

package local

// Ports of TS sandbox-just-bash just-bash-sandbox-session.test.ts onto the Go
// local sandbox (scope.go maps sandbox-just-bash to this package). Go idiom:
// the TS `/work` directory is the session work directory; a TS abort signal
// is a cancelled context; TS `null` is a nil pointer or slice; TS throws are
// returned errors. Nothing here kills or signals a process: the TS cases
// "kill() terminates the process" and "abortSignal aborts a running process"
// are not ported (safety rule of this job).

import (
	"context"
	"errors"
	"io"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/harness"
	"github.com/digitallysavvy/go-ai/pkg/providerutils"
)

func tsJBSession(t *testing.T) (*Session, string) {
	t.Helper()
	ctx := context.Background()
	sess, err := newTestProvider(t).CreateSession(ctx, harness.CreateSandboxSessionOptions{SessionID: "jb"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = sess.Destroy(ctx) })
	s := sess.(*Session)
	return s, s.DefaultWorkingDirectory()
}

func tsJBRun(t *testing.T, s *Session, opts providerutils.SandboxProcessOptions) providerutils.SandboxRunResult {
	t.Helper()
	res, err := s.Run(context.Background(), opts)
	if err != nil {
		t.Fatalf("run %q: %v", opts.Command, err)
	}
	return res
}

func tsJBText(t *testing.T, s *Session, path string) *string {
	t.Helper()
	got, err := s.ReadTextFile(context.Background(), providerutils.SandboxReadTextFileOptions{Path: path})
	if err != nil {
		t.Fatal(err)
	}
	return got
}

func tsJBWrite(t *testing.T, s *Session, path, content string) {
	t.Helper()
	if err := s.WriteTextFile(context.Background(), providerutils.SandboxWriteTextFileOptions{Path: path, Content: content}); err != nil {
		t.Fatal(err)
	}
}

// ---- run ----

// The capped-prefix case is settled by the existing TestPortToolsRunBoundedReturnsPrefixAndLengths.

// TS: packages/sandbox-just-bash/src/just-bash-sandbox-session.test.ts :: JustBashSandboxSession > run > preserves code-unit truncation with a cap
func TestTSJBRunPreservesCodeUnitTruncationWithCap(t *testing.T) {
	// TS expects stdout 'a\ud83d' (a lone UTF-16 surrogate), which a Go string
	// cannot hold: that assertion on the stdout text is not made as written.
	// The lengths (UTF-16 code units of "a😀b" = 4) and the cap's effect are.
	s, _ := tsJBSession(t)
	res := tsJBRun(t, s, providerutils.SandboxProcessOptions{Command: `printf "a😀b"`, MaxOutputLength: 2})
	if res.StdoutLength != 4 || res.Stderr != "" || res.StderrLength != 0 || res.ExitCode != 0 {
		t.Fatalf("res = %+v", res)
	}
	if !strings.HasPrefix(res.Stdout, "a") || strings.Contains(res.Stdout, "b") || len(res.Stdout) > len("a😀") {
		t.Fatalf("stdout = %q, want the prefix of 2 UTF-16 code units", res.Stdout)
	}
}

// TS: packages/sandbox-just-bash/src/just-bash-sandbox-session.test.ts :: JustBashSandboxSession > run > returns stdout, stderr, and exitCode
func TestTSJBRunReturnsStdoutStderrExitCode(t *testing.T) {
	s, _ := tsJBSession(t)
	res := tsJBRun(t, s, providerutils.SandboxProcessOptions{Command: "echo hello && echo bye >&2"})
	if res.ExitCode != 0 || res.Stdout != "hello\n" || res.Stderr != "bye\n" {
		t.Fatalf("res = %+v", res)
	}
}

// TS: packages/sandbox-just-bash/src/just-bash-sandbox-session.test.ts :: JustBashSandboxSession > run > honours workingDirectory
func TestTSJBRunHonoursWorkingDirectory(t *testing.T) {
	// TS creates /tmp/cwd-test; the directory is created under the session
	// work directory instead (nothing is written outside the test's tree).
	s, wd := tsJBSession(t)
	dir := filepath.Join(wd, "cwd-test")
	tsJBRun(t, s, providerutils.SandboxProcessOptions{Command: "mkdir -p " + dir})
	res := tsJBRun(t, s, providerutils.SandboxProcessOptions{Command: "pwd", WorkingDirectory: dir})
	if strings.TrimSpace(res.Stdout) != dir {
		t.Fatalf("pwd = %q, want %q", res.Stdout, dir)
	}
}

// TS: packages/sandbox-just-bash/src/just-bash-sandbox-session.test.ts :: JustBashSandboxSession > run > resolves a relative workingDirectory against the sandbox cwd
func TestTSJBRunResolvesRelativeWorkingDirectory(t *testing.T) {
	s, wd := tsJBSession(t)
	tsJBRun(t, s, providerutils.SandboxProcessOptions{Command: "mkdir -p " + filepath.Join(wd, "sub")})
	res := tsJBRun(t, s, providerutils.SandboxProcessOptions{Command: "pwd", WorkingDirectory: "sub"})
	if strings.TrimSpace(res.Stdout) != filepath.Join(wd, "sub") {
		t.Fatalf("pwd = %q, want %q", res.Stdout, filepath.Join(wd, "sub"))
	}
}

// TS: packages/sandbox-just-bash/src/just-bash-sandbox-session.test.ts :: JustBashSandboxSession > run > makes per-command environment variables available
func TestTSJBRunMakesEnvironmentVariablesAvailable(t *testing.T) {
	// TS WORK_DIR is '/tmp/env test'; here it is a directory with a space
	// under the session work directory.
	s, wd := tsJBSession(t)
	workDir := filepath.Join(wd, "env test")
	value := `value with spaces and "$(shell syntax)"`
	res := tsJBRun(t, s, providerutils.SandboxProcessOptions{
		Command: `mkdir -p "$WORK_DIR" && printf "%s" "$VALUE" && test "$UNSET_AFTER" = scoped`,
		Env:     map[string]string{"WORK_DIR": workDir, "VALUE": value, "UNSET_AFTER": "scoped"},
	})
	if res.ExitCode != 0 || res.Stdout != value || res.Stderr != "" {
		t.Fatalf("res = %+v", res)
	}
	if after := tsJBRun(t, s, providerutils.SandboxProcessOptions{Command: "test -d '" + workDir + `' && test -z "$UNSET_AFTER"`}); after.ExitCode != 0 {
		t.Fatalf("scoped variable leaked or directory missing: %+v", after)
	}
}

// TS: packages/sandbox-just-bash/src/just-bash-sandbox-session.test.ts :: JustBashSandboxSession > run > throws when abortSignal is already aborted
func TestTSJBRunThrowsWhenAlreadyAborted(t *testing.T) {
	s, _ := tsJBSession(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := s.Run(ctx, providerutils.SandboxProcessOptions{Command: "echo hi"}); err == nil {
		t.Fatal("Run with a cancelled context returned no error")
	}
}

// ---- file I/O ----

// TS: packages/sandbox-just-bash/src/just-bash-sandbox-session.test.ts :: JustBashSandboxSession > file I/O > writes and reads text files
func TestTSJBWritesAndReadsTextFiles(t *testing.T) {
	s, wd := tsJBSession(t)
	path := filepath.Join(wd, "notes.txt")
	tsJBWrite(t, s, path, "line 1\nline 2\nline 3\n")
	if got := tsJBText(t, s, path); got == nil || *got != "line 1\nline 2\nline 3\n" {
		t.Fatalf("full = %v", got)
	}
	start, end := 2, 3
	slice, err := s.ReadTextFile(context.Background(), providerutils.SandboxReadTextFileOptions{Path: path, StartLine: &start, EndLine: &end})
	if err != nil || slice == nil || *slice != "line 2\nline 3" {
		t.Fatalf("slice = %v, %v", slice, err)
	}
}

// TS: packages/sandbox-just-bash/src/just-bash-sandbox-session.test.ts :: JustBashSandboxSession > file I/O > resolves relative paths against the sandbox cwd
func TestTSJBResolvesRelativePathsAgainstCwd(t *testing.T) {
	s, wd := tsJBSession(t)
	tsJBWrite(t, s, "relative.txt", "hi")
	if got := tsJBText(t, s, filepath.Join(wd, "relative.txt")); got == nil || *got != "hi" {
		t.Fatalf("absolute read = %v", got)
	}
}

// TS: packages/sandbox-just-bash/src/just-bash-sandbox-session.test.ts :: JustBashSandboxSession > file I/O > returns null when reading a missing file
func TestTSJBReturnsNilForMissingFile(t *testing.T) {
	s, wd := tsJBSession(t)
	missing := filepath.Join(wd, "does-not-exist.txt")
	if got := tsJBText(t, s, missing); got != nil {
		t.Errorf("text = %q, want nil", *got)
	}
	if b, err := s.ReadBinaryFile(context.Background(), missing); err != nil || b != nil {
		t.Errorf("binary = %v, %v", b, err)
	}
	if r, err := s.ReadFile(context.Background(), missing); err != nil || r != nil {
		t.Errorf("stream = %v, %v", r, err)
	}
}

// TS: packages/sandbox-just-bash/src/just-bash-sandbox-session.test.ts :: JustBashSandboxSession > file I/O > round-trips binary payloads
func TestTSJBRoundTripsBinaryPayloads(t *testing.T) {
	s, wd := tsJBSession(t)
	payload := []byte{0, 1, 2, 255, 254, 0, 128}
	path := filepath.Join(wd, "bytes.bin")
	if err := s.WriteBinaryFile(context.Background(), path, payload); err != nil {
		t.Fatal(err)
	}
	out, err := s.ReadBinaryFile(context.Background(), path)
	if err != nil || !reflect.DeepEqual(out, payload) {
		t.Fatalf("out = %v, %v", out, err)
	}
}

// TS: packages/sandbox-just-bash/src/just-bash-sandbox-session.test.ts :: JustBashSandboxSession > file I/O > writeFile and readFile stream through the VFS
func TestTSJBWriteFileAndReadFileStream(t *testing.T) {
	s, wd := tsJBSession(t)
	path := filepath.Join(wd, "streamed.txt")
	if err := s.WriteFile(context.Background(), path, strings.NewReader("streamed")); err != nil {
		t.Fatal(err)
	}
	r, err := s.ReadFile(context.Background(), path)
	if err != nil || r == nil {
		t.Fatalf("stream = %v, %v", r, err)
	}
	defer r.Close() //nolint:errcheck
	if got, _ := io.ReadAll(r); string(got) != "streamed" {
		t.Fatalf("stream content = %q", got)
	}
}

// ---- path methods ----

// tsJBPathFixture is the beforeEach of the TS describe 'path methods': file.txt,
// dir/nested.txt and three links (the TS /work is the work directory).
func tsJBPathFixture(t *testing.T) (*Session, string) {
	t.Helper()
	s, wd := tsJBSession(t)
	tsJBWrite(t, s, filepath.Join(wd, "file.txt"), "hello")
	tsJBWrite(t, s, filepath.Join(wd, "dir", "nested.txt"), "")
	res := tsJBRun(t, s, providerutils.SandboxProcessOptions{Command: "ln -s " + filepath.Join(wd, "file.txt") + " file-link && ln -s " + filepath.Join(wd, "dir") + " dir-link && ln -s " + filepath.Join(wd, "missing") + " broken-link"})
	if res.ExitCode != 0 {
		t.Fatalf("fixture: %+v", res)
	}
	return s, wd
}

func tsJBStat(t *testing.T, s *Session, path string) *providerutils.SandboxFileStat {
	t.Helper()
	st, err := s.Stat(context.Background(), path)
	if err != nil {
		t.Fatalf("stat %s: %v", path, err)
	}
	return st
}

func tsJBList(t *testing.T, s *Session, path string) []providerutils.SandboxDirectoryEntry {
	t.Helper()
	entries, err := s.ListDirectory(context.Background(), path)
	if err != nil {
		t.Fatalf("list %s: %v", path, err)
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].Name < entries[j].Name })
	return entries
}

func tsJBNames(entries []providerutils.SandboxDirectoryEntry) []string {
	var names []string
	for _, e := range entries {
		names = append(names, e.Name)
	}
	return names
}

// TS: packages/sandbox-just-bash/src/just-bash-sandbox-session.test.ts :: JustBashSandboxSession > path methods > stat returns the type and size of a file
func TestTSJBStatFile(t *testing.T) {
	s, _ := tsJBPathFixture(t)
	if st := tsJBStat(t, s, "file.txt"); st == nil || st.Type != "file" || st.Size != 5 {
		t.Fatalf("stat = %+v", st)
	}
}

// TS: packages/sandbox-just-bash/src/just-bash-sandbox-session.test.ts :: JustBashSandboxSession > path methods > stat returns directory for a directory
func TestTSJBStatDirectory(t *testing.T) {
	s, wd := tsJBPathFixture(t)
	// TS: size is any number.
	if st := tsJBStat(t, s, filepath.Join(wd, "dir")); st == nil || st.Type != "directory" {
		t.Fatalf("stat = %+v", st)
	}
}

// TS: packages/sandbox-just-bash/src/just-bash-sandbox-session.test.ts :: JustBashSandboxSession > path methods > stat follows symbolic links
func TestTSJBStatFollowsSymlinks(t *testing.T) {
	s, _ := tsJBPathFixture(t)
	if st := tsJBStat(t, s, "file-link"); st == nil || st.Type != "file" || st.Size != 5 {
		t.Fatalf("stat = %+v", st)
	}
}

// TS: packages/sandbox-just-bash/src/just-bash-sandbox-session.test.ts :: JustBashSandboxSession > path methods > stat returns null for a missing path
func TestTSJBStatMissingPath(t *testing.T) {
	s, _ := tsJBPathFixture(t)
	if st := tsJBStat(t, s, "missing.txt"); st != nil {
		t.Errorf("missing = %+v", st)
	}
	if st := tsJBStat(t, s, "file.txt/child"); st != nil {
		t.Errorf("under a file = %+v", st)
	}
}

// TS: packages/sandbox-just-bash/src/just-bash-sandbox-session.test.ts :: JustBashSandboxSession > path methods > listDirectory lists entries with their types
func TestTSJBListDirectoryEntriesWithTypes(t *testing.T) {
	s, _ := tsJBPathFixture(t)
	want := []providerutils.SandboxDirectoryEntry{
		{Name: "broken-link", Type: "symlink"}, {Name: "dir", Type: "directory"}, {Name: "dir-link", Type: "symlink"},
		{Name: "file-link", Type: "symlink"}, {Name: "file.txt", Type: "file"},
	}
	if got := tsJBList(t, s, "."); !reflect.DeepEqual(got, want) {
		t.Fatalf("entries = %+v, want %+v", got, want)
	}
}

// TS: packages/sandbox-just-bash/src/just-bash-sandbox-session.test.ts :: JustBashSandboxSession > path methods > stat returns null for a broken symbolic link
func TestTSJBStatBrokenSymlink(t *testing.T) {
	s, _ := tsJBPathFixture(t)
	if st := tsJBStat(t, s, "broken-link"); st != nil {
		t.Errorf("stat = %+v", st)
	}
}

// TS: packages/sandbox-just-bash/src/just-bash-sandbox-session.test.ts :: JustBashSandboxSession > path methods > listDirectory lists a directory through a symbolic link
func TestTSJBListDirectoryThroughSymlink(t *testing.T) {
	s, _ := tsJBPathFixture(t)
	want := []providerutils.SandboxDirectoryEntry{{Name: "nested.txt", Type: "file"}}
	if got := tsJBList(t, s, "dir-link"); !reflect.DeepEqual(got, want) {
		t.Fatalf("entries = %+v", got)
	}
}

// TS: packages/sandbox-just-bash/src/just-bash-sandbox-session.test.ts :: JustBashSandboxSession > path methods > listDirectory returns null for a broken symbolic link
func TestTSJBListDirectoryBrokenSymlink(t *testing.T) {
	s, _ := tsJBPathFixture(t)
	if got := tsJBList(t, s, "broken-link"); got != nil {
		t.Errorf("entries = %+v", got)
	}
}

// TS: packages/sandbox-just-bash/src/just-bash-sandbox-session.test.ts :: JustBashSandboxSession > path methods > listDirectory returns null for a missing directory
func TestTSJBListDirectoryMissing(t *testing.T) {
	s, _ := tsJBPathFixture(t)
	if got := tsJBList(t, s, "missing"); got != nil {
		t.Errorf("entries = %+v", got)
	}
}

// TS: packages/sandbox-just-bash/src/just-bash-sandbox-session.test.ts :: JustBashSandboxSession > path methods > listDirectory rejects for a file
func TestTSJBListDirectoryRejectsFile(t *testing.T) {
	s, _ := tsJBPathFixture(t)
	if _, err := s.ListDirectory(context.Background(), "file.txt"); err == nil {
		t.Fatal("listing a file returned no error")
	}
}

// TS: packages/sandbox-just-bash/src/just-bash-sandbox-session.test.ts :: JustBashSandboxSession > path methods > writeTextFile rejects for a directory and keeps its contents
func TestTSJBWriteTextFileRejectsDirectory(t *testing.T) {
	s, _ := tsJBPathFixture(t)
	err := s.WriteTextFile(context.Background(), providerutils.SandboxWriteTextFileOptions{Path: "dir", Content: "x"})
	if err == nil || !strings.Contains(err.Error(), "it is a directory") {
		t.Fatalf("err = %v, want one that says it is a directory", err)
	}
	if st := tsJBStat(t, s, "dir/nested.txt"); st == nil {
		t.Fatal("the directory's contents were lost")
	}
}

// TS: packages/sandbox-just-bash/src/just-bash-sandbox-session.test.ts :: JustBashSandboxSession > path methods > deleteFile deletes a file
func TestTSJBDeleteFile(t *testing.T) {
	s, _ := tsJBPathFixture(t)
	if ok, err := s.DeleteFile(context.Background(), "file.txt"); !ok || err != nil {
		t.Fatalf("delete = %v, %v", ok, err)
	}
	if st := tsJBStat(t, s, "file.txt"); st != nil {
		t.Errorf("still there: %+v", st)
	}
}

// TS: packages/sandbox-just-bash/src/just-bash-sandbox-session.test.ts :: JustBashSandboxSession > path methods > deleteFile deletes a broken symbolic link
func TestTSJBDeleteBrokenSymlink(t *testing.T) {
	s, _ := tsJBPathFixture(t)
	if ok, err := s.DeleteFile(context.Background(), "broken-link"); !ok || err != nil {
		t.Fatalf("delete = %v, %v", ok, err)
	}
	for _, name := range tsJBNames(tsJBList(t, s, ".")) {
		if name == "broken-link" {
			t.Fatal("broken-link is still listed")
		}
	}
}

// TS: packages/sandbox-just-bash/src/just-bash-sandbox-session.test.ts :: JustBashSandboxSession > path methods > path methods reject when the signal is already aborted
func TestTSJBPathMethodsRejectWhenAlreadyAborted(t *testing.T) {
	s, _ := tsJBPathFixture(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := s.Stat(ctx, "file.txt"); !errors.Is(err, context.Canceled) {
		t.Errorf("stat err = %v", err)
	}
	if _, err := s.ListDirectory(ctx, "."); !errors.Is(err, context.Canceled) {
		t.Errorf("list err = %v", err)
	}
	if _, err := s.DeleteFile(ctx, "file.txt"); !errors.Is(err, context.Canceled) {
		t.Errorf("delete err = %v", err)
	}
	if st := tsJBStat(t, s, "file.txt"); st == nil {
		t.Error("file.txt was deleted by the cancelled call")
	}
}

// TS: packages/sandbox-just-bash/src/just-bash-sandbox-session.test.ts :: JustBashSandboxSession > path methods > deleteFile returns false for a missing file
func TestTSJBDeleteFileMissing(t *testing.T) {
	s, _ := tsJBPathFixture(t)
	if ok, err := s.DeleteFile(context.Background(), "missing.txt"); ok || err != nil {
		t.Fatalf("delete = %v, %v", ok, err)
	}
}

// TS: packages/sandbox-just-bash/src/just-bash-sandbox-session.test.ts :: JustBashSandboxSession > path methods > deleteFile rejects for a directory
func TestTSJBDeleteFileRejectsDirectory(t *testing.T) {
	s, _ := tsJBPathFixture(t)
	if ok, err := s.DeleteFile(context.Background(), "dir"); ok || err == nil || !strings.Contains(err.Error(), "it is a directory") {
		t.Fatalf("delete = %v, %v", ok, err)
	}
	if st := tsJBStat(t, s, "dir/nested.txt"); st == nil {
		t.Fatal("the directory's contents were lost")
	}
}

// TS: packages/sandbox-just-bash/src/just-bash-sandbox-session.test.ts :: JustBashSandboxSession > path methods > deleteFile rejects for a directory whose name contains "not found"
func TestTSJBDeleteFileRejectsDirectoryNamedNotFound(t *testing.T) {
	s, _ := tsJBPathFixture(t)
	tsJBRun(t, s, providerutils.SandboxProcessOptions{Command: `mkdir -p "build/not found"`})
	if ok, err := s.DeleteFile(context.Background(), "build/not found"); ok || err == nil || !strings.Contains(err.Error(), "it is a directory") {
		t.Fatalf("delete = %v, %v", ok, err)
	}
	if st := tsJBStat(t, s, "build/not found"); st == nil {
		t.Fatal("the directory was removed")
	}
}

// TS: packages/sandbox-just-bash/src/just-bash-sandbox-session.test.ts :: JustBashSandboxSession > path methods > deleteFile rejects for a symbolic link to a directory with a trailing slash
func TestTSJBDeleteFileRejectsDirSymlinkWithTrailingSlash(t *testing.T) {
	s, _ := tsJBPathFixture(t)
	if ok, err := s.DeleteFile(context.Background(), "dir-link/"); ok || err == nil || !strings.Contains(err.Error(), "it is a directory") {
		t.Fatalf("delete = %v, %v", ok, err)
	}
	listed := false
	for _, name := range tsJBNames(tsJBList(t, s, ".")) {
		listed = listed || name == "dir-link"
	}
	if !listed {
		t.Error("dir-link is no longer listed")
	}
	if st := tsJBStat(t, s, "dir/nested.txt"); st == nil {
		t.Error("the directory's contents were lost")
	}
}

// TS: packages/sandbox-just-bash/src/just-bash-sandbox-session.test.ts :: JustBashSandboxSession > path methods > deleteFile deletes a symbolic link to a directory but not the directory
func TestTSJBDeleteDirSymlinkNotDirectory(t *testing.T) {
	s, _ := tsJBPathFixture(t)
	if ok, err := s.DeleteFile(context.Background(), "dir-link"); !ok || err != nil {
		t.Fatalf("delete = %v, %v", ok, err)
	}
	if st := tsJBStat(t, s, "dir-link"); st != nil {
		t.Errorf("dir-link still resolves: %+v", st)
	}
	if st := tsJBStat(t, s, "dir/nested.txt"); st == nil {
		t.Error("the directory's contents were lost")
	}
}

// ---- spawn ----

func tsJBCollect(t *testing.T, proc providerutils.SandboxProcess) (stdout, stderr string, res providerutils.SandboxProcessResult) {
	t.Helper()
	// Both streams are drained before Wait, as the pipes would otherwise fill.
	outc, errc := make(chan string, 1), make(chan string, 1)
	go func() { b, _ := io.ReadAll(proc.Stdout()); outc <- string(b) }()
	go func() { b, _ := io.ReadAll(proc.Stderr()); errc <- string(b) }()
	stdout, stderr = <-outc, <-errc
	res, err := proc.Wait()
	if err != nil {
		t.Fatal(err)
	}
	return stdout, stderr, res
}

// TS: packages/sandbox-just-bash/src/just-bash-sandbox-session.test.ts :: JustBashSandboxSession > spawn > omits stdin when the option is %s
func TestTSJBSpawnOmitsStdinWhenOptionUnset(t *testing.T) {
	// TS runs the case for undefined and for false; Go's bool zero value is
	// both, so one input covers the pair.
	s, _ := tsJBSession(t)
	proc, err := s.Spawn(context.Background(), providerutils.SandboxProcessOptions{Command: "echo hello"})
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := proc.(providerutils.WritableSandboxProcess); ok {
		t.Error("a spawn without Stdin exposes stdin")
	}
	stdout, _, res := tsJBCollect(t, proc)
	if stdout != "hello\n" || res.ExitCode != 0 {
		t.Fatalf("stdout %q result %+v", stdout, res)
	}
}

// TS: packages/sandbox-just-bash/src/just-bash-sandbox-session.test.ts :: JustBashSandboxSession > spawn > preserves a pre-aborted signal when writable stdin is requested
func TestTSJBSpawnPreservesPreAbortedSignalWithStdin(t *testing.T) {
	s, _ := tsJBSession(t)
	reason := errors.New("already cancelled")
	ctx, cancel := context.WithCancelCause(context.Background())
	cancel(reason)
	_, err := s.Spawn(ctx, providerutils.SandboxProcessOptions{Command: "cat", Stdin: true})
	if !errors.Is(err, reason) {
		t.Fatalf("err = %v, want the cancel cause", err)
	}
}

// TS: packages/sandbox-just-bash/src/just-bash-sandbox-session.test.ts :: JustBashSandboxSession > spawn > installs realpath before starting the first process
func TestTSJBSpawnFirstProcessResolvesRealpath(t *testing.T) {
	// just-bash installs a realpath command in its VFS; the Go local sandbox
	// runs the host's realpath, so this checks that the first process can
	// resolve a path in the work directory (the installer itself has no Go
	// counterpart).
	s, wd := tsJBSession(t)
	proc, err := s.Spawn(context.Background(), providerutils.SandboxProcessOptions{Command: "realpath " + wd})
	if err != nil {
		t.Fatal(err)
	}
	stdout, _, res := tsJBCollect(t, proc)
	if stdout != wd+"\n" || res.ExitCode != 0 {
		t.Fatalf("stdout %q result %+v", stdout, res)
	}
}

// TS: packages/sandbox-just-bash/src/just-bash-sandbox-session.test.ts :: JustBashSandboxSession > spawn > streams stdout and stderr and resolves wait() with exit code
func TestTSJBSpawnStreamsStdoutAndStderr(t *testing.T) {
	s, _ := tsJBSession(t)
	proc, err := s.Spawn(context.Background(), providerutils.SandboxProcessOptions{Command: "echo out && echo err >&2"})
	if err != nil {
		t.Fatal(err)
	}
	stdout, stderr, res := tsJBCollect(t, proc)
	if stdout != "out\n" || stderr != "err\n" || res.ExitCode != 0 {
		t.Fatalf("stdout %q stderr %q result %+v", stdout, stderr, res)
	}
}

// TS: packages/sandbox-just-bash/src/just-bash-sandbox-session.test.ts :: JustBashSandboxSession > spawn > makes per-command environment variables available
func TestTSJBSpawnMakesEnvironmentVariablesAvailable(t *testing.T) {
	s, _ := tsJBSession(t)
	value := `spawned value with "$(shell syntax)"`
	proc, err := s.Spawn(context.Background(), providerutils.SandboxProcessOptions{Command: `printf "%s" "$SPAWN_VALUE"`, Env: map[string]string{"SPAWN_VALUE": value}})
	if err != nil {
		t.Fatal(err)
	}
	stdout, stderr, res := tsJBCollect(t, proc)
	if stdout != value || stderr != "" || res.ExitCode != 0 {
		t.Fatalf("stdout %q stderr %q result %+v", stdout, stderr, res)
	}
}

// TS: packages/sandbox-just-bash/src/just-bash-sandbox-session.test.ts :: JustBashSandboxSession > spawn > shares the VFS with file operations
func TestTSJBSpawnSharesFilesWithFileOperations(t *testing.T) {
	s, wd := tsJBSession(t)
	path := filepath.Join(wd, "shared.txt")
	tsJBWrite(t, s, path, "shared payload")
	proc, err := s.Spawn(context.Background(), providerutils.SandboxProcessOptions{Command: "cat " + path})
	if err != nil {
		t.Fatal(err)
	}
	if stdout, _, _ := tsJBCollect(t, proc); stdout != "shared payload" {
		t.Fatalf("stdout = %q", stdout)
	}
}

// TS: packages/sandbox-just-bash/src/just-bash-sandbox-session.test.ts :: JustBashSandboxSession > spawn > non-zero exit codes are surfaced via wait()
func TestTSJBSpawnSurfacesNonZeroExitCode(t *testing.T) {
	s, _ := tsJBSession(t)
	proc, err := s.Spawn(context.Background(), providerutils.SandboxProcessOptions{Command: "exit 7"})
	if err != nil {
		t.Fatal(err)
	}
	if _, _, res := tsJBCollect(t, proc); res.ExitCode != 7 {
		t.Fatalf("exit code = %d", res.ExitCode)
	}
}
