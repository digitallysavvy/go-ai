package google

import "testing"

// z.array(z.object(...)): a null referenceImages element is invalid.
func TestR103pbVideoReferenceImagesNullElementIsInvalid(t *testing.T) {
	_, _, err := extractVideoProviderOptions(map[string]interface{}{"google": map[string]interface{}{"referenceImages": []interface{}{nil}}})
	if err == nil {
		t.Fatal("null referenceImages element accepted")
	}
	// A null member inside an element is nullish and fine.
	o, _, err := extractVideoProviderOptions(map[string]interface{}{"google": map[string]interface{}{"referenceImages": []interface{}{map[string]interface{}{"gcsUri": nil, "bytesBase64Encoded": "QQ=="}}}})
	if err != nil || o == nil || len(o.ReferenceImages) != 1 {
		t.Fatalf("o = %+v, err = %v", o, err)
	}
}
