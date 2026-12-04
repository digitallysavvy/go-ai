package cycleguard

import (
	"math"
	"math/big"
	"testing"
)

// Round 117: the 32-bit paths. A 386 / arm test binary cannot be executed on
// the darwin/arm64 host of the round (no emulator: qemu-user is not installed
// and the Docker daemon was not running), so the saturation of the counters is
// tested with the int limit injected (SetIntMaxForTest) at the 32-bit limit
// and at small limits, and satAdd is checked against big.Int. go vet for
// linux/386 and linux/arm compiles these tests.

func TestR117budgetSatAddAgainstBigInt(t *testing.T) {
	for _, max := range []int{1, 2, 127, 255, 1<<15 - 1, math.MaxInt32, math.MaxInt} {
		edge := []int{0, 1, 2, max / 2, max/2 + 1, max - 2, max - 1, max}
		for _, a := range edge {
			for _, b := range edge {
				if a < 0 || b < 0 || a > max || b > max {
					continue
				}
				want := new(big.Int).Add(big.NewInt(int64(a)), big.NewInt(int64(b)))
				if want.Cmp(big.NewInt(int64(max))) > 0 {
					want = big.NewInt(int64(max))
				}
				if got := satAdd(a, b, max); int64(got) != want.Int64() || got < 0 {
					t.Errorf("satAdd(%d, %d, %d) = %d, want %v", a, b, max, got, want)
				}
			}
		}
	}
}

// The counters of a Budget at the 32-bit limit: Work, a re-visit that closes and
// Repeated never go negative or wrap, and the verdict is the same as the
// unsaturated one for a count past the limit.
func TestR117budgetCountersSaturateAtTheInjectedIntLimit(t *testing.T) {
	for _, max := range []int{math.MaxInt32, 1 << 20} {
		restore := SetIntMaxForTest(max)
		b := NewBudget(1000)
		b.Work(max - 3)
		b.Work(2)
		b.Work(100) // past the limit of the platform: saturates
		if got := b.Total(); got != max {
			t.Errorf("max %d: Total = %d after Work past the limit, want %d", max, got, max)
		}
		b.Work(math.MaxInt32) // far past
		if got := b.Total(); got != max || b.Total() < 0 {
			t.Errorf("max %d: Total = %d after a huge Work, want %d", max, got, max)
		}
		restore()

		// a re-visit open while the work saturates: Repeated saturates too
		restore = SetIntMaxForTest(max)
		c := NewBudget(10)
		c.Work(c.probe + 1) // past the probe: re-entries count
		m := map[string]any{"a": 1}
		t1 := c.Enter(m)
		t2 := c.Enter(m) // a re-entry
		c.Work(max)      // saturates inside the re-visit
		if !c.Exceeded() {
			t.Errorf("max %d: a re-visit that did max work is not Exceeded (Repeated = %d)", max, c.Repeated())
		}
		c.Leave(t2)
		c.Leave(t1)
		if c.Repeated() < 0 || !c.Exceeded() || c.OpenDepth() != 0 {
			t.Errorf("max %d: after Leave: Repeated = %d, Exceeded = %v, open = %d", max, c.Repeated(), c.Exceeded(), c.OpenDepth())
		}
		restore()
	}
}

// Work(n) for an n that does not fit the counter is a no-op for n <= 0 and a
// saturation, never a wrap, for a large n.
func TestR117budgetWorkBytesAtTheInjectedIntLimit(t *testing.T) {
	restore := SetIntMaxForTest(math.MaxInt32)
	defer restore()
	b := NewBudget(WorkLimit)
	b.WorkBytes(math.MaxInt32) // 2^31 bytes: 2^25 units
	b.WorkBytes(-1)
	b.Work(-5)
	if got := b.Total(); got != math.MaxInt32>>budgetByteShift {
		t.Errorf("Total = %d, want %d", got, math.MaxInt32>>budgetByteShift)
	}
	for i := 0; i < 70; i++ { // 2^25 * 70 passes 2^31: saturates
		b.WorkBytes(math.MaxInt32)
	}
	if got := b.Total(); got != math.MaxInt32 || got < 0 {
		t.Errorf("Total = %d after 70 x 2^31 bytes, want %d", got, math.MaxInt32)
	}
}
