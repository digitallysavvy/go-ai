package providers_test

import (
	"github.com/digitallysavvy/go-ai/pkg/providers/alibaba"
	"github.com/digitallysavvy/go-ai/pkg/providers/anthropic"
	"github.com/digitallysavvy/go-ai/pkg/providers/anthropicaws"
	"github.com/digitallysavvy/go-ai/pkg/providers/assemblyai"
	"github.com/digitallysavvy/go-ai/pkg/providers/azure"
	"github.com/digitallysavvy/go-ai/pkg/providers/baseten"
	"github.com/digitallysavvy/go-ai/pkg/providers/bedrock"
	"github.com/digitallysavvy/go-ai/pkg/providers/bfl"
	"github.com/digitallysavvy/go-ai/pkg/providers/bytedance"
	"github.com/digitallysavvy/go-ai/pkg/providers/cartesia"
	"github.com/digitallysavvy/go-ai/pkg/providers/cerebras"
	"github.com/digitallysavvy/go-ai/pkg/providers/cohere"
	"github.com/digitallysavvy/go-ai/pkg/providers/deepgram"
	"github.com/digitallysavvy/go-ai/pkg/providers/deepinfra"
	"github.com/digitallysavvy/go-ai/pkg/providers/deepseek"
	"github.com/digitallysavvy/go-ai/pkg/providers/elevenlabs"
	"github.com/digitallysavvy/go-ai/pkg/providers/fal"
	"github.com/digitallysavvy/go-ai/pkg/providers/fireworks"
	"github.com/digitallysavvy/go-ai/pkg/providers/fishaudio"
	"github.com/digitallysavvy/go-ai/pkg/providers/gateway"
	"github.com/digitallysavvy/go-ai/pkg/providers/gladia"
	"github.com/digitallysavvy/go-ai/pkg/providers/gmicloud"
	"github.com/digitallysavvy/go-ai/pkg/providers/google"
	"github.com/digitallysavvy/go-ai/pkg/providers/googlevertex"
	"github.com/digitallysavvy/go-ai/pkg/providers/groq"
	"github.com/digitallysavvy/go-ai/pkg/providers/heygen"
	"github.com/digitallysavvy/go-ai/pkg/providers/huggingface"
	"github.com/digitallysavvy/go-ai/pkg/providers/hume"
	"github.com/digitallysavvy/go-ai/pkg/providers/klingai"
	"github.com/digitallysavvy/go-ai/pkg/providers/liquid"
	"github.com/digitallysavvy/go-ai/pkg/providers/lmnt"
	"github.com/digitallysavvy/go-ai/pkg/providers/luma"
	"github.com/digitallysavvy/go-ai/pkg/providers/minimax"
	"github.com/digitallysavvy/go-ai/pkg/providers/mistral"
	"github.com/digitallysavvy/go-ai/pkg/providers/moonshot"
	"github.com/digitallysavvy/go-ai/pkg/providers/ollama"
	"github.com/digitallysavvy/go-ai/pkg/providers/openai"
	"github.com/digitallysavvy/go-ai/pkg/providers/openresponses"
	"github.com/digitallysavvy/go-ai/pkg/providers/parallel"
	"github.com/digitallysavvy/go-ai/pkg/providers/perplexity"
	"github.com/digitallysavvy/go-ai/pkg/providers/prodia"
	"github.com/digitallysavvy/go-ai/pkg/providers/quiverai"
	"github.com/digitallysavvy/go-ai/pkg/providers/replicate"
	"github.com/digitallysavvy/go-ai/pkg/providers/revai"
	"github.com/digitallysavvy/go-ai/pkg/providers/scaledown"
	"github.com/digitallysavvy/go-ai/pkg/providers/stability"
	"github.com/digitallysavvy/go-ai/pkg/providers/subquadratic"
	"github.com/digitallysavvy/go-ai/pkg/providers/tencent"
	"github.com/digitallysavvy/go-ai/pkg/providers/together"
	"github.com/digitallysavvy/go-ai/pkg/providers/topaz"
	"github.com/digitallysavvy/go-ai/pkg/providers/typesafeai"
	"github.com/digitallysavvy/go-ai/pkg/providers/vercel"
	"github.com/digitallysavvy/go-ai/pkg/providers/voyage"
	"github.com/digitallysavvy/go-ai/pkg/providers/xai"
	"github.com/digitallysavvy/go-ai/pkg/providers/zai"
)

// confProviderCtors maps each provider directory to its constructor.
var confProviderCtors = map[string]interface{}{
	"alibaba":       alibaba.New,
	"anthropic":     anthropic.New,
	"anthropicaws":  anthropicaws.New,
	"assemblyai":    assemblyai.New,
	"azure":         azure.New,
	"baseten":       baseten.New,
	"bedrock":       bedrock.New,
	"bfl":           bfl.New,
	"bytedance":     bytedance.New,
	"cartesia":      cartesia.New,
	"cerebras":      cerebras.New,
	"cohere":        cohere.New,
	"deepgram":      deepgram.New,
	"deepinfra":     deepinfra.New,
	"deepseek":      deepseek.New,
	"elevenlabs":    elevenlabs.New,
	"fal":           fal.New,
	"fireworks":     fireworks.New,
	"fishaudio":     fishaudio.New,
	"gateway":       gateway.New,
	"gladia":        gladia.New,
	"gmicloud":      gmicloud.New,
	"google":        google.New,
	"googlevertex":  googlevertex.New,
	"groq":          groq.New,
	"heygen":        heygen.New,
	"huggingface":   huggingface.New,
	"hume":          hume.New,
	"klingai":       klingai.New,
	"liquid":        liquid.New,
	"lmnt":          lmnt.New,
	"luma":          luma.New,
	"minimax":       minimax.New,
	"mistral":       mistral.New,
	"moonshot":      moonshot.New,
	"ollama":        ollama.New,
	"openai":        openai.New,
	"openresponses": openresponses.New,
	"parallel":      parallel.New,
	"perplexity":    perplexity.New,
	"prodia":        prodia.New,
	"quiverai":      quiverai.New,
	"replicate":     replicate.New,
	"revai":         revai.New,
	"scaledown":     scaledown.New,
	"stability":     stability.New,
	"subquadratic":  subquadratic.New,
	"tencent":       tencent.New,
	"together":      together.New,
	"topaz":         topaz.New,
	"typesafeai":    typesafeai.New,
	"vercel":        vercel.New,
	"voyage":        voyage.New,
	"xai":           xai.New,
	"zai":           zai.New,
}
