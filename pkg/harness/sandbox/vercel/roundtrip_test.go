package vercel

import (
	"reflect"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/jsonrt"
)

// TestJSONRoundTripAllTypes is the W11c round trip for the marshaler types of
// this package (see pkg/internal/jsonrt for what is asserted).
func TestJSONRoundTripAllTypes(t *testing.T) {
	jsonrt.Run(t, "pkg/harness/sandbox/vercel", []jsonrt.Case{
		{Key: "pkg/harness/sandbox/vercel.PolicyRuleMatcher", Type: reflect.TypeFor[PolicyRuleMatcher]()},
		{Key: "pkg/harness/sandbox/vercel.apiNetworkPolicy", Type: reflect.TypeFor[apiNetworkPolicy](), Fix: fixAPIPolicy, Discriminators: vercelDisc},
		{Key: "pkg/harness/sandbox/vercel.createSandboxRequest", Type: reflect.TypeFor[createSandboxRequest](), Fix: fixCreateRequest, Discriminators: vercelDisc, Normalised: map[string]string{"NameSet": "presence flag (json:\"-\") set by the decoder when name is present"}},
		{Key: "pkg/harness/sandbox/vercel.NetworkPolicy", Type: reflect.TypeFor[NetworkPolicy](), Fix: func(v any) { dropAllowList((*apiNetworkPolicy)(v.(*NetworkPolicy))) }, Discriminators: vercelDisc},
		{Key: "pkg/harness/sandbox/vercel.sessionWire", Type: reflect.TypeFor[sessionWire](), Discriminators: vercelDisc, Fix: func(v any) { dropAllowList((*apiNetworkPolicy)(v.(*sessionWire).NetworkPolicy)) }, Normalised: map[string]string{"RawNetworkPolicy": "the decoder keeps the raw bytes of the networkPolicy member (json:\"-\")"}},
	})
}

// vercelDisc: Mode selects the apiNetworkPolicy shape: the bare modes are
// written as {"mode": ...}, the empty mode as {allow, subnets}. The first
// value is the one the round trip uses (a full {allow, subnets} policy).
var vercelDisc = map[string][]string{"Mode": {"", "allow-all", "deny-all"}}

// fixAPIPolicy keeps one of the two allow representations: the filler sets
// both AllowMap and AllowList, but only the map is written when both are set.
func fixAPIPolicy(v any) {
	if p, ok := v.(*apiNetworkPolicy); ok {
		dropAllowList(p)
	}
}

func dropAllowList(p *apiNetworkPolicy) {
	if p == nil || p.AllowMap == nil {
		return
	}
	p.AllowList = nil
	// Workaround, see cr-th-L2.md CR-1: the marker walk visits map entries in
	// map order, so a map of mixed leaf kinds (the rule Response, map[string]any)
	// is marked with different names in each Mode run and a marker that only
	// the first run can emit is "lost". A one-entry map has one visit order.
	for _, rules := range p.AllowMap {
		for i := range rules {
			if rules[i].Response != nil {
				rules[i].Response = map[string]any{"statusCode": 403.0}
			}
		}
	}
}

func fixCreateRequest(v any) {
	if r, ok := v.(*createSandboxRequest); ok {
		dropAllowList(r.NetworkPolicy)
	}
}
