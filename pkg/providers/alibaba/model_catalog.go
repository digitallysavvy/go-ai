package alibaba

import "strings"

// The three matrices below are hand-ported from the TS catalog
// (alibaba-model-catalog.ts at 3435be9d27, 6ac3b8e2c9): model IDs by
// capability, one flat row each, every listed model filling in every cell and
// nothing derived from the model ID. Only the resolution of an unlisted model
// ID looks at it. TestPortprovbAlibabaMatricesMatchTS compares every cell with
// the TS source file.

// languageModelRow is one row of the language model matrix.
type languageModelRow struct {
	// documented is false for a known model ID kept out of the catalog and
	// the generated documentation.
	documented bool
	// preservedThinking: supports preserved thinking (preserve_thinking),
	// which replays the reasoning_content of previous assistant turns.
	// https://docs.qwencloud.com/developer-guides/text-generation/thinking#preserve-thinking-in-multi-turn
	preservedThinking bool
	// jsonSchema: supports JSON schema structured output.
	// https://www.alibabacloud.com/help/en/model-studio/qwen-structured-output#supported-models
	jsonSchema bool
}

var languageModelMatrix = map[string]languageModelRow{
	"qwen3.7-max":                   {documented: true, preservedThinking: true, jsonSchema: true},
	"qwen3-max":                     {documented: true, preservedThinking: false, jsonSchema: false},
	"qwen3-max-preview":             {documented: true, preservedThinking: false, jsonSchema: false},
	"qwen-plus":                     {documented: true, preservedThinking: false, jsonSchema: false},
	"qwen-plus-latest":              {documented: true, preservedThinking: false, jsonSchema: false},
	"qwen-flash":                    {documented: true, preservedThinking: false, jsonSchema: false},
	"qwen-turbo":                    {documented: true, preservedThinking: false, jsonSchema: false},
	"qwen-turbo-latest":             {documented: true, preservedThinking: false, jsonSchema: false},
	"qwen3-235b-a22b":               {documented: true, preservedThinking: false, jsonSchema: false},
	"qwen3-32b":                     {documented: true, preservedThinking: false, jsonSchema: false},
	"qwen3-30b-a3b":                 {documented: true, preservedThinking: false, jsonSchema: false},
	"qwen3-14b":                     {documented: true, preservedThinking: false, jsonSchema: false},
	"qwen3-next-80b-a3b-thinking":   {documented: true, preservedThinking: false, jsonSchema: false},
	"qwen3-235b-a22b-thinking-2507": {documented: true, preservedThinking: false, jsonSchema: false},
	"qwen3-30b-a3b-thinking-2507":   {documented: true, preservedThinking: false, jsonSchema: false},
	"qwq-plus":                      {documented: true, preservedThinking: false, jsonSchema: false},
	"qwq-plus-latest":               {documented: true, preservedThinking: false, jsonSchema: false},
	"qwq-32b":                       {documented: true, preservedThinking: false, jsonSchema: false},
	"qwen-coder":                    {documented: true, preservedThinking: false, jsonSchema: false},
	"qwen3-coder-plus":              {documented: true, preservedThinking: false, jsonSchema: false},
	"qwen3-coder-flash":             {documented: true, preservedThinking: false, jsonSchema: false},
	"kimi-k2.7-code":                {documented: false, preservedThinking: true, jsonSchema: false},
	"qwen3.6-max-preview":           {documented: false, preservedThinking: true, jsonSchema: false},
	"qwen3.6-plus":                  {documented: false, preservedThinking: true, jsonSchema: false},
	"qwen3.6-plus-2026-04-02":       {documented: false, preservedThinking: true, jsonSchema: false},
	"qwen3.7-flash":                 {documented: false, preservedThinking: true, jsonSchema: true},
	"qwen3.7-flash-2026-07-15":      {documented: false, preservedThinking: true, jsonSchema: true},
	"qwen3.7-max-2026-05-17":        {documented: false, preservedThinking: true, jsonSchema: true},
	"qwen3.7-max-2026-05-20":        {documented: false, preservedThinking: true, jsonSchema: true},
	"qwen3.7-max-2026-06-08":        {documented: false, preservedThinking: true, jsonSchema: true},
	"qwen3.7-max-preview":           {documented: false, preservedThinking: true, jsonSchema: true},
	"qwen3.7-plus":                  {documented: false, preservedThinking: true, jsonSchema: true},
	"qwen3.7-plus-2026-05-26":       {documented: false, preservedThinking: true, jsonSchema: true},
	"qwen3.8-flash":                 {documented: false, preservedThinking: true, jsonSchema: true},
	"qwen3.8-max":                   {documented: false, preservedThinking: true, jsonSchema: true},
	"qwen3.8-max-0902":              {documented: false, preservedThinking: true, jsonSchema: true},
}

// unlistedJSONSchemaModelPrefixes are the model families with JSON schema
// structured output, used only for model IDs that are not listed in the
// matrix, such as dated snapshots.
var unlistedJSONSchemaModelPrefixes = []string{
	"qwen3.7-plus",
	"qwen3.7-flash",
	"qwen3.7-max",
	"qwen3.8-max",
	"qwen3.8-flash",
}

