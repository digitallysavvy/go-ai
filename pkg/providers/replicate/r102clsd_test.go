package replicate

import (
	"reflect"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

func r102clsdPO(v interface{}) map[string]interface{} { return map[string]interface{}{"replicate": v} }

func r102clsdNilForms() map[string]interface{} {
	return map[string]interface{}{
		"typed nil poll options": (*ReplicateImagePollOptions)(nil),
		"nil map":                map[string]interface{}(nil),
		"nil string map":         map[string]string(nil),
	}
}

func r102clsdModels() (*ImageModel, *VideoModel) {
	p := New(Config{APIKey: "t"})
	return NewImageModel(p, "owner/model"), NewVideoModel(p, "owner/video")
}

// Class A.
func TestR102clsdReplicateNilOptionsAreAbsent(t *testing.T) {
	im, vm := r102clsdModels()
	baseImg, _, basePrefer, err := im.buildRequest(&provider.ImageGenerateOptions{Prompt: "p"})
	if err != nil {
		t.Fatal(err)
	}
	baseVid, err := vm.buildInput(&provider.VideoModelV3CallOptions{Prompt: "p"})
	if err != nil {
		t.Fatal(err)
	}
	for name, v := range r102clsdNilForms() {
		po := r102clsdPO(v)
		if err := validateImageOptions(po); err != nil {
			t.Errorf("%s: image validate %v", name, err)
		}
		if err := validateVideoOptions(po); err != nil {
			t.Errorf("%s: video validate %v", name, err)
		}
		img, _, prefer, err := im.buildRequest(&provider.ImageGenerateOptions{Prompt: "p", ProviderOptions: po})
		if err != nil || !reflect.DeepEqual(img, baseImg) || prefer != basePrefer {
			t.Errorf("%s: image request %v %q %v", name, img, prefer, err)
		}
		vid, err := vm.buildInput(&provider.VideoModelV3CallOptions{Prompt: "p", ProviderOptions: po})
		if err != nil || !reflect.DeepEqual(vid, baseVid) {
			t.Errorf("%s: video input %v %v", name, vid, err)
		}
		if got := extractImagePollOptions(&provider.ImageGenerateOptions{ProviderOptions: po}); got.PollIntervalMillis != nil || got.MaxPollAttempts != nil {
			t.Errorf("%s: poll options %#v", name, got)
		}
		if a, b := vm.getPollOptions(po), vm.getPollOptions(nil); a != b {
			t.Errorf("%s: video poll %#v vs %#v", name, a, b)
		}
	}
	if got := extractImagePollOptions(&provider.ImageGenerateOptions{ProviderOptions: r102clsdPO(&ReplicateImagePollOptions{})}); got.PollIntervalMillis != nil || got.MaxPollAttempts != nil {
		t.Errorf("zero struct: %#v", got)
	}
}

// Class B: the looseObject keys are exact; a differently spelled key is just
// another passthrough model input, never the declared option.
func TestR102clsdReplicateOptionKeysAreCaseSensitive(t *testing.T) {
	got := extractImagePollOptions(&provider.ImageGenerateOptions{ProviderOptions: r102clsdPO(map[string]interface{}{"PollIntervalMillis": 7, "MAXPOLLATTEMPTS": 3})})
	if got.PollIntervalMillis != nil || got.MaxPollAttempts != nil {
		t.Errorf("poll options from mis-cased keys: %#v", got)
	}
	im, _ := r102clsdModels()
	_, _, prefer, err := im.buildRequest(&provider.ImageGenerateOptions{Prompt: "p", ProviderOptions: r102clsdPO(map[string]interface{}{"MaxWaitTimeInSeconds": 9})})
	if err != nil || prefer != "wait" {
		t.Errorf("prefer = %q, %v", prefer, err)
	}
}

// Class C: the exported typed options struct carries the TS option keys.
func TestR102clsdReplicateTypedPollOptionsMatchMap(t *testing.T) {
	a, b := 7, 3
	typed := extractImagePollOptions(&provider.ImageGenerateOptions{ProviderOptions: r102clsdPO(&ReplicateImagePollOptions{PollIntervalMillis: &a, MaxPollAttempts: &b})})
	asMap := extractImagePollOptions(&provider.ImageGenerateOptions{ProviderOptions: r102clsdPO(map[string]interface{}{"pollIntervalMillis": 7, "maxPollAttempts": 3})})
	if typed.PollIntervalMillis == nil || *typed.PollIntervalMillis != 7 || typed.MaxPollAttempts == nil || *typed.MaxPollAttempts != 3 || !reflect.DeepEqual(typed, asMap) {
		t.Errorf("typed %#v vs map %#v", typed, asMap)
	}
	zero := 0
	errT := validateImageOptions(r102clsdPO(&ReplicateImagePollOptions{PollIntervalMillis: &zero}))
	errM := validateImageOptions(r102clsdPO(map[string]interface{}{"pollIntervalMillis": 0}))
	if errT == nil || errM == nil || errT.Error() != errM.Error() {
		t.Errorf("validation: typed %v, map %v", errT, errM)
	}
	_, vm := r102clsdModels()
	if got := vm.getPollOptions(r102clsdPO(map[string]int{"pollIntervalMs": 1234})); got.PollIntervalMs != 1234 {
		t.Errorf("video poll from a Go-typed map: %#v", got)
	}
	_ = types.Prompt{}
}
