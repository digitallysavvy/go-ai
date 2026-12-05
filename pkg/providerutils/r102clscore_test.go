package providerutils

import (
	"reflect"
	"testing"
)

type r102clscoreInner struct {
	Mode *string `json:"mode"`
}

type r102clscoreEmbedded struct {
	Extra *int `json:"extra"`
}

type r102clscoreOpts struct {
	r102clscoreEmbedded
	Seed    *int              `json:"seed"`
	Tags    []string          `json:"tags"`
	Labels  map[string]string `json:"labels"`
	Inner   *r102clscoreInner `json:"inner"`
	Nested  r102clscoreInner  `json:"nested"`
	Untag   *string
	Omitted *string `json:"omitted,omitempty"`
}

var r102clscoreSchema = OptionSchema{
	"seed":   OptNumber,
	"tags":   OptArray(OptString, 0, -1),
	"labels": OptRecord(nil, OptString),
	"inner":  OptObject(OptionSchema{"mode": OptString}),
	"nested": OptObject(OptionSchema{"mode": OptString}),
	"extra":  OptNumber,
	"Untag":  OptString,
}

func TestR102clscoreTypedNilIsAbsent(t *testing.T) {
	var nilPtr *r102clscoreOpts
	var nilMap map[string]interface{}
	var nilSlice []string
	var nilFlat *int
	cases := map[string]interface{}{
		"nil pointer":        nilPtr,
		"nil map":            nilMap,
		"nil slice":          nilSlice,
		"nil typed map":      map[string]string(nil),
		"nil *map in iface":  (*map[string]interface{})(nil),
		"nil func":           (func())(nil),
		"nil pointer to int": nilFlat,
	}
	for name, v := range cases {
		got, err := ParseProviderOptions("p", map[string]interface{}{"p": v}, r102clscoreSchema)
		if err != nil || got != nil {
			t.Fatalf("%s: got %v, %v; want absent", name, got, err)
		}
		if err := ValidateMapProviderOptions("p", map[string]interface{}{"p": v}, r102clscoreSchema); err != nil {
			t.Fatalf("%s: ValidateMapProviderOptions: %v", name, err)
		}
		if _, ok := NormalizeProviderOptionsObject(v); ok {
			t.Fatalf("%s: NormalizeProviderOptionsObject ok", name)
		}
	}
}

func TestR102clscoreTypedNilMembersAreAbsent(t *testing.T) {
	var nilInt *int
	var nilSlice []string
	var nilMap map[string]string
	var nilInner *r102clscoreInner
	members := map[string]interface{}{"seed": nilInt, "tags": nilSlice, "labels": nilMap, "inner": nilInner}
	got, err := ParseProviderOptions("p", map[string]interface{}{"p": members}, r102clscoreSchema)
	if err != nil {
		t.Fatalf("typed nil members rejected: %v", err)
	}
	if len(got) != 0 {
		t.Fatalf("typed nil members kept: %v", got)
	}
	if err := ValidateMapProviderOptions("p", map[string]interface{}{"p": members}, r102clscoreSchema); err != nil {
		t.Fatalf("ValidateMapProviderOptions typed nil members: %v", err)
	}
	norm := NormalizeOptionsJSON(map[string]interface{}{"p": members, "q": nilInt})
	if !reflect.DeepEqual(norm, map[string]interface{}{"p": map[string]interface{}{}}) {
		t.Fatalf("NormalizeOptionsJSON = %#v", norm)
	}
	// An untyped nil is an explicit null: still rejected by a non-nullable member.
	if _, err := ParseProviderOptions("p", map[string]interface{}{"p": map[string]interface{}{"seed": nil}}, r102clscoreSchema); err == nil {
		t.Fatal("explicit null accepted")
	}
}

func TestR102clscoreTypedStructNilFieldsAreAbsent(t *testing.T) {
	// A pointer to a zero struct: every pointer, map and slice field is nil
	// (unset) and must not become a JSON null that the schema rejects.
	for name, v := range map[string]interface{}{"pointer": &r102clscoreOpts{}, "value": r102clscoreOpts{}} {
		got, err := ParseProviderOptions("p", map[string]interface{}{"p": v}, r102clscoreSchema)
		if err != nil {
			t.Fatalf("%s: zero struct rejected: %v", name, err)
		}
		if _, has := got["seed"]; has {
			t.Fatalf("%s: nil seed kept: %v", name, got)
		}
		if nested, _ := got["nested"].(map[string]interface{}); len(nested) != 0 {
			t.Fatalf("%s: nested nil field kept: %v", name, got)
		}
		norm, ok := NormalizeProviderOptionsObject(v)
		if !ok || !reflect.DeepEqual(norm, map[string]interface{}{"nested": map[string]interface{}{}}) {
			t.Fatalf("%s: NormalizeProviderOptionsObject = %#v, %v", name, norm, ok)
		}
	}
	seed := 7
	mode := "m"
	typed := &r102clscoreOpts{Seed: &seed, Inner: &r102clscoreInner{Mode: &mode}}
	got, err := ParseProviderOptions("p", map[string]interface{}{"p": typed}, r102clscoreSchema)
	if err != nil || got["seed"] != float64(7) {
		t.Fatalf("typed struct: %v, %v", got, err)
	}
	// The typed struct and the equivalent map validate and read the same.
	asMap := map[string]interface{}{"seed": 7, "inner": map[string]interface{}{"mode": "m"}, "nested": map[string]interface{}{}}
	if want := NormalizeOptionsJSON(map[string]interface{}{"v": asMap})["v"]; !reflect.DeepEqual(NormalizeOptionsJSON(map[string]interface{}{"v": typed})["v"], want) {
		t.Fatalf("typed %#v != map %#v", NormalizeOptionsJSON(map[string]interface{}{"v": typed})["v"], want)
	}
	badTyped := &r102clscoreOpts{Tags: []string{"a"}, Untag: new(string)}
	if _, err := ParseProviderOptions("p", map[string]interface{}{"p": badTyped}, r102clscoreSchema); err != nil {
		t.Fatalf("valid typed struct rejected: %v", err)
	}
	bad := map[string]interface{}{"seed": "x"}
	badTypedSeed := map[string]interface{}{"p": &struct {
		Seed string `json:"seed"`
	}{"x"}}
	_, errMap := ParseProviderOptions("p", map[string]interface{}{"p": bad}, r102clscoreSchema)
	_, errTyped := ParseProviderOptions("p", badTypedSeed, r102clscoreSchema)
	if errMap == nil || errTyped == nil || errMap.Error() != errTyped.Error() {
		t.Fatalf("validation differs: map %v, typed %v", errMap, errTyped)
	}
}

