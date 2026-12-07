package assemblyai

import (
	"github.com/digitallysavvy/go-ai/pkg/providerutils"
)

var (
	nullBool = providerutils.OptNullable(providerutils.OptBool)
	nullStr  = providerutils.OptNullable(providerutils.OptString)
	nullNum  = providerutils.OptNullable(providerutils.OptNumber)
	nullInt  = providerutils.OptNullable(providerutils.OptInt(nil, nil))
	opt      = providerutils.OptNullable
	strArray = providerutils.OptArray(providerutils.OptString, 0, -1)
	unit     = providerutils.OptRange(0, 1)
)

func intRange(min, max int) providerutils.OptionCheck {
	return providerutils.OptNullable(providerutils.OptInt(&min, &max))
}

// assemblyaiOptionsSchema is assemblyaiTranscriptionModelOptionsSchema.
var assemblyaiOptionsSchema = providerutils.OptionSchema{
	"audioEndAt":              nullInt,
	"audioStartFrom":          nullInt,
	"autoChapters":            nullBool,
	"autoHighlights":          nullBool,
	"boostParam":              nullStr,
	"contentSafety":           nullBool,
	"contentSafetyConfidence": intRange(25, 100),
	"customSpelling": opt(providerutils.OptArray(providerutils.OptObjectWith(providerutils.OptionSchema{
		"from": strArray,
		"to":   providerutils.OptString,
	}, "from", "to"), 0, -1)),
	"disfluencies":                nullBool,
	"domain":                      nullStr,
	"entityDetection":             nullBool,
	"filterProfanity":             nullBool,
	"formatText":                  nullBool,
	"iabCategories":               nullBool,
	"keytermsPrompt":              opt(strArray),
	"languageCode":                nullStr,
	"languageConfidenceThreshold": nullNum,
	"languageDetection":           nullBool,
	"languageDetectionOptions": opt(providerutils.OptObject(providerutils.OptionSchema{
		"expectedLanguages":                opt(strArray),
		"fallbackLanguage":                 nullStr,
		"codeSwitching":                    nullBool,
		"codeSwitchingConfidenceThreshold": opt(unit),
	})),
	"multichannel":   nullBool,
	"prompt":         nullStr,
	"punctuate":      nullBool,
	"redactPii":      nullBool,
	"redactPiiAudio": nullBool,
	"redactPiiAudioOptions": opt(providerutils.OptObject(providerutils.OptionSchema{
		"returnRedactedNoSpeechAudio":  nullBool,
		"overrideAudioRedactionMethod": opt(providerutils.OptEnum("silence")),
	})),
	"redactPiiAudioQuality":     nullStr,
	"redactPiiPolicies":         opt(strArray),
	"redactPiiReturnUnredacted": nullBool,
	"redactPiiSub":              nullStr,
	"redactStaticEntities":      opt(providerutils.OptRecord(nil, strArray)),
	"removeAudioTags":           opt(providerutils.OptEnum("all", "speaker")),
	"sentimentAnalysis":         nullBool,
	"speakerLabels":             nullBool,
	"speakerOptions": opt(providerutils.OptObject(providerutils.OptionSchema{
		"minSpeakersExpected": nullInt,
		"maxSpeakersExpected": nullInt,
	})),
	"speakersExpected":       nullInt,
	"speechThreshold":        opt(unit),
	"summarization":          nullBool,
	"summaryModel":           nullStr,
	"summaryType":            nullStr,
	"temperature":            opt(unit),
	"webhookAuthHeaderName":  nullStr,
	"webhookAuthHeaderValue": nullStr,
	"webhookUrl":             nullStr,
	"wordBoost":              opt(strArray),
	"streaming":              opt(providerutils.OptObject(assemblyaiStreamingSchema)),
}

// assemblyaiStreamingSchema is the `streaming` object of
// assemblyaiTranscriptionModelOptionsSchema (bounds as in the TS zod schema).
var assemblyaiStreamingSchema = providerutils.OptionSchema{
	"agentContext":          opt(providerutils.OptStringMax(1750)),
	"domain":                opt(providerutils.OptEnum("medical-v1", "veterinary-v1")),
	"filterProfanity":       nullBool,
	"inactivityTimeout":     intRange(5, 3600),
	"includePartialTurns":   nullBool,
	"interruptionDelay":     intRange(0, 1000),
	"keytermsPrompt":        opt(providerutils.OptArray(providerutils.OptString, 0, 100)),
	"languageCodes":         opt(strArray),
	"languageDetection":     nullBool,
	"maxSpeakers":           intRange(1, 10),
	"maxTurnSilence":        opt(providerutils.OptInt(&zeroInt, nil)),
	"minTurnSilence":        opt(providerutils.OptInt(&zeroInt, nil)),
	"mode":                  opt(providerutils.OptEnum("balanced", "manual", "max_accuracy", "min_latency")),
	"previousContextNTurns": intRange(0, 100),
	"prompt":                opt(providerutils.OptStringMax(1750)),
	"redactPii":             nullBool,
	"redactPiiPolicies":     opt(strArray),
	"redactPiiSub":          opt(providerutils.OptEnum("entity_name", "hash")),
	"speakerLabels":         nullBool,
	"vadThreshold":          opt(unit),
	"voiceFocus":            opt(providerutils.OptEnum("far-field", "near-field")),
	"voiceFocusThreshold":   opt(unit),
}

var zeroInt = 0

// assemblyaiOptionOrder is the key order of the TS schema's top-level shape,
// which is the order TS iterates the parsed options in (zod keeps the shape
// order). The streaming warnings walk this list, never the caller's map, so a
// caller-invented key can never reach a warning.
var assemblyaiOptionOrder = []string{
	"audioEndAt", "audioStartFrom", "autoChapters", "autoHighlights", "boostParam",
	"contentSafety", "contentSafetyConfidence", "customSpelling", "disfluencies", "domain",
	"entityDetection", "filterProfanity", "formatText", "iabCategories", "keytermsPrompt",
	"languageCode", "languageConfidenceThreshold", "languageDetection", "languageDetectionOptions",
	"multichannel", "prompt", "punctuate", "redactPii", "redactPiiAudio", "redactPiiAudioOptions",
	"redactPiiAudioQuality", "redactPiiPolicies", "redactPiiReturnUnredacted", "redactPiiSub",
	"redactStaticEntities", "removeAudioTags", "sentimentAnalysis", "speakerLabels", "speakerOptions",
	"speakersExpected", "speechThreshold", "summarization", "summaryModel", "summaryType", "temperature",
	"webhookAuthHeaderName", "webhookAuthHeaderValue", "webhookUrl", "wordBoost", "streaming",
}

// validateOptions is parseProviderOptions with
// assemblyaiTranscriptionModelOptionsSchema: a mistyped option is an
// InvalidArgumentError.
func validateOptions(providerOptions map[string]interface{}) error {
	if err := checkOptionsEncodable(providerOptions); err != nil {
		return err
	}
	_, err := providerutils.ParseProviderOptions("assemblyai", providerOptions, assemblyaiOptionsSchema)
	return err
}