// getLanguageModelRow is the row of a listed model ID; every other ID gets an
// undocumented row without preserved thinking, and JSON schema output when it
// names one of the unlisted prefixes.
func getLanguageModelRow(modelID string) languageModelRow {
	if row, ok := languageModelMatrix[modelID]; ok {
		return row
	}
	row := languageModelRow{}
	for _, prefix := range unlistedJSONSchemaModelPrefixes {
		if modelID == prefix || strings.HasPrefix(modelID, prefix+"-") {
			row.jsonSchema = true
			break
		}
	}
	return row
}

// embeddingModelRow is one row of the embedding model matrix.
type embeddingModelRow struct {
	dimensions []int
}

var embeddingModelMatrix = map[string]embeddingModelRow{
	"text-embedding-v4": {dimensions: []int{64, 128, 256, 512, 768, 1024, 1536, 2048}},
	"text-embedding-v3": {dimensions: []int{512, 768, 1024}},
}

// getEmbeddingModelRow is the row of a listed embedding model ID; an unlisted
// ID declares no embedding capabilities (ok is false).
func getEmbeddingModelRow(modelID string) (embeddingModelRow, bool) {
	row, ok := embeddingModelMatrix[modelID]
	return row, ok
}

// videoModelRow is one row of the video model matrix. The protocol and the mode
// together decide which inputs and provider options a model accepts.
type videoModelRow struct {
	protocol alibabaVideoProtocol
	// mode is the mode a model ID is fixed to ("t2v", "i2v" or "r2v"). A wan3
	// model takes its mode from the media of the request, and its row uses
	// "t2v".
	mode string
	// audioMode, resolutionTiers and durationRange are the documented values
	// ("" and nil: not documented).
	audioMode       string
	resolutionTiers []string
	durationRange   string
}

var videoModelMatrix = map[string]videoModelRow{
	"wan2.6-t2v":            {protocol: alibabaProtocolLegacy, mode: "t2v", audioMode: "Yes", resolutionTiers: []string{"720P", "1080P"}, durationRange: "2-15s"},
	"wan2.5-t2v-preview":    {protocol: alibabaProtocolLegacy, mode: "t2v", audioMode: "Yes", resolutionTiers: []string{"480P", "720P", "1080P"}, durationRange: "5s, 10s"},
	"wan2.7-t2v":            {protocol: alibabaProtocolWan27, mode: "t2v", audioMode: "Yes", resolutionTiers: []string{"720P", "1080P"}, durationRange: "2-15s"},
	"wan2.7-t2v-2026-06-12": {protocol: alibabaProtocolWan27, mode: "t2v", audioMode: "Yes", resolutionTiers: []string{"720P", "1080P"}, durationRange: "2-15s"},
	"wan2.6-i2v":            {protocol: alibabaProtocolLegacy, mode: "i2v", audioMode: "Yes", resolutionTiers: []string{"720P", "1080P"}, durationRange: "2-15s"},
	"wan2.6-i2v-flash":      {protocol: alibabaProtocolLegacy, mode: "i2v", audioMode: "Optional", resolutionTiers: []string{"720P", "1080P"}, durationRange: "2-15s"},
	"wan2.6-r2v":            {protocol: alibabaProtocolLegacy, mode: "r2v", audioMode: "Yes", resolutionTiers: []string{"720P", "1080P"}, durationRange: "2-10s"},
	"wan2.6-r2v-flash":      {protocol: alibabaProtocolLegacy, mode: "r2v", audioMode: "Optional", resolutionTiers: []string{"720P", "1080P"}, durationRange: "2-10s"},
	"wan2.7-r2v":            {protocol: alibabaProtocolWan27, mode: "r2v", audioMode: "Yes", resolutionTiers: []string{"720P", "1080P"}, durationRange: "2-10s (with video ref), 2-15s"},
	"wan2.7-r2v-2026-06-12": {protocol: alibabaProtocolWan27, mode: "r2v", audioMode: "Yes", resolutionTiers: []string{"720P", "1080P"}, durationRange: "2-10s (with video ref), 2-15s"},
	"wan3.0-video":          {protocol: alibabaProtocolWan3, mode: "t2v", audioMode: "", resolutionTiers: nil, durationRange: ""},
}

// getVideoModelRow is the row of a listed video model ID; for every other ID
// the mode and the protocol come from what the ID names (TS
// getUnlistedVideoModelRow).
func getVideoModelRow(modelID string) videoModelRow {
	if row, ok := videoModelMatrix[modelID]; ok {
		return row
	}
	mode := "t2v"
	switch {
	case strings.Contains(modelID, "-i2v"):
		mode = "i2v"
	case strings.Contains(modelID, "-r2v"):
		mode = "r2v"
	}
	return videoModelRow{protocol: detectAlibabaVideoProtocol(modelID), mode: mode}
}
