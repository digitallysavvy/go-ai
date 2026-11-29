package gemini

import (
	"regexp"
	"strconv"
	"strings"

	"github.com/digitallysavvy/go-ai/pkg/providerutils"
)

// ModelCapabilities classifies a Gemini model ID. Mirrors the TS SDK
// GoogleModelCapabilities type (google-model-capabilities.ts).
type ModelCapabilities struct {
	SupportsGemini2Tools bool
	SupportsFileSearch   bool
	UsesGemini3Features  bool
}

var (
	gemini1ModelPattern  = regexp.MustCompile(`(?i)(^|[/.])gemini-1(?:[.-]|$)`)
	gemini2ModelPattern  = regexp.MustCompile(`(?i)(^|[/.])gemini-2(?:[.-]|$)`)
	gemini25ModelPattern = regexp.MustCompile(`(?i)(^|[/.])gemini-2\.5(?:[.-]|$)`)
	geminiModelPattern   = regexp.MustCompile(`(?i)(^|[/.])gemini-`)
	// Go's (?i) folds s with U+017F, a JS /i regexp without the u flag does
	// not, so every s of a pattern is written (?-i:[sS]).
	geminiProLegacyPattern    = regexp.MustCompile(`(?i)(^|[/.])gemini-pro(?:-vi(?-i:[sS])ion)?$`)
	geminiRoboticsER15Pattern = regexp.MustCompile(`(?i)(^|[/.])gemini-robotic(?-i:[sS])-er-1\.5(?:[.-]|$)`)
	// Go regexp has no negative lookahead; the "-lite" exclusion is handled in
	// code on the rest of the name (a JS `.` stops at a line terminator, so the
	// rest is not taken from a capture group).
	flashVersionPattern = regexp.MustCompile(`^gemini-(\d+)\.(\d+)-flash`)
	// geminiModelNamePattern extracts the bare model name after an optional
	// "/" or "." prefix (publisher path or regional prefix such as "eu.").
	geminiModelNamePattern = regexp.MustCompile(`(?i)(?:^|[/.])(gemini-[^/]*)$`)
	proVersionPattern      = regexp.MustCompile(`^gemini-(\d+)(?:\.\d+)?-pro(?:$|-)`)
)

func isKnownPreGemini2Model(modelID string) bool {
	return gemini1ModelPattern.MatchString(modelID) ||
		geminiProLegacyPattern.MatchString(modelID) ||
		geminiRoboticsER15Pattern.MatchString(modelID)
}

// GetModelCapabilities classifies Gemini capabilities by excluding known older
// generations. Google model IDs are open-ended, so unrecognized Gemini IDs and
// aliases intentionally inherit the newest supported behavior.
func GetModelCapabilities(modelID string) ModelCapabilities {
	isGemini := geminiModelPattern.MatchString(modelID)
	isGemini2 := gemini2ModelPattern.MatchString(modelID)
	isKnownPreGemini2 := isKnownPreGemini2Model(modelID)
	isKnownOlder := isKnownPreGemini2 || isGemini2
	usesGemini3Features := isGemini && !isKnownOlder

	return ModelCapabilities{
		SupportsGemini2Tools: (isGemini && !isKnownPreGemini2) ||
			strings.Contains(providerutils.JSToLower(modelID), "nano-banana"),
		SupportsFileSearch:  gemini25ModelPattern.MatchString(modelID) || usesGemini3Features,
		UsesGemini3Features: usesGemini3Features,
	}
}

// minimumThinkingLevelForGemini3Model returns the lowest thinkingLevel a
// Gemini 3+ model accepts. Pro models from 3 on, Flash models from 3.7 on (and
// gemini-flash-latest) no longer accept "minimal". Mirrors TS getMinimumThinkingLevelForGemini3Model.
func minimumThinkingLevelForGemini3Model(modelID string) string {
	modelName := ""
	if m := geminiModelNamePattern.FindStringSubmatch(modelID); m != nil {
		modelName = providerutils.JSToLower(m[1])
	}

	if modelName == "gemini-flash-latest" {
		return "low"
	}

	// Gemini 3+ Pro models no longer accept "minimal" (TS #22394).
	if m := proVersionPattern.FindStringSubmatch(modelName); m != nil {
		if major, _ := strconv.Atoi(m[1]); major >= 3 {
			return "low"
		}
	}

	match := flashVersionPattern.FindStringSubmatch(modelName)
	if match == nil {
		return "minimal"
	}
	// TS: -flash(?:$|-(?!lite(?:-|$))): the name continues with "-" or ends,
	// and is not "-flash-lite" or "-flash-lite-*".
	rest := modelName[len(match[0]):]
	if rest != "" && rest[0] != '-' {
		return "minimal"
	}
	if rest == "-lite" || strings.HasPrefix(rest, "-lite-") {
		return "minimal"
	}

	major, _ := strconv.Atoi(match[1])
	minor, _ := strconv.Atoi(match[2])
	if major > 3 || (major == 3 && minor >= 7) {
		return "low"
	}
	return "minimal"
}
