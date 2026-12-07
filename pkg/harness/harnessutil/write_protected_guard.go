package harnessutil

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/harness/internal/posixpath"
	"github.com/digitallysavvy/go-ai/pkg/providerutils"
)

// The guarded write: threat model and invariant.
//
// Adversary: a process in the sandbox that runs as the sandbox user, can
// create, rename, replace and delete anything the agent can, and does so
// concurrently with the write, at any instant, as often as it likes. It knows
// every name the script uses except the random temp file name, which it can
// only learn after the file exists.
//
// Invariant: an edit the host auto-approved never creates or modifies a file
// whose final resolved location is inside a write-protected path (an entry of
// WriteProtectedPaths, a path below one, or a parent of one, compared by name
// with ASCII case folding and conservatively for non-ASCII names). On any
// doubt the script does not write and exits with a code that makes the edit
// need approval or fail loudly; it never reports success without having
// written the exact content to the requested name.
//
// How: the script pins the target's directory (cd -P one component at a time,
// each time requiring that pwd -P of the entered inode equals the expected
// canonical location, so a swapped component that lands elsewhere fails).
// After the pin no command names a path except through the open descriptor 3
// (/dev/fd/3) or one single component relative to the pinned directory with
// no-follow semantics (mkdir, mv -T, rm, an O_EXCL create). The content is
// written only through descriptor 3, which was created with O_EXCL under a
// fresh random name by this script; the last step is one rename(2) of that
// name over the target name, which replaces whatever is at the target name
// (a symlink included) and never follows it.
//
// Threat model of "not promised" (round 116 ruling): the guard protects
// against an auto-approved edit landing in a protected location. An adversary
// that itself moves or links something INTO a protected location must already
// be able to write there and gains nothing from the guard's write, so runs in
// which the adversary's own rename or link has its destination inside a
// protected location are outside the invariant; they must still never be
// reported as success unless, at the final verify, the target is outside every
// protected location and holds exactly the content. (A hard link the adversary
// made to a protected file loses its link count when the script replaces or
// removes the adversary's own name; that is the same class.)
//
// Not promised: (1) the adversary may write protected paths itself; this
// guard prevents the host's auto-approved edit from becoming such a write, it
// is not an access control. (2) The pinned directory itself being renamed
// into a protected location between the last check and the rename: detected
// afterwards (the created file is removed; an overwritten file is NOT
// restored; ErrWriteProtectionViolation). (3) The honesty of the PATH the
// guard is started with and of the binaries it resolves (env, bash and the
// tools): a process that can replace them already acts as the sandbox user.
// This is the ONLY thing the guard trusts from its process: every script runs
// in a fresh shell with an empty environment (guardedWriteLaunch: env -i with
// PATH and LC_ALL=C), so SHELLOPTS, BASHOPTS, BASH_ENV, ENV, PS4, exported
// functions (BASH_FUNC_*), TMPDIR, IFS, CDPATH, GLOBIGNORE, POSIXLY_CORRECT and
// locale variables of the caller do not exist for it. (4) Symlinks planted inside a protected
// directory (the decision script scans them; the guarded script does not).
// (5) Atomicity of the pre-write decision (an advisory Run before the script).
// (6) Preservation of ACLs, xattrs, mtime, birth time, file watches on the old
// inode, and the identity of a hard link: a file that has other hard links,
// is not a regular file, is read-only, belongs to another user or group, or
// sits in a directory the user cannot write is refused (exit 14), never
// replaced with changed semantics.
//
// Supported userland (decided by a behavioural probe, never by a version
// string): bash >= 3.2; GNU coreutils >= 8.15 (realpath) with stat -c / -L,
// mktemp -u, mv -T, chmod through /dev/fd/N (Linux), base64 -d; uutils
// coreutils when and only when the probe passes (the probe runs the exact
// commands in a private directory); BusyBox, macOS / BSD tools and any other
// userland: unsupported, the edit needs approval.

// Deadlines of the guard's sandbox commands, on top of the caller's context.
// A command that does not return in time (a FIFO planted where the probe opens
// a file for writing, a realpath that spins on a symlink that contains itself,
// a hung sandbox) is a failure of the check: callers ask for approval, a write
// is never reported as done. Variables so the tests can shorten them.
var (
	guardedWriteCapWrite       = 30 * time.Second
	guardedWriteCapProbe       = 15 * time.Second
	guardedWriteCapReplaceable = 10 * time.Second
	guardedWriteCapSize        = 10 * time.Second
)

// guardedWriteScriptSeconds is how long the write script may run before it
// refuses to rename: two thirds of its deadline, so a script that is still
// going when the Go side gives up cannot complete afterwards.
func guardedWriteScriptSeconds() int {
	n := int(guardedWriteCapWrite.Seconds()) * 2 / 3
	if n < 1 {
		n = 1
	}
	return n
}

// guardedWriteLaunch starts every guard script as a FRESH shell with an empty
// environment built here: env -i passes only PATH (the sandbox's own, the one
// documented assumption: an honest PATH, and the env and bash binaries it
// resolves) and LC_ALL=C. Nothing else of the process environment reaches the
// script: no SHELLOPTS, BASHOPTS, BASH_ENV, ENV, PS4, BASH_FUNC_* (exported
// functions that shadow a command or a builtin), TMPDIR, IFS, CDPATH,
// GLOBIGNORE, POSIXLY_CORRECT or locale variables. The sandbox interface only
// ADDS per-command variables (SandboxProcessOptions.Env), it cannot clear them,
// so the clearing is part of the command line. bash runs with --noprofile
// --norc (BASH_ENV does not exist in the empty environment).
//
// The scripts use mktemp -d for the probe's private directory: with no TMPDIR it
// is /tmp, which is the guard's own choice, not the caller's.
const guardedWriteLaunch = `exec env -i PATH="${PATH:-/usr/local/bin:/usr/bin:/bin}" LC_ALL=C bash --noprofile --norc -c `

