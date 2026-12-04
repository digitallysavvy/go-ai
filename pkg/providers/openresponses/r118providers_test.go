package openresponses

import (
	"fmt"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// Round 118: openResponsesAllowedToolsChoiceAnyKey, generated. Provider-options
// keys (the provider name, openai, openResponses, open-responses) x content
// per key; every subset of up to three keys, in every position. Reference: the
// keys are read in the documented order; the first key whose options object
// holds a non-null allowedTools decides (valid: that allowed_tools choice;
// invalid: an error, zero requests); none: no allowed_tools at all. An options
// value that is not an object holds nothing.
func TestR118providersAllowedToolsAnyKeyGenerated(t *testing.T) {
	type S string
	var nilMap map[string]interface{}
	validA := map[string]interface{}{"allowedTools": map[string]interface{}{"toolNames": []interface{}{"t1"}, "mode": "required"}}
	validB := map[string]interface{}{"allowedTools": map[string]interface{}{"toolNames": []string{"t2"}}, "user": "u"}
	validTyped := map[string]interface{}{"allowedTools": map[string]interface{}{"toolNames": []S{"t1", "t2"}, "mode": S("auto")}}
	contents := []struct {
		name string
		v    interface{}
		kind string // none | valid | bad
		id   string
	}{
		{"nil", nil, "none", ""}, {"typed-nil-map", nilMap, "none", ""}, {"junk-string", "x", "none", ""},
		{"user-only", map[string]interface{}{"user": "u"}, "none", ""},
		{"allowed-nil", map[string]interface{}{"allowedTools": nil}, "none", ""},
		{"A", validA, "valid", "t1"}, {"B", validB, "valid", "t2"}, {"typed", validTyped, "valid", "t1,t2"},
		{"bad-string", map[string]interface{}{"allowedTools": "t1"}, "bad", ""},
		{"bad-empty", map[string]interface{}{"allowedTools": map[string]interface{}{}}, "bad", ""},
		{"bad-key", map[string]interface{}{"allowedTools": map[string]interface{}{"toolNames": []interface{}{"t1"}, "x": 1}}, "bad", ""},
		{"bad-mode", map[string]interface{}{"allowedTools": map[string]interface{}{"toolNames": []interface{}{"t1"}, "mode": "never"}}, "bad", ""},
		{"bad-name", map[string]interface{}{"allowedTools": map[string]interface{}{"toolNames": []interface{}{1}}}, "bad", ""},
	}
	tools := []types.Tool{
		{Name: "t1", Description: "d", Parameters: map[string]interface{}{"type": "object"}},
		{Name: "t2", Description: "d", Parameters: map[string]interface{}{"type": "object"}},
	}
	cells, bad := 0, 0
	for _, name := range []string{"openresponses", "lmstudio", "openai"} {
		p := New(Config{BaseURL: "http://127.0.0.1:1", APIKey: "k", Name: name})
		lm, err := p.LanguageModel("m")
		if err != nil {
			t.Fatal(err)
		}
		keys := openResponsesProviderKeys(name)
		// every ordered selection of up to 3 distinct keys, each with a content
		var rec func(chosen []int, used map[int]bool, depth int)
		var run func(chosen []int)
		run = func(chosen []int) {
			// assign contents to the chosen keys: full cross product
			n := len(chosen)
			idx := make([]int, n)
			lim := len(contents)
			if n == 3 {
				lim = 6 // the three-key selections use the first six contents (race-time bound)
			}
			for {
				po := map[string]interface{}{}
				for i, k := range chosen {
					po[keys[k]] = contents[idx[i]].v
				}
				// reference in key order
				want, wantID := "none", ""
				for k := range keys {
					for i, c := range chosen {
						if c != k {
							continue
						}
						ct := contents[idx[i]]
						if want == "none" && ct.kind != "none" {
							want, wantID = ct.kind, ct.id
						}
					}
				}
				body, _, err := lm.(*LanguageModel).buildRequestBody(&provider.GenerateOptions{Prompt: types.Prompt{Text: "hi"}, Tools: tools, ProviderOptions: po}, false)
				cells++
				got, gotID := "none", ""
				if err != nil {
					got = "bad"
				} else if ch, ok := body["tool_choice"].(map[string]interface{}); ok && ch["type"] == "allowed_tools" {
					got = "valid"
					for _, e := range ch["tools"].([]map[string]interface{}) {
						if gotID != "" {
							gotID += ","
						}
						gotID += fmt.Sprint(e["name"])
					}
				}
				if got != want || gotID != wantID {
					bad++
					if bad < 20 {
						t.Errorf("name %s options %v: got %s(%s) want %s(%s)", name, po, got, gotID, want, wantID)
					}
				}
				// next combination
				j := n - 1
				for j >= 0 {
					idx[j]++
					if idx[j] < lim {
						break
					}
					idx[j] = 0
					j--
				}
				if j < 0 {
					break
				}
			}
		}
		rec = func(chosen []int, used map[int]bool, depth int) {
			if len(chosen) > 0 {
				run(chosen)
			}
			if depth == 3 {
				return
			}
			for k := range keys {
				if used[k] {
					continue
				}
				used[k] = true
				rec(append(append([]int(nil), chosen...), k), used, depth+1)
				used[k] = false
			}
		}
		rec(nil, map[int]bool{}, 0)
	}
	t.Logf("%d cells, %d mismatches", cells, bad)
}
