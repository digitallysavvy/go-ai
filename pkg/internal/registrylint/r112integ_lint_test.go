package registrylint

import "testing"

// A function whose only cycleguard use is a guarded formatter is a format call
// site (fmt-values lint), not a walker guard site; any other cycleguard use
// still makes it a guard site.
func TestR112integFormatterOnlyCallersAreNotGuardSites(t *testing.T) {
	cases := []struct {
		idents []string
		want   bool
	}{
		{[]string{"cycleguard.Sprint"}, false},
		{[]string{"cycleguard.Sprintf", "fmt.Errorf"}, false},
		{[]string{"cycleguard.Errorf"}, false},
		{[]string{"cycleguard.Fprintf"}, false},
		{[]string{"cycleguard.Errorf", "cycleguard.Check"}, true},
		{[]string{"cycleguard.New"}, true},
		{[]string{"cycleguard.Path"}, true},
		{[]string{"cycleguard.CatchMarshal"}, true},
		{[]string{"cycleguard.ErrCycle"}, false},
		{[]string{"cycleguard.ErrCycle", "cycleguard.Check"}, true},
		{[]string{"fmt.Sprintf"}, false},
	}
	for _, c := range cases {
		n := &walkersNode{idents: map[string]bool{}}
		for _, id := range c.idents {
			n.idents[id] = true
		}
		if got := walkersUsesCycleguard(n); got != c.want {
			t.Errorf("walkersUsesCycleguard(%v) = %v, want %v", c.idents, got, c.want)
		}
	}
}
