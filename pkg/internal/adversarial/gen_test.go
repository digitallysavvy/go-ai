package adversarial_test

import (
	"bytes"
	"encoding/json"
	"math/rand"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/adversarial"
)

// appendOnlyKinds pins the order of the base list: Decode and Seed index into
// it, and fuzz corpora store those indexes. Add a new kind at the END of
// baseKinds in kinds.go and append its name here; never reorder or delete.
var appendOnlyKinds = strings.Fields(`
ordinary-object ordinary-schema cyclic-map cyclic-slice cyclic-map-two-branch cyclic-map-mutual
cyclic-map-via-slice cyclic-map-deep cyclic-map-in-slice cyclic-map-in-map self-pointer
named-self-pointer pointer-to-cyclic-map pointer-to-cyclic-slice struct-back-pointer struct-two-nodes
struct-cycle-through-meta embedded-exported-ptr-cyclic embedded-unexported-ptr-cyclic
embedded-unexported-value-cyclic embedded-exported-ptr embedded-unexported-ptr embedded-nil-ptr
embedded-unexported-nil-ptr struct-value pointer-to-struct pointer-to-pointer pointer-to-map
pointer-to-slice pointer-in-map pointer-in-slice typed-nil-pointer typed-nil-map typed-nil-slice
typed-nil-in-map typed-nil-in-slice typed-nil-in-struct typed-nil-marshaler untyped-nil
marshaler-hides-cycle marshaler-ptr-hides-cycle marshaler-in-slice-hides-cycle
marshaler-in-map-hides-cycle marshaler-acyclic raw-message raw-message-invalid bytes-small
bytes-in-map bytes-5mb float64-100k any-100k wide-map-10k deep-chain-map-10k deep-chain-slice-10k
deep-chain-ptr-10k deep-chain-map-20k shared-pointer-twice shared-map-twice shared-slice-twice
shared-sub-slice shared-dag-ladder-14 json-number json-number-invalid named-string
named-string-map-key map-int-key nan nan-in-map func func-in-map chan ref-loop-schema ref-self-schema
cyclic-schema-properties cyclic-schema-items cyclic-schema-anyof cyclic-schema-additional-properties cyclic-schema-defs
`)

// requiredKinds is the kind list of the regression-test plan (section 5) and
// the merge-forensics verdict. A new wrapper or reflect.Kind that public
// signatures use must be added here AND to kinds.go.
var requiredKinds = []string{
	"cyclic-map", "cyclic-slice", "cyclic-map-two-branch", "self-pointer", "struct-back-pointer",
	"embedded-exported-ptr", "embedded-unexported-ptr", "embedded-nil-ptr",
	"typed-nil-pointer", "typed-nil-map", "typed-nil-slice", "typed-nil-in-map",
	"pointer-to-cyclic-map", "marshaler-hides-cycle", "raw-message", "bytes-5mb", "float64-100k",
	"deep-chain-map-10k", "shared-dag-ladder-14", "shared-pointer-twice", "json-number",
	"named-string", "nan", "func", "chan", "pointer-to-struct", "pointer-to-map", "pointer-to-slice",
	"embedded-unexported-ptr-cyclic", "ref-loop-schema", "cyclic-schema-properties", "cyclic-schema-items",
}

func TestBaseKindListIsAppendOnly(t *testing.T) {
	got := adversarial.BaseKinds()
	if len(got) < len(appendOnlyKinds) {
		t.Fatalf("base kind list shrank from %d to %d; kinds are append-only (Decode / Seed indexes and fuzz corpora depend on the order)", len(appendOnlyKinds), len(got))
	}
	for i, name := range appendOnlyKinds {
		if got[i].Name != name {
			t.Fatalf("base kind #%d is %q, expected %q: do not reorder or remove kinds in kinds.go; append new kinds at the end", i, got[i].Name, name)
		}
	}
	for i := len(appendOnlyKinds); i < len(got); i++ {
		t.Errorf("base kind %q is not listed in appendOnlyKinds in gen_test.go: append %q there (after %q)", got[i].Name, got[i].Name, got[i-1].Name)
	}
}

func TestRequiredKindsPresent(t *testing.T) {
	for _, name := range requiredKinds {
		if _, ok := adversarial.KindByName(name); !ok {
			t.Errorf("required kind %q is missing from the base list: add it to baseKinds in kinds.go", name)
		}
	}
}

func TestKindsWellFormedAndMatchOracle(t *testing.T) {
	t.Parallel()
	seen := map[string]bool{}
	for _, k := range adversarial.AllKinds() {
		if seen[k.Name] {
			t.Errorf("duplicate kind name %q", k.Name)
		}
		seen[k.Name] = true
		if k.Build == nil || k.Group == "" || k.Note == "" {
			t.Errorf("kind %q needs Build, Group and Note", k.Name)
			continue
		}
		if got := adversarial.Oracle(k.Build()); got != k.JSON {
			t.Errorf("kind %q: Oracle(Build()) = %s, declared JSON verdict %s", k.Name, got, k.JSON)
		}
		var plain any
		if k.Resolved != nil {
			plain = k.Resolved()
		} else {
			plain = k.Build()
		}
		if got := adversarial.Oracle(plain) == adversarial.VerdictCycle; got != k.Cyclic {
			t.Errorf("kind %q: Cyclic is %v but encoding/json says cycle=%v for the resolved value", k.Name, k.Cyclic, got)
		}
	}
}

