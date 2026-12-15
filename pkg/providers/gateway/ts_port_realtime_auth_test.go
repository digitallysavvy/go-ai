package gateway

import (
	"regexp"
	"strings"
	"testing"
)

// Ported from packages/gateway/src/gateway-realtime-auth.test.ts. TS undefined
// and null header values are the empty string in Go (a header is a string).

func TestTSPortRealtimeAuthTeamScoping(t *testing.T) {
	// TS: packages/gateway/src/gateway-realtime-auth.test.ts :: getGatewayRealtimeProtocols > offers encoded team scoping when provided
	protocols := GetGatewayRealtimeProtocols("vck_test-token", "team/with/slashes")
	if len(protocols) != 3 {
		t.Fatalf("protocols = %v", protocols)
	}
	team := protocols[2]
	if !strings.HasPrefix(team, GatewayTeamSubprotocolPrefix) || !regexp.MustCompile(`^[A-Za-z0-9_-]+$`).MatchString(strings.TrimPrefix(team, GatewayTeamSubprotocolPrefix)) {
		t.Fatalf("team protocol = %q", team)
	}
	if got := GetGatewayRealtimeTeamIDOrSlug(strings.Join(protocols, ", ")); got != "team/with/slashes" {
		t.Fatalf("team = %q", got)
	}
}

func TestTSPortRealtimeAuthMissingHeaderValues(t *testing.T) {
	// TS: packages/gateway/src/gateway-realtime-auth.test.ts :: getGatewayRealtimeAuthToken > returns undefined for missing header values
	// undefined and null are both the empty string here; the third TS input is '' itself.
	for _, v := range []string{"", ""} {
		if got := GetGatewayRealtimeAuthToken(v); got != "" {
			t.Fatalf("token = %q", got)
		}
	}
}

func TestTSPortRealtimeAuthWhitespaceTeam(t *testing.T) {
	// TS: packages/gateway/src/gateway-realtime-auth.test.ts :: getGatewayRealtimeTeamIdOrSlug > tolerates arbitrary whitespace and subprotocol ordering
	team := GetGatewayRealtimeProtocols("token", "my-team")[2]
	header := "  " + team + "  ,  " + GatewayRealtimeSubprotocol + "  "
	if got := GetGatewayRealtimeTeamIDOrSlug(header); got != "my-team" {
		t.Fatalf("team = %q", got)
	}
}
