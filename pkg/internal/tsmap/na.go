package tsmap

import (
	"fmt"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

// Reason codes of a not-applicable row. A reason is "<code>[:<arg>] <text>"
// with at least MinReasonLength characters of free text after the code.
//
//	js-runtime            behaviour of the JavaScript runtime itself (AbortSignal
//	                      identity, prototypes, sparse arrays, Promise, NaN timers)
//	type-level            a TS type-level or compile-time check that Go does not have
//	ts-only-api           a TS API, adapter or library that Go does not port (zod,
//	                      V2 / V3 model adapters, Standard Schema, deprecated aliases)
//	framework-ui          browser / client-framework code (chat client, WebMCP,
//	                      audio playback)
//	no-go-counterpart:<p> code that has no Go counterpart, documented at the repo
//	                      path <p> (a file that exists)
//	documented-difference:<anchor>
//	                      a difference listed in the docs: <anchor> is a heading
//	                      slug of known-differences.mdx, or <file>.mdx#<slug> of
//	                      docs/08-migration-guides
var ReasonCodes = []string{"js-runtime", "type-level", "ts-only-api", "framework-ui", "no-go-counterpart", "documented-difference"}

const docsDir = "docs/08-migration-guides"

var (
	headingRe  = regexp.MustCompile(`(?m)^#{1,6}\s+(.*?)\s*$`)
	explicitID = regexp.MustCompile(`\{#([^}]+)\}\s*$`)
)

// Slug is the anchor of a Markdown heading (GitHub style, or an explicit {#id}).
func Slug(h string) string {
	if m := explicitID.FindStringSubmatch(h); m != nil {
		return m[1]
	}
	h = strings.ToLower(h)
	var b strings.Builder
	for _, r := range h {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9', r == '-', r == '_':
			b.WriteRune(r)
		case r == ' ':
			b.WriteByte('-')
		}
	}
	return b.String()
}

var slugCache = map[string]map[string]bool{}

func docSlugs(root, file string) map[string]bool {
	p := filepath.Join(root, docsDir, file)
	if s, ok := slugCache[p]; ok {
		return s
	}
	set := map[string]bool{}
	if b, err := os.ReadFile(p); err == nil {
		for _, m := range headingRe.FindAllStringSubmatch(string(b), -1) {
			set[Slug(m[1])] = true
		}
	}
	slugCache[p] = set
	return set
}

// ValidateReason checks a not-applicable reason: a known code, a resolvable
// argument where the code needs one, and free text of enough length.
func ValidateReason(root, reason string) error {
	head, text, _ := strings.Cut(reason, " ")
	code, arg, _ := strings.Cut(head, ":")
	known := false
	for _, c := range ReasonCodes {
		if c == code {
			known = true
		}
	}
	if !known {
		return fmt.Errorf("reason must start with one of the codes %s, got %q", strings.Join(ReasonCodes, ", "), head)
	}
	if len(strings.TrimSpace(text)) < MinReasonLength {
		return fmt.Errorf("reason %q: free text after the code needs at least %d characters", code, MinReasonLength)
	}
	switch code {
	case "no-go-counterpart":
		if arg == "" {
			return fmt.Errorf("no-go-counterpart needs the repo path that documents it (no-go-counterpart:<path>)")
		}
		p, _, _ := strings.Cut(arg, "#")
		if _, err := os.Stat(filepath.Join(root, filepath.FromSlash(p))); err != nil {
			return fmt.Errorf("no-go-counterpart:%s: no such file", arg)
		}
	case "documented-difference":
		if arg == "" {
			return fmt.Errorf("documented-difference needs a docs anchor (documented-difference:<slug>)")
		}
		if err := checkAnchor(root, arg); err != nil {
			return err
		}
	default:
		if arg != "" {
			if err := checkAnchor(root, arg); err != nil {
				return err
			}
		}
	}
	return nil
}

// checkAnchor resolves "<slug>" (known-differences.mdx) or "<file>.mdx#<slug>".
func checkAnchor(root, arg string) error {
	file, slug := "known-differences.mdx", arg
	if f, s, ok := strings.Cut(arg, "#"); ok {
		file, slug = f, s
	}
	if !docSlugs(root, file)[slug] {
		return fmt.Errorf("docs anchor %s#%s does not exist in %s/%s", file, slug, docsDir, file)
	}
	return nil
}

// ---- path rules (documented areas) ----

const (
	bridgesDoc  = "pkg/harness/bridges/bridges.go"
	notInGoDocs = "from-typescript-ai-sdk.mdx#not-available-in-go"
)

// hostReimplemented are bridge-directory test files whose code Go re-implements
// on the host (the ACP launch environment: pkg/harness/acp bridge_env_ts_replay_test.go).
var hostReimplemented = map[string]bool{"profile-values.test.ts": true, "protocol-configuration.test.ts": true}

var (
	vendoredBridgeRe = regexp.MustCompile(`^packages/harness-(acp|claude-code|codex|deepagents|opencode)/src/(v1/)?bridge/`)
	chatClientFiles  = map[string]bool{"chat.test.ts": true, "http-chat-transport.test.ts": true, "direct-chat-transport.test.ts": true,
		"websocket-chat-transport.test.ts": true, "call-completion-api.test.ts": true, "process-text-stream.test.ts": true,
		"convert-file-list-to-file-ui-parts.test.ts": true}
)

