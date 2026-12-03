package lmnt

import "github.com/digitallysavvy/go-ai/pkg/providerutils"

// lmntSpeechOptionsSchema is the type of every documented
// providerOptions.lmnt speech option. A value of another type used to be
// ignored (the request went out without the option); it is an error like the
// other providers' options, which TS validates with zod (round 116, class
// "dropped"). TS has no LMNT provider at ai@7.0.187, so the other providers'
// ruling is the reference.
var lmntSpeechOptionsSchema = providerutils.OptionSchema{
	"conversational": providerutils.OptNullable(providerutils.OptBool),
	"length":         providerutils.OptNullable(providerutils.OptNumber),
	"seed":           providerutils.OptNullable(providerutils.OptInt(nil, nil)),
	"speed":          providerutils.OptNullable(providerutils.OptNumber),
	"temperature":    providerutils.OptNullable(providerutils.OptNumber),
	"topP":           providerutils.OptNullable(providerutils.OptNumber),
	"sampleRate":     providerutils.OptNullable(providerutils.OptInt(nil, nil)),
}

func validateSpeechOptions(providerOptions map[string]interface{}) error {
	_, err := providerutils.ParseProviderOptions("lmnt", providerOptions, lmntSpeechOptionsSchema)
	return err
}
