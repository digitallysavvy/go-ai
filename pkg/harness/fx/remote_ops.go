package fx

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"regexp"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf16"
	"unicode/utf8"

	"github.com/digitallysavvy/go-ai/pkg/harness/harnessutil"
	"github.com/digitallysavvy/go-ai/pkg/harness/internal/posixpath"
	"github.com/digitallysavvy/go-ai/pkg/providerutils"
	"github.com/digitallysavvy/go-ai/pkg/providerutils/jsonstr"
)

// Port of TS fx-remote-ops.ts: the libfx runtime's built-in tools, run only
// through the session's sandbox and confined to the session workspace.

type remoteOps struct {
	sandbox providerutils.SandboxSession
	workDir string

	rootMu   sync.Mutex
	rootDone bool
	root     string
	rootErr  error

	guardMu        sync.Mutex
	guardProbed    bool
	guardSupported bool
}

func newRemoteOps(sandbox providerutils.SandboxSession, workDir string) *remoteOps {
	return &remoteOps{sandbox: sandbox, workDir: posixpath.Resolve("/", workDir)}
}

// runResult is a sandbox command result as the model sees it.
type runResult struct {
	ExitCode int    `json:"exitCode"`
	Stdout   string `json:"stdout"`
	Stderr   string `json:"stderr"`
}

func assertContained(root, candidate string) (string, error) {
	rel := posixRelative(root, candidate)
	if rel == ".." || strings.HasPrefix(rel, "../") || posixpath.IsAbs(rel) {
		return "", fmt.Errorf("fx path escapes the workspace: %s", candidate)
	}
	return candidate, nil
}

func (r *remoteOps) run(ctx context.Context, command string) (providerutils.SandboxRunResult, error) {
	if err := ctx.Err(); err != nil {
		return providerutils.SandboxRunResult{}, err
	}
	return r.sandbox.Run(ctx, providerutils.SandboxProcessOptions{Command: command, WorkingDirectory: r.workDir})
}

func (r *remoteOps) realpath(ctx context.Context, target string) (string, error) {
	res, err := r.run(ctx, "bash -o pipefail -c "+harnessutil.ShellQuote("realpath -mz -- "+harnessutil.ShellQuote(target)+" | base64"))
	if err != nil {
		return "", err
	}
	trimmed := strings.TrimSpace(res.Stdout)
	if res.ExitCode != 0 || trimmed == "" {
		return "", fmt.Errorf("Unable to resolve sandbox path: %s", target) //nolint:staticcheck // matches TS SDK's exact error text
	}
	decoded, err := base64.StdEncoding.DecodeString(strings.Join(strings.Fields(trimmed), ""))
	if err != nil {
		return "", fmt.Errorf("Unable to resolve sandbox path: %s", target) //nolint:staticcheck // matches TS SDK's exact error text
	}
	return strings.TrimSuffix(nodeUTF8String(decoded), "\x00"), nil
}

// nodeUTF8String is Node's Buffer#toString('utf8'): each maximal ill-formed
// subsequence (WHATWG UTF-8 decode) becomes one U+FFFD, so a path that is not
// valid UTF-8 resolves to the same string TS uses.
func nodeUTF8String(b []byte) string {
	if utf8.Valid(b) {
		return string(b)
	}
	var sb strings.Builder
	for len(b) > 0 {
		r, size := utf8.DecodeRune(b)
		if r != utf8.RuneError || size > 1 {
			sb.Write(b[:size])
			b = b[size:]
			continue
		}
		sb.WriteRune(utf8.RuneError)
		b = b[maximalIllFormedPrefix(b):]
	}
	return sb.String()
}

// maximalIllFormedPrefix is the length of the ill-formed sequence at the
// start of b that the WHATWG decoder replaces with one U+FFFD: a lead byte
// and the continuation bytes that could still have completed it.
func maximalIllFormedPrefix(b []byte) int {
	var need int
	lo, hi := byte(0x80), byte(0xBF)
	switch c := b[0]; {
	case c >= 0xC2 && c <= 0xDF:
		need = 1
	case c == 0xE0:
		need, lo = 2, 0xA0
	case c == 0xED:
		need, hi = 2, 0x9F
	case c >= 0xE1 && c <= 0xEF:
		need = 2
	case c == 0xF0:
		need, lo = 3, 0x90
	case c == 0xF4:
		need, hi = 3, 0x8F
	case c >= 0xF1 && c <= 0xF3:
		need = 3
	default:
		return 1
	}
	n := 1
	for n <= need && n < len(b) && b[n] >= lo && b[n] <= hi {
		n++
		lo, hi = 0x80, 0xBF
	}
	return n
}

