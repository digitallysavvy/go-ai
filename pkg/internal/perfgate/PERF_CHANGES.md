# Perf baseline changes

Every entry of `testdata/perf_baseline.json` has exactly one line here:
`<id>: <reason>`. Add the line when you add an entry; when you change an
entry's numbers (run the package tests with `-perfgate.update`, plain and with
`-race`), append the reason to its line. A reviewer reads this file to see why
a hot path was allowed to cost more. `TestBaselineEntriesAreExplained` fails on
an entry without a line.

Do not raise a baseline to make a failing gate pass before you know which
allocation is new. The gate failed because the path got more expensive; the
usual fix is in the code, not here.

## Entries
ai/CanonicalBig5MB: initial baseline at b615cfe40 (W7), measured from the round-106 benchmark inputs
ai/CanonicalHistory2k: initial baseline at b615cfe40 (W7), measured from the round-106 benchmark inputs
ai/CloneApprovalBig5MB: initial baseline at b615cfe40 (W7), measured from the round-106 benchmark inputs
ai/CloneChunkSmall: initial baseline at b615cfe40 (W7), measured from the round-106 benchmark inputs
ai/CloneChunk_data: initial baseline at b615cfe40 (W7), measured from the round-106 benchmark inputs
ai/CloneChunk_textDelta: initial baseline at b615cfe40 (W7), measured from the round-106 benchmark inputs
ai/CloneSchema500: initial baseline at b615cfe40 (W7), measured from the round-106 benchmark inputs
ai/CloneUIHistory2k: initial baseline at b615cfe40 (W7), measured from the round-106 benchmark inputs
internal/cycleguard/CheckMessages1k: initial baseline at b615cfe40 (W7), measured from the round-106 benchmark inputs
internal/cycleguard/HasCycleBytes5MB: initial baseline at b615cfe40 (W7), measured from the round-106 benchmark inputs
internal/cycleguard/HasCycleFloats100k: initial baseline at b615cfe40 (W7), measured from the round-106 benchmark inputs
internal/cycleguard/HasCycleMessages10k: added with the tighter gate (limits: allocs +1 or 2%, bytes x1.25), measured stable over 20 runs
internal/cycleguard/HasCycleProps2000: initial baseline at b615cfe40 (W7), measured from the round-106 benchmark inputs
internal/cycleguard/PathShallowEnterLeave: initial baseline at b615cfe40 (W7), measured from the round-106 benchmark inputs
middleware/DeepMergeDeep: added with the tighter gate (limits: allocs +1 or 2%, bytes x1.25), measured stable over 20 runs
middleware/DeepMergeOneProviderOneKey: initial baseline at b615cfe40 (W7), measured from the round-106 benchmark inputs
middleware/DeepMergeRealistic: initial baseline at b615cfe40 (W7), measured from the round-106 benchmark inputs
middleware/DeepMergeSmall: initial baseline at b615cfe40 (W7), measured from the round-106 benchmark inputs
provider/SerializableConfig200: initial baseline at b615cfe40 (W7), measured from the round-106 benchmark inputs
provider/SerializableConfigSmall: initial baseline at b615cfe40 (W7), measured from the round-106 benchmark inputs; "jsonv2" numbers (Go 1.27, where encoding/json runs on encoding/json/v2): +8 allocs, the standard encoder allocates one or two more per Marshal call, the code path is unchanged
providers/openai/NormalizeOpenAIJSONSchema500: initial baseline at b615cfe40 (W7), measured from the round-106 benchmark inputs
providerutils/tool/SanitizeAnthropicSchema500: initial baseline at b615cfe40 (W7), measured from the round-106 benchmark inputs; "jsonv2" numbers (Go 1.27, where encoding/json runs on encoding/json/v2): +1000 allocs, measured against the same inputs: the standard encoder allocates one or two more per Marshal call (a 2-key map: 6 allocs on Go 1.26, 8 on Go 1.27; a one-number slice 2 vs 4), the code path is unchanged
providerutils/tool/ToAnthropicFormat50Tools: initial baseline at b615cfe40 (W7), measured from the round-106 benchmark inputs; "jsonv2" numbers (Go 1.27, where encoding/json runs on encoding/json/v2): +800 allocs, measured against the same inputs: the standard encoder allocates one or two more per Marshal call (a 2-key map: 6 allocs on Go 1.26, 8 on Go 1.27; a one-number slice 2 vs 4), the code path is unchanged
providerutils/tool/ToOpenAIFormat50Tools: initial baseline at b615cfe40 (W7), measured from the round-106 benchmark inputs
schema/ApplyDefaultsItems2k: initial baseline at b615cfe40 (W7), measured from the round-106 benchmark inputs
schema/ApplyDefaultsProps2000: added with the tighter gate (limits: allocs +1 or 2%, bytes x1.25), measured stable over 20 runs
schema/UniqueItems1k: initial baseline at b615cfe40 (W7), measured from the round-106 benchmark inputs; "jsonv2" numbers (Go 1.27, where encoding/json runs on encoding/json/v2): +2000 allocs, measured against the same inputs: the standard encoder allocates one or two more per Marshal call (a 2-key map: 6 allocs on Go 1.26, 8 on Go 1.27; a one-number slice 2 vs 4), the code path is unchanged
schema/UniqueItemsFlatMaps1k: added with the tighter gate (limits: allocs +1 or 2%, bytes x1.25), measured stable over 20 runs; "jsonv2" numbers (Go 1.27, where encoding/json runs on encoding/json/v2): +1000 allocs, measured against the same inputs: the standard encoder allocates one or two more per Marshal call (a 2-key map: 6 allocs on Go 1.26, 8 on Go 1.27; a one-number slice 2 vs 4), the code path is unchanged
schema/UniqueItemsNumbers1k: added with the tighter gate (limits: allocs +1 or 2%, bytes x1.25), measured stable over 20 runs; "jsonv2" numbers (Go 1.27, where encoding/json runs on encoding/json/v2): +1000 allocs, measured against the same inputs: the standard encoder allocates one or two more per Marshal call (a 2-key map: 6 allocs on Go 1.26, 8 on Go 1.27; a one-number slice 2 vs 4), the code path is unchanged
schema/ValidateBigString5MB: initial baseline at b615cfe40 (W7), measured from the round-106 benchmark inputs
schema/ValidateItems2k: initial baseline at b615cfe40 (W7), measured from the round-106 benchmark inputs
schema/ValidateProps500: initial baseline at b615cfe40 (W7), measured from the round-106 benchmark inputs
workflow/ValidateSerializableToolInput1k: initial baseline at b615cfe40 (W7), measured from the round-106 benchmark inputs
workflow/ValidateSerializableToolInputSmall: initial baseline at b615cfe40 (W7), measured from the round-106 benchmark inputs
internal/cycleguard/HasCycleBytes5MBx50: added so the defect lands at >= 1.3x the limit (repeated calls make a fixed per-call cost visible), measured stable over 20 runs
internal/cycleguard/HasCycleFloats100kx50: added so the defect lands at >= 1.3x the limit (repeated calls make a fixed per-call cost visible), measured stable over 20 runs
internal/cycleguard/HasCycleSmallMapsx100: added so the defect lands at >= 1.3x the limit (repeated calls make a fixed per-call cost visible), measured stable over 20 runs
middleware/DeepMergeOneProviderOneKeyx100: added so the defect lands at >= 1.3x the limit (repeated calls make a fixed per-call cost visible), measured stable over 20 runs
middleware/DeepMergeSmallx100: added so the defect lands at >= 1.3x the limit (repeated calls make a fixed per-call cost visible), measured stable over 20 runs
schema/UniqueItemsStrings1k: added so the defect lands at >= 1.3x the limit (repeated calls make a fixed per-call cost visible), measured stable over 20 runs; "jsonv2" numbers (Go 1.27, where encoding/json runs on encoding/json/v2): +1000 allocs, measured against the same inputs: the standard encoder allocates one or two more per Marshal call (a 2-key map: 6 allocs on Go 1.26, 8 on Go 1.27; a one-number slice 2 vs 4), the code path is unchanged
workflow/ValidateSerializableToolInput1k: rebaselined after round 110 wfv (cf2a214ac: JSON view of the input, panic-safe encoding, step budget) merged with corefix: allocs -1.8%, bytes +0.1% (race +0.1%); wfv CR-3 benchmarks: OrdinaryNested 1.2-1.5x and ArrayOfStructs10k 1.1x of 4f4eb4625, under the 2x rule
workflow/ValidateSerializableToolInputSmall: rebaselined with the entry above (round 110 wfv): allocs 328 -> 327, bytes +0.5% (race allocs 340 -> 344, bytes +1.2%)
workflow/ValidateSerializableToolInput1k: rebaselined after round 111 r111g-wfv (the validator builds instance paths as parent-linked nodes and issues as (path, message) pairs, and formats text only for the issues the 1 MiB cap keeps; it no longer concatenates a path string per array element or object property): allocs 53972 -> 30093 (-44%), bytes 15194272 -> 1619832 (-89%); race allocs 60447 -> 30093, bytes 15786864 -> 1631560. Re-measured by the integrator: 3 plain runs 30093 each, 3 -race runs 30093 / 30093 / 30095
workflow/ValidateSerializableToolInputSmall: rebaselined with the entry above (round 111 r111g-wfv): allocs 327 -> 240 (-27%), bytes 68784 -> 15072 (-78%); race allocs 344 -> 240 (3 -race runs 240 each), bytes 70624 -> 15280
