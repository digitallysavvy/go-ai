package main

// Targets is the mutation list: the code whose tests carry a security or
// termination decision. Add a function here when a new guard, sanitizer or
// redaction rule lands; `mutate list` prints the resulting mutants.
var Targets = []Target{
	{
		File: "pkg/internal/cycleguard/cycleguard.go",
		Funcs: []string{"Path.Enter", "Path.EnterValue", "Path.on", "Path.Leave", "hasCycle", "check",
			"cycleWalk.leaf", "scalarKind", "cycleWalk.walk"},
		Tests: []string{"./pkg/internal/cycleguard"},
		Why:   "cycle detection: a missed cycle is a hang or stack overflow",
		Max:   25,
	},
	{
		File: "pkg/provider/serialization.go",
		Funcs: []string{"isSensitiveConfigField", "isSensitiveHeaderName", "isLiteralCredentialHeader", "isSensitiveGenericName",
			"isCredentialKeyName", "isCredentialValue", "plausibleCredentialToken", "looksLikeSecretValue",
			"dropCredentialPairValues", "pairValueIsCredential", "pairValueLooksLikeToken", "configStringHasSecret",
			"isCredentialParamName", "stripQueryCredentials", "stripURLCredentials"},
		Tests: []string{"./pkg/provider"},
		Why:   "redaction rules of SerializableConfig: a missed mutant leaks a credential",
		Max:   30,
	},
	{
		File:  "pkg/providers/deepgram/warning_text.go",
		Funcs: []string{"sanitizeWarningText", "isUnsafeWarningRune", "needsWarningEscape"},
		Tests: []string{"./pkg/providers/deepgram"},
		Why:   "warning text sanitizer",
		Max:   15,
	},
	{
		File:  "pkg/providers/assemblyai/speech_model.go",
		Funcs: []string{"toWarningText", "isWarningControl"},
		Tests: []string{"./pkg/providers/assemblyai"},
		Why:   "warning text sanitizer",
		Max:   15,
	},
	{
		File:  "pkg/providers/gemini/schema.go",
		Funcs: []string{"sanitizeResponseJSONSchema", "sanitizeSchemaMap"},
		Tests: []string{"./pkg/providers/gemini"},
		Why:   "schema sanitizer",
		Max:   12,
	},
	{
		File:  "pkg/providerutils/tool/converter.go",
		Funcs: []string{"sanitizeAnthropicSchema", "sanitizeAnthropicSchemaMap", "sanitizeAnthropicSchemaList"},
		Tests: []string{"./pkg/providerutils/tool"},
		Why:   "schema sanitizer",
		Max:   12,
	},
	{
		File:  "pkg/providerutils/provider_options_schema.go",
		Funcs: []string{"CheckOptionCycle", "cleanOptionValue", "optionCleaner.enter", "optionCleaner.descend", "optionCleaner.clean", "isCycleMarshalError"},
		Tests: []string{"./pkg/providerutils"},
		Why:   "option cycle check and cleaner",
		Max:   22,
	},
	{
		File:  "pkg/workflow/serializable_validate.go",
		Funcs: []string{"ajvWalker.visit"},
		Tests: []string{"./pkg/workflow"},
		Why:   "workflow validator step budget, run cap and depth backstop (spend became visit in r111 wfv)",
		Max:   5,
	},
	{
		File:  "pkg/workflow/serializable_schema.go",
		Funcs: []string{"ValidateSerializableToolInput", "validateSerializableInputWith", "serializableInputValidator"},
		Tests: []string{"./pkg/workflow"},
		Why:   "workflow validator entry points",
		Max:   12,
	},
}
