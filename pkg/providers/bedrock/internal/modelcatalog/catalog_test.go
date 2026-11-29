package modelcatalog

import (
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"testing"
)

// r100provaTSCatalogSource reads the TS catalog from the TS checkout, and
// skips when it is absent.
func r100provaTSCatalogSource(t *testing.T) string {
	t.Helper()
	rel := filepath.Join("packages", "amazon-bedrock", "src", "amazon-bedrock-model-catalog.ts")
	var candidates []string
	if repo := os.Getenv("GOAI_TS_REPO"); repo != "" {
		candidates = append(candidates, filepath.Join(repo, rel))
	}
	dir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	for ; dir != filepath.Dir(dir); dir = filepath.Dir(dir) {
		candidates = append(candidates, filepath.Join(dir, "ai", rel))
	}
	for _, path := range candidates {
		if raw, err := os.ReadFile(path); err == nil {
			return string(raw)
		}
	}
	t.Skip("Skipping: TS checkout (ai/packages/amazon-bedrock/src/amazon-bedrock-model-catalog.ts) not found; set GOAI_TS_REPO")
	return ""
}

// r100provaSection returns the text between a header and its closing marker.
func r100provaSection(t *testing.T, source, header, footer string) string {
	t.Helper()
	start := strings.Index(source, header)
	if start < 0 {
		t.Fatalf("%q not found in the TS catalog", header)
	}
	end := strings.Index(source[start:], footer)
	if end < 0 {
		t.Fatalf("%q not found after %q", footer, header)
	}
	return source[start+len(header) : start+end]
}

var (
	r100provaRowRe   = regexp.MustCompile(`(?s)\n  '([^']+)': \{\n(.*?)\n  \},`)
	r100provaFieldRe = regexp.MustCompile(`(?m)^\s+(\w+): (.+?),?$`)
)

func r100provaFields(body string) map[string]string {
	fields := map[string]string{}
	for _, m := range r100provaFieldRe.FindAllStringSubmatch(body, -1) {
		fields[m[1]] = strings.TrimSpace(m[2])
	}
	return fields
}

func r100provaUnquote(s string) string { return strings.Trim(s, "'") }

func r100provaList(s string) []string {
	var out []string
	for _, m := range regexp.MustCompile(`'([^']+)'`).FindAllStringSubmatch(s, -1) {
		out = append(out, m[1])
	}
	return out
}

func r100provaSortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// TS da02251aa0: every row of the TS language matrix is in the Go matrix with
// the same cells, and the Go matrix has no extra row.
func TestR100provaLanguageMatrixMatchesTS(t *testing.T) {
	source := r100provaTSCatalogSource(t)
	body := r100provaSection(t, source, "const languageModelDefinitions = {", "} satisfies Record<string, AmazonBedrockLanguageModelRow>;")
	var ids []string
	for _, m := range r100provaRowRe.FindAllStringSubmatch(body, -1) {
		id, f := m[1], r100provaFields(m[2])
		ids = append(ids, id)
		got, ok := languageModelRows[id]
		if !ok {
			t.Errorf("%s: row missing from the Go matrix", id)
			continue
		}
		want := LanguageModelRow{
			Image:            Capability(r100provaUnquote(f["image"])),
			ObjectGeneration: Capability(r100provaUnquote(f["objectGeneration"])),
			FunctionTools:    FunctionTools(r100provaUnquote(f["functionTools"])),
		}
		if f["functionTools"] == "['streaming']" {
			want.FunctionTools = ToolsStreaming
		}
		switch f["claude"] {
		case "true":
			want.Claude = ClaudeYes
			want.AnthropicModelID = r100provaUnquote(f["anthropicModelId"])
			want.StrictTools = f["strictTools"] == "true"
			want.NativeStructuredOutput = f["nativeStructuredOutput"] == "true"
			want.ThinkingField = f["thinkingField"] == "true"
			for _, absent := range []string{"reasoningEffort", "rejectedSettings", "toolCallIdFormat"} {
				if _, has := f[absent]; has {
					t.Errorf("%s: a Claude row has the Converse cell %s", id, absent)
				}
			}
		case "false":
			want.Claude = ClaudeNo
			want.ReasoningEffort = ReasoningEffortField(r100provaUnquote(f["reasoningEffort"]))
			want.RejectedSettings = r100provaList(f["rejectedSettings"])
			want.ToolCallIDFormat = r100provaUnquote(f["toolCallIdFormat"])
			for _, absent := range []string{"anthropicModelId", "strictTools", "nativeStructuredOutput", "thinkingField"} {
				if _, has := f[absent]; has {
					t.Errorf("%s: a Converse row has the Claude cell %s", id, absent)
				}
			}
		default:
			t.Fatalf("%s: unexpected claude cell %q", id, f["claude"])
		}
		if len(got.RejectedSettings) == 0 && len(want.RejectedSettings) == 0 {
			got.RejectedSettings, want.RejectedSettings = nil, nil
		}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("%s:\n got  %+v\n want %+v", id, got, want)
		}
	}
	if len(ids) < 90 {
		t.Fatalf("parsed %d TS rows, want at least 90", len(ids))
	}
	if got := strings.Count(body, "\n  '"); got != len(ids) {
		t.Fatalf("parsed %d rows but the source has %d", len(ids), got)
	}
	sorted := append([]string(nil), ids...)
	sort.Strings(sorted)
	if goIDs := r100provaSortedKeys(languageModelRows); !reflect.DeepEqual(goIDs, sorted) {
		t.Errorf("Go matrix IDs differ from the TS matrix:\n go %v\n ts %v", goIDs, sorted)
	}
}

