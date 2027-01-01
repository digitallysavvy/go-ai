package ai

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strings"
	"testing"
	"testing/synctest"

	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/schema"
)

func TestTSPortCodexSmallSearchRanking(t *testing.T) {
	candidates, _ := searchTestCandidates(8)
	names := toolNames(candidates)
	all := make([]ToolSearchCandidate, 0, len(candidates))
	for _, name := range names {
		all = append(all, ToolSearchCandidate{Name: name, Description: "Weather forecast."})
	}

	// TS: packages/ai/src/tool-search/prepare-tool-search.test.ts :: deferred tool search > lets a custom search rank all candidates before limiting results (async: $asyncSearch, maxResults: $maxResults)
	t.Run("RankBeforeLimit", func(t *testing.T) {
		for _, limit := range []int{0, 1, 3, 8, 20} {
			t.Run(fmt.Sprintf("limit=%d", limit), func(t *testing.T) {
				rank := func(_ context.Context, query string, got []ToolSearchCandidate) ([]string, error) {
					if query != "meteorology" || !slices.Equal(got, all) {
						t.Errorf("callback input = %q %+v, want meteorology %+v", query, got, all)
					}
					ranking := slices.Clone(names)
					slices.Reverse(ranking)
					return ranking, nil
				}
				registry := append([]types.Tool{ToolSearch(ToolSearchConfig{Name: "search", MaxResults: limit, Search: rank})}, candidates...)
				state, err := NewToolSearchState(registry, nil)
				if err != nil {
					t.Fatal(err)
				}
				first := state.Apply(registry, nil, nil)
				got := searchResultNames(t, runSearch(t, first, "meteorology"))
				n := limit
				if n == 0 {
					n = 5
				}
				selected := names[len(names)-min(n, len(names)):]
				want := slices.Clone(selected)
				slices.Reverse(want)
				if !slices.Equal(got, want) {
					t.Errorf("result names = %v, want %v", got, want)
				}
				if got := toolNames(first); !slices.Equal(got, []string{"search"}) {
					t.Errorf("first tools = %v, want [search]", got)
				}
				if got, want := toolNames(state.Apply(registry, nil, nil)), append([]string{"search"}, selected...); !slices.Equal(got, want) {
					t.Errorf("next tools = %v, want %v", got, want)
				}
			})
		}
	})

	// TS: packages/ai/src/tool-search/prepare-tool-search.test.ts :: deferred tool search > applies maxResults %i to search output and next-step discovery
	t.Run("OutputAndDiscoveryLimit", func(t *testing.T) {
		for _, limit := range []int{1, 3, 8, 20} {
			t.Run(fmt.Sprintf("limit=%d", limit), func(t *testing.T) {
				registry := append([]types.Tool{ToolSearch(ToolSearchConfig{Name: "search", MaxResults: limit})}, candidates...)
				state, err := NewToolSearchState(registry, nil)
				if err != nil {
					t.Fatal(err)
				}
				first := state.Apply(registry, nil, nil)
				if got := toolNames(first); !slices.Equal(got, []string{"search"}) {
					t.Fatalf("first tools = %v, want [search]", got)
				}
				want := names[:min(limit, len(names))]
				if got := searchResultNames(t, runSearch(t, first, "weather")); !slices.Equal(got, want) {
					t.Errorf("result names = %v, want %v", got, want)
				}
				if got := toolNames(first); !slices.Equal(got, []string{"search"}) {
					t.Errorf("first tools after discovery = %v, want [search]", got)
				}
				if got, want := toolNames(state.Apply(registry, nil, nil)), append([]string{"search"}, want...); !slices.Equal(got, want) {
					t.Errorf("next tools = %v, want %v", got, want)
				}
			})
		}
	})

	// TS: packages/ai/src/tool-search/prepare-tool-search.test.ts :: deferred tool search > keeps configured limits independent for multiple search tools
	t.Run("IndependentLimits", func(t *testing.T) {
		registry := append([]types.Tool{
			ToolSearch(ToolSearchConfig{Name: "search", MaxResults: 1}),
			ToolSearch(ToolSearchConfig{Name: "broadSearch", MaxResults: 8}),
		}, candidates...)
		state, err := NewToolSearchState(registry, nil)
		if err != nil {
			t.Fatal(err)
		}
		first := state.Apply(registry, nil, nil)
		for _, tc := range []struct {
			name  string
			count int
		}{{"search", 1}, {"broadSearch", 8}} {
			if got := len(searchResultNames(t, runNamedSearch(t, first, tc.name, "weather"))); got != tc.count {
				t.Errorf("%s produced %d results, want %d", tc.name, got, tc.count)
			}
		}
	})
}

