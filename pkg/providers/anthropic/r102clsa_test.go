package anthropic

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// r102clsaBody makes one DoGenerate call with providerOptions["anthropic"] =
// value (nothing when value is the r102clsaAbsent sentinel) and returns the
// request body.
type r102clsaAbsentT struct{}

var r102clsaAbsent = r102clsaAbsentT{}

func r102clsaCall(t *testing.T, value interface{}) (map[string]interface{}, error) {
	t.Helper()
	return r102clsaCallTools(t, value, nil)
}

func r102clsaCallTools(t *testing.T, value interface{}, tools []types.Tool) (map[string]interface{}, error) {
	t.Helper()
	var body map[string]interface{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewDecoder(r.Body).Decode(&body)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"msg_1","type":"message","role":"assistant","model":"claude-sonnet-4-5","content":[{"type":"text","text":"ok"}],"stop_reason":"end_turn","stop_sequence":null,"usage":{"input_tokens":1,"output_tokens":1}}`))
	}))
	defer srv.Close()
	m, err := New(Config{APIKey: "k", BaseURL: srv.URL}).LanguageModel("claude-sonnet-4-5")
	if err != nil {
		t.Fatal(err)
	}
	opts := &provider.GenerateOptions{Prompt: types.Prompt{Text: "hi"}, Tools: tools}
	if value != r102clsaAbsent {
		opts.ProviderOptions = map[string]interface{}{"anthropic": value}
	}
	_, err = m.DoGenerate(context.Background(), opts)
	return body, err
}

// Class A: a typed nil pointer, a nil map and a nil slice are absent.
func TestR102clsaNilOptionsAreAbsent(t *testing.T) {
	want, err := r102clsaCall(t, r102clsaAbsent)
	if err != nil {
		t.Fatal(err)
	}
	for name, v := range map[string]interface{}{
		"typed nil ptr": (*ModelOptions)(nil),
		"nil map":       map[string]interface{}(nil),
		"nil str map":   map[string]string(nil),
		"nil slice":     []string(nil),
		"zero ptr":      &ModelOptions{},
		"zero struct":   ModelOptions{},
	} {
		got, err := r102clsaCall(t, v)
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("%s: body %v, want %v", name, got, want)
		}
	}
}

// Class B: zod strips a key that is not exactly a schema key, at every depth.
func TestR102clsaKeysAreCaseSensitive(t *testing.T) {
	body, err := r102clsaCall(t, map[string]interface{}{
		"Thinking": map[string]interface{}{"type": "enabled", "budgetTokens": 2000},
		"Metadata": map[string]interface{}{"userId": "u"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := body["thinking"]; ok {
		t.Errorf("Thinking reached the wire: %v", body["thinking"])
	}
	if _, ok := body["metadata"]; ok {
		t.Errorf("Metadata reached the wire: %v", body["metadata"])
	}
	body, err = r102clsaCall(t, map[string]interface{}{
		"thinking": map[string]interface{}{"type": "enabled", "BudgetTokens": 2000},
	})
	if err != nil {
		t.Fatal(err)
	}
	if th, _ := body["thinking"].(map[string]interface{}); th == nil || th["budget_tokens"] != nil && th["budget_tokens"] == float64(2000) {
		t.Errorf("nested BudgetTokens reached the wire: %v", body["thinking"])
	}
}

// Class C: the typed struct and the equivalent map give the same request.
func TestR102clsaTypedStructEqualsMap(t *testing.T) {
	budget := 2048
	typed, err := r102clsaCall(t, &ModelOptions{Thinking: &ThinkingConfig{Type: "enabled", BudgetTokens: &budget}, Metadata: &Metadata{UserID: "u1"}})
	if err != nil {
		t.Fatal(err)
	}
	mapped, err := r102clsaCall(t, map[string]interface{}{
		"thinking": map[string]interface{}{"type": "enabled", "budgetTokens": 2048},
		"metadata": map[string]interface{}{"userId": "u1"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(typed, mapped) || typed["thinking"] == nil || typed["metadata"] == nil {
		t.Fatalf("typed %v\nmap   %v", typed, mapped)
	}
	// Same validation errors.
	_, typedErr := r102clsaCall(t, &ModelOptions{ServiceTier: "bogus"})
	_, mapErr := r102clsaCall(t, map[string]interface{}{"serviceTier": "bogus"})
	if typedErr == nil || mapErr == nil || typedErr.Error() != mapErr.Error() {
		t.Fatalf("typed %v, map %v", typedErr, mapErr)
	}
}

// Class B inside the contextManagement edits (own UnmarshalJSON).
func TestR102clsaContextManagementEditKeysAreCaseSensitive(t *testing.T) {
	edit := func(key string) map[string]interface{} {
		body, err := r102clsaCall(t, map[string]interface{}{"contextManagement": map[string]interface{}{"edits": []interface{}{
			map[string]interface{}{"type": "clear_tool_uses_20250919", key: map[string]interface{}{"type": "input_tokens", "value": 1000}},
		}}})
		if err != nil {
			t.Fatal(err)
		}
		cm, _ := body["context_management"].(map[string]interface{})
		edits, _ := cm["edits"].([]interface{})
		if len(edits) != 1 {
			t.Fatalf("body = %v", body)
		}
		return edits[0].(map[string]interface{})
	}
	if _, ok := edit("trigger")["trigger"]; !ok {
		t.Fatal("exact key lost")
	}
	if got := edit("Trigger"); got["trigger"] != nil {
		t.Fatalf("Trigger reached the wire: %v", got)
	}
}

func r102clsaTool(options interface{}) []types.Tool {
	return []types.Tool{{
		Name: "lookup", Description: "d",
		Parameters:      map[string]interface{}{"type": "object", "properties": map[string]interface{}{}},
		ProviderOptions: options,
	}}
}

// Class A for tool options: a typed nil pointer or nil map is absent.
func TestR102clsaNilToolOptionsAreAbsent(t *testing.T) {
	want, err := r102clsaCallTools(t, r102clsaAbsent, r102clsaTool(nil))
	if err != nil {
		t.Fatal(err)
	}
	for name, v := range map[string]interface{}{
		"typed nil ptr": (*ToolOptions)(nil),
		"nil map":       map[string]interface{}(nil),
		"nil str map":   map[string]string(nil),
		"zero ptr":      &ToolOptions{},
		"nested nil":    map[string]interface{}{"anthropic": (*ToolOptions)(nil)},
	} {
		got, err := r102clsaCallTools(t, r102clsaAbsent, r102clsaTool(v))
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		if !reflect.DeepEqual(got["tools"], want["tools"]) {
			t.Errorf("%s: tools %v, want %v", name, got["tools"], want["tools"])
		}
	}
}

// Class C for tool options: the typed struct and the map give the same tool.
func TestR102clsaTypedToolOptionsEqualMap(t *testing.T) {
	yes := true
	typed, err := r102clsaCallTools(t, r102clsaAbsent, r102clsaTool(&ToolOptions{DeferLoading: &yes, EagerInputStreaming: &yes, AllowedCallers: []string{"direct"}, CacheControl: &CacheControl{Type: "ephemeral", TTL: "1h"}}))
	if err != nil {
		t.Fatal(err)
	}
	mapped, err := r102clsaCallTools(t, r102clsaAbsent, r102clsaTool(map[string]interface{}{"anthropic": map[string]interface{}{"deferLoading": true, "eagerInputStreaming": true, "allowedCallers": []string{"direct"}, "cacheControl": map[string]interface{}{"type": "ephemeral", "ttl": "1h"}}}))
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(typed["tools"], mapped["tools"]) {
		t.Fatalf("typed %v\nmap   %v", typed["tools"], mapped["tools"])
	}
	tl, _ := typed["tools"].([]interface{})
	if len(tl) != 1 || tl[0].(map[string]interface{})["defer_loading"] != true || tl[0].(map[string]interface{})["cache_control"] == nil {
		t.Fatalf("typed options ignored: %v", typed["tools"])
	}
	// A typed struct nested under the "anthropic" key is read like the map.
	nested, err := r102clsaCallTools(t, r102clsaAbsent, r102clsaTool(map[string]interface{}{"anthropic": &ToolOptions{DeferLoading: &yes, EagerInputStreaming: &yes, AllowedCallers: []string{"direct"}, CacheControl: &CacheControl{Type: "ephemeral", TTL: "1h"}}}))
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(nested["tools"], mapped["tools"]) {
		t.Fatalf("nested typed %v\nmap   %v", nested["tools"], mapped["tools"])
	}
}

// Class C for the other typed option fields: every typed field reaches the
// wire exactly as its map twin does.
func TestR102clsaTypedModelOptionsKitchenSink(t *testing.T) {
	yes, tokens, rem := true, 4096, 100
	typed := &ModelOptions{
		DisableParallelToolUse: &yes,
		Effort:                 "high",
		ServiceTier:            "auto",
		InferenceGeo:           "us",
		AnthropicBeta:          []string{"x-beta-1"},
		MCPServers: []MCPServerConfig{{Type: "url", Name: "n", URL: "https://m", AuthorizationToken: "tok",
			ToolConfiguration: &MCPToolConfiguration{AllowedTools: []string{"a"}, Enabled: &yes}}},
		Container:    &ContainerConfig{ID: "c1", Skills: []ContainerSkill{{Type: "anthropic", SkillID: "pdf", Version: "1"}}},
		TaskBudget:   &TaskBudget{Type: "tokens", Total: 30000, Remaining: &rem},
		Fallbacks:    []FallbackConfig{{Model: "claude-sonnet-4-5", MaxTokens: &tokens}},
		Metadata:     &Metadata{UserID: "u"},
		CacheControl: &CacheControlOption{Type: "ephemeral", TTL: "5m"},
	}
	mapped := map[string]interface{}{
		"disableParallelToolUse": true,
		"effort":                 "high",
		"serviceTier":            "auto",
		"inferenceGeo":           "us",
		"anthropicBeta":          []string{"x-beta-1"},
		"mcpServers": []map[string]interface{}{{"type": "url", "name": "n", "url": "https://m", "authorizationToken": "tok",
			"toolConfiguration": map[string]interface{}{"allowedTools": []string{"a"}, "enabled": true}}},
		"container":    map[string]interface{}{"id": "c1", "skills": []map[string]interface{}{{"type": "anthropic", "skillId": "pdf", "version": "1"}}},
		"taskBudget":   map[string]interface{}{"type": "tokens", "total": 30000, "remaining": 100},
		"fallbacks":    []map[string]interface{}{{"model": "claude-sonnet-4-5", "max_tokens": 4096}},
		"metadata":     map[string]interface{}{"userId": "u"},
		"cacheControl": map[string]interface{}{"type": "ephemeral", "ttl": "5m"},
	}
	tb, terr := r102clsaCall(t, typed)
	mb, merr := r102clsaCall(t, mapped)
	if terr != nil || merr != nil {
		t.Fatalf("typed %v, map %v", terr, merr)
	}
	if !reflect.DeepEqual(tb, mb) {
		t.Fatalf("typed %v\nmap   %v", tb, mb)
	}
	for _, k := range []string{"mcp_servers", "container", "output_config", "metadata", "service_tier", "inference_geo"} {
		if tb[k] == nil {
			t.Errorf("%s missing from %v", k, tb)
		}
	}
}