// TS da02251aa0: the embedding rows (family and dimensions).
func TestR100provaEmbeddingMatrixMatchesTS(t *testing.T) {
	source := r100provaTSCatalogSource(t)
	body := r100provaSection(t, source, "const embeddingModelDefinitions = {", "} satisfies Record<string, AmazonBedrockEmbeddingModelRow>;")
	var ids []string
	for _, m := range r100provaRowRe.FindAllStringSubmatch(body, -1) {
		id, f := m[1], r100provaFields(m[2])
		ids = append(ids, id)
		dims, _ := strconv.Atoi(f["defaultDimensions"])
		want := EmbeddingModelRow{Family: r100provaUnquote(f["family"]), DefaultDimensions: dims, CustomDimensions: f["customDimensions"] == "true"}
		if got, ok := embeddingModelRows[id]; !ok || got != want {
			t.Errorf("%s: got %+v (listed %v), want %+v", id, got, ok, want)
		}
	}
	sort.Strings(ids)
	if len(ids) < 6 || !reflect.DeepEqual(r100provaSortedKeys(embeddingModelRows), ids) {
		t.Errorf("Go embedding IDs %v differ from the TS rows %v", r100provaSortedKeys(embeddingModelRows), ids)
	}
}

// TS da02251aa0: the Mantle rows and the route of an unlisted ID.
func TestR100provaMantleMatrixMatchesTS(t *testing.T) {
	source := r100provaTSCatalogSource(t)
	body := r100provaSection(t, source, "const mantleModelDefinitions = {", "} satisfies Record<string, AmazonBedrockMantleModelRow>;")
	var ids []string
	for _, m := range regexp.MustCompile(`'([^']+)': \{ responses: (true|false), route: '([^']+)' \}`).FindAllStringSubmatch(body, -1) {
		ids = append(ids, m[1])
		want := MantleModelRow{Responses: m[2] == "true", Route: m[3]}
		if got, ok := mantleModelRows[m[1]]; !ok || got != want {
			t.Errorf("%s: got %+v (listed %v), want %+v", m[1], got, ok, want)
		}
	}
	sort.Strings(ids)
	if len(ids) < 4 || !reflect.DeepEqual(r100provaSortedKeys(mantleModelRows), ids) {
		t.Errorf("Go Mantle IDs %v differ from the TS rows %v", r100provaSortedKeys(mantleModelRows), ids)
	}
	// The TS route fallback regex is the one in the source.
	if !strings.Contains(source, `/^(?:openai\.gpt-(?!oss-)|google\.gemma-4|xai\.)/.test(modelId)`) {
		t.Error("the TS Mantle route fallback changed; update MantleRoute")
	}
}

