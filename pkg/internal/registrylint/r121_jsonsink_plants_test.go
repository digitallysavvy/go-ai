package registrylint

import (
	"path/filepath"
	"strings"
	"testing"
)

// The scan's own test: each variant spelling of a direct encoding/json call
// is found when planted in a package (a virtual file: nothing on disk), and
// the same call behind the door is not a violation.
func TestR121JSONSinkScanSeesEveryPlantedSpelling(t *testing.T) {
	root := rlRepo(t).root
	file := filepath.Join(root, "pkg", "internal", "ordered", "zz_r121_plant.go")
	const pkg = "package ordered\n\n"
	plants := map[string]string{
		"aliased import":  pkg + "import j \"encoding/json\"\n\nfunc plantAlias(v any) ([]byte, error) { return j.Marshal(v) }\n",
		"method value":    pkg + "import \"encoding/json\"\n\nvar plantValue = json.Marshal\n",
		"NewEncoder call": pkg + "import (\n\t\"encoding/json\"\n\t\"io\"\n)\n\nfunc plantEnc(w io.Writer, v any) error { return json.NewEncoder(w).Encode(v) }\n",
		"in MarshalJSON":  pkg + "import \"encoding/json\"\n\ntype plantT struct{ V any }\n\nfunc (p plantT) MarshalJSON() ([]byte, error) { return json.Marshal(p.V) }\n",
		"decode target":   pkg + "import \"encoding/json\"\n\nfunc plantDec(data []byte, target any) error { return json.Unmarshal(data, target) }\n",
		"decoder":         pkg + "import \"encoding/json\"\n\nfunc plantDecoder(d *json.Decoder, target any) error { return d.Decode(target) }\n",
		"indent":          pkg + "import \"encoding/json\"\n\nfunc plantIndent(v any) ([]byte, error) { return json.MarshalIndent(v, \"\", \" \") }\n",
	}
	planted := func(v string) bool { return strings.HasPrefix(v, "pkg/internal/ordered/zz_r121_plant.go") }
	for name, src := range plants {
		refs, err := r121Scan(root, map[string]string{file: src})
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		viol, _ := r121Judge(refs, nil)
		found := false
		for _, v := range viol {
			found = found || planted(v)
		}
		if !found {
			t.Errorf("planted %s: the scan did not report it (violations: %d)", name, len(viol))
		}
	}
	// the same encode behind the door is accepted
	door := pkg + "import (\n\t\"encoding/json\"\n\n\t\"github.com/digitallysavvy/go-ai/pkg/internal/cycleguard\"\n)\n\n" +
		"func plantDoor(v any) ([]byte, error) {\n\tif err := cycleguard.CheckEncode(v); err != nil {\n\t\treturn nil, err\n\t}\n\treturn json.Marshal(v)\n}\n"
	refs, err := r121Scan(root, map[string]string{file: door})
	if err != nil {
		t.Fatal(err)
	}
	viol, _ := r121Judge(refs, nil)
	for _, v := range viol {
		if planted(v) {
			t.Errorf("a call behind the door was reported: %s", v)
		}
	}
}
