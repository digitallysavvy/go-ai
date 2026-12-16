package gateway

import (
	"reflect"
	"strings"
	"testing"
)

// Remaining packages/gateway/src/gateway-realtime-auth.test.ts cases. TS
// undefined is the empty string in Go (a header value is a string).

func TestTSPortRealtimeAuthRest(t *testing.T) {
	// TS: packages/gateway/src/gateway-realtime-auth.test.ts :: getGatewayRealtimeProtocols > offers the marker subprotocol and the prefixed auth token
	t.Run("protocols marker and token", func(t *testing.T) {
		got := GetGatewayRealtimeProtocols("vck_test-token", "")
		want := []string{GatewayRealtimeSubprotocol, GatewayAuthSubprotocolPrefix + "vck_test-token"}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("protocols = %v", got)
		}
	})
	// TS: packages/gateway/src/gateway-realtime-auth.test.ts :: getGatewayRealtimeAuthToken > round-trips a token produced by getGatewayRealtimeProtocols
	t.Run("auth token round trip", func(t *testing.T) {
		header := strings.Join(GetGatewayRealtimeProtocols("vck_test-token", ""), ", ")
		if got := GetGatewayRealtimeAuthToken(header); got != "vck_test-token" {
			t.Fatalf("token = %q", got)
		}
	})
	// TS: packages/gateway/src/gateway-realtime-auth.test.ts :: getGatewayRealtimeAuthToken > tolerates arbitrary whitespace and subprotocol ordering
	t.Run("auth token whitespace and ordering", func(t *testing.T) {
		header := "  " + GatewayAuthSubprotocolPrefix + "oidc-token  ,  " + GatewayRealtimeSubprotocol + "  "
		if got := GetGatewayRealtimeAuthToken(header); got != "oidc-token" {
			t.Fatalf("token = %q", got)
		}
	})
	// TS: packages/gateway/src/gateway-realtime-auth.test.ts :: getGatewayRealtimeAuthToken > returns undefined when no auth subprotocol is present
	t.Run("auth token absent", func(t *testing.T) {
		if got := GetGatewayRealtimeAuthToken(GatewayRealtimeSubprotocol); got != "" {
			t.Fatalf("token = %q", got)
		}
	})
	// TS: packages/gateway/src/gateway-realtime-auth.test.ts :: getGatewayRealtimeAuthToken > returns undefined for an empty/whitespace token
	t.Run("auth token whitespace only", func(t *testing.T) {
		if got := GetGatewayRealtimeAuthToken(GatewayAuthSubprotocolPrefix + "   "); got != "" {
			t.Fatalf("token = %q", got)
		}
	})
	// TS: packages/gateway/src/gateway-realtime-auth.test.ts :: getGatewayRealtimeAuthToken > preserves tokens that contain dots (e.g. JWT/OIDC)
	t.Run("auth token with dots", func(t *testing.T) {
		jwt := "header.payload.signature"
		header := strings.Join(GetGatewayRealtimeProtocols(jwt, ""), ",")
		if got := GetGatewayRealtimeAuthToken(header); got != jwt {
			t.Fatalf("token = %q", got)
		}
	})
	// TS: packages/gateway/src/gateway-realtime-auth.test.ts :: getGatewayRealtimeTeamIdOrSlug > round-trips a team id produced by getGatewayRealtimeProtocols
	t.Run("team round trip", func(t *testing.T) {
		header := strings.Join(GetGatewayRealtimeProtocols("vck_test-token", "team_123"), ", ")
		if got := GetGatewayRealtimeTeamIDOrSlug(header); got != "team_123" {
			t.Fatalf("team = %q", got)
		}
	})
	// TS: packages/gateway/src/gateway-realtime-auth.test.ts :: getGatewayRealtimeTeamIdOrSlug > returns undefined when no team subprotocol is present
	t.Run("team absent", func(t *testing.T) {
		if got := GetGatewayRealtimeTeamIDOrSlug(GatewayRealtimeSubprotocol); got != "" {
			t.Fatalf("team = %q", got)
		}
	})
	// TS: packages/gateway/src/gateway-realtime-auth.test.ts :: getGatewayRealtimeTeamIdOrSlug > returns undefined for malformed encoded team values
	t.Run("team malformed", func(t *testing.T) {
		if got := GetGatewayRealtimeTeamIDOrSlug(GatewayTeamSubprotocolPrefix + "%%%"); got != "" {
			t.Fatalf("team = %q", got)
		}
	})
}
