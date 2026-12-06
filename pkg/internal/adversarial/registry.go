package adversarial

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strings"
	"sync"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/cycleguard"
)

// CyclePolicy says what an entry must do with a cyclic value.
type CyclePolicy int

const (
	// CycleTerminates: any outcome except a crash, panic or hang (the entry
	// cuts the cycle, returns an error, or never meets it).
	CycleTerminates CyclePolicy = iota
	// CycleError: the call must return a non-nil error for a cyclic kind
	// (the documented "reference cycle" error).
	CycleError
)

// Entry is one function under test.
type Entry struct {
	// Name is unique: "<package path under pkg/>.<function>", written as a
	// string literal so a lint can find it by parsing.
	Name string
	// Call runs the function on a value. It must not retain the value.
	Call func(v any) (any, error)
	// Groups lists the kind groups to run; nil means every group.
	Groups []string
	// Kinds, when set, lists the exact kind names to run and overrides Groups
	// (for an entry that accepts only a few shapes).
	Kinds []string
	// IncludeHeavy also runs heavy kinds.
	IncludeHeavy bool
	// OnCycle is the policy for kinds with Cyclic set.
	OnCycle CyclePolicy
	// ErrContains, for CycleError, is a substring the error text must contain.
	ErrContains string
	// Skip maps a kind name to the reason it is skipped. Use it only for a
	// known defect: "known defect: <id>, see <report>".
	Skip map[string]string
	// Check, when set, is an extra assertion on each outcome; a non-nil error
	// fails the kind.
	Check func(k Kind, o Outcome) error
}

var nameRE = regexp.MustCompile(`^[a-z][a-z0-9_/]*\.[A-Za-z_][A-Za-z0-9_.-]*$`)

var (
	entriesMu sync.Mutex
	entries   = map[string]Entry{}
)

// Register adds an entry. It panics on a bad or duplicate name or a nil Call,
// so a mistake fails at package init, not silently.
func Register(e Entry) {
	if !nameRE.MatchString(e.Name) {
		panic(fmt.Sprintf("adversarial.Register: entry name %q must look like \"schema.ApplyDefaults\" (package path under pkg/, a dot, the function)", e.Name))
	}
	if e.Call == nil {
		panic(fmt.Sprintf("adversarial.Register: entry %q has no Call", e.Name))
	}
	entriesMu.Lock()
	defer entriesMu.Unlock()
	if _, dup := entries[e.Name]; dup {
		panic(fmt.Sprintf("adversarial.Register: duplicate entry %q", e.Name))
	}
	entries[e.Name] = e
}

