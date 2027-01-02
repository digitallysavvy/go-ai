package quiverai

import (
	"encoding/base64"
	"errors"
	"net/url"
	"strings"
	"testing"

	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
)

// TS: packages/quiverai/src/prepare-quiverai-image-reference.test.ts ::
// prepareQuiverAIImageReference.
func TestPrepareImageReferenceAccepts(t *testing.T) {
	b64 := base64.StdEncoding.EncodeToString([]byte(tsprSVG))
	u, _ := url.Parse("https://example.com/a b.svg")
	for name, tc := range map[string]struct {
		in   any
		want QuiverAIReferenceImageOption
	}{
		"https url":        {"https://example.com/reference.svg", QuiverAIReferenceImageOption{URL: "https://example.com/reference.svg"}},
		"http url":         {"http://example.com/reference.png", QuiverAIReferenceImageOption{URL: "http://example.com/reference.png"}},
		"url normalised":   {"HTTPS://Example.com", QuiverAIReferenceImageOption{URL: "https://example.com/"}},
		"url.URL":          {u, QuiverAIReferenceImageOption{URL: "https://example.com/a%20b.svg"}},
		"raw base64":       {b64, QuiverAIReferenceImageOption{Base64: b64}},
		"svg data uri":     {"data:image/svg+xml;base64," + b64, QuiverAIReferenceImageOption{Base64: b64}},
		"bytes":            {[]byte(tsprSVG), QuiverAIReferenceImageOption{Base64: b64}},
		"base64 no pad":    {strings.TrimRight(b64, "="), QuiverAIReferenceImageOption{Base64: strings.TrimRight(b64, "=")}},
		"data uri has \\n": {"data:image/svg+xml;base64,\n" + b64, QuiverAIReferenceImageOption{Base64: "\n" + b64}},
	} {
		t.Run(name, func(t *testing.T) {
			got, err := PrepareImageReference(tc.in)
			if err != nil {
				t.Fatal(err)
			}
			if got != tc.want {
				t.Fatalf("got %+v, want %+v", got, tc.want)
			}
		})
	}
}

func TestPrepareImageReferenceRejects(t *testing.T) {
	b64 := base64.StdEncoding.EncodeToString([]byte(tsprSVG))
	var nilURL *url.URL
	for name, in := range map[string]any{
		"ftp url":                "ftp://example.com/reference.png",
		"file url":               "file:///etc/passwd",
		"javascript scheme":      "javascript://x/%0aalert(1)",
		"not base64":             "not base64!",
		"empty string":           "",
		"bmp data uri":           "data:image/bmp;base64,Qk0=",
		"non base64 data uri":    "data:image/svg+xml,<svg/>",
		"data uri without media": "data:;base64," + b64,
		"data uri empty payload": "data:image/png;base64,",
		"data uri bad payload":   "data:image/png;base64,***",
		"unsupported bytes":      []byte{1, 2, 3},
		"empty bytes":            []byte{},
		"ftp url.URL":            &url.URL{Scheme: "ftp", Host: "example.com", Path: "/x"},
		"nil url.URL":            nilURL,
		"unsupported type":       42,
		"nil":                    nil,
	} {
		t.Run(name, func(t *testing.T) {
			got, err := PrepareImageReference(in)
			var ia *providererrors.InvalidArgumentError
			if !errorsAs(err, &ia) {
				t.Fatalf("err = %v, want InvalidArgumentError", err)
			}
			if got != (QuiverAIReferenceImageOption{}) {
				t.Fatalf("got %+v with an error", got)
			}
		})
	}
}

// The error texts and argument names are the TS ones.
func TestPrepareImageReferenceErrorTexts(t *testing.T) {
	for in, want := range map[string]string{
		"data:image/bmp;base64,Qk0=": "QuiverAI reference image data URLs must use base64 encoding and a supported image media type.",
		"ftp://example.com/x":        "QuiverAI image URLs must use HTTP or HTTPS.",
		"not base64!":                "QuiverAI reference image data must be valid base64.",
	} {
		_, err := PrepareImageReference(in)
		var ia *providererrors.InvalidArgumentError
		if !errorsAs(err, &ia) || ia.Message != want {
			t.Errorf("%q: err = %v, want message %q", in, err, want)
		}
	}
	_, err := PrepareImageReference("data:image/bmp;base64,Qk0=")
	var ia *providererrors.InvalidArgumentError
	if errorsAs(err, &ia) && ia.Field != "input" {
		t.Errorf("argument = %q, want input", ia.Field)
	}
}

// URL safety is unchanged: the {url} member still refuses data: URIs, and a
// prepared data URI is a base64 member that the edit path validates as before.
func TestReferenceImagesToWireURLMemberStillRejectsDataURI(t *testing.T) {
	b64 := base64.StdEncoding.EncodeToString([]byte(tsprSVG))
	_, err := referenceImagesToWire([]QuiverAIReferenceImageOption{{URL: "data:image/svg+xml;base64," + b64}})
	var ia *providererrors.InvalidArgumentError
	if !errorsAs(err, &ia) {
		t.Fatalf("err = %v", err)
	}
	for _, u := range []string{"ftp://example.com/x", "file:///etc/passwd", "javascript:alert(1)"} {
		if _, err := referenceImagesToWire([]QuiverAIReferenceImageOption{{URL: u}}); err == nil {
			t.Errorf("%s accepted", u)
		}
	}
	prepared, err := PrepareImageReference("data:image/svg+xml;base64," + b64)
	if err != nil {
		t.Fatal(err)
	}
	wire, err := referenceImagesToWire([]QuiverAIReferenceImageOption{prepared})
	if err != nil || wire[0]["base64"] != b64 {
		t.Fatalf("wire = %v, err = %v", wire, err)
	}
}

func errorsAs(err error, target **providererrors.InvalidArgumentError) bool {
	return errors.As(err, target)
}
