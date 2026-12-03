package telemetry

import (
	"fmt"
	"math"
	"strings"
	"testing"
)

type r116vrnPanicM struct{}

func (r116vrnPanicM) MarshalJSON() ([]byte, error) { panic("boom") }

type r116vrnErrM struct{}

func (r116vrnErrM) MarshalJSON() ([]byte, error) { return nil, fmt.Errorf("nope") }

func TestR116verifyredactnormalGranularity(t *testing.T) {
	cyc := map[string]interface{}{}
	cyc["me"] = cyc
	bad := map[string]interface{}{
		"nan": math.NaN(), "inf": math.Inf(1), "complex": complex(1, 2), "panic": r116vrnPanicM{}, "err": r116vrnErrM{},
		"cycle": cyc, "func": func() {}, "chan": make(chan int), "intkey": map[complex64]int{1: 1},
	}
	for name, b := range bad {
		body := map[string]interface{}{
			"model": "m", "messages": []interface{}{map[string]interface{}{"role": "user", "content": "hi"}},
			"tools":  []interface{}{map[string]interface{}{"type": "mcp", "authorization": "S"}},
			"result": b,
		}
		out, ch := redactBody(body)
		m, _ := out.(map[string]interface{})
		if !ch || m == nil || m["model"] != "m" || m["messages"] == nil {
			t.Errorf("%s: the readable members were lost: changed=%v out=%.150s", name, ch, fmt.Sprint(out))
			continue
		}
		if r116vrnDumpHas(out, "S") && fmt.Sprint(m["tools"]) != "[map[authorization:[redacted] type:mcp]]" {
			t.Errorf("%s: tools not redacted: %v", name, m["tools"])
		}
		switch name {
		case "complex", "err", "panic", "intkey":
			if m["result"] != redactedToolValue {
				t.Errorf("%s: unreadable member not replaced: %v", name, m["result"])
			}
		}
	}
	// no rule key at all: the unreadable member must still not come back in the original
	out0, ch0 := redactBody(map[string]interface{}{"model": "m", "result": complex(1, 2)})
	if m0, _ := out0.(map[string]interface{}); !ch0 || m0["result"] != redactedToolValue {
		t.Errorf("unreadable member without rule keys: changed=%v out=%v", ch0, out0)
	}
	// the unreadable member IS the rule position: the credential must not
	// survive in the original value that comes back
	cyc2 := make([]interface{}, 2)
	cyc2[0] = map[string]interface{}{"type": "mcp", "authorization": r116vrnM}
	cyc2[1] = cyc2
	out, ch := redactBody(map[string]interface{}{"tools": cyc2, "model": "m"})
	if !ch || r116vrnLeaksText(fmt.Sprint(out)) || strings.Contains(r115redactDump(out), r116vrnM) {
		t.Errorf("unreadable tools list kept the credential: %v", out)
	}
	out, ch = redactBody(map[string]interface{}{"tools": []interface{}{map[string]interface{}{"type": "mcp", "authorization": r116vrnM, "x": complex(1, 2)}}})
	if !ch || strings.Contains(r115redactDump(out), r116vrnM) {
		t.Errorf("tool with an unreadable member kept the credential: %v", out)
	}
}

func r116vrnDumpHas(v interface{}, sub string) bool { return strings.Contains(r115redactDump(v), sub) }
