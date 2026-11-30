package providerutils

import (
	"encoding/json"
	"errors"
	"math"
	"math/rand"
	"reflect"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/cycleguard"
)

type r110provfixTyped struct {
	Name  string            `json:"name"`
	Tags  []string          `json:"tags,omitempty"`
	Attrs map[string]string `json:"attrs,omitempty"`
	N     *int              `json:"n"`
}

func r110provfixValue(r *rand.Rand, depth int) interface{} {
	n := 9
	if depth > 3 {
		n = 6
	}
	switch r.Intn(n) {
	case 0:
		return nil
	case 1:
		return r.Intn(2) == 0
	case 2:
		return float64(r.Intn(2000)-1000) / float64(1+r.Intn(8))
	case 3:
		return r.Intn(1 << 20)
	case 4, 5:
		pool := []string{"", "a", "<tag>&amp;", "line\nbreak\t", "  ", "héllo \U0001F600", `quote"back\slash`, "\x01\x1f"}
		return pool[r.Intn(len(pool))]
	case 6:
		m := map[string]interface{}{}
		for i, k := 0, r.Intn(5); i < k; i++ {
			m[string(rune('a'+r.Intn(26)))+string(rune('a'+r.Intn(3)))] = r110provfixValue(r, depth+1)
		}
		return m
	case 7:
		s := make([]interface{}, r.Intn(5))
		for i := range s {
			s[i] = r110provfixValue(r, depth+1)
		}
		return s
	default:
		x := r.Intn(9)
		t := r110provfixTyped{Name: "n<" + string(rune('a'+r.Intn(5))), N: &x}
		if r.Intn(2) == 0 {
			t.Tags = []string{"x", "<y>"}
			t.Attrs = map[string]string{"k": "v&"}
		}
		if r.Intn(2) == 0 {
			return &t
		}
		return t
	}
}

func r110provfixDecode(t *testing.T, s string) interface{} {
	t.Helper()
	var v interface{}
	if err := json.Unmarshal([]byte(s), &v); err != nil {
		t.Fatalf("invalid JSON %q: %v", s, err)
	}
	return v
}

// Ordinary values: the checked encoder gives valid JSON that means what
// encoding/json gives (key order and HTML escaping aside).
func TestR110provfixStringifyOrderedErrMatchesEncodingJSON(t *testing.T) {
	r := rand.New(rand.NewSource(110))
	orders := map[string][]string{"": {"b", "a"}, "a": {"z"}}
	for i := 0; i < 4000; i++ {
		v := map[string]interface{}{"v": r110provfixValue(r, 0), "b": r110provfixValue(r, 0)}
		got, err := StringifyOrderedErr(v, orders)
		if err != nil {
			t.Fatalf("#%d: %v", i, err)
		}
		want, err := json.Marshal(v)
		if err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(r110provfixDecode(t, got), r110provfixDecode(t, string(want))) {
			t.Fatalf("#%d: got %s, want %s", i, got, want)
		}
		if plain := StringifyOrdered(v, orders); plain != got {
			t.Fatalf("#%d: StringifyOrdered %s differs from the checked text %s", i, plain, got)
		}
	}
}

func TestR110provfixStringifyOrderedErrRejectsUnencodable(t *testing.T) {
	cyc := map[string]interface{}{"x": 1}
	cyc["self"] = cyc
	slice := make([]interface{}, 1)
	slice[0] = slice
	for name, v := range map[string]interface{}{
		"cyclicMap":   cyc,
		"cyclicSlice": slice,
		"chan":        make(chan int),
		"func":        func() {},
		"complex":     complex(1, 2),
		"inStruct":    struct{ C chan int }{make(chan int)},
	} {
		for _, shape := range []string{"top", "nested", "inSlice"} {
			var body interface{}
			switch shape {
			case "top":
				body = map[string]interface{}{"prompt": "a", "opt": v}
			case "nested":
				body = map[string]interface{}{"prompt": "a", "opt": map[string]interface{}{"deep": []interface{}{v}}}
			default:
				body = map[string]interface{}{"prompt": "a", "list": []map[string]interface{}{{"k": v}}}
			}
			out, err := StringifyOrderedErr(body, map[string][]string{"": {"prompt"}})
			if err == nil || out != "" {
				t.Errorf("%s/%s: got (%q, %v), want an error", name, shape, out, err)
				continue
			}
			if (name == "cyclicMap" || name == "cyclicSlice") && !errors.Is(err, cycleguard.ErrCycle) && !strings.Contains(err.Error(), "cycle") {
				t.Errorf("%s/%s: %v does not name the cycle", name, shape, err)
			}
			if !strings.Contains(err.Error(), "request body") {
				t.Errorf("%s/%s: %v", name, shape, err)
			}
		}
	}
	// NaN and Inf stay JSON null (JSON.stringify), not an error.
	out, err := StringifyOrderedErr(map[string]interface{}{"t": math.NaN(), "u": math.Inf(1)}, nil)
	if err != nil || out != `{"t":null,"u":null}` {
		t.Errorf("non-finite = (%q, %v)", out, err)
	}
	// A value shared twice is not a cycle.
	shared := map[string]interface{}{"a": 1}
	if _, err := StringifyOrderedErr(map[string]interface{}{"x": shared, "y": shared}, nil); err != nil {
		t.Errorf("shared acyclic value: %v", err)
	}
}
