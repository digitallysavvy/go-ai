package ai

import (
	"context"
	"encoding/base64"
	"fmt"
	"math/rand"
	"net/netip"
	"reflect"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// r116vNonPublic is the reference "not publicly routable" set: the IANA
// special-purpose registry entries that are not globally reachable, written
// independently of the SDK's predicate.
var r116vNonPublic = func() []netip.Prefix {
	var out []netip.Prefix
	for _, s := range []string{
		"0.0.0.0/8", "10.0.0.0/8", "100.64.0.0/10", "127.0.0.0/8", "169.254.0.0/16",
		"172.16.0.0/12", "192.0.0.0/24", "192.0.2.0/24", "192.168.0.0/16", "198.18.0.0/15",
		"198.51.100.0/24", "203.0.113.0/24", "224.0.0.0/4", "240.0.0.0/4",
		"::/128", "::1/128", "fc00::/7", "fe80::/10", "fec0::/10", "ff00::/8", "2001:db8::/32",
	} {
		out = append(out, netip.MustParsePrefix(s))
	}
	return out
}()

func r116vEdges(p netip.Prefix, rng *rand.Rand) []netip.Addr {
	first := p.Masked().Addr()
	last := first.As16()
	bits := p.Bits()
	if first.Is4() {
		bits += 96
	}
	for i := bits; i < 128; i++ {
		last[i/8] |= 1 << (7 - uint(i%8))
	}
	lastAddr := netip.AddrFrom16(last)
	if first.Is4() {
		lastAddr = lastAddr.Unmap()
	}
	out := []netip.Addr{first, lastAddr}
	for i := 0; i < 6; i++ {
		b := first.As16()
		for j := bits; j < 128; j++ {
			if rng.Intn(2) == 0 {
				b[j/8] |= 1 << (7 - uint(j%8))
			}
		}
		a := netip.AddrFrom16(b)
		if first.Is4() {
			a = a.Unmap()
		}
		out = append(out, a)
	}
	return out
}

// r116vSpellings renders an address as every host spelling a URL can carry.
func r116vSpellings(a netip.Addr) []string {
	var out []string
	if a.Is4() {
		b := a.As4()
		v := uint32(b[0])<<24 | uint32(b[1])<<16 | uint32(b[2])<<8 | uint32(b[3])
		out = append(out,
			a.String(),
			fmt.Sprint(v),
			fmt.Sprintf("0x%x", v),
			fmt.Sprintf("0X%X", v),
			fmt.Sprintf("0x%x.0x%x.0x%x.0x%x", b[0], b[1], b[2], b[3]),
			fmt.Sprintf("0%o.0%o.0%o.0%o", b[0], b[1], b[2], b[3]),
			fmt.Sprintf("%d.%d", b[0], uint32(b[1])<<16|uint32(b[2])<<8|uint32(b[3])),
			fmt.Sprintf("%d.%d.%d", b[0], b[1], uint32(b[2])<<8|uint32(b[3])),
			fmt.Sprintf("0x%x.%d", b[0], uint32(b[1])<<16|uint32(b[2])<<8|uint32(b[3])),
			a.String()+".",
			fmt.Sprintf("[::ffff:%s]", a),
			fmt.Sprintf("[::ffff:%x:%x]", uint16(b[0])<<8|uint16(b[1]), uint16(b[2])<<8|uint16(b[3])),
			fmt.Sprintf("[::%s]", a),
			fmt.Sprintf("[::%x:%x]", uint16(b[0])<<8|uint16(b[1]), uint16(b[2])<<8|uint16(b[3])),
			fmt.Sprintf("[64:ff9b::%s]", a),
			fmt.Sprintf("[64:ff9b::%x:%x]", uint16(b[0])<<8|uint16(b[1]), uint16(b[2])<<8|uint16(b[3])),
			fmt.Sprintf("[64:ff9b:1::%s]", a),
			fmt.Sprintf("[::ffff:0:%s]", a),
		)
	} else {
		out = append(out, "["+a.String()+"]", "["+strings.ToUpper(a.String())+"]", "["+a.StringExpanded()+"]")
	}
	return out
}

// Contract: validateDownloadURL refuses every spelling of every address in the
// reference non-public set; a validator pass is never the only barrier (the
// dial guard is), but nothing private may pass the validator either.
func TestR116verifyfailopenValidateDownloadURLNonPublicSpellings(t *testing.T) {
	old := netLookupHost
	netLookupHost = func(h string) ([]string, error) { return nil, fmt.Errorf("no dns in test: %s", h) }
	defer func() { netLookupHost = old }()
	rng := rand.New(rand.NewSource(116))
	checked := 0
	for _, p := range r116vNonPublic {
		for _, a := range r116vEdges(p, rng) {
			for _, h := range r116vSpellings(a) {
				for _, shape := range []string{"http://%s/", "HTTP://%s:8080/x", "https://user:pw@%s/", "http://a@%s", "hTtP://%s?q=1", "http://%s#frag"} {
					u := fmt.Sprintf(shape, h)
					checked++
					if err := validateDownloadURL(u); err == nil {
						t.Errorf("%s (%s in %s) passed the validator", u, a, p)
					}
				}
			}
		}
	}
	t.Logf("checked %d URLs", checked)
}

// Hostname tricks (no IP literal): all must be refused without any DNS.
func TestR116verifyfailopenValidateDownloadURLNameTricks(t *testing.T) {
	old := netLookupHost
	netLookupHost = func(h string) ([]string, error) { return []string{"127.0.0.1"}, nil }
	defer func() { netLookupHost = old }()
	for _, u := range []string{
		"http://localhost/", "http://LOCALHOST/", "http://localhost./", "http://localhost../", "http://foo.localhost/", "http://a.b.internal/", "http://x.local./",
		"http://ｌｏｃａｌｈｏｓｔ/", "http://localhost。/", "http://127。0。0。1/", "http://①②⑦.0.0.1/",
		"http://%6c%6f%63%61%6c%68%6f%73%74/", "http://%31%32%37.0.0.1/", "http://127.0.0.1%2f@evil/", "http://[::1%25lo0]/", "http://[::1%lo0]/", "http://[fe80::1%25eth0]/",
		"http://evil.example/", // resolves to 127.0.0.1 in this test (CNAME/rebind answer)
	} {
		if err := validateDownloadURL(u); err == nil {
			t.Errorf("%s passed", u)
		}
	}
	netLookupHost = func(h string) ([]string, error) { return []string{"8.8.8.8", "10.0.0.1"}, nil }
	if err := validateDownloadURL("http://mixed.example/"); err == nil {
		t.Errorf("mixed answer passed")
	}
	netLookupHost = func(h string) ([]string, error) { return []string{"8.8.8.8", "fe80::1%eth0"}, nil }
	if err := validateDownloadURL("http://zoned-answer.example/"); err == nil {
		t.Errorf("zoned answer passed")
	}
	netLookupHost = func(h string) ([]string, error) { return nil, nil }
	if err := validateDownloadURL("http://empty-answer.example/"); err == nil {
		t.Errorf("empty answer passed: a lookup with no addresses must not validate")
	}
}

func r116vGen(rng *rand.Rand, depth int) interface{} {
	strs := []string{"", "a", "b", "a\nb", "a\\nb", "\"", "\\", "é", "é", "é", " ", "<", "\u0000", "tool", "ai-sdk-tool-approval-v1", ",", "]", "[\"x\"]"}
	nums := []float64{0, 1, -1, 1.5, 1e21, 1e-7, 123456789012345680000, 0.1}
	switch k := rng.Intn(9); {
	case k == 0:
		return nil
	case k == 1:
		return rng.Intn(2) == 0
	case k == 2:
		return nums[rng.Intn(len(nums))]
	case k <= 4 || depth == 0:
		return strs[rng.Intn(len(strs))]
	case k <= 6:
		n := rng.Intn(3)
		out := make([]interface{}, n)
		for i := range out {
			out[i] = r116vGen(rng, depth-1)
		}
		return out
	default:
		n := rng.Intn(3)
		out := map[string]interface{}{}
		for i := 0; i < n; i++ {
			out[strs[rng.Intn(len(strs))]] = r116vGen(rng, depth-1)
		}
		return out
	}
}

// Contract: two inputs get the same approval signature only when they are the
// same JSON value (metamorphic: key order never matters; distinct values never
// collide), and the (id, call id, tool name) fields cannot be shifted into each
// other.
func TestR116verifyfailopenApprovalCanonicalInjective(t *testing.T) {
	rng := rand.New(rand.NewSource(1161))
	seen := map[string]interface{}{}
	for i := 0; i < 20000; i++ {
		v := r116vGen(rng, 3)
		b, err := canonicalJSON(v)
		if err != nil {
			t.Fatal(err)
		}
		if prev, ok := seen[string(b)]; ok && !reflect.DeepEqual(prev, v) {
			t.Errorf("collision %s: %#v vs %#v", b, prev, v)
		}
		seen[string(b)] = v
	}
	secret := []byte("s3cret")
	sign := func(a, c, n string) string {
		s, err := SignToolApproval(secret, a, c, n, map[string]interface{}{"k": 1})
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	fields := []string{"", "a", "a\nb", "b", "a\",\"b", "a,b", "\\", "\u0000"}
	sigs := map[string][3]string{}
	for _, a := range fields {
		for _, c := range fields {
			for _, n := range fields {
				s := sign(a, c, n)
				if prev, ok := sigs[s]; ok && prev != [3]string{a, c, n} {
					t.Errorf("signature collision %q vs %q", prev, [3]string{a, c, n})
				}
				sigs[s] = [3]string{a, c, n}
			}
		}
	}
}

// Contract: an empty or whitespace-only secret never signs and never verifies,
// including through the legacy-format verification path.
func TestR116verifyfailopenApprovalSecretRefusals(t *testing.T) {
	for _, secret := range [][]byte{nil, {}, []byte(" "), []byte("\t\n"), []byte(" ")[:0]} {
		if _, err := SignToolApproval(secret, "a", "c", "n", nil); err == nil {
			t.Errorf("sign accepted %q", secret)
		}
		if ok, err := VerifyToolApprovalSignature(secret, "AAAA", "a", "c", "n", nil); ok || err == nil {
			t.Errorf("verify accepted %q: %v %v", secret, ok, err)
		}
	}
	// the signature an empty key would produce must not verify under a real key either
	sig := base64.RawURLEncoding.EncodeToString(hmacSHA256(nil, buildToolApprovalPayload("a", "c", "n", mustHash(t, nil))))
	if ok, _ := VerifyToolApprovalSignature([]byte("real"), sig, "a", "c", "n", nil); ok {
		t.Errorf("empty-key signature verified under a real key")
	}
}

func mustHash(t *testing.T, v interface{}) string {
	h, err := hashCanonical(v)
	if err != nil {
		t.Fatal(err)
	}
	return h
}

// Contract: whatever a caller puts in the approval setting (any Go type, typed
// nil, nil func, panicking func, unknown status), the answer is a denial or an
// error, never "approved / not applicable" unless the value says so.
func TestR116verifyfailopenApprovalValueSpellings(t *testing.T) {
	var nilGeneric types.GenericToolApprovalFunc
	var nilSingle types.SingleToolApprovalFunc
	var nilNeeds types.ToolNeedsApprovalFunc
	var nilPtr *types.ToolApprovalResult
	var nilStr *string
	values := map[string]interface{}{
		"int": 1, "float": 1.5, "bool true": true, "bool false": false, "slice": []string{"x"}, "struct": struct{}{}, "nil *string": nilStr,
		"unknown status": "maybe", "typed unknown status": types.ToolApprovalStatus("maybe"),
		"nil generic func": nilGeneric, "nil single func": nilSingle, "nil needs func": nilNeeds,
		"panicking func": func(types.ToolApprovalOptions) types.ToolApprovalResult { panic("boom") },
		"map any":        map[string]interface{}{"t": 1},
	}
	call := types.ToolCall{ToolName: "t", Arguments: map[string]interface{}{}}
	tool := types.Tool{Name: "t"}
	for name, v := range values {
		for _, wrap := range []string{"direct", "per-tool map any", "per-tool map typed"} {
			var setting interface{} = v
			switch wrap {
			case "per-tool map any":
				setting = map[string]interface{}{"t": v}
			case "per-tool map typed":
				tv, ok := v.(types.ToolApprovalValue)
				if !ok {
					continue
				}
				setting = map[string]types.ToolApprovalValue{"t": tv}
			}
			res, err := func() (r types.ToolApprovalResult, err error) {
				defer func() {
					if p := recover(); p != nil {
						err = fmt.Errorf("PANIC escaped: %v", p)
					}
				}()
				return resolveToolApproval(context.Background(), call, []types.Tool{tool}, nil, nil, nil, setting)
			}()
			if err != nil {
				if strings.Contains(err.Error(), "PANIC escaped") {
					t.Errorf("%s/%s: %v", name, wrap, err)
				}
				continue
			}
			if res.Status == types.ToolApprovalStatusApproved || res.Status == types.ToolApprovalStatusNotApplicable {
				t.Errorf("%s/%s: %v (%q): a value the SDK cannot read allowed the call", name, wrap, res.Status, setting)
			}
		}
	}
	_ = nilPtr
}
