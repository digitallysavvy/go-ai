package telemetry

import (
	"fmt"
	"os"
	"reflect"
	"sort"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// Enumerates every field reachable from the event types, that is json:"-" or
// unexported, with a type that can hold caller data, and whether the field
// name dispatch of redactStructValue covers it.
func TestR116verifyredactnormalEnumHidden(t *testing.T) {
	roots := []interface{}{
		DecideStartEvent{}, DecideEndEvent{}, DecisionModelCallStartEvent{}, DecisionModelCallEndEvent{},
		EvaluateStartEvent{}, EvaluateEndEvent{}, EvaluationModelCallStartEvent{}, EvaluationModelCallEndEvent{},
		ExtractStartEvent{}, ExtractEndEvent{}, ExtractionModelCallStartEvent{}, ExtractionModelCallEndEvent{},
		TelemetryStartEvent{}, TelemetryStepStartEvent{}, LanguageModelCallStartEvent{}, LanguageModelCallEndEvent{},
		EmbeddingModelCallStartEvent{}, EmbeddingModelCallEndEvent{}, RerankingModelCallStartEvent{}, RerankingModelCallEndEvent{},
		TelemetryToolCallStartEvent{}, TelemetryToolCallFinishEvent{}, TelemetryChunkEvent{}, TelemetryStepFinishEvent{},
		TelemetryStepEndEvent{}, TelemetryFinishEvent{}, TelemetryErrorEvent{}, TelemetryAbortEvent{},
	}
	seen := map[reflect.Type]bool{}
	var out []string
	var walk func(rt reflect.Type, path string, dispatched bool)
	holds := func(rt reflect.Type) bool {
		switch rt.Kind() {
		case reflect.Interface, reflect.Map, reflect.String, reflect.Func:
			return true
		case reflect.Slice:
			return true
		}
		return rt.Kind() == reflect.Struct || rt.Kind() == reflect.Pointer
	}
	walk = func(rt reflect.Type, path string, dispatched bool) {
		for rt.Kind() == reflect.Pointer || rt.Kind() == reflect.Slice || rt.Kind() == reflect.Array || rt.Kind() == reflect.Map {
			rt = rt.Elem()
		}
		if rt.Kind() != reflect.Struct || seen[rt] {
			return
		}
		seen[rt] = true
		for i := 0; i < rt.NumField(); i++ {
			sf := rt.Field(i)
			tag := sf.Tag.Get("json")
			hidden := tag == "-" || !sf.IsExported()
			covered := dispatched
			switch sf.Name {
			case "Tools", "StepTools", "Request", "Response", "FinalResponse", "ProviderOptions", "Headers", "RequestHeaders", "ResponseHeaders", "Steps", "FinalStep":
				covered = true
			}
			p := path + "." + sf.Name
			if hidden && holds(sf.Type) && (sf.Type.Kind() != reflect.Func) {
				out = append(out, fmt.Sprintf("%-70s %-40s covered=%v tag=%q", p, sf.Type, covered, tag))
			}
			walk(sf.Type, p, covered)
		}
	}
	for _, r := range roots {
		rt := reflect.TypeOf(r)
		walk(rt, rt.Name(), false)
	}
	_ = types.Tool{}
	sort.Strings(out)
	if p := os.Getenv("R116_ENUM_OUT"); p != "" {
		_ = os.WriteFile(p, []byte(strings.Join(out, "\n")), 0o644)
	}
	t.Logf("%d hidden fields", len(out))
}

func TestR116verifyredactnormalEnumUncovered(t *testing.T) {
	roots := []interface{}{
		DecideStartEvent{}, DecideEndEvent{}, DecisionModelCallStartEvent{}, DecisionModelCallEndEvent{},
		EvaluateStartEvent{}, EvaluateEndEvent{}, EvaluationModelCallStartEvent{}, EvaluationModelCallEndEvent{},
		ExtractStartEvent{}, ExtractEndEvent{}, ExtractionModelCallStartEvent{}, ExtractionModelCallEndEvent{},
		TelemetryStartEvent{}, TelemetryStepStartEvent{}, LanguageModelCallStartEvent{}, LanguageModelCallEndEvent{},
		EmbeddingModelCallStartEvent{}, EmbeddingModelCallEndEvent{}, RerankingModelCallStartEvent{}, RerankingModelCallEndEvent{},
		TelemetryToolCallStartEvent{}, TelemetryToolCallFinishEvent{}, TelemetryChunkEvent{}, TelemetryStepFinishEvent{},
		TelemetryStepEndEvent{}, TelemetryFinishEvent{}, TelemetryErrorEvent{}, TelemetryAbortEvent{},
	}
	covered := map[string]bool{"Tools": true, "StepTools": true, "Request": true, "Response": true, "FinalResponse": true, "ProviderOptions": true,
		"Headers": true, "RequestHeaders": true, "ResponseHeaders": true, "Steps": true, "FinalStep": true}
	toolT := reflect.TypeOf(types.Tool{})
	// interesting: type (transitively) holds a Tool, or a struct with Body / *Headers member, or a map[string][]string / map[string]string / http.Header
	var interesting func(rt reflect.Type, seen map[reflect.Type]bool) string
	interesting = func(rt reflect.Type, seen map[reflect.Type]bool) string {
		if seen[rt] {
			return ""
		}
		seen[rt] = true
		switch rt.Kind() {
		case reflect.Pointer, reflect.Slice, reflect.Array:
			return interesting(rt.Elem(), seen)
		case reflect.Map:
			if rt.Elem().Kind() == reflect.String || (rt.Elem().Kind() == reflect.Slice && rt.Elem().Elem().Kind() == reflect.String) {
				return "string map"
			}
			return interesting(rt.Elem(), seen)
		case reflect.Struct:
			if rt == toolT {
				return "Tool"
			}
			for i := 0; i < rt.NumField(); i++ {
				f := rt.Field(i)
				if f.Name == "Body" || strings.HasSuffix(f.Name, "Headers") || f.Name == "ProviderOptions" {
					return "has " + f.Name
				}
				if s := interesting(f.Type, seen); s != "" && f.IsExported() {
					return s + " via " + f.Name
				}
			}
		}
		return ""
	}
	var out []string
	seenT := map[reflect.Type]bool{}
	var walk func(rt reflect.Type, path string)
	walk = func(rt reflect.Type, path string) {
		for rt.Kind() == reflect.Pointer || rt.Kind() == reflect.Slice || rt.Kind() == reflect.Array || rt.Kind() == reflect.Map {
			rt = rt.Elem()
		}
		if rt.Kind() != reflect.Struct || seenT[rt] {
			return
		}
		seenT[rt] = true
		for i := 0; i < rt.NumField(); i++ {
			sf := rt.Field(i)
			if !sf.IsExported() {
				continue
			}
			p := path + "." + sf.Name
			if !covered[sf.Name] {
				if s := interesting(sf.Type, map[reflect.Type]bool{}); s != "" {
					out = append(out, fmt.Sprintf("%-60s %-45s %s", p, sf.Type, s))
				}
				if sf.Type.Kind() == reflect.Interface && sf.Name != "Error" {
					out = append(out, fmt.Sprintf("%-60s %-45s IFACE", p, sf.Type))
				}
			}
			if !covered[sf.Name] {
				walk(sf.Type, p)
			}
		}
	}
	for _, r := range roots {
		rt := reflect.TypeOf(r)
		walk(rt, rt.Name())
	}
	sort.Strings(out)
	if p := os.Getenv("R116_ENUM_OUT"); p != "" {
		_ = os.WriteFile(p, []byte(strings.Join(out, "\n")), 0o644)
	}
}
