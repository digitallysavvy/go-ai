package bedrock

import (
	"net/http"
	"testing"
)

// TS returns response.images untouched. A string that is not base64 stays in
// Base64Images; its Images entry is nil, not the wire text as bytes.
func TestImageNonBase64ResponseIsNotTurnedIntoBytes(t *testing.T) {
	m := NewImageModel(nil, "amazon.nova-canvas-v1:0")
	res, err := m.convertResponse([]byte(`{"images":["not base64!","Zm9v"]}`), http.Header{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Base64Images) != 2 || res.Base64Images[0] != "not base64!" || res.Base64Image != "not base64!" {
		t.Fatalf("Base64Images = %v, Base64Image = %q", res.Base64Images, res.Base64Image)
	}
	if len(res.Images) != 2 || res.Images[0] != nil || string(res.Images[1]) != "foo" || res.Image != nil {
		t.Fatalf("Images = %v, Image = %v", res.Images, res.Image)
	}
}
