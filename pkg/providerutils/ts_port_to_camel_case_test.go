package providerutils_test

import (
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/providerutils"
)

// Ports of openai-compatible utils/to-camel-case.test.ts. Go names:
// toCamelCase is ToOpenAICompatibleCamelCase, resolveProviderOptionsKey is
// ResolveOpenAICompatibleMetadataKey, and warnIfDeprecatedProviderOptionsKey
// is the deprecation warning ResolveOpenAICompatibleProviderOptions returns
// for the raw key (TS pushes into the caller's array; Go returns the slice).

func tsPortCamelCase(t *testing.T, in, want string) {
	t.Helper()
	if got := providerutils.ToOpenAICompatibleCamelCase(in); got != want {
		t.Fatalf("ToOpenAICompatibleCamelCase(%q) = %q, want %q", in, got, want)
	}
}

// TS: packages/openai-compatible/src/utils/to-camel-case.test.ts :: toCamelCase > should convert hyphenated names to camelCase
func TestTSPortToCamelCaseHyphenated(t *testing.T) {
	tsPortCamelCase(t, "provider-name", "providerName")
}

// TS: packages/openai-compatible/src/utils/to-camel-case.test.ts :: toCamelCase > should convert underscored names to camelCase
func TestTSPortToCamelCaseUnderscored(t *testing.T) {
	tsPortCamelCase(t, "provider_name", "providerName")
}

// TS: packages/openai-compatible/src/utils/to-camel-case.test.ts :: toCamelCase > should handle multiple separators
func TestTSPortToCamelCaseMultipleSeparators(t *testing.T) {
	tsPortCamelCase(t, "my-provider-name", "myProviderName")
}

// TS: packages/openai-compatible/src/utils/to-camel-case.test.ts :: toCamelCase > should return the same string when already camelCase
func TestTSPortToCamelCaseAlreadyCamelCase(t *testing.T) {
	tsPortCamelCase(t, "providerName", "providerName")
}

// TS: packages/openai-compatible/src/utils/to-camel-case.test.ts :: toCamelCase > should return the same string when no separators
func TestTSPortToCamelCaseNoSeparators(t *testing.T) { tsPortCamelCase(t, "openai", "openai") }

// TS: packages/openai-compatible/src/utils/to-camel-case.test.ts :: toCamelCase > should handle empty string
func TestTSPortToCamelCaseEmptyString(t *testing.T) { tsPortCamelCase(t, "", "") }

func tsPortOptionsKey(t *testing.T, raw string, po map[string]interface{}, want string) {
	t.Helper()
	if got := providerutils.ResolveOpenAICompatibleMetadataKey(raw, po); got != want {
		t.Fatalf("ResolveOpenAICompatibleMetadataKey(%q, %v) = %q, want %q", raw, po, got, want)
	}
}

// TS: packages/openai-compatible/src/utils/to-camel-case.test.ts :: resolveProviderOptionsKey > should return camelCase key when camelCase options are present
func TestTSPortResolveProviderOptionsKeyCamelPresent(t *testing.T) {
	tsPortOptionsKey(t, "provider-name", map[string]interface{}{"providerName": map[string]interface{}{"someOption": "value"}}, "providerName")
}

// TS: packages/openai-compatible/src/utils/to-camel-case.test.ts :: resolveProviderOptionsKey > should return raw key when only raw options are present
func TestTSPortResolveProviderOptionsKeyRawOnly(t *testing.T) {
	tsPortOptionsKey(t, "provider-name", map[string]interface{}{"provider-name": map[string]interface{}{"someOption": "value"}}, "provider-name")
}

// TS: packages/openai-compatible/src/utils/to-camel-case.test.ts :: resolveProviderOptionsKey > should return camelCase key when both are present
func TestTSPortResolveProviderOptionsKeyBoth(t *testing.T) {
	tsPortOptionsKey(t, "provider-name", map[string]interface{}{
		"provider-name": map[string]interface{}{"a": 1},
		"providerName":  map[string]interface{}{"b": 2},
	}, "providerName")
}