// guardedWritePrelude sets, first thing in every script, the shell options the
// scripts rely on, explicitly (the empty environment already gives bash's
// defaults; this makes the scripts independent of them): no errexit, nounset,
// xtrace, noglob, allexport, noclobber, pipefail or POSIX mode, and none of the
// shopt options the patterns and the unquoted word splitting could depend on.
// The probe's and the write script's own `set -C` / `set +C` come after it.
const guardedWritePrelude = "set +e +u +x +f +a +C +o pipefail +o posix\nshopt -u extglob nocasematch nocaseglob nullglob failglob dotglob expand_aliases 2>/dev/null\n"

// guardedWriteBashCommand is the command line every guard script runs under:
// guardedWriteLaunch and the script as the one argument of bash -c. The script
// begins with the option prelude, then unsets every variable the script assigns
// (guardedWriteScrub): defence in depth for a variable the script expands before
// it assigns it, which in a fresh shell is empty anyway.
func guardedWriteBashCommand(script string) string {
	return guardedWriteLaunch + ShellQuote(guardedWritePrelude+guardedWriteScrub(script)+script)
}

var (
	// a name the script assigns: `name=`, `name+=`, `for name in`, `read ... name`
	guardedWriteAssignRe = regexp.MustCompile(`(?:^|[\s;&|(){])([a-z_][a-z0-9_]*)\+?=`)
	guardedWriteForRe    = regexp.MustCompile(`\bfor\s+([a-z_][a-z0-9_]*)\s+in\b`)
	guardedWriteReadRe   = regexp.MustCompile(`\bread((?:\s+-[a-zA-Z]+(?:\s+'')?)*)\s+([a-z_][a-z0-9_]*)`)
)

// guardedWriteAssigned lists the lower-case variable names a script assigns
// (every variable of the guard scripts is lower case; the upper-case names are
// bash's own or the caller's inputs: PATH, TMPDIR, SECONDS, IFS, LC_ALL).
func guardedWriteAssigned(script string) []string {
	seen := map[string]bool{}
	var names []string
	add := func(n string) {
		if !seen[n] {
			seen[n] = true
			names = append(names, n)
		}
	}
	for _, m := range guardedWriteAssignRe.FindAllStringSubmatch(script, -1) {
		add(m[1])
	}
	for _, m := range guardedWriteForRe.FindAllStringSubmatch(script, -1) {
		add(m[1])
	}
	for _, m := range guardedWriteReadRe.FindAllStringSubmatch(script, -1) {
		add(m[2])
	}
	sort.Strings(names)
	return names
}

// guardedWriteScrub is the statement that unsets them (empty when none).
func guardedWriteScrub(script string) string {
	names := guardedWriteAssigned(script)
	if len(names) == 0 {
		return ""
	}
	return "unset -v " + strings.Join(names, " ") + "\n"
}

// guardedWriteRun runs one guard command in the sandbox under a deadline of
// cap (or the caller's, when earlier). It needs a sandbox whose Run honors the
// context, as every Run of this SDK must.
func guardedWriteRun(ctx context.Context, sandbox providerutils.SandboxSession, command string, limit time.Duration) (providerutils.SandboxRunResult, error) {
	ctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	res, err := sandbox.Run(ctx, providerutils.SandboxProcessOptions{Command: command})
	if err == nil && ctx.Err() != nil {
		// The sandbox returned a result although the deadline passed: it
		// cannot be trusted to be the whole command's outcome.
		return res, fmt.Errorf("write-protected path: the guard command exceeded its %v deadline: %w", limit, ctx.Err())
	}
	return res, err
}

// Exit codes of the guarded write script.
const (
	guardedWriteExitChanged     = 10 // pinned path differs from the checked path, or it is protected: nothing written
	guardedWriteExitViolation   = 11 // the write completed, the verification failed, a file it created was removed
	guardedWriteExitUnsupported = 12 // the sandbox userland cannot run the guarded write; nothing was touched
	guardedWriteExitOverwritten = 13 // as 11, but an existing file was replaced and is NOT restored
	guardedWriteExitReadOnly    = 14 // the target cannot be replaced faithfully (read-only, hard-linked, special, foreign owner, unwritable directory): nothing was touched
	guardedWriteExitUnverified  = 15 // the result could not be verified (tool failure, concurrent replacement): a file this call created at the target name was removed
	guardedWriteExitToolFailed  = 16 // a tool failed before the rename: nothing was written at the target name
	guardedWriteExitNoTemp      = 17 // the temp file could not be created or filled in the pinned directory (permission, read-only file system, no space, quota): nothing was written at the target name
)

const guardedWriteDoneOutput = "go-ai-guarded-write-done"

// GuardedWriteProbeOutput is what the capability probe prints when the sandbox
// userland supports the guarded write.
const GuardedWriteProbeOutput = "go-ai-guarded-write-supported"

// guardedWriteMaxEncoded is the largest base64 content embedded in the command
// line (the script is one argument of bash -c; Linux limits one argument to
// 128 KiB). Larger content is not written by the guarded write: the content
// used to be staged through a host file API write into a temp directory,
// which a swapped symlink redirects, so it is refused instead.
const guardedWriteMaxEncoded = 90000

// GuardedWriteContentFits reports whether content can be written by
// GuardedWriteTextFile (see ErrGuardedWriteTooLarge).
func GuardedWriteContentFits(content string) bool {
	return GuardedWriteSizeFits(len(content))
}