func TestR100provaMantleRoute(t *testing.T) {
	cases := map[string]string{
		"openai.gpt-oss-20b":           MantleRouteV1,
		"openai.gpt-oss-safeguard-20b": MantleRouteV1,
		"openai.gpt-oss-future":        MantleRouteV1, // unlisted, the gpt-oss exclusion
		"openai.gpt-5.5":               MantleRouteOpenAIV1,
		"openai.gpt-":                  MantleRouteOpenAIV1,
		"google.gemma-4-27b":           MantleRouteOpenAIV1,
		"google.gemma-3":               MantleRouteV1,
		"xai.grok-4":                   MantleRouteOpenAIV1,
		"zai.glm-5":                    MantleRouteV1,
		"us.openai.gpt-5.5":            MantleRouteV1, // anchored at the start
		"":                             MantleRouteV1,
	}
	for id, want := range cases {
		if got := MantleRoute(id); got != want {
			t.Errorf("MantleRoute(%q) = %s, want %s", id, got, want)
		}
	}
}

func TestR100provaEmbeddingFamily(t *testing.T) {
	cases := map[string]string{
		"amazon.titan-embed-text-v1":        EmbeddingFamilyTitan,
		"amazon.nova-embed-text-v2:0":       EmbeddingFamilyNova,
		"cohere.embed-v4:0":                 EmbeddingFamilyCohere,
		"us.cohere.embed-v4:0":              EmbeddingFamilyCohere, // unlisted
		"amazon.nova-2-multimodal-embed-v1": EmbeddingFamilyNova,   // unlisted
		"amazon.nova-pro-v1:0":              EmbeddingFamilyTitan,  // no embed
		"custom":                            EmbeddingFamilyTitan,
	}
	for id, want := range cases {
		if got := EmbeddingFamily(id); got != want {
			t.Errorf("EmbeddingFamily(%q) = %s, want %s", id, got, want)
		}
	}
}

// legacy* are the model ID checks that pkg/providers/bedrock used before the
// matrix (TS before da02251aa0): "No behavior change" means a listed ID, and
// an unlisted one that the checks cover, gives the same cells. A difference
// is reported, the rows win.
var (
	r100provaLegacyClaudePattern        = regexp.MustCompile(`claude-(?:instant|v?2|3)(?:[-.:]|$)`)
	r100provaLegacyThinkingPattern      = regexp.MustCompile(`claude-(?:instant|v?2|3-(?:5-)?(?:haiku|sonnet|opus))(?:[-.:]|$)`)
	r100provaLegacyNativeExcluded       = regexp.MustCompile(`claude-(?:sonnet-4-6|haiku-4-5)(?:[-.:]|$)`)
	r100provaLegacyOpenAIPattern        = regexp.MustCompile(`^(?:[^.]+\.)?(openai\..+)$`)
	r100provaLegacyStrictToolsFamilyRes = []*regexp.Regexp{
		regexp.MustCompile(`claude-(?:opus|sonnet)-4(?:-\d{8})?(?:-v\d+)?(?:[:.]|$)`),
		regexp.MustCompile(`claude-opus-4-(?:1|5|6)(?:[-.:]|$)`),
		regexp.MustCompile(`claude-sonnet-4-(?:5|6)(?:[-.:]|$)`),
		regexp.MustCompile(`claude-haiku-4-5(?:[-.:]|$)`),
		regexp.MustCompile(`claude-(?:opus|sonnet)-5(?:-5)?(?:-\d{8})?(?:-v\d+)?(?:[:.]|$)`),
		regexp.MustCompile(`claude-haiku-5-5(?:-\d{8})?(?:-v\d+)?(?:[:.]|$)`),
	}
)

func r100provaLegacyStrictTools(id string) bool {
	if !strings.Contains(id, "claude-") || r100provaLegacyClaudePattern.MatchString(id) {
		return true
	}
	for _, p := range r100provaLegacyStrictToolsFamilyRes {
		if p.MatchString(id) {
			return true
		}
	}
	return false
}

func r100provaLegacyNative(id string) bool {
	return r100provaLegacyStrictTools(id) && !r100provaLegacyNativeExcluded.MatchString(id)
}

