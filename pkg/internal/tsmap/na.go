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

// anchorRule says what must stand under a docs anchor (or in a documenting
// file) for a reason to cite it, and how a row must relate to it.
type anchorRule struct {
	// DocWords must all appear in the section under the anchor (the whole file
	// for a path), case-insensitively.
	DocWords []string
	// RowWords: at least one must appear in the row's TS path, chain title or
	// reason text, case-insensitively.
	RowWords []string
}

// anchorRules is every anchor or path a not-applicable reason may cite.
var anchorRules = map[string]anchorRule{
	bridgesDoc:                                     {DocWords: []string{"bridge.mjs", "never re-implements"}, RowWords: []string{"/bridge/"}},
	"dns-protection-on-by-default":                 {DocWords: []string{"DNS-pinned"}, RowWords: []string{"dns"}},
	"workflowagent-durable-runtime-internals":      {DocWords: []string{"attemptId", "schema cache", "telemetry-context"}, RowWords: []string{"attempt", "schema cache", "serializetoolset", "telemetry-context"}},
	"features-that-are-typescript-only-not-ported": {DocWords: []string{"catalog"}, RowWords: []string{"catalog"}},
	notInGoDocs:                                    {DocWords: []string{"BrowserRealtimeAudio"}, RowWords: []string{"playback"}},
}

// codeWords: a reason with one of these codes and no anchor must name, in its
// text or in the TS chain title, at least one of the words.
var codeWords = map[string][]string{
	"js-runtime":   {"abortsignal", "prototype", "sparse", "nan", "infinity", "promise", "receiver", "readablestream", "symbol", "__proto__", "frozen", "timer"},
	"ts-only-api":  {"v2", "v3", "adapter", "standard schema", "deprecated", "alias", "interface", "zod"},
	"type-level":   {"cannot fail", "type-level", "compile"},
	"framework-ui": {"playback", "browser", "react", "hook"},
}

// ValidateRow checks a not-applicable row: a known code, free text of enough
// length, and for the code a relation the checker can verify: a cited anchor
// or path must be one of anchorRules, must exist, must carry the rule's
// DocWords, and the row must carry one of its RowWords; a code without an
// anchor needs one of the code's words in the text or the title. A valid code
// with irrelevant text fails.
func ValidateRow(root string, r Row) error {
	reason := r.Ref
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
	hay := strings.ToLower(r.Path + " " + r.ChainTitle + " " + text)
	if (code == "no-go-counterpart" || code == "documented-difference") && arg == "" {
		return fmt.Errorf("%s needs the anchor or path that documents it (%s:<anchor>)", code, code)
	}
	if arg == "" {
		for _, w := range codeWords[code] {
			if strings.Contains(hay, w) {
				return nil
			}
		}
		return fmt.Errorf("reason %q names none of %v in its text or the case title: the code does not fit the case", code, codeWords[code])
	}
	rule, ok := anchorRules[arg]
	if !ok {
		return fmt.Errorf("%s:%s: no keyword rule for this anchor or path in anchorRules (na.go)", code, arg)
	}
	doc, err := anchorText(root, arg)
	if err != nil {
		return err
	}
	ld := strings.ToLower(doc)
	for _, w := range rule.DocWords {
		if !strings.Contains(ld, strings.ToLower(w)) {
			return fmt.Errorf("%s:%s: the documented text does not contain %q", code, arg, w)
		}
	}
	for _, w := range rule.RowWords {
		if strings.Contains(hay, w) {
			return nil
		}
	}
	return fmt.Errorf("%s:%s: neither the case path, its title nor the reason mentions any of %v: the anchor does not say this about the case", code, arg, rule.RowWords)
}

// anchorText returns the text under a docs anchor ("<slug>" in
// known-differences.mdx, "<file>.mdx#<slug>") or the content of a repo file.
func anchorText(root, arg string) (string, error) {
	file, slug, isDoc := "known-differences.mdx", arg, !strings.Contains(arg, "/") || strings.Contains(arg, ".mdx#")
	if f, s, ok := strings.Cut(arg, "#"); ok && strings.HasSuffix(f, ".mdx") {
		file, slug = f, s
	}
	if !isDoc {
		b, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(arg)))
		if err != nil {
			return "", fmt.Errorf("no such file %s", arg)
		}
		return string(b), nil
	}
	b, err := os.ReadFile(filepath.Join(root, docsDir, file))
	if err != nil {
		return "", fmt.Errorf("docs anchor %s#%s: %v", file, slug, err)
	}
	src := string(b)
	locs := headingRe.FindAllStringSubmatchIndex(src, -1)
	for i, l := range locs {
		if Slug(src[l[2]:l[3]]) == slug {
			end := len(src)
			if i+1 < len(locs) {
				end = locs[i+1][0]
			}
			return src[l[0]:end], nil
		}
	}
	return "", fmt.Errorf("docs anchor %s#%s does not exist in %s/%s", file, slug, docsDir, file)
}

// ---- path rules (documented areas) ----

const (
	bridgesDoc  = "pkg/harness/bridges/bridges.go"
	notInGoDocs = "from-typescript-ai-sdk.mdx#not-available-in-go"
)

var vendoredBridgeRe = regexp.MustCompile(`^packages/harness-(acp|claude-code|codex|deepagents|opencode)/src/(v1/)?bridge/`)

// hostReimplemented are bridge-directory test files whose code Go re-implements
// on the host (the ACP launch environment: pkg/harness/acp bridge_env_ts_replay_test.go).
var hostReimplemented = map[string]bool{"profile-values.test.ts": true, "protocol-configuration.test.ts": true}

// PathNotApplicable returns the not-applicable reason of a TS test file whose
// whole area is documented as having no Go counterpart, or "". Only the
// vendored bridge directories are: the Go doc of the bridges package says the
// host never re-implements them. zod3-to-json-schema, the as-* adapters, the
// chat client, lazy schemas, WebMCP, the realtime client runtime, the tracing
// channel and sandbox-just-bash are NOT here: no docs anchor says so yet.
func PathNotApplicable(tsPath string) string {
	if vendoredBridgeRe.MatchString(tsPath) && !hostReimplemented[path.Base(tsPath)] {
		return "no-go-counterpart:" + bridgesDoc + " in-sandbox bridge code that Go embeds as bytes and never re-implements"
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
	{regexp.MustCompile(`WebMCP`), "", ""},
	{regexp.MustCompile(`browser audio playback`), "framework-ui:" + notInGoDocs, ""},
	{regexp.MustCompile(`bridge-only|TS bridge code; runs inside the vendored`), "no-go-counterpart:" + bridgesDoc, ""},
	{regexp.MustCompile(`DNS protection`), "documented-difference:dns-protection-on-by-default", ""},
	{regexp.MustCompile(`JS method receiver`), "js-runtime", ""},
	{regexp.MustCompile(`NaN / Infinity`), "js-runtime", ""},
	{regexp.MustCompile(`sparse array`), "js-runtime", ""},
	{regexp.MustCompile(`lazy zod`), "", ""},
	{regexp.MustCompile(`__proto__`), "js-runtime", ""},
	{regexp.MustCompile(`deprecated export alias`), "ts-only-api", ""},
	{regexp.MustCompile(`v2 model compatibility|Go has no V3 provider|Go has no V2 provider|no v2/v3 provider adapters|no receiver binding or video-model adapters|versioned model spec`), "ts-only-api", ""},
	{regexp.MustCompile(`Standard Schema`), "ts-only-api", ""},
	{regexp.MustCompile(`zod3-to-json-schema`), "", ""},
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