func TestTSPortCodexSmallSearchResults(t *testing.T) {
	empty := map[string]interface{}{"tools": []map[string]interface{}{}}
	weather := map[string]interface{}{"tools": []map[string]interface{}{
		{"name": "getWeather", "description": "Weather forecast."},
	}}
	registry := searchTestTools()
	apply := func(t *testing.T, tools []types.Tool, routing ResolvedToolCallers) *ToolSearchState {
		t.Helper()
		state, err := NewToolSearchState(tools, routing)
		if err != nil {
			t.Fatal(err)
		}
		return state
	}
	for _, tc := range []struct {
		name                  string
		excluded, query       string
		routing               ResolvedToolCallers
		otherCaller, discover bool
		limit                 int
		want                  map[string]interface{}
		checkHidden           []string
	}{
		// TS: packages/ai/src/tool-search/prepare-tool-search.test.ts :: deferred tool search > does not discover excluded tools or tools belonging to another caller
		{name: "ExcludeCandidateAndOtherCaller", excluded: "getWeather", query: "weather", routing: searchTestCallers, otherCaller: true, discover: true, want: empty, checkHidden: []string{"getWeather", "otherWeather"}},
		// TS: packages/ai/src/tool-search/prepare-tool-search.test.ts :: deferred tool search > requires an active caller to discover tools
		{name: "RequiresActiveCaller", excluded: "code", query: "weather", routing: searchTestCallers, want: empty},
		// TS: packages/ai/src/tool-search/prepare-tool-search.test.ts :: deferred tool search > respects activeTools before and after direct discovery
		{name: "ActiveToolsBeforeAndAfterDiscovery", excluded: "getWeather", query: "weather", discover: true, want: empty, checkHidden: []string{"getWeather"}},
		// TS: packages/ai/src/tool-search/prepare-tool-search.test.ts :: deferred tool search > respects active tools and caller restrictions with a larger limit
		{name: "LimitPreservesRestrictions", excluded: "excludedWeather", query: "weather", routing: searchTestCallers, otherCaller: true, limit: 10, want: weather, checkHidden: []string{"otherWeather", "excludedWeather"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tools := slices.Clone(registry)
			routing := maps.Clone(tc.routing)
			if tc.otherCaller {
				caller, otherWeather := searchTestCaller(), searchTestWeatherTool()
				caller.Name, otherWeather.Name = "otherCode", "otherWeather"
				tools = append(tools, caller, otherWeather)
				routing["otherWeather"] = []string{"otherCode"}
			}
			if tc.limit != 0 {
				tools[1] = ToolSearch(ToolSearchConfig{Name: "search", MaxResults: tc.limit})
				excluded := searchTestWeatherTool()
				excluded.Name = "excludedWeather"
				tools = append(tools, excluded)
				routing["excludedWeather"] = []string{"code"}
			}
			state := apply(t, tools, routing)
			active := slices.DeleteFunc(slices.Clone(tools), func(tool types.Tool) bool { return tool.Name == tc.excluded })
			if got := runSearch(t, state.Apply(active, nil, nil), tc.query); !reflect.DeepEqual(got, tc.want) {
				t.Errorf("result = %#v, want %#v", got, tc.want)
			}
			if tc.discover {
				runSearch(t, state.Apply(tools, nil, nil), tc.query)
			}
			for _, name := range tc.checkHidden {
				from := tools
				if name == "getWeather" {
					from = active
				}
				if hasTool(state.Apply(from, nil, nil), name) {
					t.Errorf("%s should stay hidden", name)
				}
			}
		})
	}

	// TS: packages/ai/src/tool-search/prepare-tool-search.test.ts :: deferred tool search > returns no matches for %j
	t.Run("NoMatches", func(t *testing.T) {
		for _, query := range []string{"unrelated", "   ", ".*"} {
			state := apply(t, registry, searchTestCallers)
			got := runSearch(t, state.Apply(registry, nil, nil), query)
			if !reflect.DeepEqual(got, empty) || hasTool(state.Apply(registry, nil, nil), "getWeather") {
				t.Errorf("query %q = %#v or discovered getWeather, want %#v and hidden getWeather", query, got, empty)
			}
		}
	})

	// TS: packages/ai/src/tool-search/prepare-tool-search.test.ts :: deferred tool search > discovers directly callable tools with routing %j
	t.Run("DirectRouting", func(t *testing.T) {
		for _, routing := range []ResolvedToolCallers{
			nil, {}, {"search": {DirectToolCall}}, {"getWeather": {DirectToolCall}},
			{"search": {DirectToolCall}, "getWeather": {DirectToolCall}},
			{"search": {"code", DirectToolCall}, "getWeather": {DirectToolCall}},
		} {
			state := apply(t, registry, routing)
			first := state.Apply(registry, nil, nil)
			if hasTool(first, "getWeather") {
				t.Fatalf("routing %v showed getWeather before discovery", routing)
			}
			got := runSearch(t, first, "weather")
			if !reflect.DeepEqual(got, weather) || hasTool(first, "getWeather") {
				t.Errorf("routing %v produced %#v and first tools %v", routing, got, toolNames(first))
			}
			next := findTool(state.Apply(registry, nil, nil), "getWeather")
			input := findTool(registry, "getWeather")
			if next == nil || next.Description != input.Description || next.DeferLoading != input.DeferLoading ||
				!reflect.DeepEqual(next.Parameters, input.Parameters) || next.Execute == nil ||
				reflect.ValueOf(next.Execute).Pointer() != reflect.ValueOf(input.Execute).Pointer() {
				t.Errorf("routing %v did not preserve the discovered tool: %#v", routing, next)
			}
		}
	})

	// TS: packages/ai/src/tool-search/prepare-tool-search.test.ts :: deferred tool search > does not cross caller boundaries with routing %j
	t.Run("CallerBoundaries", func(t *testing.T) {
		for _, routing := range []ResolvedToolCallers{
			{"getWeather": {}}, {"search": {}}, {"getWeather": {"code"}}, {"search": {"code"}},
		} {
			state := apply(t, registry, routing)
			got := runSearch(t, state.Apply(registry, nil, nil), "weather")
			if !reflect.DeepEqual(got, empty) || hasTool(state.Apply(registry, nil, nil), "getWeather") {
				t.Errorf("routing %v produced %#v or discovered getWeather", routing, got)
			}
		}
	})

	// TS: packages/ai/src/tool-search/prepare-tool-search.test.ts :: deferred tool search > discovers tools for the next preparation without exposing schemas in results
	t.Run("DiscoverOnNextPreparation", func(t *testing.T) {
		state := apply(t, registry, searchTestCallers)
		first := state.Apply(registry, nil, nil)
		if got := toolNames(first); !slices.Equal(got, []string{"code", "search"}) {
			t.Fatalf("first = %v, want [code search]", got)
		}
		if got := runSearch(t, first, "WEATHER"); !reflect.DeepEqual(got, weather) {
			t.Errorf("result = %#v, want %#v", got, weather)
		}
		if got := toolNames(first); !slices.Equal(got, []string{"code", "search"}) {
			t.Errorf("first after discovery = %v, want [code search]", got)
		}
		for range 2 {
			tool := findTool(state.Apply(registry, nil, nil), "getWeather")
			original := findTool(registry, "getWeather")
			if tool == nil || tool.Description != original.Description || tool.DeferLoading != original.DeferLoading ||
				!reflect.DeepEqual(tool.Parameters, original.Parameters) || tool.Execute == nil ||
				reflect.ValueOf(tool.Execute).Pointer() != reflect.ValueOf(original.Execute).Pointer() {
				t.Errorf("discovery returned %#v, want the weather tool", tool)
			}
		}
	})

	// TS: packages/ai/src/tool-search/prepare-tool-search.test.ts :: deferred tool search > keeps state isolated when generations share tool instances
	t.Run("IsolatedGenerations", func(t *testing.T) {
		first, second := apply(t, registry, searchTestCallers), apply(t, registry, searchTestCallers)
		runSearch(t, first.Apply(registry, nil, nil), "weather")
		tool := findTool(first.Apply(registry, nil, nil), "getWeather")
		original := findTool(registry, "getWeather")
		if tool == nil || tool.Description != original.Description || tool.DeferLoading != original.DeferLoading ||
			!reflect.DeepEqual(tool.Parameters, original.Parameters) || tool.Execute == nil ||
			reflect.ValueOf(tool.Execute).Pointer() != reflect.ValueOf(original.Execute).Pointer() {
			t.Errorf("first state returned %#v, want the weather tool", tool)
		}
		if hasTool(second.Apply(registry, nil, nil), "getWeather") {
			t.Error("second state shared discovery")
		}
		_, err := findTool(registry, "search").Execute(t.Context(), map[string]interface{}{"query": "weather"}, types.ToolExecutionOptions{ToolCallID: "search"})
		if err == nil || !strings.Contains(err.Error(), "must be bound") {
			t.Errorf("unbound search error = %v, want must be bound", err)
		}
	})

	// TS: packages/ai/src/tool-search/prepare-tool-search.test.ts :: deferred tool search > preserves the search marker when spreading the tool
	t.Run("SearchToolCopy", func(t *testing.T) {
		tools := slices.Clone(registry)
		tools[1].Description = "Custom search"
		state := apply(t, tools, searchTestCallers)
		if got := searchResultNames(t, runSearch(t, state.Apply(tools, nil, nil), "weather")); !slices.Equal(got, []string{"getWeather"}) {
			t.Errorf("result names = %v, want [getWeather]", got)
		}
	})

	// TS: packages/ai/src/tool-search/prepare-tool-search.test.ts :: deferred tool search > treats inherited routing properties as omitted entries
	t.Run("OmittedConstructorRouting", func(t *testing.T) {
		ctor := searchTestWeatherTool()
		ctor.Name = "constructor"
		tools := []types.Tool{ToolSearch(ToolSearchConfig{Name: "search"}), ctor}
		state := apply(t, tools, ResolvedToolCallers{})
		want := map[string]interface{}{"tools": []map[string]interface{}{{"name": "constructor", "description": "Weather forecast."}}}
		if got := runSearch(t, state.Apply(tools, nil, nil), "weather"); !reflect.DeepEqual(got, want) {
			t.Errorf("result = %#v, want %#v", got, want)
		}
		next := findTool(state.Apply(tools, nil, nil), "constructor")
		if next == nil || next.Description != ctor.Description || next.DeferLoading != ctor.DeferLoading ||
			!reflect.DeepEqual(next.Parameters, ctor.Parameters) || next.Execute == nil ||
			reflect.ValueOf(next.Execute).Pointer() != reflect.ValueOf(ctor.Execute).Pointer() {
			t.Errorf("discovery returned %#v, want constructor tool", next)
		}
	})
}

