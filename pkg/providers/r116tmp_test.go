package providers_test

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"testing"
)

func TestR116tmpBase(t *testing.T) {
	for _, dk := range strings.Split(os.Getenv("DK"), ",") {
		p := strings.SplitN(dk, "/", 2)
		rig, err := r116newRig(p[0])
		if err != nil {
			t.Fatal(err)
		}
		method := "generate"
		if strings.HasPrefix(p[1], "transcription") {
			method = "transcribe"
		}
		var po map[string]interface{}
		if s := os.Getenv("PO"); s != "" {
			_ = json.Unmarshal([]byte(s), &po)
		}
		o := rig.run(p[1], method, &r111prov2Call{po: po})
		var uris []string
		for _, r := range rig.srv.Requests() {
			uris = append(uris, r.Method+" "+r.URI+" "+string(r.Body))
		}
		e := ""
		if o.err != nil {
			e = o.err.Error()
			if len(e) > 300 {
				e = e[:300]
			}
		}
		fmt.Printf("%s: err=%v reqs=%v\n", dk, e, uris)
		rig.stop()
	}
}
