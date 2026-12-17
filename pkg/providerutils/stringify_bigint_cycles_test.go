package providerutils

import (
	"math/big"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/cycleguard"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

type stringifyPoint struct {
	X int `json:"x"`
}

func TestStringifyWithBigIntAndCycles(t *testing.T) {
	n, _ := new(big.Int).SetString("12345678901234567890", 10)
	cyclic := map[string]interface{}{"id": n}
	cyclic["self"] = cyclic
	slice := []interface{}{1, nil}
	slice[1] = slice
	shared := map[string]interface{}{"a": 1}
	cases := []struct {
		name string
		in   interface{}
		want string
	}{
		{"big int pointer", n, `"12345678901234567890"`},
		{"big int value", *big.NewInt(-7), `"-7"`},
		{"nil big int", (*big.Int)(nil), `null`},
		{"map cycle", cyclic, `{"id":"12345678901234567890","self":"[Circular]"}`},
		{"slice cycle", slice, `[1,"[Circular]"]`},
		{"reused sibling is not circular", map[string]interface{}{"x": shared, "y": shared}, `{"x":{"a":1},"y":{"a":1}}`},
		{"typed map and slice", map[string][]int{"k": {1, 2}}, `{"k":[1,2]}`},
		{"struct as is", &stringifyPoint{X: 3}, `{"x":3}`},
		{"bytes as is", []byte("hi"), `"aGk="`},
		{"plain", map[string]interface{}{"s": "<&>", "f": 1.5}, `{"f":1.5,"s":"<&>"}`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := StringifyWithBigIntAndCycles(tc.in)
			if err != nil || got != tc.want {
				t.Fatalf("got %s, %v; want %s", got, err, tc.want)
			}
		})
	}
	t.Run("deeper than the bound fails", func(t *testing.T) {
		var v interface{} = "leaf"
		for i := 0; i <= cycleguard.MaxDepth+1; i++ {
			v = []interface{}{v}
		}
		if _, err := StringifyWithBigIntAndCycles(v); err == nil {
			t.Fatal("no error past MaxDepth")
		}
	})
	t.Run("an unencodable member still fails", func(t *testing.T) {
		if _, err := StringifyWithBigIntAndCycles(map[string]interface{}{"f": func() {}}); err == nil {
			t.Fatal("a func member encoded")
		}
	})
}

// The strict check rejects a cycle; the BigInt-and-cycles variant accepts a
// cycle in arguments and json outputs but still rejects what it cannot
// encode, and a non-string text output.
func TestCheckToolPartsEncodableWithBigIntAndCycles(t *testing.T) {
	cyclic := map[string]interface{}{"n": big.NewInt(1)}
	cyclic["self"] = cyclic
	call := types.Message{Role: types.RoleAssistant, Content: []types.ContentPart{types.ToolCallContent{ToolCallID: "c", ToolName: "t", Arguments: cyclic}}}
	result := func(kind types.ToolResultOutputType, v interface{}) types.Message {
		return types.Message{Role: types.RoleTool, Content: []types.ContentPart{types.ToolResultContent{ToolCallID: "c", ToolName: "t", Output: &types.ToolResultOutput{Type: kind, Value: v}}}}
	}
	for _, msgs := range [][]types.Message{{call}, {result(types.ToolResultOutputJSON, cyclic)}, {result(types.ToolResultOutputError, cyclic)}} {
		if err := CheckToolPartsEncodable(msgs); err == nil || !strings.Contains(err.Error(), "cannot be encoded") {
			t.Fatalf("strict check: err = %v, want the encoding error", err)
		}
		if err := CheckToolPartsEncodableWithBigIntAndCycles(msgs); err != nil {
			t.Fatalf("BigInt-and-cycles check: %v", err)
		}
	}
	bad := map[string]interface{}{"f": func() {}}
	for _, msgs := range [][]types.Message{
		{{Role: types.RoleAssistant, Content: []types.ContentPart{types.ToolCallContent{ToolCallID: "c", ToolName: "t", Arguments: bad}}}},
		{result(types.ToolResultOutputJSON, bad)},
		{result(types.ToolResultOutputText, cyclic)},
	} {
		if err := CheckToolPartsEncodableWithBigIntAndCycles(msgs); err == nil {
			t.Fatal("BigInt-and-cycles check accepted an unencodable value")
		}
	}
}
