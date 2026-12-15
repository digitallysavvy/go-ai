package bridge

import (
	"strings"
	"testing"
)

// Ports bridge-auth-protocol.test.ts. TS parseBridgeAuthProofFrame is
// proofFrameRegexp's first submatch in Go (see VerifyBridgeAuthProof).

func tsParseProofFrame(text string) (string, bool) {
	m := proofFrameRegexp.FindStringSubmatch(text)
	if m == nil {
		return "", false
	}
	return m[1], true
}

var (
	tsAuthChallenge = strings.Repeat("a", 64)
	tsAuthSignature = strings.Repeat("A", 86)
)

// TS: packages/harness/src/utils/bridge-auth-protocol.test.ts :: bridge auth protocol > creates a domain-separated message for the challenge
func TestTSBridgeAuthProtocolDomainSeparatedMessage(t *testing.T) {
	if got, want := string(bridgeAuthMessage(tsAuthChallenge)), "ai-sdk-harness-bridge-auth-v1\x00"+tsAuthChallenge; got != want {
		t.Fatalf("message = %q, want %q", got, want)
	}
}

// TS: packages/harness/src/utils/bridge-auth-protocol.test.ts :: bridge auth protocol > round-trips canonical challenge and proof frames
func TestTSBridgeAuthProtocolRoundTripsCanonicalFrames(t *testing.T) {
	challengeFrame := SerializeBridgeAuthChallengeFrame(tsAuthChallenge)
	proofFrame := serializeBridgeAuthProofFrame(tsAuthSignature)
	if want := `{"type":"bridge-auth-challenge","challenge":"` + tsAuthChallenge + `"}`; challengeFrame != want {
		t.Fatalf("challenge frame = %s", challengeFrame)
	}
	if want := `{"type":"bridge-auth-proof","signature":"` + tsAuthSignature + `"}`; proofFrame != want {
		t.Fatalf("proof frame = %s", proofFrame)
	}
	if got, ok := parseBridgeAuthChallengeFrame(challengeFrame); !ok || got != tsAuthChallenge {
		t.Fatalf("parsed challenge = %q, %v", got, ok)
	}
	if got, ok := tsParseProofFrame(proofFrame); !ok || got != tsAuthSignature {
		t.Fatalf("parsed signature = %q, %v", got, ok)
	}
}

// TS: packages/harness/src/utils/bridge-auth-protocol.test.ts :: bridge auth protocol > rejects non-canonical challenge frame %s
func TestTSBridgeAuthProtocolRejectsNonCanonicalChallengeFrames(t *testing.T) {
	for _, text := range []string{
		`{"type":"bridge-auth-challenge","challenge":"` + strings.Repeat("A", 64) + `"}`,
		`{"type":"bridge-auth-challenge","challenge":"` + strings.Repeat("a", 63) + `"}`,
		`{"challenge":"` + tsAuthChallenge + `","type":"bridge-auth-challenge"}`,
		`{"type":"bridge-auth-challenge","challenge":"` + tsAuthChallenge + `","extra":1}`,
		` {"type":"bridge-auth-challenge","challenge":"` + tsAuthChallenge + `"}`,
		`{"type":"bridge-hello"}`,
	} {
		if got, ok := parseBridgeAuthChallengeFrame(text); ok {
			t.Errorf("accepted %s as challenge %q", text, got)
		}
	}
}

// TS: packages/harness/src/utils/bridge-auth-protocol.test.ts :: bridge auth protocol > rejects non-canonical proof frame %s
func TestTSBridgeAuthProtocolRejectsNonCanonicalProofFrames(t *testing.T) {
	for _, text := range []string{
		`{"type":"bridge-auth-proof","signature":"` + strings.Repeat("A", 85) + `"}`,
		`{"type":"bridge-auth-proof","signature":"` + strings.Repeat("A", 85) + `="}`,
		`{"signature":"` + tsAuthSignature + `","type":"bridge-auth-proof"}`,
		`{"type":"bridge-auth-proof","signature":"` + tsAuthSignature + `","extra":1}`,
		`{"type":"start"}`,
	} {
		if got, ok := tsParseProofFrame(text); ok {
			t.Errorf("accepted %s as proof %q", text, got)
		}
	}
}
