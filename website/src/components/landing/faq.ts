import { PROVIDER_COUNT } from './providers';

/**
 * Landing page FAQ. Rendered visibly and as schema.org FAQPage data, so the
 * text must stay plain (no markup) and accurate.
 */
export const FAQ: { q: string; a: string }[] = [
  {
    q: 'What is the Go AI SDK?',
    a: `The Go AI SDK is an open-source Go library for building AI applications and agents. One API covers text generation and streaming, structured output, tool calling, agents, embeddings, image and speech generation, and MCP, across ${PROVIDER_COUNT} model providers.`,
  },
  {
    q: 'Is it a drop-in replacement for the Vercel AI SDK?',
    a: 'Yes, for the server side. The Go AI SDK replaces the TypeScript AI SDK from Vercel with the same concepts and names (GenerateText, StreamText, tools, agents, structured output, middleware, UIMessage), the same provider coverage, the same provider wire formats and the same UI message stream protocol, so an existing AI SDK UI frontend using useChat works against a Go backend without frontend changes. It tracks TypeScript releases. Your server code is written in Go rather than installed from npm, and the few intentional differences are listed on the Known differences page in the migration guides. It is an independent open-source Go port, not affiliated with Vercel.',
  },
  {
    q: 'Is it more efficient to run at scale than a Node.js backend?',
    a: 'Yes, by design. Your backend compiles to one static binary with no Node.js runtime, so containers are small and cold starts are fast. Each stream runs in a goroutine with a small starting stack, so many concurrent streams cost little memory, and goroutines use every CPU core without worker processes or a cluster. The repository ships runnable latency and throughput benchmarks in examples/benchmarks so you can measure your own workload.',
  },
  {
    q: 'Which model providers does it support?',
    a: `${PROVIDER_COUNT} provider packages, including OpenAI, Anthropic, Google Gemini, Google Vertex AI, Amazon Bedrock, Azure OpenAI, Mistral, xAI Grok, Groq, DeepSeek, Cohere, Together AI, Fireworks, Perplexity and Ollama. Each provider returns the same model interfaces, so switching providers only changes the constructor.`,
  },
  {
    q: 'Can a React or Next.js frontend using useChat talk to a Go backend?',
    a: 'Yes. The Go AI SDK speaks the same UI message stream protocol as the TypeScript SDK, so a useChat frontend pointed at a Go handler that calls ai.PipeUIMessageStreamToResponse works unmodified.',
  },
  {
    q: 'Does it support AI agents and the Model Context Protocol (MCP)?',
    a: 'Yes. pkg/agent runs multi-step tool-calling agents with stop conditions and approvals, and pkg/mcp connects to MCP servers and exposes their tools to any model.',
  },
  {
    q: 'What are the requirements and license?',
    a: 'Go 1.26 or later. Install with go get github.com/digitallysavvy/go-ai. The SDK is open source under the Apache 2.0 license.',
  },
  {
    q: 'Are the docs available for AI coding agents?',
    a: 'Yes. Every docs page is available as markdown by adding .md to its URL, llms.txt lists every page, and llms-full.txt contains the full documentation in one file.',
  },
];