// canonicalRoot resolves the workspace once; like TS, a failure is kept.
func (r *remoteOps) canonicalRoot(ctx context.Context) (string, error) {
	r.rootMu.Lock()
	defer r.rootMu.Unlock()
	if !r.rootDone {
		r.root, r.rootErr = r.realpath(context.WithoutCancel(ctx), r.workDir)
		r.rootDone = true
	}
	return r.root, r.rootErr
}

func (r *remoteOps) resolvePath(ctx context.Context, filePath string) (string, error) {
	candidate, err := assertContained(r.workDir, posixpath.Resolve(r.workDir, filePath))
	if err != nil {
		return "", err
	}
	root, err := r.canonicalRoot(ctx)
	if err != nil {
		return "", err
	}
	real, err := r.realpath(ctx, candidate)
	if err != nil {
		return "", err
	}
	return assertContained(root, real)
}

func decodeToolInput(input json.RawMessage, dst any) error {
	if err := jsonstr.StdUnmarshal(input, dst); err != nil {
		return fmt.Errorf("invalid tool input: %w", err)
	}
	return nil
}

func (r *remoteOps) read(ctx context.Context, filePath string) (string, error) {
	resolved, err := r.resolvePath(ctx, filePath)
	if err != nil {
		return "", err
	}
	content, err := r.sandbox.ReadTextFile(ctx, providerutils.SandboxReadTextFileOptions{Path: resolved})
	if err != nil {
		return "", err
	}
	if content == nil {
		return "", fmt.Errorf("File not found: %s", filePath) //nolint:staticcheck // matches TS SDK's exact error text
	}
	return *content, nil
}

// fxWriteGuardKey marks a context whose writes must not reach a
// write-protected path (an edit auto-approved in allow-edits mode).
type fxWriteGuardKey struct{}

func withFxWriteGuard(ctx context.Context) context.Context {
	return context.WithValue(ctx, fxWriteGuardKey{}, true)
}

func hasFxWriteGuard(ctx context.Context) bool {
	guarded, _ := ctx.Value(fxWriteGuardKey{}).(bool)
	return guarded
}

// guardedWriteSupported probes once per sandbox whether its userland can run
// the guarded write (harnessutil.GuardedWriteSupported). A probe that could not
// run (an error, a canceled context) is not remembered and reports false, so
// the edit asks for approval.
func (r *remoteOps) guardedWriteSupported(ctx context.Context) bool {
	r.guardMu.Lock()
	defer r.guardMu.Unlock()
	if r.guardProbed {
		return r.guardSupported
	}
	supported, err := harnessutil.GuardedWriteSupported(ctx, r.sandbox)
	if err != nil {
		return false
	}
	r.guardProbed, r.guardSupported = true, supported
	return supported
}

// guardedWrite writes through harnessutil.GuardedWriteTextFile: the decision
// and the write act on the same pinned directory, so a path component swapped
// for a symlink after the approval check cannot redirect the write into a
// protected location. A symlink component or a protected target now fails the
// call (the approval decision would have asked for approval).
func (r *remoteOps) guardedWrite(ctx context.Context, filePath, content string) (string, error) {
	candidate, err := assertContained(r.workDir, posixpath.Resolve(r.workDir, filePath))
	if err != nil {
		return "", err
	}
	if err := harnessutil.GuardedWriteTextFile(ctx, harnessutil.GuardedWriteOptions{
		Sandbox: r.sandbox, WorkDir: r.workDir, Path: candidate, Content: content,
		WriteProtectedPaths: fxWriteProtectedPaths,
	}); err != nil {
		return "", err
	}
	return "Wrote " + filePath, nil
}

func (r *remoteOps) write(ctx context.Context, filePath, content string) (string, error) {
	if hasFxWriteGuard(ctx) {
		return r.guardedWrite(ctx, filePath, content)
	}
	resolved, err := r.resolvePath(ctx, filePath)
	if err != nil {
		return "", err
	}
	if err := r.sandbox.WriteTextFile(ctx, providerutils.SandboxWriteTextFileOptions{Path: resolved, Content: content}); err != nil {
		return "", err
	}
	return "Wrote " + filePath, nil
}

