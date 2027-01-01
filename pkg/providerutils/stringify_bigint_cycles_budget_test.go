package providerutils

import (
	"errors"
	"fmt"
	"math/big"
	"strings"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/internal/cycleguard"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/providerutils/jsonstr"
)

type bigIntLadderNode struct {
	A any `json:"a"`
	B any `json:"b"`
}

// stringifyWithin runs StringifyWithBigIntAndCycles and fails the test when it
// does not return within the guard. A late walk is then waited for before the
// test ends, so it does not run on beside the next subtests (a walk that never
// returns is stopped by the package timeout).
func stringifyWithin(t *testing.T, v any, guard time.Duration) (string, error) {
	t.Helper()
	type res struct {
		s   string
		err error
	}
	done := make(chan res, 1)
	go func() {
		s, err := StringifyWithBigIntAndCycles(v)
		done <- res{s, err}
	}()
	select {
	case r := <-done:
		return r.s, r.err
	case <-time.After(guard):
		t.Errorf("StringifyWithBigIntAndCycles did not return within %v", guard)
		<-done
		t.FailNow()
		return "", nil
	}
}

// A ladder (level k holds level k-1 twice: 2^40 paths behind 40 containers) is
// rejected with the shared-value error after bounded work, whatever kind of
// container the levels are: the walk itself (maps, slices, arrays, pointers)
// or encoding/json behind it (structs, typed slices of structs).
func TestStringifyWithBigIntAndCyclesRejectsLadders(t *testing.T) {
	rungs := map[string]func(b any) any{
		"map":            func(b any) any { return map[string]any{"a": b, "b": b} },
		"slice":          func(b any) any { return []any{b, b} },
		"array":          func(b any) any { return [2]any{b, b} },
		"pointer to map": func(b any) any { m := map[string]any{"a": b, "b": b}; return &m },
		"pointer to slice": func(b any) any {
			s := []any{b, b}
			return &s
		},
		"pointer to struct":  func(b any) any { return &bigIntLadderNode{b, b} },
		"struct":             func(b any) any { return bigIntLadderNode{b, b} },
		"slice of structs":   func(b any) any { return []bigIntLadderNode{{b, b}} },
		"map of struct":      func(b any) any { return map[string]bigIntLadderNode{"n": {b, b}} },
		"big int under maps": func(b any) any { return map[string]any{"n": big.NewInt(1), "a": b, "b": b} },
	}
	for name, rung := range rungs {
		t.Run(name, func(t *testing.T) {
			var v any = "leaf"
			for i := 0; i < 40; i++ {
				v = rung(v)
			}
			out, err := stringifyWithin(t, v, 60*time.Second)
			if !errors.Is(err, jsonstr.ErrSharedValueTooLarge) {
				t.Fatalf("got %d bytes, err %v; want ErrSharedValueTooLarge", len(out), err)
			}
		})
	}
}