// GuardedWriteSizeFits reports whether n bytes of content can be written by
// GuardedWriteTextFile.
func GuardedWriteSizeFits(n int) bool {
	return n >= 0 && base64.StdEncoding.EncodedLen(n) <= guardedWriteMaxEncoded
}

// GuardedWriteFileSize reports the size in bytes of the regular file at path
// (0 when nothing is there). The caller uses it to decide, before an edit is
// auto-approved, whether the edited file will fit GuardedWriteTextFile: an
// edit's result is only known at write time, and a result over the limit
// would fail an ordinary edit that worked before the guarded write. It is
// advisory (the file can change afterwards; the write then fails loudly with
// ErrGuardedWriteTooLarge). A failure reports an error: the caller asks for
// approval.
func GuardedWriteFileSize(ctx context.Context, sandbox providerutils.SandboxSession, path string) (int64, error) {
	if !posixpath.IsAbs(path) || strings.Contains(path, "\n") {
		return 0, errors.New("write-protected path: not an absolute single-line path")
	}
	const prefix = "go-ai-size:"
	script := strings.Join([]string{
		"target=" + ShellQuote(path),
		`size=0`,
		`if [ -e "$target" ] || [ -L "$target" ]; then size=$(stat -c %s -- "$target") || exit 1; fi`,
		`printf '%s' "` + prefix + `$size"`,
	}, "\n")
	res, err := guardedWriteRun(ctx, sandbox, guardedWriteBashCommand(script), guardedWriteCapSize)
	if err != nil {
		return 0, err
	}
	digits := strings.TrimSuffix(strings.TrimPrefix(res.Stdout, prefix), "\n")
	if res.ExitCode != 0 || !strings.HasPrefix(res.Stdout, prefix) || digits == "" || len(digits) > 15 || strings.Trim(digits, "0123456789") != "" {
		return 0, fmt.Errorf("write-protected path: the size of %s could not be read", path)
	}
	var n int64
	for _, c := range digits {
		n = n*10 + int64(c-'0')
	}
	return n, nil
}

// ErrGuardedWriteUnsupported is returned (wrapped) by GuardedWriteTextFile
// when the sandbox userland cannot run the guarded write (see the probe).
// Nothing was written.
var ErrGuardedWriteUnsupported = errors.New("write-protected path: the sandbox userland cannot run the guarded write")

// ErrGuardedWriteTooLarge is returned (wrapped) by GuardedWriteTextFile for
// content over about 67 KB (GuardedWriteContentFits). Nothing was written;
// the edit needs approval.
var ErrGuardedWriteTooLarge = errors.New("write-protected path: the content is too large for the guarded write")

// ErrGuardedWriteNoTemp is returned (wrapped) by GuardedWriteTextFile when a
// temp file could not be created or filled in the target's directory
// (permission denied, read-only file system, no space, quota). Nothing was
// written at the target name; an in-place write may still work, so the edit
// needs approval (fx asks beforehand, see GuardedWriteReplaceable).
var ErrGuardedWriteNoTemp = errors.New("write-protected path: a temp file could not be created in the target's directory")

// ErrWriteProtectedPath is returned (wrapped) by GuardedWriteTextFile when the
// target is, or became, a write-protected location, or cannot be replaced
// faithfully. Nothing was written.
var ErrWriteProtectedPath = errors.New("write-protected path: the write was refused")

// ErrWriteProtectionViolation is returned (wrapped) by GuardedWriteTextFile
// when the post-write verification found the file in a protected location:
// a security event. A file the call created has been removed; a file it
// replaced is not restored.
var ErrWriteProtectionViolation = errors.New("write-protected path: a write landed in a protected location")

// guardedWriteBaseFunctions are shared by the probe and the write script.
// here sets here_path to the physical location of the current directory (the
// inode the process is in) by running realpath, a separate process whose only
// source is the kernel (getcwd(2)): bash's own pwd -P / cd -P may resolve a
// cached path string by name (bash 5), which cannot see a directory that was
// renamed away and replaced by a decoy at the old name. pin enters a
// directory and requires that the entered inode is at the expected physical
// location: a name that was swapped for a symlink, or for another directory,
// lands elsewhere and fails.
const guardedWriteBaseFunctions = `
LC_ALL=C
export LC_ALL
# A process in the sandbox can plant a symlink that contains itself
# (ws -> ws/x): GNU realpath then spins instead of failing. A CPU limit turns
# that hang into a failed command (and so a typed refusal); the script needs
# well under a second of CPU.
ulimit -t 5 2>/dev/null
here() {
  canonical . || return 1
  here_path=$canonical_path
}
# fd3_retry COMMAND ARGS...: runs a stat or chmod of /dev/fd/3 up to 5 times
# and stops at the first run that succeeds (its output is that run's). On macOS
# the command intermittently fails in a freshly forked child although the shell
# holds the descriptor open; the failures come in short runs (one pair in 12,000
# calls under load), so a bounded number of immediate retries, with no sleep,
# is used. Only a command that reported an error runs again; a comparison that
# came out different is never retried. A command that fails all 5 times fails
# the check, which fails closed ("could not be verified").
fd3_retry() {
  fd3_i=0
  while [ "$fd3_i" -lt 5 ]; do
    "$@" 2>/dev/null && return 0
    fd3_i=$((fd3_i + 1))
  done
  return 1
}
# same_location ACTUAL EXPECTED: the physical path the kernel reports for the
# entered directory is the path the caller asked for. Equal strings, or equal
# component by component where each differing pair is one real directory
# (never a symlink) under both spellings: a case- or normalization-insensitive
# file system (macOS, a bind mount of one) reports the stored spelling, not the
# typed one. A swapped-in symlink or directory lands under another name and
# fails.
same_location() {
  [ "$1" = "$2" ] && return 0
  IFS=/ read -r -a sl_a <<< "$1"
  IFS=/ read -r -a sl_e <<< "$2"
  [ "${#sl_a[@]}" = "${#sl_e[@]}" ] || return 1
  sl_i=0
  sl_pa=
  sl_pe=
  while [ "$sl_i" -lt "${#sl_a[@]}" ]; do
    sl_x=${sl_a[$sl_i]}
    sl_y=${sl_e[$sl_i]}
    if [ -n "$sl_x" ]; then sl_pa=$sl_pa/$sl_x; fi
    if [ -n "$sl_y" ]; then sl_pe=$sl_pe/$sl_y; fi
    if [ "$sl_x" != "$sl_y" ]; then
      [ -d "$sl_pe" ] && [ ! -L "$sl_pe" ] && [ "$sl_pa" -ef "$sl_pe" ] || return 1
    fi
    sl_i=$((sl_i + 1))
  done
  return 0
}
pin() {
  cd -P -- "$1" || return 1
  here || return 1
  same_location "$here_path" "$2"
}
` + writeProtectionResolveFunctions