// TS: packages/ai/src/tool-search/prepare-tool-search.test.ts :: deferred tool search > accumulates independent searches in the same step
func TestTSPortCodexSmallConcurrentDiscovery(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		registry := append(searchTestTools(), types.Tool{
			Name: "getStockPrice", DeferLoading: true, Parameters: map[string]interface{}{"type": "object"},
		})
		routing := maps.Clone(searchTestCallers)
		routing["getStockPrice"] = []string{"code"}
		state, err := NewToolSearchState(registry, routing)
		if err != nil {
			t.Fatal(err)
		}
		first := state.Apply(registry, nil, nil)
		search := findTool(first, "search")
		if search == nil {
			t.Fatal("missing search")
		}
		for _, query := range []string{"weather", "stock price"} {
			go func() {
				if _, err := search.Execute(t.Context(), map[string]interface{}{"query": query}, types.ToolExecutionOptions{ToolCallID: "search"}); err != nil {
					t.Errorf("%s search: %v", query, err)
				}
			}()
		}
		synctest.Wait()
		if got := toolNames(first); !slices.Equal(got, []string{"code", "search"}) {
			t.Errorf("first = %v, want [code search]", got)
		}
		if got, want := toolNames(state.Apply(registry, nil, nil)), []string{"code", "search", "getWeather", "getStockPrice"}; !slices.Equal(got, want) {
			t.Errorf("next = %v, want %v", got, want)
		}
	})
}