// A container shared by many paths is written once per path (as
// JSON.stringify does) until the text repeated inside shared containers passes
// the budget; then the value is rejected. The output is bounded: what is
// accepted is at most the budget plus the value's own size, in units of one
// value or 64 bytes of text.
func TestStringifyWithBigIntAndCyclesWideSharedOutputIsBounded(t *testing.T) {
	const limit = 1 << 14
	defer cycleguard.SetWorkLimitForTest(limit)()
	const perUnit = 64 + 16 // 64 bytes of text per unit, plus JSON punctuation
	shapes := map[string]func(n int) (v any, distinct int){
		"one wide map referenced n times": func(n int) (any, int) {
			inner := map[string]any{}
			for i := 0; i < 64; i++ {
				inner[fmt.Sprintf("k%02d", i)] = i
			}
			outer := make([]any, n)
			for i := range outer {
				outer[i] = inner
			}
			return outer, 64 + n
		},
		"one long string map referenced n times": func(n int) (any, int) {
			inner := map[string]any{"s": strings.Repeat("x", 1<<12)}
			outer := make([]any, n)
			for i := range outer {
				outer[i] = inner
			}
			return outer, (1<<12)/64 + 2 + n
		},
		"one big integer referenced n times": func(n int) (any, int) {
			b, _ := new(big.Int).SetString("1"+strings.Repeat("0", 1<<12), 10)
			inner := map[string]any{"n": b}
			outer := make([]any, n)
			for i := range outer {
				outer[i] = inner
			}
			return outer, (1<<12)/64 + 2 + n
		},
	}
	for name, shape := range shapes {
		t.Run(name, func(t *testing.T) {
			rejected := false
			for n := 1; n <= 1<<14; n *= 2 {
				v, distinct := shape(n)
				out, err := stringifyWithin(t, v, 60*time.Second)
				if err != nil {
					if !errors.Is(err, jsonstr.ErrSharedValueTooLarge) {
						t.Fatalf("n=%d: unexpected error %v", n, err)
					}
					rejected = true
					continue
				}
				if bound := perUnit * (limit + 1<<16 + distinct); len(out) > bound {
					t.Fatalf("n=%d: %d bytes written, bound %d", n, len(out), bound)
				}
			}
			if !rejected {
				t.Fatal("no size of the shared value was rejected")
			}
		})
	}
}

// A plain tree of any size is never rejected: no container is met twice.
func TestStringifyWithBigIntAndCyclesAcceptsLargePlainTree(t *testing.T) {
	defer cycleguard.SetWorkLimitForTest(1000)()
	items := make([]any, 20000)
	for i := range items {
		items[i] = map[string]any{"i": i, "n": big.NewInt(int64(i))}
	}
	out, err := StringifyWithBigIntAndCycles(map[string]any{"items": items})
	if err != nil {
		t.Fatalf("plain tree rejected: %v", err)
	}
	if !strings.Contains(out, `{"i":19999,"n":"19999"}`) {
		t.Fatalf("last item missing: %.200s", out[len(out)-200:])
	}
}

// The checks the OpenAI chat and OpenAI-compatible chat models run before
// building a request report the rejection as an ArgumentError that names the
// tool part and keeps the cause.
func TestCheckToolPartsEncodableWithBigIntAndCyclesRejectsLadder(t *testing.T) {
	var v any = "leaf"
	for i := 0; i < 40; i++ {
		v = map[string]any{"a": v, "b": v}
	}
	msgs := []types.Message{{Role: types.RoleAssistant, Content: []types.ContentPart{
		types.ToolCallContent{ToolCallID: "c1", ToolName: "t", Arguments: map[string]interface{}{"x": v}},
	}}}
	done := make(chan error, 1)
	go func() { done <- CheckToolPartsEncodableWithBigIntAndCycles(msgs) }()
	var err error
	select {
	case err = <-done:
	case <-time.After(60 * time.Second):
		t.Fatal("check did not return")
	}
	var arg *providererrors.InvalidArgumentError
	if !errors.As(err, &arg) || !errors.Is(err, jsonstr.ErrSharedValueTooLarge) {
		t.Fatalf("got %T %v; want an InvalidArgumentError wrapping ErrSharedValueTooLarge", err, err)
	}
	if !strings.Contains(err.Error(), `"c1"`) {
		t.Fatalf("error does not name the tool call: %v", err)
	}
}

type stringifyPtrMarshal struct{ V int }

func (*stringifyPtrMarshal) MarshalJSON() ([]byte, error) { return []byte(`"pm"`), nil }

// An element of a slice is addressable: encoding/json calls a MarshalJSON with
// a pointer receiver for it, and so does the walk.
func TestStringifyWithBigIntAndCyclesPointerReceiverMarshaler(t *testing.T) {
	v := []stringifyPtrMarshal{{1}}
	want, err := jsonstr.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	got, err := StringifyWithBigIntAndCycles(v)
	if err != nil || got != string(want) || got != `["pm"]` {
		t.Fatalf("got %s, %v; want %s", got, err, want)
	}
}