// guardedWriteProbeFunctions probes the tools and shell behaviour the guarded
// write relies on, by behaviour, in a private directory that is pinned before
// anything is created in it (a name swapped for a symlink between mktemp -d
// and the cd would otherwise send the probe's files into the symlink target).
// Everything is created exclusively (noclobber) or by no-follow commands; no
// command writes through a name. It checks: pinning (cd -P + pwd -P through a
// symlink), mkdir not following a symlink, exclusive creation by the shell
// refusing a regular file, a symlink to one and a dangling symlink without
// creating the target, mv -fT replacing a symlink-to-directory with a file,
// the mktemp -u name shape without creating it, stat -c %f %h %u %g %a,
// chmod through /dev/fd/3 (changes the mode of the file the descriptor
// refers to), stat of /dev/fd/3 against a name (the inode the descriptor
// refers to), the size of /dev/fd/3, base64 -d, realpath through a symlink.
//
// The probe subshell removes its temp file on exit through the directory it
// runs in (its pinned working directory), not through the directory's name: a
// directory renamed while the probe runs (on a case-sensitive file system a
// change of case is a rename) is no longer at the name the final rm -rf uses.
// The trap is armed only after the name was generated and checked to be the
// prefix plus 12 letters and digits (no separator), and probe_tmp is assigned
// empty first thing in the subshell: the trap never removes a name that did not
// pass the check, whatever the environment held.
//
// Every command that reads or changes the descriptor through /dev/fd/3 runs
// again (fd3_retry, up to 5 runs in all, round 119) when a run FAILS (the retry never follows a
// comparison that came out different, only a command that reported an error):
// on macOS a stat or chmod of /dev/fd/N in a freshly forked child
// intermittently fails with "Bad file descriptor" although the shell holds the
// descriptor open (reproduced with a bare loop of exec 3>f; stat -L /dev/fd/3,
// no guard involved: about 2 in 10,000 runs under load). A real failure fails
// every run too and is reported as before; the result of the retried
// command is judged by the same unchanged comparison.
const guardedWriteProbeFunctions = `
guard_probe() {
  probe_dir=$(mktemp -d 2>/dev/null) || return 1
  case "$probe_dir" in /*) ;; *) return 1 ;; esac
  probe_parent=${probe_dir%/*}
  [ -n "$probe_parent" ] || probe_parent=/
  probe_status=1
  if canonical "$probe_parent"; then
    probe_expect=${canonical_path%/}/${probe_dir##*/}
    (
      probe_tmp=
      set -C
      pin "$probe_dir" "$probe_expect" &&
      mkdir d && : > f && ln -s d l && ln -s f lf && ln -s nothing ld &&
      ! mkdir l &&
      canonical "$probe_expect/l" && [ "$canonical_path" = "$probe_expect/d" ] &&
      ( pin ./l "$probe_expect/d" ) &&
      ! ( exec 5>./f ) && ! ( exec 5>./lf ) && ! ( exec 5>./ld ) &&
      [ ! -e nothing ] && [ ! -L nothing ] &&
      mv -fT -- f l && [ -f l ] && [ ! -L l ] &&
      probe_name=$(mktemp -u -- ".go-ai-write.XXXXXXXXXXXX") &&
      case "$probe_name" in .go-ai-write.*[!A-Za-z0-9]*) false ;; .go-ai-write.????????????) ;; *) false ;; esac &&
      probe_tmp=$probe_name &&
      trap 'if [ -n "$probe_tmp" ]; then rm -f -- "./$probe_tmp"; fi' EXIT &&
      [ ! -e "$probe_tmp" ] && [ ! -L "$probe_tmp" ] &&
      exec 3>"./$probe_tmp" && [ -f "./$probe_tmp" ] && [ ! -L "./$probe_tmp" ] &&
      set -- $(stat -c '%f %h %u %g' -- "./$probe_tmp") && [ $# = 4 ] &&
      case "$1" in 81[0-9a-f][0-9a-f]) ;; *) false ;; esac &&
      [ "$2" = 1 ] && [ "$3:$4" = "$(stat -c %u:%g -- l)" ] &&
      [ "$(fd3_retry stat -L -c %i -- /dev/fd/3)" = "$(stat -c %i -- "./$probe_tmp")" ] && [ "$(stat -c %i -- l)" != "$(fd3_retry stat -L -c %i -- /dev/fd/3)" ] &&
      fd3_retry chmod 751 /dev/fd/3 && [ "$(stat -c %a -- "./$probe_tmp")" = 751 ] &&
      printf 'eA==' | base64 -d >&3 && [ "$(<"./$probe_tmp")" = x ] &&
      [ "$(fd3_retry stat -L -c %s -- /dev/fd/3)" = 1 ]
    ) >/dev/null 2>&1 && probe_status=0
  fi
  rm -rf -- "$probe_dir" >/dev/null 2>&1
  return $probe_status
}
`

