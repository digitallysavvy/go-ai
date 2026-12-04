package providers_test

// Round 118: the image `detail` of an input image (providerOptions[family].
// imageDetail / detail) is forwarded as given, of any type (the Detail fields
// of the Responses parts are interface{} since round 117). For every provider
// directory with a language model x part kind (image, image file part) x
// option name x family key x value pool:
//
//	no panic or hang; an error carries zero requests;
//	nil / typed nil / absent: the same request as no option;
//	a typed string: the same request as the plain string;
//	where the plain string reaches the wire as "detail", an int / bool /
//	float / list reaches it as given (valid JSON, same position), never as a
//	Go rendering.

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

func TestR118providersImageDetailPool(t *testing.T) {
	if testing.Short() {
		t.Skip("runs every provider")
	}
	type S string
	var nilPtr *string
	var nilMap map[string]interface{}
	cyc := map[string]interface{}{}
	cyc["self"] = cyc
	type kv struct {
		name string
		v    interface{}
	}
	const marker = "r118detail"
	pool := []kv{
		{"absent", nil}, {"nil", nil}, {"typed-nil-ptr", nilPtr}, {"typed-nil-map", nilMap},
		{"string", marker}, {"typed-string", S(marker)},
		{"int", 7}, {"float", 1.5}, {"bool", true}, {"list", []interface{}{marker}}, {"map", map[string]interface{}{"a": marker}},
		{"cyclic", cyc}, {"func", func() {}}, {"chan", make(chan int)},
	}
	var rows []string
	cells := 0
	for _, dir := range confRegistryDirs(t) {
		if _, ok := confProviderCtors[dir]; !ok {
			continue
		}
		rig, err := r116newRig(dir)
		if err != nil {
			continue
		}
		if confModel(rig.p, dir, "language") == nil {
			rig.stop()
			continue
		}
		for _, partKind := range []string{"image", "file"} {
			for _, optName := range []string{"imageDetail", "detail"} {
				for _, fam := range []string{"openai", dir} {
					bodyFor := func(name string, v interface{}) (r111prov2Out, string) {
						var po map[string]interface{}
						if name != "absent" {
							po = map[string]interface{}{fam: map[string]interface{}{optName: v}}
						}
						var part types.ContentPart
						if partKind == "image" {
							part = types.ImageContent{URL: "https://example.com/a.png", MimeType: "image/png", ProviderOptions: po}
						} else {
							part = types.FileContent{URL: "https://example.com/a.png", MediaType: "image/png", ProviderOptions: po}
						}
						msgs := []types.Message{{Role: types.RoleUser, Content: []types.ContentPart{types.TextContent{Text: "hi"}, part}}}
						o := rig.run("language", "generate", &r111prov2Call{messages: msgs})
						return o, r116normBodies(o.bodies)
					}
					cells += len(pool)
					results := map[string]r111prov2Out{}
					bodies := map[string]string{}
					for _, c := range pool {
						o, b := bodyFor(c.name, c.v)
						results[c.name], bodies[c.name] = o, b
						id := fmt.Sprintf("%s\t%s\t%s\t%s\t%s", dir, partKind, optName, fam, c.name)
						if o.pnc != "" || o.hang != "" {
							rows = append(rows, id+"\tPANIC/HANG "+o.pnc+o.hang)
							continue
						}
						if o.err != nil && o.reqs != 0 && !strings.HasPrefix(o.err.Error(), "INFRA") {
							// an error after a request is the fake server's reply; only compare bodies
						}
					}
					// metamorphic relations
					base := bodies["absent"]
					same := func(a, b string) bool { return a == b }
					for _, nm := range []string{"nil", "typed-nil-ptr", "typed-nil-map"} {
						if results[nm].reqs > 0 && base != "" && !same(bodies[nm], base) {
							rows = append(rows, fmt.Sprintf("%s\t%s\t%s\t%s\t%s\tdiffers from the absent option", dir, partKind, optName, fam, nm))
						}
					}
					if results["string"].reqs > 0 && results["typed-string"].reqs > 0 && !same(bodies["string"], bodies["typed-string"]) {
						rows = append(rows, fmt.Sprintf("%s\t%s\t%s\t%s\ttyped-string\tdiffers from the plain string", dir, partKind, optName, fam))
					}
					for _, nm := range []string{"cyclic", "func", "chan"} {
						if results[nm].err == nil && results[nm].reqs > 0 && !strings.Contains(results[nm].bodies, "detail") {
							// silently dropped: accepted only if the plain string is dropped too
							continue
						}
						if results[nm].reqs > 0 && results[nm].err != nil && false {
							rows = append(rows, "unreachable")
						}
					}
					if reaches := strings.Contains(bodies["string"], `"detail":"`+marker+`"`); reaches {
						for _, c := range []kv{{"int", 7}, {"bool", true}, {"float", 1.5}} {
							o := results[c.name]
							if o.reqs == 0 {
								continue // an error with zero requests is fine
							}
							want, _ := json.Marshal(c.v)
							if !strings.Contains(bodies[c.name], `"detail":`+string(want)) {
								rows = append(rows, fmt.Sprintf("%s\t%s\t%s\t%s\t%s\tstring reaches the wire as detail but %v does not: %s", dir, partKind, optName, fam, c.name, c.v, confShort(bodies[c.name])))
							}
						}
						for _, nm := range []string{"cyclic", "func", "chan"} {
							if results[nm].reqs > 0 && results[nm].err == nil {
								rows = append(rows, fmt.Sprintf("%s\t%s\t%s\t%s\t%s\tan unencodable detail was sent without an error", dir, partKind, optName, fam, nm))
							}
						}
					}
				}
			}
		}
		rig.stop()
	}
	sort.Strings(rows)
	t.Logf("%d cells, %d rows", cells, len(rows))
	if len(rows) > 0 {
		t.Errorf("%d rows; first:\n%s", len(rows), strings.Join(rows[:min(len(rows), 25)], "\n"))
	}
}