// TS: packages/openai-compatible/src/utils/to-camel-case.test.ts :: resolveProviderOptionsKey > should return raw key when no options are present
func TestTSPortResolveProviderOptionsKeyNoOptions(t *testing.T) {
	tsPortOptionsKey(t, "provider-name", map[string]interface{}{}, "provider-name")
}

// TS: packages/openai-compatible/src/utils/to-camel-case.test.ts :: resolveProviderOptionsKey > should return raw key when providerOptions is undefined
func TestTSPortResolveProviderOptionsKeyUndefined(t *testing.T) {
	tsPortOptionsKey(t, "provider-name", nil, "provider-name")
}

// TS: packages/openai-compatible/src/utils/to-camel-case.test.ts :: resolveProviderOptionsKey > should return raw key when name has no separators
func TestTSPortResolveProviderOptionsKeyNoSeparators(t *testing.T) {
	tsPortOptionsKey(t, "openai", map[string]interface{}{"openai": map[string]interface{}{"a": 1}}, "openai")
}

// TS: packages/openai-compatible/src/utils/to-camel-case.test.ts :: warnIfDeprecatedProviderOptionsKey > should push a deprecated warning when raw key is used and differs from camelCase
func TestTSPortWarnIfDeprecatedProviderOptionsKeyRawKey(t *testing.T) {
	_, warnings := providerutils.ResolveOpenAICompatibleProviderOptions("black-forest-labs", map[string]interface{}{"black-forest-labs": map[string]interface{}{"style": "hd"}})
	if len(warnings) != 1 || warnings[0].Type != "deprecated" || warnings[0].Setting != "providerOptions key 'black-forest-labs'" || warnings[0].Message != "Use 'blackForestLabs' instead." {
		t.Fatalf("warnings = %+v", warnings)
	}
}

func tsPortNoDeprecatedWarning(t *testing.T, raw string, po map[string]interface{}) {
	t.Helper()
	if _, warnings := providerutils.ResolveOpenAICompatibleProviderOptions(raw, po); len(warnings) != 0 {
		t.Fatalf("warnings = %+v, want none", warnings)
	}
}

// TS: packages/openai-compatible/src/utils/to-camel-case.test.ts :: warnIfDeprecatedProviderOptionsKey > should not push a warning when only camelCase key is used
func TestTSPortWarnIfDeprecatedProviderOptionsKeyCamelOnly(t *testing.T) {
	tsPortNoDeprecatedWarning(t, "black-forest-labs", map[string]interface{}{"blackForestLabs": map[string]interface{}{"style": "hd"}})
}

// TS: packages/openai-compatible/src/utils/to-camel-case.test.ts :: warnIfDeprecatedProviderOptionsKey > should not push a warning when raw name is already camelCase
func TestTSPortWarnIfDeprecatedProviderOptionsKeyAlreadyCamel(t *testing.T) {
	tsPortNoDeprecatedWarning(t, "openai", map[string]interface{}{"openai": map[string]interface{}{"user": "test"}})
}

// TS: packages/openai-compatible/src/utils/to-camel-case.test.ts :: warnIfDeprecatedProviderOptionsKey > should not push a warning when raw key is not present in providerOptions
func TestTSPortWarnIfDeprecatedProviderOptionsKeyAbsent(t *testing.T) {
	tsPortNoDeprecatedWarning(t, "black-forest-labs", map[string]interface{}{})
}

// TS: packages/openai-compatible/src/utils/to-camel-case.test.ts :: warnIfDeprecatedProviderOptionsKey > should not push a warning when providerOptions is undefined
func TestTSPortWarnIfDeprecatedProviderOptionsKeyUndefined(t *testing.T) {
	tsPortNoDeprecatedWarning(t, "black-forest-labs", nil)
}