// guardedWriteProbeScript is the capability probe as one command.
const guardedWriteProbeScript = guardedWriteBaseFunctions + guardedWriteProbeFunctions +
	`guard_probe && printf '%s' ` + "'" + GuardedWriteProbeOutput + "'"

// GuardedWriteSupported reports whether the sandbox userland can run
// GuardedWriteTextFile. A failed or odd run reports false with a nil error
// (the caller then asks for approval); only a failure to run the probe at all
// (the Run error, a canceled context) is returned as an error.
func GuardedWriteSupported(ctx context.Context, sandbox providerutils.SandboxSession) (bool, error) {
	res, err := guardedWriteRun(ctx, sandbox, guardedWriteBashCommand(guardedWriteProbeScript), guardedWriteCapProbe)
	if err != nil {
		return false, err
	}
	return res.ExitCode == 0 && isExactToken(res.Stdout, GuardedWriteProbeOutput), nil
}

// isExactToken reads a script's closing token: exactly the token, with at most
// one trailing newline (some transports add it). Anything else (empty,
// truncated, extra output before or after) is not the token.
func isExactToken(stdout, token string) bool {
	return stdout == token || stdout == token+"\n"
}

// GuardedWriteOptions are the options of GuardedWriteTextFile.
type GuardedWriteOptions struct {
	Sandbox providerutils.SandboxSession
	// WorkDir is the session working directory (absolute, lexical).
	WorkDir string
	// Path is the absolute, normalized, lexical path of the file, below
	// WorkDir.
	Path    string
	Content string
	// WriteProtectedPaths entries are relative to WorkDir, as for
	// IsSandboxWriteProtectedPath.
	WriteProtectedPaths []string
}

// guardedWriteScript is the write script (see the threat model above). The
// bash features it needs are those of bash 3.2: arrays and +=, here-strings,
// $'..', $(( )) with hex, exec N>, set -C, trap EXIT, -ef.
const guardedWriteScript = `
# Guarded write (go-ai). Adversary: a process in the sandbox that renames,
# replaces and deletes anything the agent can, concurrently, at any instant.
# Invariant: an auto-approved write never creates or modifies a file whose
# final resolved location is write-protected; on any doubt nothing is written
# and the exit code says why. After the directory is pinned (cd -P, then the
# kernel's physical path of the entered inode must be the expected one, up to
# the spelling a case- or normalization-insensitive file system stores) no
# command names anything except descriptor 3 or one ./component with
# no-follow semantics; the content goes through descriptor 3 (O_EXCL, random
# name); the last step is one rename. Not promised: an adversary that writes
# protected paths itself; the pinned directory moved into a protected
# location after the last check (detected afterwards: exit 11 / 13); honest
# bash, PATH and tools; ACLs, xattrs, watches on the old inode.
fail=10
lc_up=ABCDEFGHIJKLMNOPQRSTUVWXYZ
lc_lo=abcdefghijklmnopqrstuvwxyz
# lc STRING: lc_out is STRING with ASCII upper case folded (no fork).
lc() {
  lc_in=$1
  lc_out=
  while [ -n "$lc_in" ]; do
    lc_c=${lc_in:0:1}
    lc_in=${lc_in:1}
    case "$lc_c" in
      [A-Z]) lc_pre=${lc_up%%"$lc_c"*}; lc_c=${lc_lo:${#lc_pre}:1} ;;
    esac
    lc_out=$lc_out$lc_c
  done
}
is_ascii() { case "$1" in *[!$'\001'-$'\177']*) return 1 ;; esac; return 0; }
no_newline() { case "$1" in *$'\n'*) exit $fail ;; esac; }
# names_inside PARENT CANDIDATE: CANDIDATE is PARENT or below it. Component
# names are compared as isInsideWriteProtectionPath does: ASCII names with
# ASCII case folded; a pair that differs and is not all ASCII is one name on a
# file system that folds case or normalizes names unless both paths exist and
# are different inodes (a missing path or a failed stat counts as a match).
names_inside() {
  IFS=/ read -r -a ni_p <<< "$1"
  IFS=/ read -r -a ni_c <<< "$2"
  [ "${#ni_p[@]}" -le "${#ni_c[@]}" ] || return 1
  ni_i=0
  ni_pp=
  ni_cp=
  while [ "$ni_i" -lt "${#ni_p[@]}" ]; do
    ni_a=${ni_p[$ni_i]}
    ni_b=${ni_c[$ni_i]}
    if [ -n "$ni_a" ]; then ni_pp=$ni_pp/$ni_a; fi
    if [ -n "$ni_b" ]; then ni_cp=$ni_cp/$ni_b; fi
    if [ "$ni_a" != "$ni_b" ]; then
      if is_ascii "$ni_a" && is_ascii "$ni_b"; then
        lc "$ni_a"
        ni_la=$lc_out
        lc "$ni_b"
        [ "$ni_la" = "$lc_out" ] || return 1
      elif [ -e "$ni_pp" ] && [ -e "$ni_cp" ]; then
        ni_x=$(stat -L -c %d:%i -- "$ni_pp") || return 0
        ni_y=$(stat -L -c %d:%i -- "$ni_cp") || return 0
        [ "$ni_x" = "$ni_y" ] || return 1
      fi
    fi
    ni_i=$((ni_i + 1))
  done
  return 0
}
# names_conflict PATH: PATH is a protected name, below one, or a parent of one.
names_conflict() {
  for nc_p in "${prot_names[@]}"; do
    if names_inside "$nc_p" "$1" || names_inside "$1" "$nc_p"; then return 0; fi
  done
  return 1
}
# verify: the pinned directory is, right now, at the expected location and not
# a protected location (0), is a protected location (1), the check could not be
# made (2), or is no longer at the expected location (3: an ancestor was
# renamed or replaced while the script ran, so the requested path no longer
# names the directory the content went into).
verify() {
  here || return 2
  if names_conflict "${here_path%/}/$base"; then return 1; fi
  same_location "$here_path" "$expected" || return 3
  return 0
}
` + guardedWriteBaseFunctions + guardedWriteProbeFunctions