// r100provaCorpus is every listed ID plus unlisted variants: regional and
// global prefixes, ARNs, dated and revised Claude IDs, and non-Claude IDs.
func r100provaCorpus() []string {
	ids := r100provaSortedKeys(languageModelRows)
	prefixes := []string{"", "us.", "eu.", "global.", "apac.", "jp.", "custom."}
	for _, id := range r100provaSortedKeys(languageModelRows) {
		bare := id
		for _, p := range []string{"us.", "eu.", "global.", "apac."} {
			bare = strings.TrimPrefix(bare, p)
		}
		for _, p := range prefixes {
			ids = append(ids, p+bare, p+bare+"-preview", p+bare+"x", p+strings.TrimSuffix(bare, ":0"))
		}
	}
	ids = append(ids,
		"arn:aws:bedrock:us-east-1:123456789012:application-inference-profile/abc",
		"arn:aws:bedrock:us-east-1:123456789012:inference-profile/us.anthropic.claude-sonnet-4-6-v1",
		"anthropic.claude-opus-4-60-v1", "us.anthropic.claude-opus-4-9-v1:0", "us.anthropic.claude-opus-6-v1:0",
		"global.anthropic.claude-future-v1:0", "anthropic.claude-haiku-5", "anthropic.claude-haiku-5-5-preview",
		"anthropic.claude-haiku-5-5-9", "anthropic.claude-sonnet-5-9", "anthropic.claude-opus-5-60-v1",
		"anthropic.claude-sonnet-4-20250514-v1:0", "us.anthropic.claude-sonnet-4-20250514-v1:0", "anthropic.claude-sonnet-4-v1:0",
		"anthropic.claude-opus-4-1-20250805-v1:0", "anthropic.claude-3-opus", "anthropic.claude-3.5", "anthropic.claude-v2.1",
		"anthropic.claude-instant", "claude-opus-4-8", "anthropic.foo", "anthropic", "mistral.x", "my.mistral.large",
		"openai.gpt-5.5", "us.openai.gpt-oss-120b-1:0", "openai.gpt-oss-safeguard-20b", "amazon.nova-2-lite-v1:0",
		"us.amazon.nova-2-lite-v1:0", "us.amazon.nova-2-lite-v1:0-extra", "us.deepseek.r1-v1:0", "meta.llama3-70b-instruct-v1:0", "")
	return ids
}

// The model ID checks and the matrix agree for the Claude cells and the
// Converse cells of every ID in the corpus, except a known difference.
func TestR100provaMatrixAgreesWithLegacyChecks(t *testing.T) {
	for _, id := range r100provaCorpus() {
		cfg := LanguageModel(id)
		if got, want := cfg.StrictTools, r100provaLegacyStrictTools(id); got != want {
			t.Errorf("%q: strictTools = %v, legacy %v", id, got, want)
		}
		if got, want := cfg.NativeStructuredOutput, r100provaLegacyNative(id); got != want {
			t.Errorf("%q: nativeStructuredOutput = %v, legacy %v", id, got, want)
		}
		if cfg.Claude == ClaudeYes {
			if got, want := cfg.ThinkingField, !r100provaLegacyThinkingPattern.MatchString(id); got != want {
				t.Errorf("%q: thinkingField = %v, legacy %v", id, got, want)
			}
		}
		if got, want := cfg.Claude == ClaudeYes, strings.Contains(id, "anthropic"); got != want {
			t.Errorf("%q: claude = %v, legacy anthropic check %v", id, got, want)
		}
		if got, want := cfg.Claude == ClaudeUnknown, !strings.Contains(id, "anthropic") && strings.Contains(id, ":application-inference-profile/"); got != want {
			t.Errorf("%q: claude unknown = %v, legacy %v", id, got, want)
		}
		if strings.Contains(id, "anthropic") {
			continue // a Claude model rejects nothing, reasons through the Anthropic fields and has any tool call ID
		}
		m := r100provaLegacyOpenAIPattern.FindStringSubmatch(id)
		isOpenAI, isGptOss := m != nil, m != nil && strings.HasPrefix(m[1], "openai.gpt-oss-")
		wantRejected := []string(nil)
		if isOpenAI && isGptOss {
			wantRejected = []string{SettingStopSequences}
		} else if isOpenAI {
			wantRejected = []string{SettingTemperature, SettingTopP, SettingStopSequences}
		}
		if !(len(wantRejected) == 0 && len(cfg.RejectedSettings) == 0) && !reflect.DeepEqual(cfg.RejectedSettings, wantRejected) {
			t.Errorf("%q: rejectedSettings = %v, legacy %v", id, cfg.RejectedSettings, wantRejected)
		}
		wantEffort := EffortUnknown
		switch {
		case isOpenAI && isGptOss:
			wantEffort = EffortReasoningUnderscoreEffort
		case isOpenAI:
			wantEffort = EffortReasoningDotEffort
		case strings.Contains(id, "amazon.nova-2-lite-v1:0"):
			wantEffort = EffortReasoningConfig
		}
		if cfg.ReasoningEffort != wantEffort {
			t.Errorf("%q: reasoningEffort = %s, legacy %s", id, cfg.ReasoningEffort, wantEffort)
		}
		wantFormat := ToolCallIDAny
		if strings.Contains(id, "mistral.") {
			wantFormat = ToolCallIDMistral
		}
		if cfg.ToolCallIDFormat != wantFormat {
			t.Errorf("%q: toolCallIdFormat = %s, legacy %s", id, cfg.ToolCallIDFormat, wantFormat)
		}
	}
}