// Entries returns the registered entries sorted by name.
func Entries() []Entry {
	entriesMu.Lock()
	defer entriesMu.Unlock()
	out := make([]Entry, 0, len(entries))
	for _, e := range entries {
		out = append(out, e)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// Lookup finds an entry by name.
func Lookup(name string) (Entry, bool) {
	entriesMu.Lock()
	defer entriesMu.Unlock()
	e, ok := entries[name]
	return e, ok
}

// KindsFor returns the kinds an entry runs: its Kinds, or its groups, minus heavy kinds
// unless IncludeHeavy, in AllKinds order.
func (e Entry) KindsFor() []Kind {
	var out []Kind
	for _, k := range AllKinds() {
		if k.Heavy && !e.IncludeHeavy {
			continue
		}
		if len(e.Kinds) > 0 {
			if !contains(e.Kinds, k.Name) {
				continue
			}
		} else if len(e.Groups) > 0 && !contains(e.Groups, k.Group) {
			continue
		}
		out = append(out, k)
	}
	return out
}

// validate reports an entry that would run no kind, or names a kind or group
// that does not exist: such an entry passed every check without calling the
// function (a misspelled kind name is filtered out, not rejected). It runs
// when the entry is run, not at Register, because a package's own kinds may
// register after its entries.
func (e Entry) validate() error {
	groups := map[string]bool{}
	for _, k := range AllKinds() {
		groups[k.Group] = true
	}
	for _, kn := range e.Kinds {
		if _, ok := KindByName(kn); !ok {
			return fmt.Errorf("adversarial: entry %q lists kind %q, which is not registered", e.Name, kn)
		}
	}
	if len(e.Kinds) == 0 {
		for _, g := range e.Groups {
			if !groups[g] {
				return fmt.Errorf("adversarial: entry %q lists group %q, which has no registered kind", e.Name, g)
			}
		}
	}
	for kn := range e.Skip {
		if _, ok := KindByName(kn); !ok {
			return fmt.Errorf("adversarial: entry %q skips kind %q, which is not registered", e.Name, kn)
		}
	}
	if len(e.KindsFor()) == 0 {
		return fmt.Errorf("adversarial: entry %q runs no kind (its kinds or groups are all heavy without IncludeHeavy)", e.Name)
	}
	return nil
}

func contains(ss []string, s string) bool {
	for _, x := range ss {
		if x == s {
			return true
		}
	}
	return false
}

// Outcome is what one call did. Exactly one of Panic, Err, or neither is set.
type Outcome struct {
	Err   string `json:"err,omitempty"`   // error text
	Panic string `json:"panic,omitempty"` // recovered panic value
	Out   string `json:"out,omitempty"`   // bounded rendering of the result
}

const maxOut = 4096

func render(v any) string {
	if v == nil {
		return ""
	}
	b, err := marshal(v)
	if err != nil {
		return fmt.Sprintf("(unmarshalable %T)", v)
	}
	if len(b) > maxOut {
		return fmt.Sprintf("sha256:%x len:%d", sha256.Sum256(b), len(b))
	}
	return string(b)
}

// Invoke runs the entry on a fresh value of the kind, recovering a panic. It
// cannot recover a fatal stack overflow: use Run for that.
func Invoke(e Entry, k Kind) (o Outcome) {
	defer func() {
		if r := recover(); r != nil {
			o = Outcome{Panic: fmt.Sprint(r)}
		}
	}()
	out, err := e.Call(k.Build())
	o.Out = render(out)
	if err != nil {
		o.Err = err.Error()
	}
	return o
}

// Verify applies the entry's policy to one outcome and returns a
// self-explaining error, or nil.
func Verify(e Entry, k Kind, o Outcome) error {
	if o.Panic != "" {
		return fmt.Errorf("%s panicked on kind %q (group %s): %s\n  reproduce: build adversarial.KindByName(%q).Build() and pass it to the entry", e.Name, k.Name, k.Group, o.Panic, k.Name)
	}
	if k.Cyclic && e.OnCycle == CycleError {
		if o.Err == "" {
			return fmt.Errorf("%s accepted cyclic kind %q (group %s) without an error (policy CycleError); result %q\n  reproduce: adversarial.KindByName(%q).Build()", e.Name, k.Name, k.Group, o.Out, k.Name)
		}
		if e.ErrContains != "" && !strings.Contains(o.Err, e.ErrContains) {
			return fmt.Errorf("%s returned an error for cyclic kind %q that does not contain %q: %s", e.Name, k.Name, e.ErrContains, o.Err)
		}
	}
	if e.Check != nil {
		if err := e.Check(k, o); err != nil {
			return fmt.Errorf("%s, kind %q: %w", e.Name, k.Name, err)
		}
	}
	return nil
}

// FuzzBody returns the function body for f.Fuzz: it decodes the bytes, calls
// the entry in process and applies Verify. A recovered panic or a policy
// violation fails; a fatal overflow or hang is reported by the fuzz engine as
// a crasher whose input goes to testdata/fuzz. The kind used for the policy is
// derived with Oracle on the decoded value.
func FuzzBody(e Entry) func(t *testing.T, data []byte) {
	return func(t *testing.T, data []byte) {
		v := Decode(data)
		kd := Kind{Name: "fuzz-decoded", Group: "fuzz", Cyclic: Oracle(v) == VerdictCycle, JSON: Oracle(v), Build: func() any { return v }}
		if err := Verify(e, kd, Invoke(e, kd)); err != nil {
			t.Fatalf("%v\n  input bytes: %q", err, data)
		}
	}
}

// marshal is json.Marshal for a value the product produced: a value that
// reaches itself through pointers alone is an error (as encoding/json reports
// it up to Go 1.26), where Go 1.27's encoder would recurse until the stack is
// exhausted.
func marshal(v any) ([]byte, error) {
	// Only a loop is the check's to report here: a value nested deeper than
	// the walk goes is the encoder's to judge (it has no limit up to Go 1.26
	// and one of 10000 levels from Go 1.27).
	if err := cycleguard.FindJSONLoop(v); err != nil && !errors.Is(err, cycleguard.ErrTooDeep) {
		return nil, err
	}
	return json.Marshal(v)
}
