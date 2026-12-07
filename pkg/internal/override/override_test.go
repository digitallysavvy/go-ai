package override

import "testing"

type iface interface{ M() }
type impl struct{}

func (*impl) M() {}

func TestUnsetRule(t *testing.T) {
	var np *impl
	var nm map[string]any
	var ns []int
	var nc chan int
	var nf func()
	for name, tc := range map[string]struct {
		v     any
		unset bool
	}{
		"nil": {nil, true}, "typed nil ptr": {np, true}, "typed nil map": {nm, true}, "typed nil slice": {ns, true}, "typed nil chan": {nc, true},
		"typed nil func is set": {nf, false}, "empty map is set": {map[string]any{}, false}, "empty slice is set": {[]int{}, false},
		"value": {1, false}, "ptr": {&impl{}, false}, "iface holder": {iface(&impl{}), false},
	} {
		if got := Unset(tc.v); got != tc.unset {
			t.Errorf("%s: Unset = %v", name, got)
		}
	}
	if UnsetApproval(np) || !UnsetApproval(nm) || !UnsetApproval(nil) || UnsetApproval(map[string]any{}) {
		t.Error("UnsetApproval: only nil and a nil map are unset")
	}
	if First(np, nm, nil, 2, 3) != 2 || First(np) != nil {
		t.Error("First")
	}
	if string(Secret(nil, []byte{}, []byte("k"), []byte("z"))) != "k" || Secret([]byte{}) != nil {
		t.Error("Secret: empty is unset")
	}
}