// TS: packages/ai/src/tool-search/prepare-tool-search.test.ts :: deferred tool search > ranks names above descriptions and caps discovery at five tools
func TestTSPortCodexSmallSearchNameRanking(t *testing.T) {
	candidates, routing := searchTestCandidates(8)
	maps.Copy(routing, searchTestCallers)
	registry := append(candidates, searchTestTools()...)
	state, err := NewToolSearchState(registry, routing)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"getWeather", "candidate0", "candidate1", "candidate2", "candidate3"}
	if got := searchResultNames(t, runSearch(t, state.Apply(registry, nil, nil), "weather")); !slices.Equal(got, want) {
		t.Errorf("results = %v, want %v", got, want)
	}
	if got := len(state.Apply(registry, nil, nil)); got != 7 {
		t.Errorf("next tool count = %d, want 7", got)
	}
}

func TestTSPortCodexSmallToolSearchDescriptions(t *testing.T) {
	// TS: packages/ai/src/tool-search/tool-search.test.ts :: toolSearch options > describes the default five-result limit for %j
	t.Run("Default", func(t *testing.T) {
		for _, cfg := range [][]ToolSearchConfig{nil, {{}}, {{MaxResults: 0}}, {{MaxResults: 5}}} {
			if got := ToolSearch(cfg...).Description; !strings.Contains(got, "Returns up to five matching tools.") {
				t.Errorf("tool search description = %q", got)
			}
		}
	})
	// TS: packages/ai/src/tool-search/tool-search.test.ts :: toolSearch options > describes a configured limit of %i
	t.Run("Configured", func(t *testing.T) {
		for _, limit := range []int{1, 3, 10} {
			want := fmt.Sprintf("Returns up to %d matching tools.", limit)
			if got := ToolSearch(ToolSearchConfig{MaxResults: limit}).Description; !strings.Contains(got, want) {
				t.Errorf("tool search description = %q, want %q", got, want)
			}
		}
	})
	// TS: packages/ai/src/tool-search/tool-search.test.ts :: toolSearch options > describes custom search with its configured result limit
	t.Run("Custom", func(t *testing.T) {
		got := ToolSearch(ToolSearchConfig{
			MaxResults: 3,
			Search:     func(context.Context, string, []ToolSearchCandidate) ([]string, error) { return []string{}, nil },
		}).Description
		if !strings.Contains(got, "Search for tools matching a query.") || !strings.Contains(got, "Returns up to 3 matching tools.") {
			t.Errorf("custom tool search description = %q", got)
		}
	})
}