// PathNotApplicable returns the not-applicable reason of a TS test file whose
// whole area is documented as having no Go counterpart, or "".
//
// Areas the repository does not document (the realtime client runtime, the
// Node tracing channel, sandbox-just-bash) are deliberately not here.
func PathNotApplicable(tsPath string) string {
	base := path.Base(tsPath)
	switch {
	case vendoredBridgeRe.MatchString(tsPath) && !hostReimplemented[base]:
		return "no-go-counterpart:" + bridgesDoc + " in-sandbox bridge code that Go embeds as bytes and never re-implements"
	case strings.Contains(tsPath, "/to-json-schema/zod3-to-json-schema/"):
		return "ts-only-api conversion of zod v3 schemas, the zod library internals; Go builds JSON schemas without zod"
	case strings.HasPrefix(tsPath, "packages/ai/src/model/") && strings.HasPrefix(base, "as-"):
		return "ts-only-api adapters from the V2 and V3 model specifications; Go has only the current interfaces"
	case strings.HasPrefix(tsPath, "packages/ai/src/ui/") && chatClientFiles[base]:
		return "framework-ui:" + notInGoDocs + " client-side chat state and transports of the UI hooks; Go serves the stream protocol only"
	case base == "lazy-schemas.test.ts":
		return "js-runtime lazy zod schema construction is a JS module-initialisation optimisation; Go has no zod schemas"
	}
	return ""
}

// ---- reasons of the old report ----

type naRule struct {
	re   *regexp.Regexp
	code string // "" drops the row (it is re-decided by the other rules)
	text string
}

var naRules = []naRule{
	{regexp.MustCompile(`durable-runtime internals`), "documented-difference:workflowagent-durable-runtime-internals", ""},
	{regexp.MustCompile(`durable-step internals`), "documented-difference:workflowagent-durable-runtime-internals", ""},
	{regexp.MustCompile(`WebMCP`), "framework-ui:" + notInGoDocs, ""},
	{regexp.MustCompile(`browser audio playback`), "framework-ui:" + notInGoDocs, ""},
	{regexp.MustCompile(`bridge-only|TS bridge code; runs inside the vendored`), "no-go-counterpart:" + bridgesDoc, ""},
	{regexp.MustCompile(`DNS protection`), "documented-difference:dns-protection-on-by-default", ""},
	{regexp.MustCompile(`JS method receiver`), "js-runtime", ""},
	{regexp.MustCompile(`NaN / Infinity`), "js-runtime", ""},
	{regexp.MustCompile(`sparse array`), "js-runtime", ""},
	{regexp.MustCompile(`lazy zod`), "js-runtime", ""},
	{regexp.MustCompile(`__proto__`), "js-runtime", ""},
	{regexp.MustCompile(`deprecated export alias`), "ts-only-api", ""},
	{regexp.MustCompile(`v2 model compatibility|Go has no V3 provider|Go has no V2 provider|no v2/v3 provider adapters|no receiver binding or video-model adapters|versioned model spec`), "ts-only-api", ""},
	{regexp.MustCompile(`Standard Schema`), "ts-only-api", ""},
	{regexp.MustCompile(`zod3-to-json-schema`), "ts-only-api", ""},
	{regexp.MustCompile(`ToolErrorText cannot fail`), "type-level", ""},
	{regexp.MustCompile(`Deepgram model catalog`), "documented-difference:features-that-are-typescript-only-not-ported", ""},
	// re-decided by the other rules: not a reason that makes the case not apply
	{regexp.MustCompile(`no Go twin: Go validates decoded JSON`), "", ""},
	{regexp.MustCompile(`tracing publisher`), "", ""},
	{regexp.MustCompile(`just-bash`), "", ""},
	{regexp.MustCompile(`renamed describe`), "", ""},
	{regexp.MustCompile(`skipped in TestTSWire`), "", ""},
	{regexp.MustCompile(`known difference, was partial`), "", ""},
	{regexp.MustCompile(`StreamTransformFunc receives no tool set`), "", ""},
}

var workflowRuntimeRe = regexp.MustCompile(`Workflow DevKit / live-service runtime`)

var reasonTagRe = regexp.MustCompile(`\s*\[(port\d? refresh|r\d+[^\]]*|port wave[^\]]*)[^\]]*\]\s*$`)

// naFromOld turns the old report's n/a status of a case into a reason with a
// code, or "" when the row must be decided by the other rules.
func naFromOld(o OldRow) string {
	full := strings.TrimSpace(o.Status + " " + o.Col3 + " " + o.Rest)
	if workflowRuntimeRe.MatchString(full) {
		if strings.HasPrefix(o.Path, "packages/workflow/") {
			return "documented-difference:workflowagent-durable-runtime-internals " + cleanReason(full)
		}
		return ""
	}
	for _, r := range naRules {
		if r.re.MatchString(full) {
			if r.code == "" {
				return ""
			}
			return r.code + " " + cleanReason(full)
		}
	}
	return ""
}

func cleanReason(s string) string {
	s = oneLine(s)
	s = strings.TrimPrefix(s, "n/a")
	s = strings.TrimSpace(s)
	s = reasonTagRe.ReplaceAllString(s, "")
	s = strings.Trim(s, " ()")
	for len(s) < MinReasonLength {
		s += " (old report)"
	}
	return s
}

// SortedCodes is ReasonCodes sorted, for messages.
func SortedCodes() []string {
	c := append([]string{}, ReasonCodes...)
	sort.Strings(c)
	return c
}

// (na_test.go checks these)