// GuardedWriteTextFile writes opts.Content to opts.Path through one sandbox
// command that decides and writes on the same pinned directory, so a process
// in the sandbox cannot redirect the write into a protected location between
// the decision and the write (a symlink swapped in between). The threat model
// and the invariant are at the top of this file.
//
// It first runs the ordinary decision (IsSandboxWriteProtectedPath with
// RejectSymlinkComponents; advisory, it also scans symlinks inside protected
// directories) and refuses a protected target. The script then pins every
// component below the canonical working directory one at a time, creates
// missing directories itself, writes the content through a descriptor of an
// exclusively created temp file in the pinned directory, and renames it over
// the final name. An existing regular file keeps its permission bits (setuid /
// setgid / sticky are dropped); its inode is replaced, so a file with other
// hard links, a non-regular file, a read-only file or one owned by another
// user is refused (ErrWriteProtectedPath, exit 14) rather than replaced with
// different semantics. Content over GuardedWriteContentFits is refused with
// ErrGuardedWriteTooLarge.
func GuardedWriteTextFile(ctx context.Context, opts GuardedWriteOptions) error {
	return guardedWriteTextFile(ctx, opts, false)
}

// guardedWriteTextFile is GuardedWriteTextFile; skipDecision (tests only)
// omits the preliminary decision so the script's own checks are exercised.
func guardedWriteTextFile(ctx context.Context, opts GuardedWriteOptions, skipDecision bool) error {
	// Intentional double validation: IsSandboxWriteProtectedPath validates the
	// entries again; this one also covers the skipDecision path, which omits
	// that call.
	if err := AssertWriteProtectedPathEntries(opts.WriteProtectedPaths); err != nil {
		return err
	}
	probes, ok := symlinkComponentProbes(opts.WorkDir, []string{opts.Path})
	if !ok || len(probes) == 0 || opts.Path == "/" {
		return fmt.Errorf("%w: %q is not a normalized path below the working directory", ErrWriteProtectedPath, opts.Path)
	}
	if len(opts.WriteProtectedPaths) == 0 {
		return opts.Sandbox.WriteTextFile(ctx, providerutils.SandboxWriteTextFileOptions{Path: opts.Path, Content: opts.Content})
	}
	encoded := base64.StdEncoding.EncodeToString([]byte(opts.Content))
	if len(encoded) > guardedWriteMaxEncoded {
		return fmt.Errorf("%w: %s (%d bytes)", ErrGuardedWriteTooLarge, opts.Path, len(opts.Content))
	}
	if !skipDecision {
		protected, err := IsSandboxWriteProtectedPath(ctx, IsSandboxWriteProtectedPathOptions{
			Sandbox: opts.Sandbox, WorkDir: opts.WorkDir, Paths: []string{opts.Path},
			WriteProtectedPaths: opts.WriteProtectedPaths, RejectSymlinkComponents: true,
		})
		if err != nil {
			return err
		}
		if protected {
			return fmt.Errorf("%w: %s needs approval", ErrWriteProtectedPath, opts.Path)
		}
	}

	root := withoutTrailingSlashes(posixpath.Normalize(opts.WorkDir))
	rel := strings.TrimPrefix(strings.TrimPrefix(opts.Path, root), "/")
	segments := strings.Split(rel, "/")
	base := segments[len(segments)-1]
	dirs := segments[:len(segments)-1]
	for _, s := range append(append([]string{}, opts.WriteProtectedPaths...), opts.WorkDir, opts.Path) {
		if strings.Contains(s, "\n") {
			return fmt.Errorf("%w: a path contains a newline", ErrWriteProtectedPath)
		}
	}

	quoted := func(values []string) string {
		parts := make([]string, len(values))
		for i, v := range values {
			parts[i] = ShellQuote(v)
		}
		return strings.Join(parts, " ")
	}

	script := strings.Join([]string{
		guardedWriteScript,
		"workdir=" + ShellQuote(opts.WorkDir),
		"base=" + ShellQuote(base),
		`guard_started=$SECONDS`,
		`guard_probe || exit 12`,
		`no_newline "$workdir"; no_newline "$base"`,
		`canonical "$workdir" || exit $fail`,
		`cw=$canonical_path`,
		`no_newline "$cw"`,
		// Protected names: every entry at its literal and canonical location.
		`prot_names=()`,
		"for entry in " + quoted(opts.WriteProtectedPaths) + "; do",
		`  no_newline "$entry"`,
		`  resolve "$cw/$entry" || exit $fail`,
		`  no_newline "$resolved"`,
		`  prot_names+=("${cw%/}/$entry" "$resolved")`,
		`done`,
		// Names first: a missing protected directory must not be created by
		// the walk below.
		`rel_target=${cw%/}/` + ShellQuote(rel),
		`if names_conflict "$rel_target"; then exit $fail; fi`,
		`pin "$cw" "$cw" || exit $fail`,
		`expected=$cw`,
		"for seg in " + quoted(dirs) + "; do",
		`  mkdir -- "./$seg" 2>/dev/null || [ -e "./$seg" ] || [ -L "./$seg" ] || exit 16`,
		`  expected=${expected%/}/$seg`,
		`  pin "./$seg" "$expected" || exit $fail`,
		`done`,
		`verify; verify_rc=$?`,
		`if [ "$verify_rc" = 2 ]; then exit 15; fi`,
		`if [ "$verify_rc" != 0 ]; then exit $fail; fi`,
		// The directory must be one the user can replace entries in.
		`if [ ! -w . ] || [ ! -x . ]; then exit 14; fi`,
		// One stat of the existing name decides everything about it (a regular
		// file with a single link, owned by us, writable); the snapshot is not
		// repeated by name.
		`existed=0`,
		`if [ -e "./$base" ] || [ -L "./$base" ]; then`,
		`  existed=1`,
		`  snap=$(stat -c '%f %h %u %g' -- "./$base") || exit 16`,
		`  set -- $snap`,
		`  [ $# = 4 ] || exit 16`,
		`  snap_mode=$(( 0x$1 ))`,
		`  snap_ug=$3:$4`,
		`  if [ $(( snap_mode & 61440 )) != 32768 ] || [ "$2" != 1 ] || [ ! -w "./$base" ]; then exit 14; fi`,
		`fi`,
		// The temp file is created with O_EXCL (noclobber) under a fresh
		// random name and written through the open descriptor, never through
		// its name again; its identity is checked on the descriptor.
		`tmp=$(mktemp -u -- ".go-ai-write.XXXXXXXXXXXX") || exit 16`,
		`case "$tmp" in .go-ai-write.*[!A-Za-z0-9]*) exit 16 ;; .go-ai-write.????????????) ;; *) exit 16 ;; esac`,
		`trap 'rm -f -- "./$tmp"' EXIT`,
		`set -C`,
		`exec 3>"./$tmp" || exit 17`,
		`set +C`,
		// The name must be a plain regular file: bash opens a pre-existing
		// non-regular file (or a symlink to one) at the name without O_EXCL.
		`[ -f "./$tmp" ] && [ ! -L "./$tmp" ] || exit 16`,
		// Mode and owner of an existing file: through the descriptor only,
		// before any content is written. setuid / setgid / sticky are never
		// carried over.
		`if [ "$existed" = 1 ]; then`,
		`  own=$(stat -c '%u:%g' -- "./$tmp") || exit 16`,
		`  [ "$own" = "$snap_ug" ] || exit 14`,
		`  fd3_retry chmod "$(printf '%o' $(( snap_mode & 511 )))" /dev/fd/3 || exit 16`,
		`fi`,
		`printf '%s' ` + ShellQuote(encoded) + ` | base64 -d >&3 || exit 17`,
		// The descriptor must now hold exactly the content (a decoder that
		// exits 0 after a short write, a deferred write error): nothing is
		// renamed over the target otherwise.
		`[ "$(fd3_retry stat -L -c %s -- /dev/fd/3)" = ` + strconv.Itoa(len(opts.Content)) + ` ] || exit 17`,
		// A command the sandbox could not stop when the Go-side deadline passed
		// (a remote sandbox that only abandons the request) keeps running: the
		// caller has been told the write failed and asked for approval, so the
		// late script must not rename anything. It stops well before that
		// deadline.
		`[ $(( SECONDS - guard_started )) -lt ` + strconv.Itoa(guardedWriteScriptSeconds()) + ` ] || exit 15`,
		`mv -fT -- "$tmp" "./$base" || exit 16`,
		`trap - EXIT`,
		// What the rename moved must be the file the content went into: the
		// temp NAME can be swapped for another file between its creation and
		// the rename (the content went to the descriptor, never to the name).
		// The name must now be a regular file that is the same inode as
		// descriptor 3; otherwise the content is not at the name: nothing is
		// reported as written. A name this call made appear is removed when
		// it is something that can lead somewhere else (a symlink, a special
		// file, a file with another hard link: the swapped-in objects of an
		// adversary); a plain regular file with one link stays: it can be
		// another writer's file, replaced after ours (two parallel writes to
		// one new file), and removing it would delete a write that was
		// reported as done.
		`if [ ! -f "./$base" ] || [ -L "./$base" ] || [ "$(stat -c %i -- "./$base")" != "$(fd3_retry stat -L -c %i -- /dev/fd/3)" ]; then`,
		`  if [ "$existed" = 0 ] && { [ -L "./$base" ] || [ ! -f "./$base" ] || [ "$(stat -c %h -- "./$base")" != 1 ]; }; then rm -f -- "./$base"; fi`,
		`  exit 15`,
		`fi`,
		`verify; verify_rc=$?`,
		`if [ "$verify_rc" != 0 ]; then`,
		`  if [ "$existed" = 0 ] && [ "$(stat -c %i -- "./$base")" = "$(fd3_retry stat -L -c %i -- /dev/fd/3)" ]; then rm -f -- "./$base"; fi`,
		`  if [ "$verify_rc" = 2 ] || [ "$verify_rc" = 3 ]; then exit 15; fi`,
		`  if [ "$existed" = 0 ]; then exit 11; fi`,
		`  exit 13`,
		`fi`,
		`printf '%s' ` + ShellQuote(guardedWriteDoneOutput),
	}, "\n")

	res, err := guardedWriteRun(ctx, opts.Sandbox, guardedWriteBashCommand(script), guardedWriteCapWrite)
	return guardedWriteOutcome(opts.Path, res, err)
}

