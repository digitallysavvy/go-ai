package tsrec

import (
	"fmt"
	"path/filepath"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/fileutil"
	"github.com/digitallysavvy/go-ai/pkg/internal/tsfixture"
)

// recDir holds the committed assertion recordings.
const recDir = "../tsfixture/testdata/tsrec"

// detectMediaTypeAdapters are the Go sides of the exported functions of
// packages/provider-utils/src/detect-media-type.ts. They only convert the
// recorded arguments; the expected values come from the recorded assertions.
var detectMediaTypeAdapters = map[string]PureFn{
	"detectMediaType": func(args []interface{}) (interface{}, error) {
		o, _ := args[0].(map[string]interface{})
		top := ""
		if s, ok := o["topLevelType"].(string); ok {
			top = s
		}
		switch d := o["data"].(type) {
		case []byte:
			if m, ok := fileutil.DetectMediaTypeSignature(d, top); ok {
				return m, nil
			}
			return Undefined{}, nil
		case string:
			m, ok, err := fileutil.DetectMediaTypeSignatureBase64(d, top)
			if err != nil {
				return nil, err
			}
			if ok {
				return m, nil
			}
			return Undefined{}, nil
		}
		return nil, fmt.Errorf("detectMediaType: data is %T", o["data"])
	},
	"getTopLevelMediaType": func(args []interface{}) (interface{}, error) {
		s, _ := args[0].(string)
		return fileutil.TopLevelMediaType(s), nil
	},
	"isFullMediaType": func(args []interface{}) (interface{}, error) {
		s, _ := args[0].(string)
		return fileutil.IsFullMediaType(s), nil
	},
}

// TestPilotDetectMediaType replays the recording of
// packages/provider-utils/src/detect-media-type.test.ts: every complete record
// runs the Go function on the recorded arguments and checks each recorded
// assertion (matcher and the expected value written in the TS test).
func TestPilotDetectMediaType(t *testing.T) {
	const f = "provider-utils__src-detect-media-type.jsonl.gz"
	h, recs, err := tsfixture.ReadRec(filepath.Join(recDir, f))
	if err != nil {
		t.Fatal(err)
	}
	if h.Package != "provider-utils" || h.TestFile != "src/detect-media-type.test.ts" {
		t.Fatalf("unexpected fixture header %+v", h)
	}
	rs := ReplayPure(t, "pkg/internal/tsfixture/testdata/tsrec/"+f, recs, detectMediaTypeAdapters)
	p, fl, pa := Counts(rs)
	t.Logf("keys: %d proved, %d failed, %d partial (of %d)", p, fl, pa, len(rs))
	WriteEvidence(rs)
}