// execute runs the built-in tool name.
func (r *remoteOps) execute(ctx context.Context, name string, input json.RawMessage) (any, error) {
	switch name {
	case "read":
		var in struct {
			FilePath string `json:"file_path"`
		}
		if err := decodeToolInput(input, &in); err != nil {
			return nil, err
		}
		return r.read(ctx, in.FilePath)
	case "write":
		var in struct {
			FilePath string `json:"file_path"`
			Content  string `json:"content"`
		}
		if err := decodeToolInput(input, &in); err != nil {
			return nil, err
		}
		return r.write(ctx, in.FilePath, in.Content)
	case "edit":
		var in struct {
			FilePath  string `json:"file_path"`
			OldString string `json:"old_string"`
			NewString string `json:"new_string"`
		}
		if err := decodeToolInput(input, &in); err != nil {
			return nil, err
		}
		content, err := r.read(ctx, in.FilePath)
		if err != nil {
			return nil, err
		}
		index := strings.Index(content, in.OldString)
		if index == -1 || in.OldString == "" {
			return nil, errors.New("Text to replace was not found or is empty.") //nolint:staticcheck // matches TS SDK's exact error text
		}
		if strings.Contains(content[index+len(in.OldString):], in.OldString) {
			return nil, errors.New("Text to replace occurs more than once. Include more context.") //nolint:staticcheck // matches TS SDK's exact error text
		}
		if _, err := r.write(ctx, in.FilePath, content[:index]+in.NewString+content[index+len(in.OldString):]); err != nil {
			return nil, err
		}
		return "Edited " + in.FilePath, nil
	case "bash":
		var in struct {
			Command string   `json:"command"`
			Timeout *float64 `json:"timeout"`
		}
		if err := decodeToolInput(input, &in); err != nil {
			return nil, err
		}
		if in.Timeout != nil && *in.Timeout > 0 {
			d, err := abortSignalTimeout(*in.Timeout * 1000)
			if err != nil {
				return nil, err
			}
			var cancel context.CancelFunc
			ctx, cancel = context.WithTimeout(ctx, d)
			defer cancel()
		}
		res, err := r.run(ctx, in.Command)
		if err != nil {
			return nil, err
		}
		return runResult{ExitCode: res.ExitCode, Stdout: res.Stdout, Stderr: res.Stderr}, nil
	case "grep":
		var in struct {
			Pattern    string   `json:"pattern"`
			Path       *string  `json:"path"`
			Glob       string   `json:"glob"`
			IgnoreCase bool     `json:"ignoreCase"`
			Literal    bool     `json:"literal"`
			Context    *float64 `json:"context"`
			Limit      *float64 `json:"limit"`
		}
		if err := decodeToolInput(input, &in); err != nil {
			return nil, err
		}
		target, err := r.resolvePath(ctx, stringOr(in.Path, "."))
		if err != nil {
			return nil, err
		}
		flags := []string{"-r", "-n", "--binary-files=without-match"}
		if in.IgnoreCase {
			flags = append(flags, "-i")
		}
		if in.Literal {
			flags = append(flags, "-F")
		}
		if in.Glob != "" {
			flags = append(flags, "--include="+in.Glob)
		}
		if in.Context != nil && *in.Context != 0 {
			flags = append(flags, "-C", jsNumber(*in.Context))
		}
		quoted := make([]string, len(flags))
		for i, f := range flags {
			quoted[i] = harnessutil.ShellQuote(f)
		}
		limit := 100.0
		if in.Limit != nil {
			limit = *in.Limit
		}
		res, err := r.run(ctx, "grep "+strings.Join(quoted, " ")+" -- "+harnessutil.ShellQuote(in.Pattern)+" "+harnessutil.ShellQuote(target)+
			" | head -n "+jsNumber(math.Max(1, math.Floor(limit))))
		if err != nil {
			return nil, err
		}
		switch {
		case res.Stdout != "":
			return res.Stdout, nil
		case res.Stderr != "":
			return res.Stderr, nil
		}
		return "No matches found", nil
	case "glob":
		var in struct {
			Pattern string   `json:"pattern"`
			Path    *string  `json:"path"`
			Limit   *float64 `json:"limit"`
		}
		if err := decodeToolInput(input, &in); err != nil {
			return nil, err
		}
		target, err := r.resolvePath(ctx, stringOr(in.Path, "."))
		if err != nil {
			return nil, err
		}
		res, err := r.run(ctx, "find "+harnessutil.ShellQuote(target)+" -type f -print0")
		if err != nil {
			return nil, err
		}
		if res.ExitCode != 0 {
			return nil, errors.New(res.Stderr)
		}
		// TS compiles the pattern in path.matchesGlob, once per file, so with
		// no files an invalid or too long pattern is never compiled and the
		// result is empty.
		var re *globPattern
		files := []string{}
		for _, file := range strings.Split(res.Stdout, "\x00") {
			if file == "" {
				continue
			}
			if re == nil {
				if re, err = globRegexpContext(ctx, in.Pattern); err != nil {
					return nil, err
				}
			}
			if rel := posixRelative(target, file); re.MatchString(rel) {
				files = append(files, rel)
			}
		}
		sortUTF16(files)
		return limitStrings(files, in.Limit, 1000), nil
	case "ls":
		var in struct {
			Path  *string  `json:"path"`
			Limit *float64 `json:"limit"`
		}
		if err := decodeToolInput(input, &in); err != nil {
			return nil, err
		}
		target, err := r.resolvePath(ctx, stringOr(in.Path, "."))
		if err != nil {
			return nil, err
		}
		res, err := r.run(ctx, "find "+harnessutil.ShellQuote(target)+` -mindepth 1 -maxdepth 1 -printf '%f\0'`)
		if err != nil {
			return nil, err
		}
		if res.ExitCode != 0 {
			return nil, errors.New(res.Stderr)
		}
		names := []string{}
		for _, n := range strings.Split(res.Stdout, "\x00") {
			if n != "" {
				names = append(names, n)
			}
		}
		sortUTF16(names)
		return limitStrings(names, in.Limit, 500), nil
	}
	return nil, fmt.Errorf("Unsupported sandbox tool %s", name) //nolint:staticcheck // matches TS SDK's exact error text
}

