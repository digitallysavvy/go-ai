package policy

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

type r102secLeaf struct {
	Tags []string
	Next *r102secLeaf
	priv []string
}

// The copy of a tool input shares no mutable memory with it: typed maps and
// slices, byte slices, pointers, struct fields, arrays and cycles included.
func TestR102secCloneToolInputIsDeep(t *testing.T) {
	leaf := &r102secLeaf{Tags: []string{"a"}, priv: []string{"p"}}
	cyc := map[string]interface{}{"k": "v"}
	cyc["self"] = cyc
	in := map[string]interface{}{
		"json":   map[string]interface{}{"list": []interface{}{map[string]interface{}{"x": 1.0}}},
		"strs":   []string{"a", "b"},
		"typed":  []map[string]interface{}{{"x": "y"}},
		"strmap": map[string]string{"a": "b"},
		"nested": map[string]map[string][]int{"a": {"b": {1, 2}}},
		"bytes":  []byte("abc"),
		"ptr":    leaf,
		"arr":    [2][]string{{"q"}, {"r"}},
		"cyc":    cyc,
	}
	out := cloneToolInput(in)
	if !reflect.DeepEqual(out["json"], in["json"]) || !reflect.DeepEqual(out["strs"], in["strs"]) {
		t.Fatalf("copy differs: %v", out)
	}
	out["json"].(map[string]interface{})["list"].([]interface{})[0].(map[string]interface{})["x"] = 2.0
	out["strs"].([]string)[0] = "changed"
	out["typed"].([]map[string]interface{})[0]["x"] = "changed"
	out["strmap"].(map[string]string)["a"] = "changed"
	out["nested"].(map[string]map[string][]int)["a"]["b"][0] = 99
	out["bytes"].([]byte)[0] = 'X'
	out["ptr"].(*r102secLeaf).Tags[0] = "changed"
	out["arr"].([2][]string)[0][0] = "changed"
	oc := out["cyc"].(map[string]interface{})
	if oc["self"].(map[string]interface{})["k"] != "v" {
		t.Fatalf("cycle not kept: %v", oc)
	}
	oc["k"] = "changed"
	if in["json"].(map[string]interface{})["list"].([]interface{})[0].(map[string]interface{})["x"] != 1.0 ||
		in["strs"].([]string)[0] != "a" ||
		in["typed"].([]map[string]interface{})[0]["x"] != "y" ||
		in["strmap"].(map[string]string)["a"] != "b" ||
		in["nested"].(map[string]map[string][]int)["a"]["b"][0] != 1 ||
		string(in["bytes"].([]byte)) != "abc" ||
		leaf.Tags[0] != "a" ||
		in["arr"].([2][]string)[0][0] != "q" ||
		cyc["k"] != "v" {
		t.Fatalf("writing the copy changed the original: %v", in)
	}
	if cloneToolInput(nil) != nil {
		t.Fatal("nil map must stay nil")
	}
}

// An earlier call of the response keeps the input as it was decided, with no
// race detector and no goroutine: the tool's write comes before the next
// evaluation.
func TestR102secEarlierCallInputIgnoresLaterWrites(t *testing.T) {
	var later string
	client := &portcarryClient{fn: func(_ string, in any) (any, error) {
		input := in.(DefaultOPAInput)
		raw, _ := json.Marshal(input)
		if input.Tool["name"] == "tool-r2-c1" {
			later = string(raw)
		}
		return map[string]any{"decision": "allow"}, nil
	}}
	approve := OPAPolicy(client, OPAPolicyOptions{Path: "p"})
	messages := make([]types.Message, 0, 2)
	first := r101polCall(2, 0)
	first.Arguments["nested"] = []string{"kept"}
	approve(types.ToolApprovalOptions{ToolCall: first, Messages: messages})
	first.Arguments["secret"] = "changed"
	first.Arguments["nested"].([]string)[0] = "changed"
	approve(types.ToolApprovalOptions{ToolCall: r101polCall(2, 1), Messages: messages})
	if !strings.Contains(later, "secret-2") || !strings.Contains(later, "kept") || strings.Contains(later, "changed") {
		t.Fatalf("later evaluation saw %s", later)
	}
}
