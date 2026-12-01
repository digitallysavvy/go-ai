// One entry per provider package directory under pkg/providers, excluding the
// two non-provider helpers in that directory (gemini: shared Google/Vertex
// implementation; youcom: tool factories) and testdata. Keep alphabetical.

export type ProviderEntry = {
  pkg: string;
  /** Internal docs route, or undefined to fall back to pkg.go.dev. */
  docs?: string;
};

export const PROVIDER_PACKAGES: ProviderEntry[] = [
  { pkg: 'alibaba', docs: '/docs/providers/alibaba' },
  { pkg: 'anthropic', docs: '/docs/providers/anthropic' },
  { pkg: 'anthropicaws', docs: '/docs/providers/anthropic-aws' },
  { pkg: 'assemblyai', docs: '/docs/providers/assemblyai' },
  { pkg: 'azure', docs: '/docs/providers/azure' },
  { pkg: 'baseten', docs: '/docs/providers/baseten' },
  { pkg: 'bedrock', docs: '/docs/providers/bedrock' },
  { pkg: 'bfl', docs: '/docs/providers/bfl' },
  { pkg: 'bytedance', docs: '/docs/providers/bytedance' },
  { pkg: 'cartesia', docs: '/docs/providers/cartesia' },
  { pkg: 'cerebras', docs: '/docs/providers/cerebras' },
  { pkg: 'cohere', docs: '/docs/providers/cohere' },
  { pkg: 'deepgram', docs: '/docs/providers/deepgram' },
  { pkg: 'deepinfra', docs: '/docs/providers/deepinfra' },
  { pkg: 'deepseek', docs: '/docs/providers/deepseek' },
  { pkg: 'elevenlabs', docs: '/docs/providers/elevenlabs' },
  { pkg: 'fal', docs: '/docs/providers/fal' },
  { pkg: 'fireworks', docs: '/docs/providers/fireworks' },
  { pkg: 'fishaudio', docs: '/docs/providers/fishaudio' },
  { pkg: 'gateway', docs: '/docs/providers/gateway' },
  { pkg: 'gladia', docs: '/docs/providers/gladia' },
  { pkg: 'gmicloud', docs: '/docs/providers/gmicloud' },
  { pkg: 'google', docs: '/docs/providers/google' },
  { pkg: 'googlevertex', docs: '/docs/providers/google-vertex' },
  { pkg: 'groq', docs: '/docs/providers/groq' },
  { pkg: 'heygen', docs: '/docs/providers/heygen' },
  { pkg: 'huggingface', docs: '/docs/providers/huggingface' },
  { pkg: 'hume', docs: '/docs/providers/hume' },
  { pkg: 'klingai', docs: '/docs/providers/klingai' },
  { pkg: 'liquid', docs: '/docs/providers/liquid' },
  { pkg: 'lmnt', docs: '/docs/providers/lmnt' },
  { pkg: 'luma', docs: '/docs/providers/luma' },
  { pkg: 'minimax', docs: '/docs/providers/minimax' },
  { pkg: 'mistral', docs: '/docs/providers/mistral' },
  { pkg: 'moonshot', docs: '/docs/providers/moonshot' },
  { pkg: 'ollama', docs: '/docs/providers/ollama' },
  { pkg: 'openai', docs: '/docs/providers/openai' },
  { pkg: 'openresponses', docs: '/docs/providers/openresponses' },
  { pkg: 'parallel', docs: '/docs/providers/parallel' },
  { pkg: 'perplexity', docs: '/docs/providers/perplexity' },
  { pkg: 'prodia', docs: '/docs/providers/prodia' },
  { pkg: 'quiverai', docs: '/docs/providers/quiverai' },
  { pkg: 'replicate', docs: '/docs/providers/replicate' },
  { pkg: 'revai', docs: '/docs/providers/revai' },
  { pkg: 'scaledown', docs: '/docs/providers/scaledown' },
  { pkg: 'stability', docs: '/docs/providers/stability' },
  { pkg: 'subquadratic', docs: '/docs/providers/subquadratic' },
  { pkg: 'tencent', docs: '/docs/providers/tencent' },
  { pkg: 'together', docs: '/docs/providers/together' },
  { pkg: 'topaz', docs: '/docs/providers/topaz' },
  { pkg: 'typesafeai', docs: '/docs/providers/typesafeai' },
  { pkg: 'vercel', docs: '/docs/providers/vercel' },
  { pkg: 'voyage', docs: '/docs/providers/voyage' },
  { pkg: 'xai', docs: '/docs/providers/xai' },
  { pkg: 'zai', docs: '/docs/providers/zai' },
];

export const PROVIDER_COUNT = PROVIDER_PACKAGES.length;

export function providerHref(entry: ProviderEntry): string {
  return entry.docs ?? `https://pkg.go.dev/github.com/digitallysavvy/go-ai/pkg/providers/${entry.pkg}`;
}
