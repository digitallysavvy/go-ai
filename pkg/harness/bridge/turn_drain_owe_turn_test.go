package bridge_test

import (
	"context"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/harness/bridge"
	"github.com/digitallysavvy/go-ai/pkg/harness/bridge/bridgetest"
)

// OweTurn's pay settles exactly the debt its call recorded: never a later debt,
// and nothing when that call recorded none.
func TestTurnDrainOweTurnPaysOnlyItsOwnDebt(t *testing.T) {
	newCh := func(t *testing.T) *bridge.Channel {
		t.Helper()
		mb := bridgetest.NewMemBridge()
		ch := bridge.NewChannel(bridge.ChannelOptions{Connect: mb.Connect})
		if err := ch.Open(context.Background(), false); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(ch.Close)
		return ch
	}

	t.Run("pay settles the recorded debt", func(t *testing.T) {
		ch := newCh(t)
		d := ch.TurnDrain()
		pay, recorded := d.OweTurn(ch)
		if !recorded || !d.Pending() {
			t.Fatalf("recorded=%v pending=%v, want both true", recorded, d.Pending())
		}
		pay()
		if d.Pending() {
			t.Fatal("still pending after pay")
		}
		pay() // idempotent
	})

	t.Run("pay leaves a later debt alone", func(t *testing.T) {
		ch := newCh(t)
		d := ch.TurnDrain()
		pay1, _ := d.OweTurn(ch)
		pay1()
		_, recorded := d.OweTurn(ch)
		if !recorded {
			t.Fatal("second debt not recorded")
		}
		pay1()
		if !d.Pending() {
			t.Fatal("an earlier turn's pay settled a later turn's debt")
		}
	})

	t.Run("a call that recorded nothing pays nothing", func(t *testing.T) {
		ch := newCh(t)
		d := ch.TurnDrain()
		_, _ = d.OweTurn(ch)
		pay2, recorded := d.OweTurn(ch)
		if recorded {
			t.Fatal("second OweTurn while one is pending recorded a debt")
		}
		pay2()
		if !d.Pending() {
			t.Fatal("the pay of a call that recorded nothing settled the pending debt")
		}
	})
}
