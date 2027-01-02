package ai

import (
	"os"
	"reflect"
	"regexp"
	"slices"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

func TestTSPortCodexSmallLogger(t *testing.T) {
	deprecated := types.Warning{
		Type: "deprecated", Setting: "generateObject",
		Message: "Use generateText with an output setting instead.",
	}
	const deprecatedLine = `[AISDK_DEP_GENERATE_OBJECT] AI SDK Warning: Deprecated: "generateObject". Use generateText with an output setting instead.`
	other := func(message string) types.Warning {
		return types.Warning{Type: "other", Message: message}
	}
	for _, tc := range []struct {
		name       string
		calls      []LogWarningsOptions
		disabled   bool
		custom     bool
		wantLines  []string
		wantCustom []LogWarningsOptions
	}{
		// TS: packages/ai/src/logger/log-warnings.test.ts :: logWarnings > when AI_SDK_LOG_WARNINGS is false > should not log any warnings (single)
		{name: "DisabledSingle", disabled: true, calls: []LogWarningsOptions{
			{Warnings: []types.Warning{other("Test warning")}, Provider: "providerX", Model: "modelY"},
		}},
		// TS: packages/ai/src/logger/log-warnings.test.ts :: logWarnings > when AI_SDK_LOG_WARNINGS is false > should not log any warnings (multiple)
		{name: "DisabledMultiple", disabled: true, calls: []LogWarningsOptions{
			{Warnings: []types.Warning{other("Test warning 1"), other("Test warning 2")}, Provider: "provider", Model: "model"},
		}},
		// TS: packages/ai/src/logger/log-warnings.test.ts :: logWarnings > when AI_SDK_LOG_WARNINGS is false > should not count empty arrays as first call
		{name: "DisabledEmptyFirst", disabled: true, calls: []LogWarningsOptions{
			{Warnings: []types.Warning{}, Provider: "prov", Model: "mod"},
			{Warnings: []types.Warning{other("foo")}, Provider: "p1", Model: "m1"},
		}},
		// TS: packages/ai/src/logger/log-warnings.test.ts :: logWarnings > when AI_SDK_LOG_WARNINGS is a custom function > should call the custom function with warning options
		{name: "CustomSingle", custom: true, calls: []LogWarningsOptions{
			{Warnings: []types.Warning{other("Test warning")}, Provider: "pp", Model: "mm"},
		}, wantCustom: []LogWarningsOptions{
			{Warnings: []types.Warning{other("Test warning")}, Provider: "pp", Model: "mm"},
		}},
		// TS: packages/ai/src/logger/log-warnings.test.ts :: logWarnings > when AI_SDK_LOG_WARNINGS is a custom function > should call the custom function with multiple warnings
		{name: "CustomMultiple", custom: true, calls: []LogWarningsOptions{
			{Warnings: []types.Warning{
				{Type: "unsupported", Feature: "temperature", Details: "Temperature not supported"},
				other("Another warning"),
			}, Provider: "provider", Model: "model"},
		}, wantCustom: []LogWarningsOptions{
			{Warnings: []types.Warning{
				{Type: "unsupported", Feature: "temperature", Details: "Temperature not supported"},
				other("Another warning"),
			}, Provider: "provider", Model: "model"},
		}},
		// TS: packages/ai/src/logger/log-warnings.test.ts :: logWarnings > when AI_SDK_LOG_WARNINGS is a custom function > should not call the custom function with empty warnings array
		{name: "CustomEmpty", custom: true, calls: []LogWarningsOptions{
			{Warnings: []types.Warning{}, Provider: "x", Model: "y"},
		}},
		// TS: packages/ai/src/logger/log-warnings.test.ts :: logWarnings > when AI_SDK_LOG_WARNINGS is unset/undefined (default behavior) > should only emit the information note on the first non-empty call
		{name: "DefaultBannerOnce", calls: []LogWarningsOptions{
			{Warnings: []types.Warning{other("1")}, Provider: "a", Model: "b"},
			{Warnings: []types.Warning{other("2")}, Provider: "a", Model: "b"},
		}, wantLines: []string{FirstWarningInfoMessage, "AI SDK Warning (a / b): 1", "AI SDK Warning (a / b): 2"}},
		// TS: packages/ai/src/logger/log-warnings.test.ts :: logWarnings > when AI_SDK_LOG_WARNINGS is unset/undefined (default behavior) > should handle various warning types per formatWarning
		{name: "FormattedWarnings", calls: []LogWarningsOptions{
			{Warnings: []types.Warning{
				{Type: "unsupported", Feature: "mediaType", Details: "detail"},
				{Type: "unsupported", Feature: "voice", Details: "detail2"},
				{Type: "deprecated", Setting: "providerOptions key 'old-key'", Message: "Use 'oldKey' instead."},
				other("other msg"),
			}, Provider: "zzz", Model: "MMM"},
		}, wantLines: []string{
			FirstWarningInfoMessage,
			`AI SDK Warning (zzz / MMM): The feature "mediaType" is not supported. detail`,
			`AI SDK Warning (zzz / MMM): The feature "voice" is not supported. detail2`,
			`[AISDK_DEP_PROVIDER_zzz__providerOptions_0020key_0020_0027old_002Dkey_0027] AI SDK Warning (zzz / MMM): Deprecated: "providerOptions key 'old-key'". Use 'oldKey' instead.`,
			"AI SDK Warning (zzz / MMM): other msg",
		}},
		// TS: packages/ai/src/logger/log-warnings.test.ts :: logWarnings > when AI_SDK_LOG_WARNINGS is unset/undefined (default behavior) > should include warning even with "unknown provider" and "unknown model"
		{name: "UnknownScope", calls: []LogWarningsOptions{
			{Warnings: []types.Warning{other("messx")}, Provider: "unknown provider", Model: "unknown model"},
		}, wantLines: []string{FirstWarningInfoMessage, "AI SDK Warning (unknown provider / unknown model): messx"}},
		// TS: packages/ai/src/logger/log-warnings.test.ts :: logWarnings > deprecation warnings > emits each code once across batches, calls, and message changes
		{name: "DedupeAcrossCalls", calls: []LogWarningsOptions{
			{Warnings: []types.Warning{deprecated, deprecated}},
			{Warnings: []types.Warning{{Type: "deprecated", Setting: "generateObject", Message: "Updated wording."}}},
			{Warnings: []types.Warning{{Type: "deprecated", Setting: "streamObject", Message: deprecated.Message}}},
		}, wantLines: []string{
			FirstWarningInfoMessage, deprecatedLine,
			`[AISDK_DEP_STREAM_OBJECT] AI SDK Warning: Deprecated: "streamObject". Use generateText with an output setting instead.`,
		}},
		// TS: packages/ai/src/logger/log-warnings.test.ts :: logWarnings > deprecation warnings > deduplicates across models while keeping providers separate
		{name: "DedupeByProvider", calls: []LogWarningsOptions{
			{Warnings: []types.Warning{deprecated}, Provider: "a", Model: "first"},
			{Warnings: []types.Warning{deprecated}, Provider: "a", Model: "second"},
			{Warnings: []types.Warning{deprecated}, Provider: "b", Model: "first"},
		}, wantLines: []string{
			FirstWarningInfoMessage,
			`[AISDK_DEP_PROVIDER_a__generateObject] AI SDK Warning (a / first): Deprecated: "generateObject". Use generateText with an output setting instead.`,
			`[AISDK_DEP_PROVIDER_b__generateObject] AI SDK Warning (b / first): Deprecated: "generateObject". Use generateText with an output setting instead.`,
		}},
		// TS: packages/ai/src/logger/log-warnings.test.ts :: logWarnings > deprecation warnings > continues emitting ordinary warnings on every call
		{name: "OrdinaryWarningsRepeat", calls: []LogWarningsOptions{
			{Warnings: []types.Warning{deprecated, other("Repeated warning.")}},
			{Warnings: []types.Warning{deprecated, other("Repeated warning.")}},
		}, wantLines: []string{FirstWarningInfoMessage, deprecatedLine, "AI SDK Warning: Repeated warning.", "AI SDK Warning: Repeated warning."}},
		// TS: packages/ai/src/logger/log-warnings.test.ts :: logWarnings > first-time information note > should not display the info message for empty warnings
		{name: "EmptyNoBanner", calls: []LogWarningsOptions{{Warnings: []types.Warning{}, Provider: "a", Model: "b"}}},
		// TS: packages/ai/src/logger/log-warnings.test.ts :: logWarnings > first-time information note > should not display information note when using custom logger
		{name: "CustomNoBanner", custom: true, calls: []LogWarningsOptions{
			{Warnings: []types.Warning{other("Message")}, Provider: "provV", Model: "modZ"},
		}, wantCustom: []LogWarningsOptions{
			{Warnings: []types.Warning{other("Message")}, Provider: "provV", Model: "modZ"},
		}},
		// TS: packages/ai/src/logger/log-warnings.test.ts :: logWarnings > first-time information note > should not display information note when AI_SDK_LOG_WARNINGS is false
		{name: "DisabledNoBanner", disabled: true, calls: []LogWarningsOptions{
			{Warnings: []types.Warning{other("Suppressed")}, Provider: "notProv", Model: "notModel"},
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			buf := setupLogWarnings(t)
			var customCalls []LogWarningsOptions
			if tc.disabled {
				DisableLogWarnings()
			}
			if tc.custom {
				SetLogWarnings(func(options LogWarningsOptions) { customCalls = append(customCalls, options) })
			}
			for _, options := range tc.calls {
				LogWarnings(options)
			}
			if got := logLines(buf); !slices.Equal(got, tc.wantLines) {
				t.Errorf("default output = %q, want %q", got, tc.wantLines)
			}
			if !reflect.DeepEqual(customCalls, tc.wantCustom) {
				t.Errorf("custom calls = %+v, want %+v", customCalls, tc.wantCustom)
			}
		})
	}

	// TS: packages/ai/src/logger/log-warnings.test.ts :: logWarnings > when AI_SDK_LOG_WARNINGS is unset/undefined (default behavior) > should emit the information note and warning via process.emitWarning without logging to stdout
	t.Run("DefaultFirstWarning", func(t *testing.T) {
		buf := setupLogWarnings(t)
		stdout, err := os.CreateTemp(t.TempDir(), "stdout")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = stdout.Close() })
		func() {
			previous := os.Stdout
			defer func() { os.Stdout = previous }()
			os.Stdout = stdout
			LogWarnings(LogWarningsOptions{
				Warnings: []types.Warning{other("Test warning message")}, Provider: "myProvider", Model: "myModel",
			})
		}()
		info, err := stdout.Stat()
		if err != nil {
			t.Fatal(err)
		}
		if info.Size() != 0 {
			t.Errorf("default logger wrote %d bytes to stdout", info.Size())
		}
		want := []string{FirstWarningInfoMessage, "AI SDK Warning (myProvider / myModel): Test warning message"}
		if got := logLines(buf); !slices.Equal(got, want) {
			t.Errorf("default output = %q, want %q", got, want)
		}
	})

	// TS: packages/ai/src/logger/log-warnings.test.ts :: logWarnings > when AI_SDK_LOG_WARNINGS is unset/undefined (default behavior) > should only log for non-empty warnings
	t.Run("OnlyNonEmpty", func(t *testing.T) {
		buf := setupLogWarnings(t)
		LogWarnings(LogWarningsOptions{Warnings: []types.Warning{}, Provider: "err", Model: "m"})
		if buf.Len() != 0 {
			t.Fatalf("initial empty output = %q", buf.String())
		}
		LogWarnings(LogWarningsOptions{Warnings: []types.Warning{other("t1")}, Provider: "prov", Model: "mod"})
		if got := len(logLines(buf)); got != 2 {
			t.Fatalf("lines after first warning = %d, want 2", got)
		}
		LogWarnings(LogWarningsOptions{Warnings: []types.Warning{}, Provider: "prov", Model: "mod"})
		if got := len(logLines(buf)); got != 2 {
			t.Fatalf("lines after second empty call = %d, want 2", got)
		}
		LogWarnings(LogWarningsOptions{Warnings: []types.Warning{other("t2")}, Provider: "prov", Model: "mod"})
		if got := len(logLines(buf)); got != 3 {
			t.Fatalf("lines after second warning = %d, want 3", got)
		}
	})

	// TS: packages/ai/src/logger/log-warnings.test.ts :: logWarnings > when AI_SDK_LOG_WARNINGS is undefined (explicitly set) > should use default behavior and emit via process.emitWarning
	t.Run("ExplicitDefault", func(t *testing.T) {
		buf := setupLogWarnings(t)
		SetLogWarnings(nil)
		LogWarnings(LogWarningsOptions{Warnings: []types.Warning{other("Test warning with undefined logger")}, Provider: "p1", Model: "m1"})
		want := []string{FirstWarningInfoMessage, "AI SDK Warning (p1 / m1): Test warning with undefined logger"}
		if got := logLines(buf); !slices.Equal(got, want) {
			t.Fatalf("default output = %q, want %q", got, want)
		}
	})

	// TS: packages/ai/src/logger/log-warnings.test.ts :: logWarnings > deprecation warnings > does not consume codes while warnings are disabled
	t.Run("DisabledDoesNotConsumeCode", func(t *testing.T) {
		buf := setupLogWarnings(t)
		options := LogWarningsOptions{Warnings: []types.Warning{deprecated}}
		DisableLogWarnings()
		LogWarnings(options)
		if buf.Len() != 0 {
			t.Fatalf("disabled output = %q", buf.String())
		}
		SetLogWarnings(nil)
		LogWarnings(options)
		if got := len(logLines(buf)); got != 2 {
			t.Fatalf("lines after enabling = %d, want 2", got)
		}
	})

	// TS: packages/ai/src/logger/log-warnings.test.ts :: logWarnings > deprecation warnings > passes every original warning to custom loggers, including after default emission
	t.Run("CustomReceivesPreviouslyEmittedWarnings", func(t *testing.T) {
		buf := setupLogWarnings(t)
		options := LogWarningsOptions{Warnings: []types.Warning{deprecated, deprecated}}
		LogWarnings(options)
		var customCalls []LogWarningsOptions
		SetLogWarnings(func(options LogWarningsOptions) { customCalls = append(customCalls, options) })
		LogWarnings(options)
		LogWarnings(options)
		if want := []LogWarningsOptions{options, options}; !reflect.DeepEqual(customCalls, want) {
			t.Errorf("custom calls = %+v, want %+v", customCalls, want)
		}
		if got := len(logLines(buf)); got != 2 {
			t.Errorf("default output has %d lines, want 2", got)
		}
	})

	// TS: packages/ai/src/logger/log-warnings.test.ts :: logWarnings > deprecation warnings > does not consume codes while using a custom logger
	t.Run("CustomDoesNotConsumeCode", func(t *testing.T) {
		buf := setupLogWarnings(t)
		options := LogWarningsOptions{Warnings: []types.Warning{deprecated}}
		SetLogWarnings(func(LogWarningsOptions) {})
		LogWarnings(options)
		if buf.Len() != 0 {
			t.Fatalf("default output while custom logger active = %q", buf.String())
		}
		SetLogWarnings(nil)
		LogWarnings(options)
		if got := len(logLines(buf)); got != 2 {
			t.Fatalf("lines after restoring default = %d, want 2", got)
		}
	})

	// TS: packages/ai/src/logger/log-warnings.test.ts :: logWarnings > deprecation warnings > clears deduplication state when resetting the logger for tests
	t.Run("ResetClearsCodes", func(t *testing.T) {
		buf := setupLogWarnings(t)
		options := LogWarningsOptions{Warnings: []types.Warning{deprecated}}
		LogWarnings(options)
		resetLogWarningsState(buf)
		LogWarnings(options)
		if got := len(logLines(buf)); got != 4 {
			t.Fatalf("lines after reset = %d, want 4", got)
		}
	})

	// TS: packages/ai/src/logger/log-warnings.test.ts :: logWarnings > first-time information note > should display informational note only on first real call
	t.Run("BannerOnlyOnFirstRealCall", func(t *testing.T) {
		buf := setupLogWarnings(t)
		for range 2 {
			LogWarnings(LogWarningsOptions{Warnings: []types.Warning{}, Provider: "a", Model: "b"})
			if buf.Len() != 0 {
				t.Fatalf("empty output = %q", buf.String())
			}
		}
		for i, message := range []string{"foo", "bar"} {
			LogWarnings(LogWarningsOptions{Warnings: []types.Warning{other(message)}, Provider: "abc", Model: "bbb"})
			if got, want := len(logLines(buf)), i+2; got != want {
				t.Fatalf("lines after %q = %d, want %d", message, got, want)
			}
		}
	})
}