// TS: packages/ai/src/tool-search/prepare-tool-search.test.ts :: deferred tool search > rejects description discovery and provider callers
func TestTSPortCodexSmallToolSearchStateRejectsDescriptionDiscoveryCallers(t *testing.T) {
	t.Parallel()
	// Local caller without PrepareModelMessage.
	noMessage := types.Tool{
		Name:       "code",
		Parameters: map[string]interface{}{"type": "object"},
		ExperimentalToolCaller: &types.ToolCallerDefinition{
			Type: types.ToolCallerTypeLocal,
			Bind: func(tools []types.Tool) types.Tool { return types.Tool{Name: "code"} },
		},
	}
	// Provider caller.
	providerCaller := types.Tool{
		Name:       "code",
		Parameters: map[string]interface{}{"type": "object"},
		ExperimentalToolCaller: &types.ToolCallerDefinition{
			Type:                   types.ToolCallerTypeProvider,
			PrepareProviderOptions: func(map[string]interface{}) map[string]interface{} { return map[string]interface{}{} },
		},
	}

	for _, code := range []types.Tool{noMessage, providerCaller} {
		tools := []types.Tool{code, ToolSearch(ToolSearchConfig{Name: "search"}), searchTestWeatherTool()}
		_, err := NewToolSearchState(tools, searchTestCallers)
		if err == nil || !strings.Contains(err.Error(), "toolDiscovery: 'conversation'") {
			t.Fatalf("expected toolDiscovery error, got %v", err)
		}
	}
}