// guardedWriteOutcome maps what the sandbox reported for the write script to
// the Go decision. Success is exit 0 AND exactly the closing token: a sandbox
// that reports 0 for a script that never finished (kill, truncation, timeout)
// or prints anything else is not a successful write. A Run error (timeout,
// cancel, transport) means the outcome is unknown: an error.
func guardedWriteOutcome(path string, res providerutils.SandboxRunResult, err error) error {
	if err != nil {
		return fmt.Errorf("write-protected path: guarded write of %s did not complete (it may or may not have written): %w", path, err)
	}
	switch res.ExitCode {
	case 0:
		if !isExactToken(res.Stdout, guardedWriteDoneOutput) {
			return fmt.Errorf("write-protected path: guarded write of %s ended without confirmation", path)
		}
		return nil
	case guardedWriteExitChanged:
		return fmt.Errorf("%w: %s changed or became protected after the approval check", ErrWriteProtectedPath, path)
	case guardedWriteExitUnverified:
		return fmt.Errorf("write-protected path: the guarded write of %s could not be verified (a tool failed in the sandbox, for example a fork failure, or the file was replaced concurrently); a file it created at that name was removed, an existing file may have been replaced", path)
	case guardedWriteExitReadOnly:
		return fmt.Errorf("%w: %s cannot be replaced in place (it is read-only, has other hard links, is not a regular file, belongs to another user or group, or its directory is not writable); the edit needs approval", ErrWriteProtectedPath, path)
	case guardedWriteExitUnsupported:
		return fmt.Errorf("%w (%s)", ErrGuardedWriteUnsupported, path)
	case guardedWriteExitViolation:
		return fmt.Errorf("%w: %s was created, found in a protected location after the write, and removed", ErrWriteProtectionViolation, path)
	case guardedWriteExitOverwritten:
		return fmt.Errorf("%w: %s replaced an existing file that is now in a protected location; the previous content was NOT restored", ErrWriteProtectionViolation, path)
	case guardedWriteExitNoTemp:
		return fmt.Errorf("%w: %s (nothing was written; permission, read-only file system, no space or quota; the edit needs approval): %s", ErrGuardedWriteNoTemp, path, strings.TrimSpace(res.Stderr))
	case guardedWriteExitToolFailed:
		return fmt.Errorf("write-protected path: guarded write of %s failed before anything was written at that name: %s", path, strings.TrimSpace(res.Stderr))
	}
	return fmt.Errorf("write-protected path: guarded write of %s failed (exit %d): %s", path, res.ExitCode, strings.TrimSpace(res.Stderr))
}

