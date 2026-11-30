package schema

import (
	"reflect"
	"strings"
	"testing"
)

type r111core2Dash struct {
	Name string         `json:"name" validate:"required"`
	Up   *r111core2Dash `json:"-"`
}

type r111core2Hide struct {
	Name string `json:"name"`
	Up   *r111core2Hide
}

func (r111core2Hide) MarshalJSON() ([]byte, error) { return []byte(`{"name":"h"}`), nil }

type r111core2Unexp struct {
	Name string `json:"name"`
	up   *r111core2Unexp
}

type r111core2Skip struct {
	Name string         `json:"name"`
	Up   *r111core2Skip `json:"up" validate:"-"`
}

type r111core2Kids struct {
	Name string           `json:"name"`
	Kids []*r111core2Kids `json:"kids"`
}

type r111core2DiveKids struct {
	Name string               `json:"name"`
	Kids []*r111core2DiveKids `json:"kids" validate:"dive"`
}

// The struct validator walks validate tags, not json tags: a cycle it would
// follow for ever is an error whatever encoding/json writes, and one it never
// follows is not reported.
func TestR111core2StructValidateWalksWhatPlaygroundWalks(t *testing.T) {
	dash := &r111core2Dash{Name: "a"}
	dash.Up = dash
	hide := &r111core2Hide{Name: "a"}
	hide.Up = hide
	unexp := &r111core2Unexp{Name: "a"}
	unexp.up = unexp
	skip := &r111core2Skip{Name: "a"}
	skip.Up = skip
	kids := &r111core2Kids{Name: "a"}
	kids.Kids = []*r111core2Kids{kids}
	dive := &r111core2DiveKids{Name: "a"}
	dive.Kids = []*r111core2DiveKids{dive}
	for _, tc := range []struct {
		name  string
		v     interface{}
		cycle bool
	}{
		{"json dash back pointer", dash, true},
		{"marshaler hides the pointer", hide, true},
		{"unexported pointer", unexp, false},
		{"validate dash", skip, false},
		{"slice without dive", kids, false},
		{"slice with dive", dive, true},
	} {
		err := NewStructSchema(reflect.TypeOf(tc.v)).Validate(tc.v)
		if got := err != nil && strings.Contains(err.Error(), "reference to itself"); got != tc.cycle {
			t.Errorf("%s: err = %v, want cycle %v", tc.name, err, tc.cycle)
		}
	}
}