// TS: packages/ai/src/tool-search/prepare-tool-search.test.ts :: deferred tool search > rejects deferring the search tool itself
func TestTSPortCodexSmallToolSearchStateRejectsDeferringSearchToolItself(t *testing.T) {
	t.Parallel()
	tools := searchTestTools()
	for i := range tools {
		if tools[i].Name == "search" {
			tools[i].DeferLoading = true
		}
	}
	_, err := NewToolSearchState(tools, searchTestCallers)
	if err == nil || !strings.Contains(err.Error(), "search tool itself must not defer loading") {
		t.Fatalf("expected defer-loading error, got %v", err)
	}
}

// TS: packages/ai/src/tool-search/prepare-tool-search.test.ts :: deferred tool search > filters ineligible names and duplicates before applying the limit
func TestTSPortCodexSmallToolSearchStateCustomSearchFiltersIneligibleAndDuplicates(t *testing.T) {
	t.Parallel()
	rank := func(ctx context.Context, query string, tools []ToolSearchCandidate) ([]string, error) {
		expected := make([]ToolSearchCandidate, 0, 6)
		for i := range 6 {
			expected = append(expected, ToolSearchCandidate{Name: fmt.Sprintf("candidate%d", i), Description: "Weather forecast."})
		}
		if query != "weather" || !slices.Equal(tools, expected) {
			t.Errorf("callback input = %q %+v, want weather %+v", query, tools, expected)
		}
		return []string{
			"missing", "toString", "otherWeather", "excludedWeather", "code", "search",
			"candidate0", "candidate0", "candidate1", "candidate2", "candidate3", "candidate4", "candidate5",
		}, nil
	}
	otherCode := searchTestCaller()
	otherCode.Name = "otherCode"
	excludedWeather := searchTestWeatherTool()
	excludedWeather.Name = "excludedWeather"
	otherWeather := searchTestWeatherTool()
	otherWeather.Name = "otherWeather"
	candidates, candidateCallers := searchTestCandidates(6)

	registry := []types.Tool{
		searchTestCaller(), otherCode,
		ToolSearch(ToolSearchConfig{Name: "search", Search: rank}),
		excludedWeather, otherWeather,
	}
	registry = append(registry, candidates...)

	callers := ResolvedToolCallers{
		"search":          {"code"},
		"excludedWeather": {"code"},
		"otherWeather":    {"otherCode"},
	}
	for name, c := range candidateCallers {
		callers[name] = c
	}

	eligible := make([]types.Tool, 0, len(registry))
	for _, tl := range registry {
		if tl.Name != "excludedWeather" {
			eligible = append(eligible, tl)
		}
	}

	state, err := NewToolSearchState(registry, callers)
	if err != nil {
		t.Fatal(err)
	}
	result := runSearch(t, state.Apply(eligible, nil, nil), "weather")
	want := []string{"candidate0", "candidate1", "candidate2", "candidate3", "candidate4"}
	if got := searchResultNames(t, result); !equalStrings(got, want) {
		t.Fatalf("result = %v, want %v", got, want)
	}

	next := state.Apply(registry, nil, nil)
	wantOrder := []string{"code", "otherCode", "search", "candidate0", "candidate1", "candidate2", "candidate3", "candidate4"}
	if got := toolNames(next); !equalStrings(got, wantOrder) {
		t.Fatalf("next tools = %v, want %v", got, wantOrder)
	}
}

