package minimax

import "strconv"

// This file hand-ports the per-model capability matrices of
// packages/minimax/src/minimax-model-catalog.ts (TS 34d3512ddb): every listed
// model ID is one flat row and every listed model fills in every cell. Nothing
// in a row is derived from the model ID; only the fallback for unlisted
// language model IDs looks at it. Cells that only feed the TS documentation
// catalog (documented, image, objectGeneration, tools) have no Go consumer and
// are not ported. TestR100toolsbCatalogMatchesTS compares every carried cell
// with the TS source file.

// minimaxCacheControlNamespace names the provider options the cache control
// of a request is read from.
type minimaxCacheControlNamespace string

const (
	minimaxCacheControlAnthropic minimaxCacheControlNamespace = "anthropic"
	minimaxCacheControlMiniMax   minimaxCacheControlNamespace = "minimax"
)

// minimaxReasoningMode is how the portable reasoning setting is sent.
type minimaxReasoningMode string

const (
	// minimaxReasoningEffort sends a MiniMax effort.
	minimaxReasoningEffort minimaxReasoningMode = "effort"
	// minimaxReasoningBudget sends an Anthropic thinking budget.
	minimaxReasoningBudget minimaxReasoningMode = "budget"
)

// minimaxLanguageModelRow is one row of the language model matrix (TS
// MiniMaxLanguageModelRow, request-config cells).
type minimaxLanguageModelRow struct {
	// mediaURLs: accepts image and video inputs as HTTP(S) URLs.
	mediaURLs bool
	// maxTemperature is the highest temperature the model accepts; nil means
	// the limit of the Anthropic-compatible API applies.
	maxTemperature *float64
	// samplingWithThinking: accepts temperature and topP while thinking.
	samplingWithThinking bool
	cacheControl         minimaxCacheControlNamespace
	reasoning            minimaxReasoningMode
}

// overridesTransport reports whether the row changes the Anthropic transport
// config (the TS constructor spreads one override per non-default cell).
func (r minimaxLanguageModelRow) overridesTransport() bool {
	return r.mediaURLs || r.maxTemperature != nil || r.samplingWithThinking || r.cacheControl == minimaxCacheControlMiniMax
}

func minimaxFloat(v float64) *float64 { return &v }

// minimaxM31LanguageRow is the row of minimax-m3.1-flash and of every
// unlisted M-series model from M3.1 on.
func minimaxM31LanguageRow() minimaxLanguageModelRow {
	return minimaxLanguageModelRow{
		mediaURLs:            true,
		maxTemperature:       minimaxFloat(2),
		samplingWithThinking: true,
		cacheControl:         minimaxCacheControlMiniMax,
		reasoning:            minimaxReasoningEffort,
	}
}

// minimaxLegacyLanguageRow is the row of the M3, M2.x models and of every
// other unlisted language model ID.
func minimaxLegacyLanguageRow() minimaxLanguageModelRow {
	return minimaxLanguageModelRow{
		cacheControl: minimaxCacheControlAnthropic,
		reasoning:    minimaxReasoningBudget,
	}
}

// minimaxLanguageModelMatrix is the language model matrix: model IDs by
// capability, in the TS table order.
var minimaxLanguageModelMatrix = map[string]minimaxLanguageModelRow{
	"minimax-m3.1-flash":     minimaxM31LanguageRow(),
	"minimax-m3":             minimaxLegacyLanguageRow(),
	"minimax-m2.7":           minimaxLegacyLanguageRow(),
	"minimax-m2.7-highspeed": minimaxLegacyLanguageRow(),
	"minimax-m2.5":           minimaxLegacyLanguageRow(),
	"minimax-m2.5-highspeed": minimaxLegacyLanguageRow(),
	"minimax-m2.1":           minimaxLegacyLanguageRow(),
	"minimax-m2.1-highspeed": minimaxLegacyLanguageRow(),
	"minimax-m2":             minimaxLegacyLanguageRow(),
}

// minimaxLanguageModelRowFor returns the row of a listed language model ID.
// Every other model ID uses the fallback for unlisted IDs (TS
// getMiniMaxLanguageModelEntry).
func minimaxLanguageModelRowFor(modelID string) minimaxLanguageModelRow {
	if row, ok := minimaxLanguageModelMatrix[modelID]; ok {
		return row
	}
	return minimaxUnlistedLanguageModelRow(modelID)
}

// minimaxUnlistedLanguageModelRow resolves a language model ID that is not
// listed in the matrix to a row. This is the only place that derives
// capabilities from the model ID: an unlisted M-series model from M3.1 on is
// assumed to behave like M3.1, so that new models keep working before they
// are listed (TS getUnlistedLanguageModelRow).
func minimaxUnlistedLanguageModelRow(modelID string) minimaxLanguageModelRow {
	if minimaxM31OrLater(modelID) {
		return minimaxM31LanguageRow()
	}
	return minimaxLegacyLanguageRow()
}

// minimaxM31OrLater compares the version components as numbers (M3.123 is
// newer than M3.1).
func minimaxM31OrLater(modelID string) bool {
	version := minimaxVersionPattern.FindStringSubmatch(modelID)
	if version == nil {
		return false
	}
	major, _ := strconv.ParseFloat(version[1], 64)
	minor := 0.0
	if version[2] != "" {
		minor, _ = strconv.ParseFloat(version[2], 64)
	}
	return major > 3 || (major == 3 && minor >= 1)
}

// minimaxVideoModelRow is one row of the video model matrix (TS
// MiniMaxVideoModelRow).
type minimaxVideoModelRow struct {
	resolutions        []string
	defaultResolution  string
	minDurationSeconds int
	// references: reference-to-video (reference images, videos and audio).
	references bool
}

// minimaxVideoModelMatrix is the video model matrix.
var minimaxVideoModelMatrix = map[string]minimaxVideoModelRow{
	ModelH3:    {resolutions: []string{"768P", "2K"}, defaultResolution: "2K", minDurationSeconds: 4, references: true},
	ModelH3Max: {resolutions: []string{"480P", "768P"}, defaultResolution: "768P", minDurationSeconds: 5, references: false},
}

// minimaxUnlistedVideoModelRow is the row for video model IDs that are not
// listed in the matrix.
func minimaxUnlistedVideoModelRow() minimaxVideoModelRow {
	return minimaxVideoModelRow{
		resolutions:        []string{"480P", "768P", "2K"},
		defaultResolution:  "2K",
		minDurationSeconds: 5,
		references:         true,
	}
}

// minimaxVideoModelRowFor returns the row of a video model ID (TS
// getMiniMaxVideoModelEntry).
func minimaxVideoModelRowFor(modelID string) minimaxVideoModelRow {
	if row, ok := minimaxVideoModelMatrix[modelID]; ok {
		return row
	}
	return minimaxUnlistedVideoModelRow()
}
