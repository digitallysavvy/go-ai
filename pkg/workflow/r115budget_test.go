package workflow

import (
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/adversarial"
	"github.com/digitallysavvy/go-ai/pkg/internal/cycleguard"
)

// r115budget invariant for the validator. (i) The generic walk is linear in
// the distinct containers (the memo; r113dag tests). (ii) The typed subtrees
// reach encoding/json, whose output expands shared containers: the one
// pre-pass of the budget walks them. Rejection is an issue (the too-large
// text) where the validator reports issues.

type r115budgetLeaf struct {
	Type string `json:"type"`
	N    int    `json:"n"`
}
type r115budgetObj struct {
	Name  string                     `json:"name"`
	Items map[string]*r115budgetLeaf `json:"items"`
}

func r115budgetObject(c int) *r115budgetObj {
	o := &r115budgetObj{Name: "o", Items: map[string]*r115budgetLeaf{}}
	for i := 0; i < c; i++ {
		o.Items[fmt.Sprintf("k%04d", i)] = &r115budgetLeaf{Type: "string", N: i}
	}
	return o
}

func TestR115budgetValidatorTypedPlainTreeAccepted(t *testing.T) {
	n := 100_000
	if os.Getenv("R115_BIG") != "" {
		n = 1_000_000
	}
	leaves := make([]r115budgetLeaf, n)
	for i := range leaves {
		leaves[i] = r115budgetLeaf{Type: "x", N: i}
	}
	got := collectActionableErrors(map[string]interface{}{"x": leaves}, map[string]interface{}{}, nil, "data")
	if len(got) != 0 {
		t.Fatalf("plain typed tree of %d values: %v", 3*n, got)
	}
}

// One typed object (100 or 1,000 sub-objects) referenced from 1,000 places is
// accepted.
func TestR115budgetValidatorTypedModestSharingAccepted(t *testing.T) {
	for _, c := range []int{100, 1000} {
		obj := r115budgetObject(c)
		items := make([]interface{}, 1000)
		for i := range items {
			items[i] = map[string]interface{}{"o": obj, "i": i}
		}
		if got := collectActionableErrors(items, map[string]interface{}{}, nil, "data"); len(got) != 0 {
			t.Fatalf("%d-object from 1,000 places: %v", c, got)
		}
	}
}

func TestR115budgetValidatorTypedLaddersFailClosedAfterBoundedWork(t *testing.T) {
	for _, l := range adversarial.Ladders {
		if l.Name == "map" || l.Name == "slice" {
			continue // generic: the memo, not the budget
		}
		for _, k := range []int{24, 30, 40, 60} {
			got := collectActionableErrors(map[string]interface{}{"x": l.Build(k)}, map[string]interface{}{}, nil, "data")
			if len(got) == 0 || !strings.Contains(strings.Join(got, ","), "too large") {
				t.Fatalf("%s %d levels: issues = %v", l.Name, k, got)
			}
		}
		adversarial.AssertLinearSteps(t, "marshaledTooLarge", l.Name, 24, 2*cycleguard.WorkLimit, func(levels int) int {
			st := &ajvViewState{}
			if !st.marshaledTooLarge(l.Build(levels)) {
				t.Fatalf("%s %d levels not too large", l.Name, levels)
			}
			return st.budget.Total()
		})
	}
}
