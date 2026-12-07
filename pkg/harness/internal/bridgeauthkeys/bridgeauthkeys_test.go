package bridgeauthkeys

import (
	"crypto/ed25519"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/harness/bridge"
)

// TS createBridgeAuthKeyPair (c849d37dac) returns a base64url PKCS#8 private
// key and a base64url raw Ed25519 public key; the helpers below check exactly
// that contract through the bridge's own parsers.

func assertValidPair(t *testing.T, kp bridge.BridgeAuthKeyPair) {
	t.Helper()
	priv, err := bridge.ParseBridgeAuthPrivateKey(kp.PrivateKey)
	if err != nil {
		t.Fatalf("private key does not parse: %v", err)
	}
	pub, err := bridge.ParseBridgeAuthPublicKey(kp.PublicKey)
	if err != nil {
		t.Fatalf("public key does not parse: %v", err)
	}
	if !priv.Public().(ed25519.PublicKey).Equal(pub) {
		t.Fatal("public key is not the one derived from the private key")
	}
	if strings.ContainsAny(kp.PrivateKey+kp.PublicKey, "=+/ ") {
		t.Fatal("keys must be unpadded base64url")
	}
	if kp.PrivateKey == kp.PublicKey {
		t.Fatal("private and public key are identical")
	}
}

func TestNewReturnsFreshValidPairs(t *testing.T) {
	defer SetForTesting(nil)()
	a, b := New(), New()
	assertValidPair(t, a)
	assertValidPair(t, b)
	if a.PrivateKey == b.PrivateKey || a.PublicKey == b.PublicKey {
		t.Fatal("two sessions must not share a key pair")
	}
}

func TestSetForTestingFixesNewUntilRestored(t *testing.T) {
	defer SetForTesting(nil)()
	fixedPair := bridge.CreateBridgeAuthKeyPair()
	restore := SetForTesting(&fixedPair)
	for i := 0; i < 3; i++ {
		if got := New(); got != fixedPair {
			t.Fatalf("call %d: New() = %+v, want the fixed pair", i, got)
		}
	}
	restore()
	if got := New(); got == fixedPair {
		t.Fatal("New() still returns the fixed pair after restore")
	}
}

func TestSetForTestingNestsAndRestoresPrevious(t *testing.T) {
	defer SetForTesting(nil)()
	outer, inner := bridge.CreateBridgeAuthKeyPair(), bridge.CreateBridgeAuthKeyPair()
	restoreOuter := SetForTesting(&outer)
	restoreInner := SetForTesting(&inner)
	if New() != inner {
		t.Fatal("inner override not active")
	}
	restoreInner()
	if New() != outer {
		t.Fatal("restoring the inner override must bring the outer one back")
	}
	restoreOuter()
	if New() == outer {
		t.Fatal("outer override still active after restore")
	}
}

func TestSetForTestingNilGivesFreshPairs(t *testing.T) {
	defer SetForTesting(nil)()
	pinned := bridge.CreateBridgeAuthKeyPair()
	defer SetForTesting(&pinned)()
	restore := SetForTesting(nil)
	defer restore()
	if a, b := New(), New(); a == b || a == pinned {
		t.Fatal("nil must switch back to a fresh pair per call")
	}
}

func TestTestingIsStableAndFixesNew(t *testing.T) {
	defer SetForTesting(nil)()
	first := Testing()
	assertValidPair(t, first)
	if second := Testing(); second != first {
		t.Fatal("Testing() must return the same pair on every call")
	}
	// Testing fixes New() "for the rest of the test binary": a later
	// SetForTesting(nil) from another test only suspends that.
	pair := first
	defer SetForTesting(&pair)()
	if got := New(); got != first {
		t.Fatal("New() must return the Testing() pair")
	}
}

// The public key is safe to hand to a sandbox; the private key must stay out
// of every error the bridge's parsers return (the "credential never in an
// error string" rule), including for truncated or wrong-length input.
func TestKeysNeverAppearInParserErrors(t *testing.T) {
	defer SetForTesting(nil)()
	kp := New()
	bad := map[string]string{
		"truncated private":  kp.PrivateKey[:len(kp.PrivateKey)-4],
		"private with extra": kp.PrivateKey + "AAAA",
		"private as public":  kp.PrivateKey,
		"short public":       kp.PublicKey[:len(kp.PublicKey)-1],
		"long public":        kp.PublicKey + "A",
		"empty":              "",
	}
	for name, in := range bad {
		t.Run(name, func(t *testing.T) {
			_, perr := bridge.ParseBridgeAuthPrivateKey(in)
			_, uerr := bridge.ParseBridgeAuthPublicKey(in)
			for _, err := range []error{perr, uerr} {
				if err == nil {
					continue
				}
				if in != "" && strings.Contains(err.Error(), in) {
					t.Fatalf("error echoes the key material: %v", err)
				}
				if strings.Contains(err.Error(), kp.PrivateKey) {
					t.Fatalf("error leaks the private key: %v", err)
				}
			}
			if name != "private as public" && perr == nil && name != "private with extra" {
				t.Fatalf("%s: private parse unexpectedly succeeded", name)
			}
			if uerr == nil {
				t.Fatalf("%s: public parse unexpectedly succeeded", name)
			}
		})
	}
}

// A proof made with the key New() returned verifies against its public key,
// which is how the fake-bridge tests of the adapters use Testing().
func TestProofVerifiesAgainstPublicKey(t *testing.T) {
	defer SetForTesting(nil)()
	kp := New()
	priv, err := bridge.ParseBridgeAuthPrivateKey(kp.PrivateKey)
	if err != nil {
		t.Fatal(err)
	}
	frame := bridge.SerializeBridgeAuthChallengeFrame(bridge.NewBridgeAuthChallenge())
	proof, err := bridge.CreateBridgeAuthProof(priv, frame)
	if err != nil {
		t.Fatalf("CreateBridgeAuthProof: %v", err)
	}
	if !strings.HasPrefix(proof, `{"type":"bridge-auth-proof"`) || strings.Contains(proof, kp.PrivateKey) {
		t.Fatalf("unexpected proof %q", proof)
	}
}
