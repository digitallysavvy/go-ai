package ai

import "testing"

type r116revbudgetItem struct{ A, B, C int }
type r116revbudgetSub struct{ Items []r116revbudgetItem }

func r116revbudgetPlaces(typed bool, items, places int) any {
	sub := &r116revbudgetSub{Items: make([]r116revbudgetItem, items)}
	generic := make([]any, items)
	for i := range generic {
		generic[i] = map[string]any{"A": 0, "B": 0, "C": 0}
	}
	out := make([]any, places)
	for i := range out {
		if typed {
			out[i] = sub
		} else {
			out[i] = generic
		}
	}
	return out
}

// The same data as a typed pointer or as generic maps meets the same budget
// (lowered so the test is small): accepted and rejected at the same size.
func TestR116revbudgetTypedAndGenericSharingAgree(t *testing.T) {
	old := maxCanonicalWork
	maxCanonicalWork = 400_000
	defer func() { maxCanonicalWork = old }()
	for _, items := range []int{500, 900, 980, 1000, 1100, 1500} { // 4 units an item, 100 places
		g, ty := r116revbudgetPlaces(false, items, 100), r116revbudgetPlaces(true, items, 100)
		_, ge := canonicalJSON(g)
		_, te := canonicalJSON(ty)
		_, gf := hashFingerprintCanonical(g)
		_, tf := hashFingerprintCanonical(ty)
		t.Logf("%d items: canonical generic=%v typed=%v; fingerprint generic=%v typed=%v", items, ge == nil, te == nil, gf == nil, tf == nil)
		if items <= 1100 && (ge != nil || te != nil || gf != nil || tf != nil) {
			t.Errorf("%d items rejected", items)
		}
		if items >= 1500 && (ge == nil || te == nil || gf == nil || tf == nil) {
			t.Errorf("%d items accepted", items)
		}
	}
}
