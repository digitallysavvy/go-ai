package cycleguard

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

type r107iAmbig struct {
	r107iE1
	r107iE2
}
type r107iE1 struct{ Self *r107iAmbig }
type r107iE2 struct{ Self *r107iAmbig }

type r107iDepth struct {
	r107iDeep
	Self *r107iDepth
}
type r107iDeep struct{ Self *r107iDepth }

type r107iTagged struct {
	r107iT1
	r107iT2
}
type r107iT1 struct {
	Self *r107iTagged `json:"Self"`
}
type r107iT2 struct{ Self *r107iTagged }

type r107iNilEmb struct {
	*r107iE1
	X int
}

// Round 107 (cg note): the guard walked struct fields encoding/json does not
// write (a field shadowed by a shallower one of the same JSON name, or two
// ambiguous ones at one depth), so it could report a cycle for a value
// json.Marshal encodes. It now resolves fields by json's own rules: Check
// reports a cycle exactly when json.Marshal does.
func TestR107integCheckFollowsJSONFieldDominance(t *testing.T) {
	ambig := &r107iAmbig{}
	ambig.r107iE1.Self = ambig
	depth := &r107iDepth{}
	depth.r107iDeep.Self = depth
	depthTop := &r107iDepth{}
	depthTop.Self = depthTop
	tagged := &r107iTagged{}
	tagged.r107iT2.Self = tagged
	taggedHit := &r107iTagged{}
	taggedHit.r107iT1.Self = taggedHit
	nilEmb := &r107iNilEmb{X: 1}
	for _, c := range []struct {
		name string
		v    interface{}
	}{
		{"ambiguous embedded fields (json drops both)", ambig},
		{"embedded field shadowed by a shallower one", depth},
		{"shallower field holds the cycle", depthTop},
		{"untagged field loses to a tagged one", tagged},
		{"tagged field holds the cycle", taggedHit},
		{"nil embedded pointer", nilEmb},
	} {
		_, jerr := json.Marshal(c.v)
		jsonCycle := jerr != nil && strings.Contains(jerr.Error(), "cycle")
		err := Check(c.v)
		if jsonCycle != errors.Is(err, ErrCycle) {
			t.Errorf("%s: Check = %v, json.Marshal error = %v", c.name, err, jerr)
		}
	}
}
