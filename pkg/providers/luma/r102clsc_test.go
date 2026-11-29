package luma

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
)

func r102clscRun(t *testing.T, po map[string]interface{}) (map[string]interface{}, error) {
	t.Helper()
	var captured map[string]interface{}
	server := newLumaTestServer(t, []string{"completed"}, &captured)
	defer server.Close()
	model := NewImageModel(New(Config{APIKey: "k", BaseURL: server.URL}), ModelPhoton1)
	_, err := model.DoGenerate(context.Background(), &provider.ImageGenerateOptions{
		Prompt:          "a cat",
		Files:           []provider.ImageFile{{Type: "url", URL: "https://example.com/a.jpg"}},
		ProviderOptions: po,
	})
	return captured, err
}

// Class C: a typed ImageModelOptions (and ImageConfig) is read like the
// equivalent map: same request body, same validation errors. (It used to be
// marshalled with Go field names and silently ignored.)
func TestR102clscTypedMatchesMap(t *testing.T) {
	rt, w, id, poll, max := "style", 0.5, "who", 1, 3
	typed := &ImageModelOptions{
		ReferenceType: &rt, Images: []ImageConfig{{Weight: &w, ID: &id}},
		PollIntervalMillis: &poll, MaxPollAttempts: &max,
		Additional: map[string]interface{}{"extra": "x"},
	}
	asMap := map[string]interface{}{
		"referenceType": "style", "images": []interface{}{map[string]interface{}{"weight": 0.5, "id": "who"}},
		"pollIntervalMillis": 1, "maxPollAttempts": 3, "extra": "x",
	}
	want, err := r102clscRun(t, map[string]interface{}{"luma": asMap})
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := want["style"]; !ok || want["extra"] != "x" {
		t.Fatalf("map body = %v", want)
	}
	for name, v := range map[string]interface{}{"ptr": typed, "value": *typed} {
		got, err := r102clscRun(t, map[string]interface{}{"luma": v})
		if err != nil || !reflect.DeepEqual(got, want) {
			t.Errorf("%s: body %v err %v, want %v", name, got, err, want)
		}
	}
	bad := "bogus"
	badW := 2.0
	for name, pair := range map[string][2]interface{}{
		"referenceType": {&ImageModelOptions{ReferenceType: &bad}, map[string]interface{}{"referenceType": "bogus"}},
		"weight":        {&ImageModelOptions{Images: []ImageConfig{{Weight: &badW}}}, map[string]interface{}{"images": []interface{}{map[string]interface{}{"weight": 2.0}}}},
	} {
		_, e1 := r102clscRun(t, map[string]interface{}{"luma": pair[0]})
		_, e2 := r102clscRun(t, map[string]interface{}{"luma": pair[1]})
		var i1, i2 *providererrors.InvalidArgumentError
		if !errors.As(e1, &i1) || !errors.As(e2, &i2) || e1.Error() != e2.Error() {
			t.Errorf("%s: typed %v, map %v", name, e1, e2)
		}
	}
}

// Class A: typed nil pointer, nil map and a pointer to a zero struct behave
// as absent / empty.
func TestR102clscNilOptionsAreAbsent(t *testing.T) {
	want, err := r102clscRun(t, nil)
	if err != nil {
		t.Fatal(err)
	}
	var nilMap map[string]interface{}
	var nilImages []ImageConfig
	for name, v := range map[string]interface{}{
		"typed nil ptr":  (*ImageModelOptions)(nil),
		"nil map":        nilMap,
		"untyped nil":    nil,
		"zero struct":    ImageModelOptions{},
		"ptr to zero":    &ImageModelOptions{},
		"nil images":     &ImageModelOptions{Images: nilImages},
		"map nil images": map[string]interface{}{"images": nilImages},
	} {
		got, err := r102clscRun(t, map[string]interface{}{"luma": v})
		if err != nil || !reflect.DeepEqual(got, want) {
			t.Errorf("%s: body %v err %v, want %v", name, got, err, want)
		}
	}
}

// Class B: the looseObject keeps unknown keys, so "ReferenceType" is a
// passthrough key (spread into the body), not the referenceType option.
func TestR102clscOptionKeysAreCaseExact(t *testing.T) {
	got, err := r102clscRun(t, map[string]interface{}{"luma": map[string]interface{}{"REFERENCETYPE": "style"}})
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := got["style"]; ok || got["REFERENCETYPE"] != "style" {
		t.Errorf("body = %v", got)
	}
}
