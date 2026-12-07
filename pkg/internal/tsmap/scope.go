package tsmap

import "sort"

// Scope maps a TS package (the directory name under packages/) to the Go
// directories that port it. A directory ending in "/..." includes its
// subdirectories; a plain directory is only itself.
//
// A TS package that is absent from the table has no Go counterpart: its tests
// are listed by NoCounterpart and are not part of the map.
var Scope = map[string][]string{
	"ai": {"pkg/ai/...", "pkg/agent/...", "pkg/middleware/...", "pkg/telemetry/...", "pkg/schema/...",
		"pkg/jsonparser/...", "pkg/registry/...", "pkg/modelcatalog/...", "pkg/core/...", "pkg/providerutils/prompt", "pkg/provider/types"},
	"provider":         {"pkg/provider/..."},
	"provider-utils":   {"pkg/providerutils/...", "pkg/internal/http/...", "pkg/internal/fileutil/...", "pkg/internal/tsfixture", "pkg/providers/..."},
	"mcp":              {"pkg/mcp/..."},
	"code-mode":        {"pkg/codemode/..."},
	"workflow":         {"pkg/workflow/..."},
	"workflow-harness": {"pkg/workflow/...", "pkg/harness/..."},
	"policy-opa":       {"pkg/policy/..."},
	"otel":             {"pkg/observability/...", "pkg/telemetry/..."},
	"langchain":        {"pkg/langchain/..."},
	"llamaindex":       {"pkg/llamaindex/..."},
	"tool-bash":        {"pkg/toolbash/..."},
	"tool-web-fetch":   {"pkg/toolwebfetch/..."},
	"tui":              {"pkg/tui/..."},
	"test-server":      {"pkg/testutil/..."},

	"harness":                {"pkg/harness/...", "pkg/ai"},
	"harness-acp":            {"pkg/harness/acp/..."},
	"harness-claude-code":    {"pkg/harness/claudecode/...", "pkg/harness/bridge/...", "pkg/harness/bridges/..."},
	"harness-codex":          {"pkg/harness/codex/..."},
	"harness-cursor":         {"pkg/harness/cursor/..."},
	"harness-deepagents":     {"pkg/harness/deepagents/..."},
	"harness-fx":             {"pkg/harness/fx/..."},
	"harness-github-copilot": {"pkg/harness/githubcopilot/..."},
	"harness-grok-build":     {"pkg/harness/grokbuild/..."},
	"harness-opencode":       {"pkg/harness/opencode/..."},
	"sandbox-just-bash":      {"pkg/harness/sandbox/..."},
	"sandbox-vercel":         {"pkg/harness/sandbox/..."},

	"alibaba":           {"pkg/providers/alibaba/..."},
	"amazon-bedrock":    {"pkg/providers/bedrock/..."},
	"anthropic":         {"pkg/providers/anthropic/...", "pkg/providerutils/prompt"},
	"anthropic-aws":     {"pkg/providers/anthropicaws/..."},
	"assemblyai":        {"pkg/providers/assemblyai/..."},
	"azure":             {"pkg/providers/azure/..."},
	"baseten":           {"pkg/providers/baseten/..."},
	"black-forest-labs": {"pkg/providers/bfl/..."},
	"bytedance":         {"pkg/providers/bytedance/..."},
	"cartesia":          {"pkg/providers/cartesia/..."},
	"cerebras":          {"pkg/providers/cerebras/..."},
	"cohere":            {"pkg/providers/cohere/..."},
	"deepgram":          {"pkg/providers/deepgram/..."},
	"deepinfra":         {"pkg/providers/deepinfra/..."},
	"deepseek":          {"pkg/providers/deepseek/..."},
	"elevenlabs":        {"pkg/providers/elevenlabs/..."},
	"fal":               {"pkg/providers/fal/..."},
	"fireworks":         {"pkg/providers/fireworks/..."},
	"fish-audio":        {"pkg/providers/fishaudio/..."},
	"gateway":           {"pkg/providers/gateway/..."},
	"gladia":            {"pkg/providers/gladia/..."},
	"gmicloud":          {"pkg/providers/gmicloud/..."},
	"google":            {"pkg/providers/google/...", "pkg/providers/gemini/..."},
	"google-vertex":     {"pkg/providers/googlevertex/..."},
	"groq":              {"pkg/providers/groq/..."},
	"heygen":            {"pkg/providers/heygen/..."},
	"huggingface":       {"pkg/providers/huggingface/..."},
	"hume":              {"pkg/providers/hume/..."},
	"klingai":           {"pkg/providers/klingai/..."},
	"liquid":            {"pkg/providers/liquid/..."},
	"luma":              {"pkg/providers/luma/..."},
	"minimax":           {"pkg/providers/minimax/..."},
	"mistral":           {"pkg/providers/mistral/..."},
	"moonshotai":        {"pkg/providers/moonshot/..."},
	"open-responses":    {"pkg/providers/openresponses/..."},
	"openai":            {"pkg/providers/openai/..."},
	"openai-compatible": {"pkg/providers/openai/...", "pkg/providers"},
	"parallel":          {"pkg/providers/parallel/..."},
	"perplexity":        {"pkg/providers/perplexity/..."},
	"prodia":            {"pkg/providers/prodia/..."},
	"quiverai":          {"pkg/providers/quiverai/..."},
	"replicate":         {"pkg/providers/replicate/..."},
	"revai":             {"pkg/providers/revai/..."},
	"scaledown":         {"pkg/providers/scaledown/..."},
	"subquadratic":      {"pkg/providers/subquadratic/..."},
	"tencent":           {"pkg/providers/tencent/..."},
	"togetherai":        {"pkg/providers/together/..."},
	"topaz":             {"pkg/providers/topaz/..."},
	"typesafe-ai":       {"pkg/providers/typesafeai/..."},
	"voyage":            {"pkg/providers/voyage/..."},
	"xai":               {"pkg/providers/xai/..."},
	"zai":               {"pkg/providers/zai/..."},
}

// InScope reports whether the TS package has a Go counterpart.
func InScope(pkg string) bool { _, ok := Scope[pkg]; return ok }

// NoCounterpart returns the sorted TS packages among pkgs that the Scope
// table does not map to Go code.
func NoCounterpart(pkgs []string) []string {
	var out []string
	for _, p := range pkgs {
		if !InScope(p) {
			out = append(out, p)
		}
	}
	sort.Strings(out)
	return out
}

// PackageOf returns the TS package of a case path (packages/<name>/...).
func PackageOf(p string) string { return TSPackage(p) }