func stringOr(p *string, def string) string {
	if p == nil {
		return def
	}
	return *p
}

// sortUTF16 sorts like JavaScript's default Array.prototype.sort, which
// compares UTF-16 code units (so a surrogate pair sorts before U+E000..U+FFFF,
// unlike a UTF-8 byte order). The sort is stable, as in JavaScript.
func sortUTF16(values []string) {
	keys := make(map[string][]uint16, len(values))
	for _, v := range values {
		if _, ok := keys[v]; !ok {
			keys[v] = utf16.Encode([]rune(v))
		}
	}
	sort.SliceStable(values, func(i, j int) bool {
		a, b := keys[values[i]], keys[values[j]]
		for k := 0; k < len(a) && k < len(b); k++ {
			if a[k] != b[k] {
				return a[k] < b[k]
			}
		}
		return len(a) < len(b)
	})
}

// jsNumber formats n like JavaScript's String(n).
func jsNumber(n float64) string { return providerutils.JSNumberString(n) }

// abortSignalTimeout mirrors Node's AbortSignal.timeout(ms), which TS bash
// calls with `timeout * 1000`: the delay must be an integer in
// [0, 4294967295] (ERR_OUT_OF_RANGE otherwise), and one that does not fit a
// signed 32-bit integer fires after 1 ms (TimeoutOverflowWarning).
func abortSignalTimeout(ms float64) (time.Duration, error) {
	if math.IsNaN(ms) || math.IsInf(ms, 0) || ms != math.Trunc(ms) {
		return 0, nodeOutOfRange("delay", "an integer", ms)
	}
	if ms < 0 || ms > 4294967295 {
		return 0, nodeOutOfRange("delay", ">= 0 && <= 4294967295", ms)
	}
	if ms > math.MaxInt32 {
		ms = 1
	}
	return time.Duration(ms) * time.Millisecond, nil
}

// nodeOutOfRange is the message of Node's ERR_OUT_OF_RANGE for a number:
// an integer above 2**32 is written with `_` digit separators.
func nodeOutOfRange(name, rng string, input float64) error {
	received := jsNumber(input)
	if input == math.Trunc(input) && math.Abs(input) > 1<<32 {
		received = addNumericalSeparator(received)
	}
	return fmt.Errorf("The value of %q is out of range. It must be %s. Received %s", name, rng, received) //nolint:staticcheck // matches Node's exact error text
}

// addNumericalSeparator is Node's internal addNumericalSeparator.
func addNumericalSeparator(val string) string {
	res := ""
	i := len(val)
	start := 0
	if strings.HasPrefix(val, "-") {
		start = 1
	}
	for ; i >= start+4; i -= 3 {
		res = "_" + val[i-3:i] + res
	}
	return val[:i] + res
}

// limitStrings mirrors Array.slice(0, limit ?? def).
func limitStrings(values []string, limit *float64, def int) []string {
	n := float64(def)
	if limit != nil {
		n = *limit
	}
	// ToIntegerOrInfinity truncates toward zero, so -0.5 is -0: not
	// negative, and the slice is empty.
	t := math.Trunc(n)
	length := float64(len(values))
	switch {
	case math.IsNaN(t):
		return values[:0]
	case t < 0:
		return values[:int(math.Max(length+t, 0))]
	}
	return values[:int(math.Min(t, length))]
}

// Node's path.matchesGlob runs minimatch with `nocase: isMacOS || isWindows`
// and `nocaseMagicOnly: true`, and with the win32 platform on Windows. So on
// a macOS or Windows host a segment with a wildcard or class ignores case
// (like a JavaScript `i` regexp), while a plain segment such as `src` still
// compares exactly; on Windows, `\` also separates the path's segments.
// Variables so tests can exercise every host.
var (
	globNoCase     = runtime.GOOS == "darwin" || runtime.GOOS == "windows"
	globWin32Paths = runtime.GOOS == "windows"
)