func TestR102clscoreKeysMatchExactly(t *testing.T) {
	schema := OptionSchema{"seed": OptNumber, "temperature": OptNumber}
	// zod matches keys exactly: "Seed" / "TEMPERATURE" are unknown keys (stripped),
	// so their wrong types are not validated and never read as "seed".
	opts := map[string]interface{}{"Seed": "not a number", "TEMPERATURE": "hot"}
	got, err := ParseProviderOptions("p", map[string]interface{}{"p": opts}, schema)
	if err != nil {
		t.Fatalf("differently-cased keys validated: %v", err)
	}
	if _, has := got["seed"]; has {
		t.Fatalf("Seed read as seed: %v", got)
	}
	// The exact key is validated even when a differently-cased twin is valid.
	if _, err := ParseProviderOptions("p", map[string]interface{}{"p": map[string]interface{}{"seed": "x", "Seed": 2}}, schema); err == nil {
		t.Fatal("exact key seed not validated")
	}
	// Duplicate keys differing by case: the exact key alone decides.
	dup := map[string]interface{}{"seed": 1, "Seed": 2, "SEED": "x"}
	got, err = ParseProviderOptions("p", map[string]interface{}{"p": dup}, schema)
	if err != nil || got["seed"] != 1 {
		t.Fatalf("duplicate case keys: %v, %v", got, err)
	}
	// A typed struct round-trips with exact tag names and survives the
	// normalization without re-matching case-insensitively.
	type typed struct {
		Seed *int `json:"seed"`
	}
	n := 3
	norm := NormalizeOptionsJSON(map[string]interface{}{"p": typed{Seed: &n}, "Seed": 9})
	if m := norm["p"].(map[string]interface{}); m["seed"] != float64(3) || len(m) != 1 || norm["Seed"] != float64(9) {
		t.Fatalf("normalized = %#v", norm)
	}
	// Option readers look keys up exactly.
	if _, ok := OpenAICompatibleStringOption(map[string]interface{}{"User": "u"}, "user"); ok {
		t.Fatal("User read as user")
	}
	if _, ok := OpenAICompatibleReasoningEffortOption(map[string]interface{}{"ReasoningEffort": "high"}); ok {
		t.Fatal("ReasoningEffort read as reasoningEffort")
	}
}

func TestR102clscoreReasoningEffortTypedNil(t *testing.T) {
	var nilStr *string
	opts := NormalizeOptionsJSON(map[string]interface{}{"reasoningEffort": nilStr})
	if _, ok := OpenAICompatibleReasoningEffortOption(opts); ok {
		t.Fatalf("typed nil reasoningEffort sent: %#v", opts)
	}
	opts = NormalizeOptionsJSON(map[string]interface{}{"reasoningEffort": nil})
	if v, ok := OpenAICompatibleReasoningEffortOption(opts); !ok || v != nil {
		t.Fatalf("explicit null reasoningEffort lost: %#v", opts)
	}
	resolved, _ := ResolveOpenAICompatibleProviderOptions("p", map[string]interface{}{"p": (*r102clscoreOpts)(nil), "openaiCompatible": map[string]string(nil)})
	if len(resolved) != 0 {
		t.Fatalf("resolved = %v", resolved)
	}
}

func TestR102clscoreResolveTypedNilNoWarning(t *testing.T) {
	var nilPtr *r102clscoreOpts
	opts := map[string]interface{}{"openai-compatible": nilPtr, "my-prov": []string(nil), "myProv": map[string]string(nil)}
	resolved, warnings := ResolveOpenAICompatibleProviderOptions("my-prov", opts)
	if len(resolved) != 0 || len(warnings) != 0 {
		t.Fatalf("resolved %v, warnings %v", resolved, warnings)
	}
	if got := ResolveOpenAICompatibleMetadataKey("my-prov", opts); got != "my-prov" {
		t.Fatalf("metadata key = %q", got)
	}
	_, warnings = ResolveOpenAICompatibleProviderOptions("my-prov", map[string]interface{}{"my-prov": map[string]interface{}{"a": 1}})
	if len(warnings) != 1 {
		t.Fatalf("present key lost its warning: %v", warnings)
	}
}
