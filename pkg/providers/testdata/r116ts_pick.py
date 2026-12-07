import json, re, sys
d = json.load(open('schemas.json'))
PKG = {'alibaba':'alibaba','amazon-bedrock':'bedrock','anthropic':'anthropic','assemblyai':'assemblyai','azure':'azure','black-forest-labs':'bfl','bytedance':'bytedance','cartesia':'cartesia','cerebras':'cerebras','cohere':'cohere','deepgram':'deepgram','deepinfra':'deepinfra','deepseek':'deepseek','elevenlabs':'elevenlabs','fal':'fal','fireworks':'fireworks','fish-audio':'fishaudio','gateway':'gateway','gladia':'gladia','gmicloud':'gmicloud','google-vertex':'googlevertex','google':'google','groq':'groq','hume':'hume','klingai':'klingai','luma':'luma','minimax':'minimax','mistral':'mistral','moonshotai':'moonshot','open-responses':'openresponses','openai':'openai','parallel':'parallel','perplexity':'perplexity','prodia':'prodia','quiverai':'quiverai','replicate':'replicate','revai':'revai','scaledown':'scaledown','tencent':'tencent','togetherai':'together','topaz':'topaz','typesafe-ai':'typesafeai','voyage':'voyage','xai':'xai','zai':'zai','huggingface':'huggingface','heygen':'heygen','subquadratic':'subquadratic'}
SKIP_NAME = re.compile(r'(ResponseSchema|Error|Chunk|ExtractionContent|Metadata|Usage|Citation|ArgsSchema|OutputSchema|InputSchema|PartProviderOptions|FilePart|ImagePart|TextPart|VideoPart|SystemMessage|MessageProviderOptions|ToolResultOptions|ReasoningMetadata|VideoMetadata|FilesOptions|SkillsApi|Sources?Schema|^responseSchema$)', re.I)
def kind(f, name, pkg):
    fl = f.lower()
    if 'files-options' in fl or 'file-options' in fl: return None
    if 'realtime' in fl: return None
    if 'interactions' in fl: return 'language:Interactions'
    if 'completion-language' in fl or 'completion-options' in fl: return 'language:CompletionModel'
    if 'speech-translation' in fl: return None
    if 'decision' in fl: return 'decision'
    if 'extraction' in fl: return 'extraction:ExtractionModel'
    if 'reranking' in fl: return 'rerank'
    if 'embedding' in fl: return 'embedding'
    if 'image' in fl: return 'image'
    if 'video' in fl: return 'video'
    if 'speech' in fl: return 'speech'
    if 'transcription' in fl: return 'transcription'
    if 'chat' in fl and pkg == 'openai': return 'language:ChatModel'
    if any(x in fl for x in ('language-model', 'chat', 'responses', 'language')): return 'language'
    return None
def simp(t):
    o = {'k': t['kind']}
    if t.get('optional'): o['opt'] = 1
    if t.get('nullable'): o['null'] = 1
    if t.get('int'): o['int'] = 1
    if t.get('refined') or t.get('transform'): o['fuzzy'] = 1
    if t.get('bounds'): o['bounds'] = t['bounds']
    if t['kind'] == 'enum': o['values'] = t['values']
    if t['kind'] == 'literal': o['value'] = t.get('value')
    if t['kind'] == 'array': o['elem'] = simp(t['elem'])
    if t['kind'] == 'record': o['value'] = simp(t['value'])
    if t['kind'] == 'object':
        o['mode'] = t.get('mode', 'strip'); o['fields'] = {k: simp(v) for k, v in t['fields'].items()}; o['order'] = t['order']
    if t['kind'] in ('union', 'intersection'): o['options'] = [simp(x) for x in t['options']]
    if t['kind'] == 'ref': o['name'] = t.get('name', '')
    return o
out = []
for x in d:
    f = x['file'].split('/'); pkg = f[1]
    if pkg not in PKG: continue
    if SKIP_NAME.search(x['name']): continue
    k = kind(f[-1], x['name'], pkg)
    if not k: continue
    uses = x.get('uses', [])
    full = any((u['parse'] or u['validate']) and u.get('picked') is None for u in uses)
    picked = sorted(set(k for u in uses if u.get('picked') for k in u['picked']))
    out.append({'parsed': full, 'pickedOnly': picked if (not full and picked) else [], 'usedIn': sorted(set(u['file'].split('/')[-1] for u in uses)), 'pkg': pkg, 'dir': PKG[pkg], 'kind': k, 'file': '/'.join(f[1:]), 'schema': x['name'], 'type': simp(x['type'])})
json.dump(out, open('r116ts_options.json', 'w'), separators=(',', ':'), sort_keys=True)
print(len(out), sum(len(o['type']['order']) for o in out))
import os; print(os.path.getsize('r116ts_options.json'))
for o in out: print(o['dir'], o['kind'], o['schema'], len(o['type']['order']))