// globPattern is a compiled glob (`*`, `?`, `**`, `[...]`, and braces and
// path preprocessing as in glob_expand.go) over slash-separated relative
// paths: Node's path.matchesGlob (minimatch without the dot option, without
// extglobs) as the fx glob tool uses it. As there,
// a wildcard never matches a path segment that starts with "." unless the
// pattern segment itself starts with ".", so `**/*` skips .git and other
// dot directories. A `\` in the pattern is a separator, never an escape
// (minimatch windowsPathsNoEscape).
type globPattern struct {
	alternatives [][]globSegment
	noCase       bool
	win32        bool
}

// globSegment is one slash-separated pattern segment.
type globSegment struct {
	globstar bool // the whole segment is **
	dot      bool // the segment starts with a literal "."
	magic    bool // the segment has a wildcard or a class (minimatch hasMagic)
	// unicode: minimatch adds the u flag (a posix class other than
	// [:ascii:] and [:xdigit:]). Without it the JavaScript regexp sees
	// UTF-16 code units, so `?` matches half of a character outside the BMP.
	unicode bool
	never   bool   // a class that matches nothing (minimatch `$.`)
	literal string // the text a segment without magic must equal exactly
	tokens  []globToken
}

type globTokenKind int

const (
	globTokenLiteral globTokenKind = iota
	globTokenAny
	globTokenStar
	globTokenClass
)

// globToken is one element of a magic segment.
type globToken struct {
	kind globTokenKind
	r    rune // globTokenLiteral
	// globTokenClass, built like minimatch's parseClass: ranges holds the
	// listed characters, ranges and posix classes; negs the negated posix
	// class [:graph:]. Either may be nil.
	ranges, negs *regexp.Regexp
	negate       bool
}

func globRegexp(pattern string) (*globPattern, error) {
	return compileGlob(pattern, globNoCase, globWin32Paths)
}

func globRegexpContext(ctx context.Context, pattern string) (*globPattern, error) {
	return compileGlobContext(ctx, pattern, globNoCase, globWin32Paths)
}

func compileGlob(pattern string, noCase, win32 bool) (*globPattern, error) {
	return compileGlobContext(context.Background(), pattern, noCase, win32)
}

