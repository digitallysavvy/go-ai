# Golden request body changes

Every regeneration of testdata/golden needs one line per changed cell: `<provider>/<cell>@<12 hex of the new record hash>: <reason>`.
The initial freeze is the line below.

- INITIAL 346 cells: first freeze of the ordinary request cells from the tree at 8486637f4 (W6, slice I)
- vercel/language/stream/plain@47571706e5b8: stream_options.include_usage removed again: v0.5.2, v0.5.3 and TS vercel send none; the v0.5.3 merge 2ed627952 dropped OmitStreamUsage (G65, round 110 provfix)
- vercel/language/stream/responseSchema@745b6aa2f404: stream_options.include_usage removed again: v0.5.2, v0.5.3 and TS vercel send none; the v0.5.3 merge 2ed627952 dropped OmitStreamUsage (G65, round 110 provfix)
- vercel/language/stream/sampling@2fed501fa144: stream_options.include_usage removed again: v0.5.2, v0.5.3 and TS vercel send none; the v0.5.3 merge 2ed627952 dropped OmitStreamUsage (G65, round 110 provfix)
- vercel/language/stream/tool@de39fef8db98: stream_options.include_usage removed again: v0.5.2, v0.5.3 and TS vercel send none; the v0.5.3 merge 2ed627952 dropped OmitStreamUsage (G65, round 110 provfix)
- subquadratic/language/stream/responseSchema@111e908807a4: new provider SubQ (round 112 subq port of TS @ai-sdk/subquadratic 3.0.0, 5af5999435); first freeze; bodies checked against the TS chat test bodies (OpenAI-compatible chat completions)
- subquadratic/language/generate/tool@6c739994287a: new provider SubQ (round 112 subq port of TS @ai-sdk/subquadratic 3.0.0, 5af5999435); first freeze; bodies checked against the TS chat test bodies (OpenAI-compatible chat completions)
- subquadratic/language/stream/tool@c801c7123e13: new provider SubQ (round 112 subq port of TS @ai-sdk/subquadratic 3.0.0, 5af5999435); first freeze; bodies checked against the TS chat test bodies (OpenAI-compatible chat completions)
- subquadratic/language/generate/sampling@0a5b60120aea: new provider SubQ (round 112 subq port of TS @ai-sdk/subquadratic 3.0.0, 5af5999435); first freeze; bodies checked against the TS chat test bodies (OpenAI-compatible chat completions); temperature 0.5 omitted as TS transformSubquadraticRequestBody does (only 1 is sent)
- subquadratic/language/stream/sampling@588e8304fed8: new provider SubQ (round 112 subq port of TS @ai-sdk/subquadratic 3.0.0, 5af5999435); first freeze; bodies checked against the TS chat test bodies (OpenAI-compatible chat completions); temperature 0.5 omitted as TS transformSubquadraticRequestBody does (only 1 is sent)
- subquadratic/language/generate/plain@ac2a9b480c65: new provider SubQ (round 112 subq port of TS @ai-sdk/subquadratic 3.0.0, 5af5999435); first freeze; bodies checked against the TS chat test bodies (OpenAI-compatible chat completions)
- subquadratic/language/stream/plain@42dae00f26a9: new provider SubQ (round 112 subq port of TS @ai-sdk/subquadratic 3.0.0, 5af5999435); first freeze; bodies checked against the TS chat test bodies (OpenAI-compatible chat completions)
- subquadratic/language/generate/responseSchema@04b115f8e6a2: new provider SubQ (round 112 subq port of TS @ai-sdk/subquadratic 3.0.0, 5af5999435); first freeze; bodies checked against the TS chat test bodies (OpenAI-compatible chat completions)