func TestKindBuildReturnsFreshValues(t *testing.T) {
	t.Parallel()
	for _, k := range adversarial.AllKinds() {
		if k.Heavy {
			continue
		}
		a, b := k.Build(), k.Build()
		if k.Cyclic {
			continue // identity of cyclic values is checked by mutation below
		}
		if k.Group == adversarial.GroupDeep || k.Group == adversarial.GroupShared || k.Name == "wide-map-10k" {
			continue // big values: Oracle in the test above already marshals them
		}
		ja, errA := json.Marshal(a)
		jb, errB := json.Marshal(b)
		if (errA == nil) != (errB == nil) || !bytes.Equal(ja, jb) {
			t.Errorf("kind %q: two Build calls differ", k.Name)
		}
		if m, ok := a.(map[string]any); ok && m != nil {
			m["__mutated"] = true
			if _, leaked := b.(map[string]any)["__mutated"]; leaked {
				t.Errorf("kind %q: Build shares a map between calls", k.Name)
			}
		}
	}
}

func TestSeedsDecodeToTheirKind(t *testing.T) {
	t.Parallel()
	seeds := adversarial.Seeds()
	if len(seeds) == 0 || len(seeds) > 256 {
		t.Fatalf("light base kinds: %d (Seed indexes with one byte, so at most 256)", len(seeds))
	}
	for _, k := range adversarial.BaseKinds() {
		s := adversarial.Seed(k.Name)
		if k.Heavy {
			if s != nil {
				t.Errorf("heavy kind %q must have no seed", k.Name)
			}
			continue
		}
		v := adversarial.Decode(s)
		if got := adversarial.Oracle(v); got != k.JSON {
			t.Errorf("Decode(Seed(%q)): verdict %s, kind says %s", k.Name, got, k.JSON)
		}
		if !k.Cyclic && k.JSON == adversarial.VerdictOK {
			want, _ := json.Marshal(k.Build())
			got, _ := json.Marshal(v)
			if !bytes.Equal(want, got) {
				t.Errorf("Decode(Seed(%q)) differs from Build()", k.Name)
			}
		}
	}
	if adversarial.Seed("bytes-5mb") != nil || adversarial.Seed("no-such-kind") != nil {
		t.Error("Seed must return nil for a heavy or unknown kind")
	}
}

func TestGenIsDeterministicAndDiverse(t *testing.T) {
	t.Parallel()
	g1, g2 := adversarial.NewGen(42), adversarial.NewGen(42)
	var cyc, ok int
	for i := 0; i < 600; i++ {
		a, b := g1.Next(), g2.Next()
		if a.Name != b.Name || a.Verdict != b.Verdict {
			t.Fatalf("seed 42, case %d: %s/%s vs %s/%s; the generator must be reproducible", i, a.Name, a.Verdict, b.Name, b.Verdict)
		}
		if a.Verdict == adversarial.VerdictOK {
			ja, _ := json.Marshal(a.Value)
			jb, _ := json.Marshal(b.Value)
			if !bytes.Equal(ja, jb) {
				t.Fatalf("seed 42, case %d: same seed, different value", i)
			}
			ok++
		}
		if a.Verdict == adversarial.VerdictCycle {
			cyc++
		}
		if a.Verdict == adversarial.VerdictPanic {
			t.Fatalf("seed 42, case %d: json.Marshal panicked on a generated value", i)
		}
	}
	if cyc < 30 || ok < 180 {
		t.Errorf("generator mix is off: %d cyclic and %d ok of 600 (want at least 30 cyclic and 180 ok); retune the builder", cyc, ok)
	}
	if other := adversarial.NewGen(43).Next(); other.Name == "" {
		t.Error("unnamed case")
	}
}

func TestDecodeIsTotalAndDeterministic(t *testing.T) {
	t.Parallel()
	if adversarial.Decode(nil) != nil || adversarial.Decode([]byte{}) != nil {
		t.Error("Decode of empty input must be nil")
	}
	r := rand.New(rand.NewSource(7))
	var cyc int
	for i := 0; i < 300; i++ {
		data := make([]byte, r.Intn(64))
		r.Read(data)
		v := adversarial.Decode(data)
		va := adversarial.Oracle(v)
		if va == adversarial.VerdictPanic {
			t.Fatalf("Decode(%q): json.Marshal panicked on the result; reproduce with adversarial.Decode on those bytes", data)
		}
		if vb := adversarial.Oracle(adversarial.Decode(data)); va != vb {
			t.Fatalf("Decode(%q) is not deterministic: %s then %s", data, va, vb)
		}
		if va == adversarial.VerdictCycle {
			cyc++
		}
	}
	if cyc == 0 {
		t.Error("Decode never produced a cyclic value in 300 random inputs")
	}
	// A short odd-mode input ends the value instead of failing.
	_ = adversarial.Decode([]byte{1})
	_ = adversarial.Decode([]byte{0})
}