// compileGlobContext compiles pattern, returning ctx.Err() when ctx ends
// first (see globCanceler).
func compileGlobContext(ctx context.Context, pattern string, noCase, win32 bool) (*globPattern, error) {
	if jsLength(pattern) > globMaxPatternLength {
		// minimatch assertValidPattern throws a TypeError.
		return nil, errors.New("pattern is too long")
	}
	g := &globPattern{noCase: noCase, win32: win32}
	partLists, err := globPatternPartsContext(ctx, strings.ReplaceAll(pattern, `\`, "/"))
	if err != nil {
		return nil, err
	}
	c := newGlobCanceler(ctx)
	for _, parts := range partLists {
		if c.stop() {
			return nil, c.err
		}
		var segs []globSegment
		for _, part := range parts {
			if part == "**" {
				segs = append(segs, globSegment{globstar: true})
				continue
			}
			seg, err := parseGlobSegment(part)
			if err != nil {
				return nil, fmt.Errorf("invalid glob pattern %q: %w", pattern, err)
			}
			segs = append(segs, seg)
		}
		g.alternatives = append(g.alternatives, segs)
	}
	return g, nil
}

// MatchString reports whether path matches the pattern.
func (g *globPattern) MatchString(path string) bool {
	if g.win32 {
		path = strings.ReplaceAll(path, `\`, "/")
	}
	parts := globLevelTwoFileOptimize(globSlashSplit(path))
	for _, segs := range g.alternatives {
		if g.matchSegments(segs, parts) {
			return true
		}
	}
	return false
}

func (g *globPattern) matchSegments(segs []globSegment, parts []string) bool {
	if len(segs) == 0 {
		return len(parts) == 0
	}
	s := segs[0]
	if s.globstar {
		// A trailing ** needs at least one segment (minimatch: "a/**" does
		// not match "a"); elsewhere it matches zero or more. It never
		// crosses a dot segment.
		min := 0
		if len(segs) == 1 {
			min = 1
		}
		for n := 0; n <= len(parts); n++ {
			if n > 0 && strings.HasPrefix(parts[n-1], ".") {
				return false
			}
			if n >= min && g.matchSegments(segs[1:], parts[n:]) {
				return true
			}
		}
		return false
	}
	if len(parts) == 0 {
		return false
	}
	if strings.HasPrefix(parts[0], ".") && !s.dot {
		return false
	}
	return g.matchSegment(s, parts[0]) && g.matchSegments(segs[1:], parts[1:])
}

// matchSegment matches one path segment. Without magic the segment is a
// string compared exactly even when case is ignored (nocaseMagicOnly).
func (g *globPattern) matchSegment(s globSegment, name string) bool {
	if s.never {
		return false
	}
	if !s.magic {
		return name == s.literal
	}
	toks, rs := s.tokens, []rune(name)
	if !s.unicode {
		rs = utf16Units(rs)
	}
	ti, ni, starTi, starNi := 0, 0, -1, 0
	for ni < len(rs) {
		switch {
		case ti < len(toks) && toks[ti].kind == globTokenStar:
			starTi, starNi = ti, ni
			ti++
		case ti < len(toks) && g.matchToken(toks[ti], rs[ni], s.unicode):
			ti++
			ni++
		case starTi >= 0:
			ti = starTi + 1
			starNi++
			ni = starNi
		default:
			return false
		}
	}
	for ti < len(toks) && toks[ti].kind == globTokenStar {
		ti++
	}
	return ti == len(toks)
}

func (g *globPattern) matchToken(t globToken, c rune, unicodeMode bool) bool {
	switch t.kind {
	case globTokenAny:
		return true
	case globTokenLiteral:
		switch {
		case !g.noCase:
			return t.r == c
		case unicodeMode:
			// An iu regexp compares simple case foldings.
			return foldOrbitHas(t.r, func(x rune) bool { return x == c })
		}
		return jsCanonicalize(t.r) == jsCanonicalize(c)
	}
	// minimatch builds `[ranges]`, `[^negs]` or `([ranges]|[^negs])`, with
	// the inner negations flipped for `[!...]`.
	matched := false
	if t.ranges != nil {
		matched = g.classHas(t.ranges, c, unicodeMode) != t.negate
	}
	if !matched && t.negs != nil {
		matched = g.classHas(t.negs, c, unicodeMode) == t.negate
	}
	return matched
}

// foldOrbitHas reports whether f holds for r or any character in r's
// simple case-folding orbit.
func foldOrbitHas(r rune, f func(rune) bool) bool {
	for x := r; ; {
		if f(x) {
			return true
		}
		if x = unicode.SimpleFold(x); x == r {
			return false
		}
	}
}

// utf16Units splits the characters outside the BMP into surrogate pairs.
func utf16Units(rs []rune) []rune {
	var out []rune
	for _, r := range rs {
		if r > 0xFFFF {
			hi, lo := utf16.EncodeRune(r)
			out = append(out, hi, lo)
			continue
		}
		out = append(out, r)
	}
	return out
}

// classHas reports whether the class holds c; ignoring case, whether it
// holds any character that canonicalizes like c (the ES CharacterSetMatcher
// rule for an `i` regexp).
func (g *globPattern) classHas(class *regexp.Regexp, c rune, unicodeMode bool) bool {
	if !g.noCase {
		return class.MatchString(string(c))
	}
	if unicodeMode {
		return foldOrbitHas(c, func(x rune) bool { return class.MatchString(string(x)) })
	}
	want := jsCanonicalize(c)
	if class.MatchString(string(c)) {
		return true
	}
	for x := unicode.SimpleFold(want); ; x = unicode.SimpleFold(x) {
		if jsCanonicalize(x) == want && class.MatchString(string(x)) {
			return true
		}
		if x == want {
			return false
		}
	}
}

// jsCanonicalize is ES Canonicalize(ch) for a regexp with the i flag and
// no u flag: the character's toUpperCase when that is one UTF-16 code unit
// and does not map a non-ASCII character into ASCII. Characters outside the
// BMP are two code units there, so they never change case.
func jsCanonicalize(r rune) rune {
	if r < utf8.RuneSelf {
		if 'a' <= r && r <= 'z' {
			return r - ('a' - 'A')
		}
		return r
	}
	if r > 0xFFFF || jsUpperIsMultiUnit(r) {
		return r
	}
	u := unicode.ToUpper(r)
	if u < utf8.RuneSelf || u > 0xFFFF {
		return r
	}
	return u
}

// jsUpperIsMultiUnit reports the BMP characters whose JavaScript
// toUpperCase is more than one code unit (SpecialCasing.txt), such as ß.
func jsUpperIsMultiUnit(r rune) bool {
	for _, rg := range jsMultiUnitUpper {
		if r < rg[0] {
			return false
		}
		if r <= rg[1] {
			return true
		}
	}
	return false
}

var jsMultiUnitUpper = [][2]rune{
	{0xdf, 0xdf}, {0x149, 0x149}, {0x1f0, 0x1f0}, {0x390, 0x390}, {0x3b0, 0x3b0}, {0x587, 0x587},
	{0x1e96, 0x1e9a}, {0x1f50, 0x1f50}, {0x1f52, 0x1f52}, {0x1f54, 0x1f54}, {0x1f56, 0x1f56},
	{0x1f80, 0x1faf}, {0x1fb2, 0x1fb4}, {0x1fb6, 0x1fb7}, {0x1fbc, 0x1fbc}, {0x1fc2, 0x1fc4},
	{0x1fc6, 0x1fc7}, {0x1fcc, 0x1fcc}, {0x1fd2, 0x1fd3}, {0x1fd6, 0x1fd7}, {0x1fe2, 0x1fe4},
	{0x1fe6, 0x1fe7}, {0x1ff2, 0x1ff4}, {0x1ff6, 0x1ff7}, {0x1ffc, 0x1ffc}, {0xfb00, 0xfb06},
	{0xfb13, 0xfb17},
}

// globPosixClasses are minimatch's posix classes: the regexp class body and
// whether the class is negated.
var globPosixClasses = map[string]struct {
	body            string
	unicode, negate bool
}{
	"[:alnum:]": {`\p{L}\p{Nl}\p{Nd}`, true, false}, "[:alpha:]": {`\p{L}\p{Nl}`, true, false},
	"[:ascii:]": {`\x00-\x7f`, false, false}, "[:blank:]": {`\p{Zs}\t`, true, false},
	"[:cntrl:]": {`\p{Cc}`, true, false}, "[:digit:]": {`\p{Nd}`, true, false},
	"[:graph:]": {`\p{Z}\p{C}`, true, true}, "[:lower:]": {`\p{Ll}`, true, false},
	"[:print:]": {`\p{C}`, true, false}, "[:punct:]": {`\p{P}`, true, false},
	"[:space:]": {`\p{Z}\t\r\n\v\f`, true, false}, "[:upper:]": {`\p{Lu}`, true, false},
	"[:word:]": {`\p{L}\p{Nl}\p{Nd}\p{Pc}`, true, false}, "[:xdigit:]": {`A-Fa-f0-9`, false, false},
}

// parseGlobSegment splits one segment into tokens.
func parseGlobSegment(part string) (globSegment, error) {
	seg := globSegment{dot: strings.HasPrefix(part, ".")}
	var literal strings.Builder
	rs := []rune(part)
	for i := 0; i < len(rs); i++ {
		switch c := rs[i]; c {
		case '*':
			for i+1 < len(rs) && rs[i+1] == '*' {
				i++
			}
			seg.magic = true
			seg.tokens = append(seg.tokens, globToken{kind: globTokenStar})
		case '?':
			seg.magic = true
			seg.tokens = append(seg.tokens, globToken{kind: globTokenAny})
		case '[':
			tok, single, end, ok, never, uflag, err := parseGlobClass(rs, i)
			if err != nil {
				return globSegment{}, err
			}
			if never {
				// minimatch's `$.`: the segment matches nothing.
				seg.magic, seg.never = true, true
				return seg, nil
			}
			if !ok {
				literal.WriteRune(c)
				seg.tokens = append(seg.tokens, globToken{kind: globTokenLiteral, r: c})
				continue
			}
			i = end
			seg.unicode = seg.unicode || uflag
			if single >= 0 {
				// minimatch: a class of one character is that character.
				literal.WriteRune(single)
				seg.tokens = append(seg.tokens, globToken{kind: globTokenLiteral, r: single})
				continue
			}
			seg.magic = true
			seg.tokens = append(seg.tokens, tok)
		default:
			literal.WriteRune(c)
			seg.tokens = append(seg.tokens, globToken{kind: globTokenLiteral, r: c})
		}
	}
	seg.literal = literal.String()
	if !seg.unicode {
		// Without the u flag a character outside the BMP is two code units.
		var toks []globToken
		for _, t := range seg.tokens {
			if t.kind == globTokenLiteral && t.r > 0xFFFF {
				hi, lo := utf16.EncodeRune(t.r)
				toks = append(toks, globToken{kind: globTokenLiteral, r: hi}, globToken{kind: globTokenLiteral, r: lo})
				continue
			}
			toks = append(toks, t)
		}
		seg.tokens = toks
	}
	return seg, nil
}

// classRune escapes r for a regexp class body.
func classRune(r rune) string {
	if r == '-' {
		return `\-`
	}
	return regexp.QuoteMeta(string(r))
}

// parseGlobClass ports minimatch's parseClass for the class opening at
// rs[start]. It returns the index of the class's last character, or
// ok=false when the class never closes (the "[" is then literal). single
// is the class's only character when it is a plain one-character class
// ([_], [a-a]), else -1. never reports a class that cannot match anything
// (minimatch's `$.`, which also swallows the rest of the segment): every
// range out of order, or a range ending in a posix class ([a-[:digit:]]).
// An out-of-order range is dropped while the others still match.
func parseGlobClass(rs []rune, start int) (tok globToken, single rune, end int, ok, never, uflag bool, err error) {
	var ranges, negs []string
	i := start + 1
	sawStart := false
	endPos := start
	rangeStart := rune(-1)
	// A `\` never reaches here (it is a separator), so there is no
	// escaping state.
outer:
	for i < len(rs) {
		c := rs[i]
		if (c == '!' || c == '^') && i == start+1 {
			tok.negate = true
			i++
			continue
		}
		if c == ']' && sawStart {
			endPos = i + 1
			break
		}
		sawStart = true
		if c == '[' {
			for _, name := range globPosixClassOrder {
				if !hasRunePrefix(rs[i:], name) {
					continue
				}
				if rangeStart >= 0 {
					return globToken{}, -1, len(rs) - 1, true, true, false, nil
				}
				pc := globPosixClasses[name]
				i += len(name)
				if pc.negate {
					negs = append(negs, pc.body)
				} else {
					ranges = append(ranges, pc.body)
				}
				uflag = uflag || pc.unicode
				continue outer
			}
		}
		if rangeStart >= 0 {
			// Runes compare like minimatch's UTF-16 code units except for a
			// range end outside the BMP.
			switch {
			case c > rangeStart:
				ranges = append(ranges, classRune(rangeStart)+"-"+classRune(c))
			case c == rangeStart:
				ranges = append(ranges, classRune(c))
			}
			rangeStart = -1
			i++
			continue
		}
		if i+2 < len(rs) && rs[i+1] == '-' && rs[i+2] == ']' {
			ranges = append(ranges, classRune(c)+classRune('-'))
			i += 2
			continue
		}
		if i+1 < len(rs) && rs[i+1] == '-' {
			rangeStart = c
			i += 2
			continue
		}
		ranges = append(ranges, classRune(c))
		i++
	}
	if endPos < i {
		return globToken{}, -1, 0, false, false, false, nil
	}
	end = endPos - 1
	if len(ranges) == 0 && len(negs) == 0 {
		return globToken{}, -1, len(rs) - 1, true, true, false, nil
	}
	if len(negs) == 0 && len(ranges) == 1 && !tok.negate {
		// minimatch /^\\?.$/: one escaped or plain character other than a
		// line terminator, as a single UTF-16 code unit.
		if r, ok := classSingleRune(ranges[0]); ok {
			return globToken{}, r, end, true, false, false, nil
		}
	}
	tok.kind = globTokenClass
	if len(ranges) > 0 {
		if tok.ranges, err = regexp.Compile("^[" + strings.Join(ranges, "") + "]$"); err != nil {
			return globToken{}, -1, 0, false, false, false, err
		}
	}
	if len(negs) > 0 {
		if tok.negs, err = regexp.Compile("^[" + strings.Join(negs, "") + "]$"); err != nil {
			return globToken{}, -1, 0, false, false, false, err
		}
	}
	return tok, -1, end, true, false, uflag, nil
}

// globPosixClassOrder is minimatch's posixClasses key order.
var globPosixClassOrder = []string{
	"[:alnum:]", "[:alpha:]", "[:ascii:]", "[:blank:]", "[:cntrl:]", "[:digit:]", "[:graph:]",
	"[:lower:]", "[:print:]", "[:punct:]", "[:space:]", "[:upper:]", "[:word:]", "[:xdigit:]",
}

func hasRunePrefix(rs []rune, prefix string) bool {
	i := 0
	for _, p := range prefix {
		if i >= len(rs) || rs[i] != p {
			return false
		}
		i++
	}
	return true
}

// classSingleRune reports the character of a class item built by classRune
// for one character, unless it is a line terminator (which `.` does not
// match) or outside the BMP (two code units).
func classSingleRune(item string) (rune, bool) {
	rs := []rune(item)
	if len(rs) == 2 && rs[0] == '\\' {
		rs = rs[1:]
	}
	if len(rs) != 1 {
		return 0, false
	}
	switch r := rs[0]; {
	case r == '\n' || r == '\r' || r == 0x2028 || r == 0x2029 || r > 0xFFFF:
		return 0, false
	default:
		return r, true
	}
}

// posixRelative mirrors path.posix.relative for absolute paths.
func posixRelative(from, to string) string {
	f := strings.Split(strings.Trim(posixpath.Resolve("/", from), "/"), "/")
	t := strings.Split(strings.Trim(posixpath.Resolve("/", to), "/"), "/")
	if len(f) == 1 && f[0] == "" {
		f = nil
	}
	if len(t) == 1 && t[0] == "" {
		t = nil
	}
	i := 0
	for i < len(f) && i < len(t) && f[i] == t[i] {
		i++
	}
	parts := make([]string, 0, len(f)-i+len(t)-i)
	for range f[i:] {
		parts = append(parts, "..")
	}
	parts = append(parts, t[i:]...)
	return strings.Join(parts, "/")
}