// A non-Claude row still has Claude cells for modelFamily 'anthropic': they
// are those of an unlisted ID, and a Claude row has the Converse cells of no
// restriction.
func TestR100provaCellsOfTheOtherKind(t *testing.T) {
	llama := LanguageModel("meta.llama3-70b-instruct-v1:0")
	if llama.Claude != ClaudeNo || llama.AnthropicModelID != "meta.llama3-70b-instruct-v1:0" || !llama.StrictTools || !llama.NativeStructuredOutput || !llama.ThinkingField {
		t.Errorf("llama: %+v", llama)
	}
	opus := LanguageModel("anthropic.claude-opus-4-7")
	if opus.Claude != ClaudeYes || opus.AnthropicModelID != "claude-opus-4-7" || opus.StrictTools || opus.NativeStructuredOutput || !opus.ThinkingField ||
		opus.ReasoningEffort != EffortUnknown || len(opus.RejectedSettings) != 0 || opus.ToolCallIDFormat != ToolCallIDAny {
		t.Errorf("opus: %+v", opus)
	}
	v2 := LanguageModel("anthropic.claude-v2:1")
	if v2.AnthropicModelID != "claude-2.1" || v2.ThinkingField {
		t.Errorf("claude v2.1: %+v", v2)
	}
	gptOss := LanguageModel("openai.gpt-oss-120b-1:0")
	if gptOss.ReasoningEffort != EffortReasoningUnderscoreEffort || !reflect.DeepEqual(gptOss.RejectedSettings, []string{SettingStopSequences}) || !gptOss.RejectsSetting(SettingStopSequences) || gptOss.RejectsSetting(SettingTemperature) {
		t.Errorf("gpt-oss: %+v", gptOss)
	}
	mistral := LanguageModel("mistral.mistral-large-2402-v1:0")
	if mistral.ToolCallIDFormat != ToolCallIDMistral {
		t.Errorf("mistral: %+v", mistral)
	}
	profile := LanguageModel("arn:aws:bedrock:us-east-1:1:application-inference-profile/x")
	if profile.Claude != ClaudeUnknown {
		t.Errorf("application inference profile: %+v", profile)
	}
	// An ID that names an openai model by a prefix with a dot-free first label.
	if got := LanguageModel("us.openai.gpt-5.5").ReasoningEffort; got != EffortReasoningDotEffort {
		t.Errorf("us.openai.gpt-5.5: %s", got)
	}
	// JS '.' does not match a line terminator: the ID is not an openai ID.
	for _, id := range []string{"openai.gpt\r5", "openai.gpt\n5", "openai.gpt\u20285"} {
		if got := LanguageModel(id).ReasoningEffort; got != EffortUnknown {
			t.Errorf("%q: reasoningEffort = %s, want unknown (JS . excludes line terminators)", id, got)
		}
	}
}
