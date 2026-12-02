package harnessutil

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"

	"github.com/digitallysavvy/go-ai/pkg/harness/internal/posixpath"
	"github.com/digitallysavvy/go-ai/pkg/providerutils"
)

// Exit codes of the guarded write script.
const (
	guardedWriteExitChanged     = 10 // pinned path differs from the checked path, or it is protected
	guardedWriteExitViolation   = 11 // the write completed, the verification failed, a file it created was removed
	guardedWriteExitUnsupported = 12 // the sandbox userland cannot run the guarded write; nothing was touched
	guardedWriteExitOverwritten = 13 // as 11, but an existing file was replaced and is NOT restored
	guardedWriteExitUnverified  = 15 // a tool failed (fork failure) so the check could not be made; a file the call created was removed
	guardedWriteExitReadOnly    = 14 // the existing file is not writable by the sandbox user: nothing was touched
)

const guardedWriteDoneOutput = "go-ai-guarded-write-done"

// GuardedWriteProbeOutput is what the capability probe prints when the sandbox
// userland supports the guarded write.
const GuardedWriteProbeOutput = "go-ai-guarded-write-supported"

// ErrGuardedWriteUnsupported is returned (wrapped) by GuardedWriteTextFile
// when the sandbox userland lacks what the guarded write needs (a mv that
// supports -T, mktemp, base64 -d, stat). Nothing was written.
var ErrGuardedWriteUnsupported = errors.New("write-protected path: the sandbox userland cannot run the guarded write")

// ErrWriteProtectedPath is returned (wrapped) by GuardedWriteTextFile when the
// target is, or became, a write-protected location. Nothing was written.
var ErrWriteProtectedPath = errors.New("write-protected path: the write was refused")

// ErrWriteProtectionViolation is returned (wrapped) by GuardedWriteTextFile
// when the post-write verification found the file in a protected location:
// a security event. A file the call created has been removed; a file it
// replaced is not restored.
var ErrWriteProtectionViolation = errors.New("write-protected path: a write landed in a protected location")

// guardedWriteProbeFunctions probes the tools the guarded write uses by
// behaviour, in a private temp directory, not by name or version string:
// mv -fT must replace a symlink-to-directory with a file, mktemp, chmod,
// base64 -d and a stat that prints an identity must work.
const guardedWriteProbeFunctions = `
guard_probe() {
  probe_dir=$(mktemp -d 2>/dev/null) || return 1
  case "$probe_dir" in /*) ;; *) return 1 ;; esac
  (
    cd "$probe_dir" &&
    mkdir d && : > f && ln -s d l &&
    mv -fT -- f l && [ -f l ] && [ ! -L l ] &&
    [ -n "$(stat_id l)" ] && [ -n "$(stat_mode l)" ] &&
    probe_tmp=$(mktemp -- "./t.XXXXXX") && chmod 600 "$probe_tmp" &&
    ( set -C; exec 3>"./pf" && chmod 755 /dev/fd/3 ) && [ "$(stat_mode ./pf)" = 755 ] &&
    [ "$(printf 'eA==' | base64 -d)" = x ]
  ) >/dev/null 2>&1
  probe_status=$?
  rm -rf -- "$probe_dir" >/dev/null 2>&1
  return $probe_status
}
`

// GuardedWriteSupported reports whether the sandbox userland can run
// GuardedWriteTextFile. A failed or odd run reports false with a nil error
// (the caller then asks for approval); only a failure to run the probe at all
// (the Run error, a canceled context) is returned as an error.
func GuardedWriteSupported(ctx context.Context, sandbox providerutils.SandboxSession) (bool, error) {
	script := strings.Join([]string{
		guardedWriteStatFunctions, guardedWriteProbeFunctions,
		`guard_probe && printf '%s' ` + ShellQuote(GuardedWriteProbeOutput),
	}, "\n")
	res, err := sandbox.Run(ctx, providerutils.SandboxProcessOptions{Command: "bash -c " + ShellQuote(script)})
	if err != nil {
		return false, err
	}
	return res.ExitCode == 0 && res.Stdout == GuardedWriteProbeOutput, nil
}

const guardedWriteStatFunctions = `
stat_id() { stat -c %d:%i -- "$1" 2>/dev/null || stat -f %d:%i "$1" 2>/dev/null; }
stat_mode() { stat -c %a -- "$1" 2>/dev/null || stat -f %Lp "$1" 2>/dev/null; }
`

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