// TS: packages/ai/src/tool-search/prepare-tool-search.test.ts :: deferred tool search > resolves candidate descriptions with the current context
func TestTSPortCodexSmallToolSearchStateCustomSearchResolvesDescriptionsWithContext(t *testing.T) {
	t.Parallel()
	var captured []ToolSearchCandidate
	var capturedQuery string
	rank := func(ctx context.Context, query string, tools []ToolSearchCandidate) ([]string, error) {
		capturedQuery = query
		captured = append([]ToolSearchCandidate(nil), tools...)
		names := make([]string, len(tools))
		for i, tl := range tools {
			names[i] = tl.Name
		}
		return names, nil
	}
	registry := []types.Tool{
		ToolSearch(ToolSearchConfig{Name: "search", Search: rank}),
		{
			Name:         "getWeather",
			DeferLoading: true,
			Parameters:   map[string]interface{}{"type": "object"},
			ContextSchema: schema.NewSimpleJSONSchema(map[string]interface{}{
				"type": "object", "required": []string{"capability"},
				"properties": map[string]interface{}{"capability": map[string]interface{}{"type": "string"}},
			}),
			DescriptionFunc: func(ctx context.Context, opts types.ToolDescriptionOptions) string {
				m, _ := opts.Context.(map[string]interface{})
				capability, _ := m["capability"].(string)
				return capability
			},
		},
	}
	state, err := NewToolSearchState(registry, nil)
	if err != nil {
		t.Fatal(err)
	}
	toolsContext := map[string]interface{}{"getWeather": map[string]interface{}{"capability": "Meteorology"}}
	result := runSearch(t, state.Apply(registry, toolsContext, nil), "forecast")

	want := map[string]interface{}{"tools": []map[string]interface{}{{"name": "getWeather", "description": "Meteorology"}}}
	if !reflect.DeepEqual(result, want) {
		t.Errorf("result = %#v, want %#v", result, want)
	}
	if capturedQuery != "forecast" || !slices.Equal(captured, []ToolSearchCandidate{{Name: "getWeather", Description: "Meteorology"}}) {
		t.Errorf("callback input = %q %+v", capturedQuery, captured)
	}
}

// TS: packages/ai/src/tool-search/prepare-tool-search.test.ts :: deferred tool search > resolves description functions with the current tool context
func TestTSPortCodexSmallToolSearchStateResolvesDescriptionFunctionsWithContext(t *testing.T) {
	t.Parallel()
	registry := []types.Tool{
		searchTestCaller(),
		ToolSearch(ToolSearchConfig{Name: "search"}),
		{
			Name:         "getWeather",
			DeferLoading: true,
			Parameters:   map[string]interface{}{"type": "object"},
			ContextSchema: schema.NewSimpleJSONSchema(map[string]interface{}{
				"type": "object", "required": []string{"capability"},
				"properties": map[string]interface{}{"capability": map[string]interface{}{"type": "string"}},
			}),
			DescriptionFunc: func(ctx context.Context, opts types.ToolDescriptionOptions) string {
				m, _ := opts.Context.(map[string]interface{})
				capability, _ := m["capability"].(string)
				return capability
			},
		},
	}
	state, err := NewToolSearchState(registry, searchTestCallers)
	if err != nil {
		t.Fatal(err)
	}
	toolsContext := map[string]interface{}{
		"getWeather": map[string]interface{}{"capability": "Meteorology"},
	}
	result := runSearch(t, state.Apply(registry, toolsContext, nil), "meteorology")
	want := map[string]interface{}{"tools": []map[string]interface{}{
		{"name": "getWeather", "description": "Meteorology"},
	}}
	if !reflect.DeepEqual(result, want) {
		t.Errorf("result = %#v, want %#v", result, want)
	}
}

