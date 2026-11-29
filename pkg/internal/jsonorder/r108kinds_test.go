package jsonorder

import "testing"

func TestR108kindsStringifyAndPlainAcceptEveryKind(t *testing.T) {
	wrap := func(v interface{}) []interface{} {
		o := New()
		o.Set("a", v)
		o.Set("b", v)
		return []interface{}{v, []interface{}{v, v}, o, FromMap(map[string]interface{}{"a": v, "b": []interface{}{v}})}
	}
	r108kindsRun(t, "Stringify", 600, func(v interface{}) interface{} {
		var out []string
		for _, in := range wrap(v) {
			out = append(out, Stringify(in))
		}
		return out
	})
	r108kindsRun(t, "Plain", 600, func(v interface{}) interface{} {
		var out []interface{}
		for _, in := range wrap(v) {
			out = append(out, Plain(in))
		}
		return out
	})
}
