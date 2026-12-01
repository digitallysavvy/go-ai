// Package subquadratic is the SubQ provider (TS @ai-sdk/subquadratic,
// 5af5999435). It has two model kinds: a chat language model for the OpenAI
// compatible Chat Completions API (POST {baseURL}/chat/completions, models
// subq-savant-1.4 and subq-savant-latest) and a decision model for the SubQ
// Decisions API (POST {baseURL}/systemone, models subq-snap-1.2 and
// subq-snap-latest). Every other model family is a NoSuchModelError.
//
// Create the provider, then ask it for a model:
//
//	p := subquadratic.New(subquadratic.Config{
//		APIKey: os.Getenv("SUBQUADRATIC_API_KEY"),
//	})
//	model, err := p.LanguageModel(subquadratic.ModelSavant14)
//	if err != nil {
//		log.Fatal(err)
//	}
//
// The API key is sent as an "Authorization: Bearer" header and is never
// serialized, printed or placed in an error or warning. Guide:
// https://goaisdk.com/docs/providers/subquadratic.
package subquadratic