// TS: packages/ai/src/tool-search/prepare-tool-search.test.ts :: deferred tool search > preserves SDK metadata when a callback mutates its candidate list
func TestTSPortCodexSmallToolSearchStateCustomSearchMutationDoesNotAffectResults(t *testing.T) {
	t.Parallel()
	rank := func(ctx context.Context, query string, tools []ToolSearchCandidate) ([]string, error) {
		tools[0].Name = "missing"
		tools[0].Description = "Changed description"
		tools = append(tools, ToolSearchCandidate{Name: "missing"})
		_ = tools
		return []string{"missing", "getWeather"}, nil
	}
	registry := []types.Tool{ToolSearch(ToolSearchConfig{Name: "search", Search: rank}), searchTestWeatherTool()}
	state, err := NewToolSearchState(registry, nil)
	if err != nil {
		t.Fatal(err)
	}
	result := runSearch(t, state.Apply(registry, nil, nil), "weather")
	want := map[string]interface{}{"tools": []map[string]interface{}{{"name": "getWeather", "description": "Weather forecast."}}}
	if !reflect.DeepEqual(result, want) {
		t.Errorf("result = %#v, want %#v", result, want)
	}

	next := state.Apply(registry, nil, nil)
	if got, want := toolNames(next), []string{"search", "getWeather"}; !equalStrings(got, want) {
		t.Fatalf("next = %v, want %v", got, want)
	}
}

// TS: packages/ai/src/tool-search/prepare-tool-search.test.ts :: deferred tool search > honors empty results instead of falling back to keyword search
func TestTSPortCodexSmallToolSearchStateCustomSearchEmptyResultsSkipsFallback(t *testing.T) {
	t.Parallel()
	rank := func(ctx context.Context, query string, tools []ToolSearchCandidate) ([]string, error) {
		return []string{}, nil
	}
	registry := []types.Tool{ToolSearch(ToolSearchConfig{Name: "search", Search: rank}), searchTestWeatherTool()}
	state, err := NewToolSearchState(registry, nil)
	if err != nil {
		t.Fatal(err)
	}
	result := runSearch(t, state.Apply(registry, nil, nil), "weather")
	if want := (map[string]interface{}{"tools": []map[string]interface{}{}}); !reflect.DeepEqual(result, want) {
		t.Errorf("result = %#v, want %#v", result, want)
	}
	next := state.Apply(registry, nil, nil)
	if got, want := toolNames(next), []string{"search"}; !equalStrings(got, want) {
		t.Fatalf("next = %v, want %v", got, want)
	}
}

// TS: packages/ai/src/tool-search/prepare-tool-search.test.ts :: deferred tool search > propagates search failures without discovery (async: %s)
func TestTSPortCodexSmallToolSearchStateCustomSearchErrorPropagatesWithoutDiscovery(t *testing.T) {
	t.Parallel()
	wantErr := errors.New("Search unavailable")
	rank := func(ctx context.Context, query string, tools []ToolSearchCandidate) ([]string, error) {
		return nil, wantErr
	}
	registry := []types.Tool{ToolSearch(ToolSearchConfig{Name: "search", Search: rank}), searchTestWeatherTool()}
	state, err := NewToolSearchState(registry, nil)
	if err != nil {
		t.Fatal(err)
	}
	first := state.Apply(registry, nil, nil)
	search := findTool(first, "search")
	if search == nil {
		t.Fatalf("search tool not found in %v", toolNames(first))
	}
	_, gotErr := search.Execute(context.Background(), map[string]interface{}{"query": "weather"}, types.ToolExecutionOptions{ToolCallID: "search"})
	if gotErr != wantErr {
		t.Fatalf("err = %v, want %v", gotErr, wantErr)
	}

	next := state.Apply(registry, nil, nil)
	if got, want := toolNames(next), []string{"search"}; !equalStrings(got, want) {
		t.Fatalf("next = %v, want %v", got, want)
	}
}
