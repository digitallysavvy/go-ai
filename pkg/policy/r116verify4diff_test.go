package policy

// Self-contained differential probe (public API of v0.5.3 only): the same file
// runs on the v0.5.3 export and on the tip. R116V4_OUT writes rows; R116V4_BASE
// compares against a rows file. Attack: every map whose keys are a subset or
// superset of {type, reason} (plus tool names), tools literally named "type" /
// "reason", over value kinds.

import (
	"fmt"
	"os"
	"sort"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

func r116v4Resolve(cfg any, args types.ToolApprovalOptions) (out string) {
	defer func() {
		if r := recover(); r != nil {
			out = "PANIC"
		}
	}()
	var val any
	switch v := cfg.(type) {
	case types.GenericToolApprovalFunc:
		return string(v(args).Status)
	case map[string]interface{}:
		val = v[args.ToolCall.ToolName]
	case map[string]types.ToolApprovalValue:
		val = v[args.ToolCall.ToolName]
	default:
		return fmt.Sprintf("ERR(%T)", cfg)
	}
	switch v := val.(type) {
	case nil:
		return "unset"
	case string:
		return v
	case types.ToolApprovalStatus:
		return string(v)
	case types.ToolApprovalResult:
		return string(v.Status)
	case types.GenericToolApprovalFunc:
		return string(v(args).Status)
	}
	return fmt.Sprintf("ERR(%T)", val)
}

func r116v4Rows() []string {
	var rows []string
	keySets := [][]string{{}, {"type"}, {"reason"}, {"type", "reason"}, {"type", "x"}, {"reason", "x"}, {"type", "reason", "x"}, {"x"}, {"x", "y"}, {"Type"}, {"type", "Reason"}, {"type", "reason", "x", "y"}}
	vals := []any{"approved", "denied", "user-approval", "not-applicable", "", "bogus", nil, 1}
	tools := []string{"type", "reason", "x", "y", "z"}
	kinds := []string{"ss", "any", "tav", "stat"}
	for _, ks := range keySets {
		for _, kind := range kinds {
			for vi, v := range vals {
				for vj, v2 := range vals {
					// first listed member gets v, the rest get v2
					build := func() types.ToolApprovalConfig {
						switch kind {
						case "ss":
							m := map[string]string{}
							for i, k := range ks {
								x := v
								if i > 0 {
									x = v2
								}
								s, ok := x.(string)
								if !ok {
									s = "approved"
									if x == nil {
										s = ""
									}
								}
								m[k] = s
							}
							return m
						case "any":
							m := map[string]any{}
							for i, k := range ks {
								if i > 0 {
									m[k] = v2
								} else {
									m[k] = v
								}
							}
							return m
						case "tav":
							m := map[string]types.ToolApprovalValue{}
							for i, k := range ks {
								if i > 0 {
									m[k] = v2
								} else {
									m[k] = v
								}
							}
							return m
						default:
							m := map[string]types.ToolApprovalStatus{}
							for i, k := range ks {
								x := v
								if i > 0 {
									x = v2
								}
								s, _ := x.(string)
								m[k] = types.ToolApprovalStatus(s)
							}
							return m
						}
					}
					if (kind == "ss" || kind == "stat") && (vi > 5 || vj > 5) {
						continue
					}
					for _, tn := range tools {
						args := types.ToolApprovalOptions{ToolCall: types.ToolCall{ID: "c1", ToolName: tn, Arguments: map[string]interface{}{"a": 1}}}
						key := fmt.Sprintf("%v|%s|%v|%v|%s", ks, kind, v, v2, tn)
						sh := func() (out string) {
							defer func() {
								if r := recover(); r != nil {
									out = "PANIC"
								}
							}()
							return string(Shadow(build(), ShadowOptions{Enforce: true})(args).Status)
						}()
						rows = append(rows, "shadow|"+key+"|"+sh)
						for _, fb := range []types.ToolApprovalStatus{"", "denied"} {
							w := func() (out string) {
								defer func() {
									if r := recover(); r != nil {
										out = "PANIC"
									}
								}()
								return r116v4Resolve(WrapMCPTools(map[string]types.Tool{tn: {Name: tn}}, build(), fb).ToolApproval, args)
							}()
							rows = append(rows, "wrap/"+string(fb)+"|"+key+"|"+w)
						}
					}
				}
			}
		}
	}
	return rows
}

func r116v4Rank(s string) int {
	switch s {
	case "approved", "not-applicable", "", "unset":
		return 0
	case "user-approval":
		return 1
	}
	return 2
}

func TestR116verify4MapAmbiguityDifferential(t *testing.T) {
	rows := r116v4Rows()
	if out := os.Getenv("R116V4_OUT"); out != "" {
		if err := os.WriteFile(out, []byte(strings.Join(rows, "\n")+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	basePath := os.Getenv("R116V4_BASE")
	if basePath == "" {
		t.Skip("no v0.5.3 rows")
	}
	data, err := os.ReadFile(basePath)
	if err != nil {
		t.Fatal(err)
	}
	base := map[string]string{}
	for _, line := range strings.Split(strings.TrimSpace(string(data)), "\n") {
		i := strings.LastIndex(line, "|")
		base[line[:i]] = line[i+1:]
	}
	var looser, stricter []string
	for _, row := range rows {
		i := strings.LastIndex(row, "|")
		key, got := row[:i], row[i+1:]
		want, ok := base[key]
		if !ok {
			t.Fatalf("no base row for %s", key)
		}
		switch {
		case r116v4Rank(got) < r116v4Rank(want):
			looser = append(looser, fmt.Sprintf("%s: v0.5.3=%s tip=%s", key, want, got))
		case r116v4Rank(got) > r116v4Rank(want):
			stricter = append(stricter, key)
		}
	}
	sort.Strings(looser)
	if p := os.Getenv("R116V4_LOOSER"); p != "" {
		_ = os.WriteFile(p, []byte(strings.Join(looser, "\n")+"\n"), 0o644)
	}
	for i, l := range looser {
		if i < 40 {
			t.Errorf("LOOSER: %s", l)
		}
	}
	t.Logf("%d rows, %d stricter, %d looser", len(base), len(stricter), len(looser))
}
