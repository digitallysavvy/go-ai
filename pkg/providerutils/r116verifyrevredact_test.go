package providerutils_test

import (
	"encoding/json"
	"strconv"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/providerutils"
)

type r116vValMarshaler struct{}

func (r116vValMarshaler) MarshalJSON() ([]byte, error) { return []byte(`3`), nil }

type r116vPtrMarshaler struct{}

func (*r116vPtrMarshaler) MarshalJSON() ([]byte, error) { return []byte(`3`), nil }

type r116vNamedInt int
type r116vNamedFloat float64

// Every numeric check of the typed option schemas accepts every Go spelling of
// a number whose JSON form is an integer in range (the contract v0.5.3's
// json.Marshal round trip gave), whichever provider's schema uses the check.
func TestR116verifyrevredactNumericSpellingsAccepted(t *testing.T) {
	three, i3, f3, u3 := 3, int32(3), 3.0, uint16(3)
	pi := &three
	checks := map[string]providerutils.OptionCheck{
		"OptInt":            providerutils.OptInt(nil, nil),
		"OptIntRange":       providerutils.OptInt(ptr(1), ptr(5)),
		"OptNumber":         providerutils.OptNumber,
		"OptRange":          providerutils.OptRange(1, 5),
		"OptPositiveInt":    providerutils.OptPositive(true),
		"OptPositive":       providerutils.OptPositive(false),
		"OptNumberLiterals": providerutils.OptNumberLiterals(3),
		"OptBoolOrNumber":   providerutils.OptBoolOrNumber,
		"OptNullableInt":    providerutils.OptNullable(providerutils.OptInt(nil, nil)),
	}
	spellings := map[string]interface{}{
		"int": 3, "int32": i3, "uint16": u3, "float64": f3, "float32": float32(3), "int64": int64(3),
		"json.Number": json.Number("3"), "json.Number 3.0": json.Number("3.0"), "ptr": pi, "ptr float": &f3, "ptrptr": &pi,
		"named int": r116vNamedInt(3), "named float": r116vNamedFloat(3), "value marshaler": r116vValMarshaler{},
		"ptr marshaler (ptr)": &r116vPtrMarshaler{}, "iface ptr": interface{}(&three),
	}
	for cn, check := range checks {
		schema := providerutils.OptionSchema{"x": check}
		for sn, v := range spellings {
			for _, shape := range []string{"map", "normalized"} {
				po := map[string]interface{}{"p": map[string]interface{}{"x": v}}
				if shape == "normalized" {
					po = providerutils.NormalizeOptionsJSON(po)
				}
				if _, err := providerutils.ParseProviderOptions("p", po, schema); err != nil {
					t.Errorf("%s rejects %s (%s): %v", cn, sn, shape, err)
				}
			}
		}
	}
	_ = strconv.Itoa
}

func ptr(i int) *int { return &i }