// TS: packages/ai/src/logger/deprecations.test.ts :: getDeprecationCode > keeps the registered code for %s
func TestTSPortCodexSmallRegisteredDeprecationCodes(t *testing.T) {
	for _, tc := range []struct{ setting, code string }{
		{"generateObject", "AISDK_DEP_GENERATE_OBJECT"},
		{"streamObject", "AISDK_DEP_STREAM_OBJECT"},
		{"experimental_generateSpeech", "AISDK_DEP_EXPERIMENTAL_GENERATE_SPEECH"},
		{"experimental_transcribe", "AISDK_DEP_EXPERIMENTAL_TRANSCRIBE"},
		{"experimental_streamTranscribe", "AISDK_DEP_EXPERIMENTAL_STREAM_TRANSCRIBE"},
		{"experimental_streamTranslate", "AISDK_DEP_EXPERIMENTAL_STREAM_TRANSLATE"},
		{`"image" content part`, "AISDK_DEP_IMAGE_CONTENT_PART"},
		{"rawInput in output-error UI message parts", "AISDK_DEP_UI_MESSAGE_RAW_INPUT"},
		{`"tool-result" content of type "file-data"`, "AISDK_DEP_TOOL_RESULT_FILE_DATA"},
		{`"tool-result" content of type "file-url"`, "AISDK_DEP_TOOL_RESULT_FILE_URL"},
		{`"tool-result" content of type "file-id"`, "AISDK_DEP_TOOL_RESULT_FILE_ID"},
		{`"tool-result" content of type "file-reference"`, "AISDK_DEP_TOOL_RESULT_FILE_REFERENCE"},
		{`"tool-result" content of type "image-data"`, "AISDK_DEP_TOOL_RESULT_IMAGE_DATA"},
		{`"tool-result" content of type "image-url"`, "AISDK_DEP_TOOL_RESULT_IMAGE_URL"},
		{`"tool-result" content of type "image-file-id"`, "AISDK_DEP_TOOL_RESULT_IMAGE_FILE_ID"},
		{`"tool-result" content of type "image-file-reference"`, "AISDK_DEP_TOOL_RESULT_IMAGE_FILE_REFERENCE"},
	} {
		if got := GetDeprecationCode(tc.setting, ""); got != tc.code {
			t.Errorf("code for %q = %q, want %q", tc.setting, got, tc.code)
		}
	}
}

