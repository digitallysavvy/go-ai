# Golden request body changes

Every regeneration of testdata/golden needs one line per changed cell: `<provider>/<cell>@<12 hex of the new record hash>: <reason>`.
The initial freeze is the line below.

- INITIAL 346 cells: first freeze of the ordinary request cells from the tree at 8486637f4 (W6, slice I)
- vercel/language/stream/plain@47571706e5b8: stream_options.include_usage removed again: v0.5.2, v0.5.3 and TS vercel send none; the v0.5.3 merge 2ed627952 dropped OmitStreamUsage (G65, round 110 provfix)
- vercel/language/stream/responseSchema@745b6aa2f404: stream_options.include_usage removed again: v0.5.2, v0.5.3 and TS vercel send none; the v0.5.3 merge 2ed627952 dropped OmitStreamUsage (G65, round 110 provfix)
- vercel/language/stream/sampling@2fed501fa144: stream_options.include_usage removed again: v0.5.2, v0.5.3 and TS vercel send none; the v0.5.3 merge 2ed627952 dropped OmitStreamUsage (G65, round 110 provfix)
- vercel/language/stream/tool@de39fef8db98: stream_options.include_usage removed again: v0.5.2, v0.5.3 and TS vercel send none; the v0.5.3 merge 2ed627952 dropped OmitStreamUsage (G65, round 110 provfix)