// guardedWriteInlineLimit is the largest base64 content embedded in the
// command line; larger content is staged through a private temp directory.
const guardedWriteInlineLimit = 60000

// guardedWriteScript pins the target's parent directory and writes through the
// pinned directory. Every step uses the shell's current directory as the
// handle: `cd -P` into one component at a time, each time comparing `pwd -P`
// (the location of the inode actually entered) with the location expected
// from the canonical working directory plus the components walked so far. A
// component replaced by a symlink (or by anything that lands elsewhere) makes
// the comparison fail, and the later steps (protected identity check, temp
// file, rename of the temp file over the final name, which replaces a symlink
// at that name and never follows it) all go through the pinned handle, so a
// swap after the pin changes nothing. The check is repeated after the write.
// GNU userland (stat -c, mv -T, mktemp) is required, as for the fx
// realpath -m calls; any missing tool fails the script, which fails closed.
const guardedWriteScript = `
LC_ALL=C
export LC_ALL
fail=10
violation=11
here() {
  here_framed=$(pwd -P; printf x) || return 1
  here_path=${here_framed%x}
  here_path=${here_path%$'\n'}
}
lc() { printf '%s' "$1" | tr 'A-Z' 'a-z'; }
is_ascii() { case "$1" in *[!$'\001'-$'\177']*) return 1 ;; esac; return 0; }
no_newline() { case "$1" in *$'\n'*) exit $fail ;; esac; }
# names_inside PARENT CANDIDATE: CANDIDATE is PARENT or below it, comparing
# existing and missing names conservatively (ASCII case folded, any non-ASCII
# difference counts as a match), as isInsideWriteProtectionPath does.
names_inside() {
  IFS=/ read -r -a ni_p <<< "$1"
  IFS=/ read -r -a ni_c <<< "$2"
  [ "${#ni_p[@]}" -le "${#ni_c[@]}" ] || return 1
  ni_i=0
  while [ "$ni_i" -lt "${#ni_p[@]}" ]; do
    ni_a=${ni_p[$ni_i]}
    ni_b=${ni_c[$ni_i]}
    if [ "$ni_a" != "$ni_b" ] && is_ascii "$ni_a" && is_ascii "$ni_b"; then
      [ "$(lc "$ni_a")" = "$(lc "$ni_b")" ] || return 1
    fi
    ni_i=$((ni_i + 1))
  done
  return 0
}
# verify: the pinned directory is not a protected directory or below one (by
# dev:inode chain up to /) and the target name, at the pinned directory's
# current location, is not protected. Before the write this repeats what the
# walk's pwd -P comparisons and the name pre-check already guarantee (defense
# in depth: it also covers an alias of a protected directory that neither
# comparison sees, such as a bind mount); after the write it is the detection.
# Returns 1 for a protected location, 2 when a tool failed (fork failure under
# load, missing tool): the check could not be made.
verify() {
  here || return 2
  verify_rel=.
  while :; do
    verify_id=$(stat_id "$verify_rel") || return 2
    case "$prot_ids" in *"|$verify_id|"*) return 1 ;; esac
    verify_up=$(stat_id "$verify_rel/..") || return 2
    [ "$verify_up" != "$verify_id" ] || break
    verify_rel=$verify_rel/..
  done
  verify_target=${here_path%/}/$base
  for verify_prot in "${prot_names[@]}"; do
    if names_inside "$verify_prot" "$verify_target" || names_inside "$verify_target" "$verify_prot"; then return 1; fi
  done
  return 0
}
` + guardedWriteStatFunctions + guardedWriteProbeFunctions + writeProtectionShellFunctions