// TS: packages/ai/src/logger/deprecations.test.ts :: getDeprecationCode > scopes provider warnings separately from built-in deprecations
func TestTSPortCodexSmallProviderDeprecationCode(t *testing.T) {
	const want = "AISDK_DEP_PROVIDER_test__generateObject"
	if got := GetDeprecationCode("generateObject", "test"); got != want {
		t.Fatalf("provider code = %q, want %q", got, want)
	}
}

// TS: packages/ai/src/logger/deprecations.test.ts :: getDeprecationCode > does not collapse punctuation, case, Unicode, or provider boundaries
func TestTSPortCodexSmallDistinctDeprecationCodes(t *testing.T) {
	inputs := []struct{ setting, provider string }{
		{"old-key", "test"}, {"old_key", "test"}, {"old_002Dkey", "test"}, {"Old-key", "test"},
		{"old-key", "other"}, {"old-key", ""}, {"key", "test__old"}, {"old__key", "test"},
		{"😀", ""}, {"😁", ""}, {"\uFFFD", ""}, {"toString", ""},
	}
	// A standalone UTF-16 high surrogate decodes to U+FFFD in Go.
	seen := make(map[string]bool, len(inputs))
	valid := regexp.MustCompile(`^[a-zA-Z0-9_]+$`)
	for _, input := range inputs {
		code := GetDeprecationCode(input.setting, input.provider)
		if seen[code] || !valid.MatchString(code) {
			t.Errorf("code for %+v is duplicate or malformed: %q", input, code)
		}
		seen[code] = true
		if again := GetDeprecationCode(input.setting, input.provider); again != code {
			t.Errorf("code for %+v changed from %q to %q", input, code, again)
		}
	}
	if got := GetDeprecationCode(inputs[0].setting, inputs[0].provider); got != "AISDK_DEP_PROVIDER_test__old_002Dkey" {
		t.Errorf("first code = %q", got)
	}
}