// GuardedWriteReplaceable reports whether the guarded write can replace path
// faithfully: its directory (or, for a new path, the nearest existing
// ancestor) is writable and searchable, and an existing target is a regular
// file with one link, writable, owned by the sandbox user and group, and not a
// symlink. When it reports false (or an error), an in-place write might still
// work (a writable file in a directory the user cannot write, a hard-linked
// file), so the caller asks for approval and runs the ordinary write after it,
// instead of failing an edit that worked before the guarded write. It is a
// static check made with shell builtins and stat; the guarded script repeats
// the checks that matter and fails loudly if the files changed since.
func GuardedWriteReplaceable(ctx context.Context, sandbox providerutils.SandboxSession, path string) (bool, error) {
	if !posixpath.IsAbs(path) || strings.Contains(path, "\n") {
		return false, nil
	}
	script := strings.Join([]string{
		"target=" + ShellQuote(path),
		`ulimit -t 5 2>/dev/null`,
		`d=${target%/*}`,
		`[ -n "$d" ] || d=/`,
		`while [ ! -e "$d" ] && [ ! -L "$d" ]; do d=${d%/*}; [ -n "$d" ] || d=/; done`,
		`[ -d "$d" ] && [ -w "$d" ] && [ -x "$d" ] || exit 1`,
		`if [ -e "$target" ] || [ -L "$target" ]; then`,
		`  [ -f "$target" ] && [ ! -L "$target" ] && [ -w "$target" ] && [ -O "$target" ] && [ -G "$target" ] || exit 1`,
		// A setgid directory gives the temp file the directory's group; the
		// script refuses a file whose group differs from it (exit 14).
		`  if [ -g "$d" ] && [ ! -G "$d" ]; then exit 1; fi`,
		// stat -c is the tool the probe checks (find -links is not: uutils
		// findutils may lack it, which would make every edit ask).
		`  links=$(stat -c %h -- "$target") || exit 1`,
		`  [ "$links" = 1 ] || exit 1`,
		// A file that is itself a mount point (a single-file bind mount)
		// cannot be renamed over (EBUSY) but can be written in place: ask.
		// /proc/self/mountinfo escapes space, tab, newline and backslash in
		// the mount point as octal.
		`  if [ -r /proc/self/mountinfo ]; then`,
		`    rp=$(realpath -- "$target") || exit 1`,
		`    rp=${rp//\\/\\134}; rp=${rp// /\\040}; rp=${rp//$'\t'/\\011}`,
		`    set -f`,
		`    while IFS= read -r mi; do`,
		`      set -- $mi`,
		`      if [ "${5:-}" = "$rp" ]; then exit 1; fi`,
		`    done < /proc/self/mountinfo`,
		`  fi`,
		`fi`,
		`printf '%s' go-ai-guarded-write-replaceable`,
	}, "\n")
	res, err := guardedWriteRun(ctx, sandbox, guardedWriteBashCommand(script), guardedWriteCapReplaceable)
	if err != nil {
		return false, err
	}
	return res.ExitCode == 0 && isExactToken(res.Stdout, "go-ai-guarded-write-replaceable"), nil
}