// GuardedWriteTextFile writes opts.Content to opts.Path through one sandbox
// command that decides and writes on the same pinned directory, so a process
// in the sandbox cannot redirect the write into a protected location between
// the decision and the write (round 113 symlink-swap window).
//
// It first runs the ordinary decision (IsSandboxWriteProtectedPath with
// RejectSymlinkComponents) and refuses a protected target. The write then
// pins every component below the canonical working directory one at a time
// without trusting a name twice (see guardedWriteScript), creates missing
// directories itself, verifies the protected identities and names on the
// pinned directory, writes a temp file in it, renames it over the final name
// and verifies again. An existing file keeps its permission bits; its inode
// is replaced (a hard link is not written through).
//
// Residual: symlinks planted inside a protected directory (which protect
// their targets in the decision) are evaluated at the first step only; a
// process that can already write inside a protected directory needs no
// swap. The pinned directory itself being renamed into a protected
// location between the verification and the rename is detected only by the
// post-write verification (ErrWriteProtectionViolation).
func GuardedWriteTextFile(ctx context.Context, opts GuardedWriteOptions) error {
	return guardedWriteTextFile(ctx, opts, false)
}

// guardedWriteTextFile is GuardedWriteTextFile; skipDecision (tests only)
// omits the preliminary decision so the script's own checks are exercised.
func guardedWriteTextFile(ctx context.Context, opts GuardedWriteOptions, skipDecision bool) error {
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

	encoded := base64.StdEncoding.EncodeToString([]byte(opts.Content))
	var contentCommand, stagedDir string
	if len(encoded) <= guardedWriteInlineLimit {
		contentCommand = `printf '%s' ` + ShellQuote(encoded) + ` | base64 -d >&3`
	} else {
		staged, err := opts.Sandbox.Run(ctx, providerutils.SandboxProcessOptions{Command: `mktemp -d`})
		stagedDir = strings.TrimSpace(staged.Stdout)
		if err != nil || staged.ExitCode != 0 || !posixpath.IsAbs(stagedDir) || strings.ContainsAny(stagedDir, "\n'") {
			return errors.New("write-protected path: cannot stage the content in the sandbox")
		}
		defer func() {
			_, _ = opts.Sandbox.Run(context.WithoutCancel(ctx), providerutils.SandboxProcessOptions{Command: "rm -rf -- " + ShellQuote(stagedDir)})
		}()
		if err := opts.Sandbox.WriteTextFile(ctx, providerutils.SandboxWriteTextFileOptions{Path: stagedDir + "/content", Content: opts.Content}); err != nil {
			return err
		}
		contentCommand = `cat -- ` + ShellQuote(stagedDir+"/content") + ` >&3`
	}

	script := strings.Join([]string{
		guardedWriteScript,
		"workdir=" + ShellQuote(opts.WorkDir),
		"base=" + ShellQuote(base),
		`guard_probe || exit 12`,
		`no_newline "$workdir"; no_newline "$base"`,
		`canonical "$workdir" || exit $fail`,
		`cw=$canonical_path`,
		`no_newline "$cw"`,
		// Protected identities (existing entries) and names (every entry,
		// at its literal and canonical location).
		`prot_ids='|'`,
		`prot_names=()`,
		"for entry in " + quoted(opts.WriteProtectedPaths) + "; do",
		`  no_newline "$entry"`,
		`  resolve "$cw/$entry" || exit $fail`,
		`  no_newline "$resolved"`,
		`  prot_names+=("${cw%/}/$entry" "$resolved")`,
		`  if [ -e "$resolved" ] || [ -L "$resolved" ]; then`,
		`    entry_id=$(stat_id "$resolved") || exit $fail`,
		`    prot_ids=$prot_ids$entry_id'|'`,
		`  fi`,
		`done`,
		// Names first: a missing protected directory must not be created by
		// the walk below.
		`rel_target=${cw%/}/` + ShellQuote(rel),
		`for prot_name in "${prot_names[@]}"; do`,
		`  if names_inside "$prot_name" "$rel_target" || names_inside "$rel_target" "$prot_name"; then exit $fail; fi`,
		`done`,
		`cd -P -- "$cw" || exit $fail`,
		`expected=$cw`,
		`here || exit $fail`,
		`[ "$here_path" = "$expected" ] || exit $fail`,
		"for seg in " + quoted(dirs) + "; do",
		`  if [ ! -e "./$seg" ] && [ ! -L "./$seg" ]; then mkdir -- "./$seg" || exit $fail; fi`,
		`  cd -P -- "./$seg" || exit $fail`,
		`  expected=${expected%/}/$seg`,
		`  here || exit $fail`,
		`  [ "$here_path" = "$expected" ] || exit $fail`,
		`done`,
		`verify; verify_rc=$?`,
		`if [ "$verify_rc" = 2 ]; then exit 15; fi`,
		`if [ "$verify_rc" != 0 ]; then exit $fail; fi`,
		`existed=0`,
		`if [ -e "./$base" ] || [ -L "./$base" ]; then existed=1; fi`,
		// An existing file the sandbox user cannot write stays unwritten, as
		// with a plain write (a rename over it would bypass the mode).
		`if [ "$existed" = 1 ] && [ -f "./$base" ] && [ ! -w "./$base" ]; then exit 14; fi`,
		// The temp file is created with O_EXCL (noclobber) under a fresh name
		// and written through the open descriptor, never through its name
		// again: a process that swaps the name for a symlink after the
		// creation redirects nothing (round 114).
		`tmp=$(mktemp -u -- "./.go-ai-write.XXXXXX") || exit $fail`,
		`mode_umask=$(umask)`,
		`if [ "$existed" = 1 ] && [ -f "./$base" ]; then`,
		`  mode=$(stat_mode "./$base") || exit $fail`,
		// setuid / setgid / sticky are never carried over.
		`  mode=$(printf '%o' $(( 0$mode & 0777 )))`,
		`  umask $(printf '%03o' $(( ~0$mode & 0777 )))`,
		`else`,
		`  mode=$(printf '%o' $((0666 & ~0$mode_umask)))`,
		`fi`,
		`set -C`,
		`exec 3>"$tmp" || exit $fail`,
		`set +C`,
		`umask "$mode_umask"`,
		`trap 'rm -f -- "$tmp"' EXIT`,
		contentCommand + ` || exit $fail`,
		// Execute bits: through the descriptor only, never by name (no
		// fallback: a platform without it is rejected by the probe).
		`if [ $(( 0$mode & ~0666 )) != 0 ]; then`,
		`  chmod "$mode" /dev/fd/3 || exit $fail`,
		`fi`,
		`exec 3>&-`,
		`mv -fT -- "$tmp" "./$base" || exit $fail`,
		`trap - EXIT`,
		`verify; verify_rc=$?`,
		`if [ "$verify_rc" != 0 ]; then`,
		`  if [ "$existed" = 0 ]; then rm -f -- "./$base"; fi`,
		`  if [ "$verify_rc" = 2 ]; then exit 15; fi`,
		`  if [ "$existed" = 0 ]; then exit $violation; fi`,
		`  exit 13`,
		`fi`,
		`printf '%s' ` + ShellQuote(guardedWriteDoneOutput),
	}, "\n")

	res, err := opts.Sandbox.Run(ctx, providerutils.SandboxProcessOptions{Command: "bash -c " + ShellQuote(script)})
	if err != nil {
		return err
	}
	switch res.ExitCode {
	case 0:
		// Success is exit 0 AND the closing token: a sandbox that reports
		// exit 0 for a script that never finished (kill, truncation) is not
		// a successful write.
		if strings.TrimSpace(res.Stdout) != guardedWriteDoneOutput {
			return fmt.Errorf("write-protected path: guarded write of %s ended without confirmation", opts.Path)
		}
		return nil
	case guardedWriteExitChanged:
		return fmt.Errorf("%w: %s changed or became protected after the approval check", ErrWriteProtectedPath, opts.Path)
	case guardedWriteExitUnverified:
		return fmt.Errorf("write-protected path: the guarded write of %s could not be verified because a tool failed in the sandbox (for example a fork failure); a file it created was removed, an existing file may have been replaced", opts.Path)
	case guardedWriteExitReadOnly:
		return fmt.Errorf("write-protected path: %s exists and is not writable (permission denied)", opts.Path)
	case guardedWriteExitUnsupported:
		return fmt.Errorf("%w (%s)", ErrGuardedWriteUnsupported, opts.Path)
	case guardedWriteExitViolation:
		return fmt.Errorf("%w: %s was created, found in a protected location after the write, and removed", ErrWriteProtectionViolation, opts.Path)
	case guardedWriteExitOverwritten:
		return fmt.Errorf("%w: %s replaced an existing file that is now in a protected location; the previous content was NOT restored", ErrWriteProtectionViolation, opts.Path)
	}
	return fmt.Errorf("write-protected path: guarded write of %s failed (exit %d): %s", opts.Path, res.ExitCode, strings.TrimSpace(res.Stderr))
}
