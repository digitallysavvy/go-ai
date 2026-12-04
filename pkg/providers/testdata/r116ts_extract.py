#!/usr/bin/env python3
"""Mechanical extraction of zod option schemas from the TS source at a commit.
Reads only with `git show` / `git ls-tree` (read-only). Output: JSON list of schemas.
Usage: TS_REPO=/path/to/ai-checkout python3 r116ts_extract.py   (or pass the path as argv[1])"""
import os, re, subprocess, sys, json

REPO = (sys.argv[1] if len(sys.argv) > 1 else os.environ.get('TS_REPO', ''))
if not REPO:
    sys.exit('error: path to the TypeScript SDK checkout is required: set TS_REPO or pass it as the first argument')
COMMIT = 'cb13b44329'

def git(*a):
    return subprocess.run(['git', '-C', REPO] + list(a), capture_output=True, text=True, check=True).stdout

def strip_comments(s):
    out = []; i = 0; n = len(s)
    while i < n:
        c = s[i]
        if c in '\'"`':
            q = c; j = i + 1
            while j < n and s[j] != q:
                if s[j] == '\\': j += 1
                j += 1
            out.append(s[i:j+1]); i = j + 1
        elif s.startswith('//', i):
            while i < n and s[i] != '\n': i += 1
        elif s.startswith('/*', i):
            j = s.find('*/', i + 2)
            i = n if j < 0 else j + 2
        else:
            out.append(c); i += 1
    return ''.join(out)

# ---- tokenizer / parser for the expression subset ----
TOK = re.compile(r"""\s*(?:(?P<str>'(?:\\.|[^'\\])*'|"(?:\\.|[^"\\])*"|`(?:\\.|[^`\\])*`)|(?P<num>-?\d+(?:\.\d+)?(?:e[+-]?\d+)?)|(?P<id>[A-Za-z_$][A-Za-z0-9_$]*)|(?P<arrow>=>)|(?P<spread>\.\.\.)|(?P<p>[()\[\]{}.,:;?<>=|&!+*/%-]))""")

def tokenize(s):
    pos = 0; toks = []
    while pos < len(s):
        m = TOK.match(s, pos)
        if not m:
            if s[pos:].strip() == '': break
            pos += 1; continue
        pos = m.end()
        for k in ('str', 'num', 'id', 'arrow', 'spread', 'p'):
            if m.group(k) is not None:
                toks.append((k, m.group(k))); break
    return toks

class P:
    def __init__(self, toks): self.t = toks; self.i = 0
    def peek(self, o=0): return self.t[self.i + o] if self.i + o < len(self.t) else (None, None)
    def next(self): x = self.peek(); self.i += 1; return x
    def eat(self, v):
        if self.peek()[1] == v: self.i += 1; return True
        return False
    def skip_balanced(self, open_, close):
        d = 0
        while self.i < len(self.t):
            v = self.t[self.i][1]
            if self.t[self.i][0] == 'p':
                if v == open_: d += 1
                elif v == close:
                    d -= 1
                    if d == 0: self.i += 1; return
            self.i += 1
    def expr(self):
        # unary/binary chain flattened: primary with postfix, optionally | & etc. (only for TS types; we parse zod values)
        node = self.primary()
        while True:
            k, v = self.peek()
            if v == '.':
                self.next(); name = self.next()[1]
                node = ('member', node, name)
            elif v == '(' and k == 'p':
                node = ('call', node, self.args())
            elif v == '[' and k == 'p':
                self.next(); idx = self.expr(); self.eat(']'); node = ('index', node, idx)
            elif v == '?' and self.peek(1)[1] == '.':
                self.next(); self.next(); name = self.next()[1]; node = ('member', node, name)
            elif v == '<' and k == 'p':
                save = self.i
                self.skip_balanced('<', '>')
                if self.peek()[1] != '(':
                    self.i = save; break
            elif v in ('as',):
                self.next(); self.skip_type(); 
            else:
                break
        return node
    def skip_type(self):
        # skip a TS type after `as`
        self.next()
        if self.peek()[1] == '<': self.skip_balanced('<', '>')
    def args(self):
        self.eat('(')
        out = []
        while self.peek()[1] != ')' and self.peek()[0] is not None:
            if self.eat('...'): out.append(('spread', self.expr()))
            else: out.append(self.expr())
            if not self.eat(','): break
        self.eat(')')
        return out
    def primary(self):
        k, v = self.peek()
        if k == 'str': self.next(); return ('str', v[1:-1])
        if k == 'num': self.next(); return ('num', float(v))
        if k == 'p' and v == '[':
            self.next(); items = []
            while self.peek()[1] != ']' and self.peek()[0] is not None:
                if self.eat('...'): items.append(('spread', self.expr()))
                else: items.append(self.expr())
                if not self.eat(','): break
            self.eat(']'); return ('arr', items)
        if k == 'p' and v == '{':
            self.next(); props = []
            while self.peek()[1] != '}' and self.peek()[0] is not None:
                if self.eat('...'):
                    props.append(('spread', self.expr()))
                else:
                    kk, kv = self.next()
                    if kk == 'p' and kv == '[':  # computed
                        e = self.expr(); self.eat(']'); key = ('computed', e)
                    else:
                        key = kv[1:-1] if kk == 'str' else kv
                    if self.eat(':'):
                        props.append((key, self.expr()))
                    elif self.peek()[1] == '(':  # method shorthand
                        self.skip_balanced('(', ')')
                        if self.peek()[1] == '{': self.skip_balanced('{', '}')
                        props.append((key, ('opaque',)))
                    else:
                        props.append((key, ('id', key)))
                if not self.eat(','):
                    # recover: skip to the next top-level ',' or the closing '}'
                    d = 0
                    while self.peek()[0] is not None:
                        pv = self.peek()[1]
                        if self.peek()[0] == 'p':
                            if pv in '([{': d += 1
                            elif pv in ')]': d -= 1
                            elif pv == '}':
                                if d == 0: break
                                d -= 1
                            elif pv == ',' and d == 0:
                                self.next(); break
                        self.next()
                    else:
                        break
                    if self.peek()[1] == '}' : break
                    continue
            self.eat('}'); return ('obj', props)
        if k == 'p' and v == '(':
            # arrow function params or parenthesised expr
            save = self.i
            self.skip_balanced('(', ')')
            if self.peek()[0] == 'arrow':
                self.next()
                if self.peek()[1] == '{':
                    self.skip_balanced('{', '}'); return ('fn', ('opaque',))
                return ('fn', self.expr())
            self.i = save; self.next(); e = self.expr(); self.eat(')'); return e
        if k == 'id':
            self.next()
            if v in ('true', 'false'): return ('bool', v == 'true')
            if v == 'null': return ('null',)
            if self.peek()[0] == 'arrow':  # x => expr
                self.next(); return ('fn', self.expr())
            return ('id', v)
        self.next(); return ('opaque',)

def parse_expr(src):
    p = P(tokenize(src)); 
    try: return p.expr()
    except Exception as e: return ('opaque',)

# ---- zod evaluation ----
def ty(kind, **kw):
    d = {'kind': kind, 'optional': False, 'nullable': False}
    d.update(kw); return d

class Env:
    def __init__(self, consts): self.consts = consts; self.depth = 0

def chain(node):
    """flatten a call chain into base + [(method,args)]"""
    mods = []
    while node[0] in ('call', 'member'):
        if node[0] == 'call' and node[1][0] == 'member':
            mods.append((node[1][2], node[2])); node = node[1][1]
        elif node[0] == 'member':
            node = node[1]
        else:
            break
    mods.reverse(); return node, mods

def zod(node, env, depth=0):
    if depth > 30: return ty('unknown_ref')
    if node[0] == 'id':
        c = env.consts.get(node[1])
        if c is not None:
            return zod(c, env, depth + 1)
        return ty('ref', name=node[1])
    if node[0] == 'fn':
        return zod(node[1], env, depth + 1)
    if node[0] == 'call' and node[1][0] == 'id' and node[1][1] in ('lazySchema', 'zodSchema', 'lazyValidator', 'lazy'):
        for a in node[2]:
            return zod(a, env, depth + 1)
    if node[0] == 'call' and node[1][0] == 'member' and node[1][1] == ('id', 'z') or (node[0] == 'call' and node[1][0] == 'member' and node[1][1][0] == 'id' and node[1][1][1] == 'z'):
        fn = node[1][2]; args = node[2]
        return apply_ctor(fn, args, env, depth)
    if node[0] == 'call' and node[1][0] == 'member':
        # modifier on a sub-expression
        base = zod(node[1][1], env, depth + 1)
        return apply_mod(base, node[1][2], node[2], env, depth)
    if node[0] == 'member' and node[1] == ('id', 'z'):
        return ty('ref', name='z.' + node[2])
    return ty('ref', name=str(node[0]))

def apply_ctor(fn, args, env, depth):
    if fn in ('string', 'number', 'boolean', 'bigint', 'date', 'null', 'undefined', 'any', 'unknown', 'never', 'nan', 'int', 'url', 'uuid', 'email'):
        k = {'int': 'number', 'url': 'string', 'uuid': 'string', 'email': 'string', 'bigint': 'number', 'undefined': 'any'}.get(fn, fn)
        t = ty(k)
        if fn == 'int': t['int'] = True
        if fn == 'undefined': t['optional'] = True
        return t
    if fn == 'coerce' : return ty('any')
    if fn == 'enum':
        vals = []
        if args and args[0][0] == 'arr':
            vals = [a[1] for a in args[0][1] if a[0] == 'str']
        elif args and args[0][0] == 'id':
            c = env.consts.get(args[0][1])
            if c and c[0] == 'arr': vals = [a[1] for a in c[1] if a[0] == 'str']
            else: return ty('ref', name='enum:' + args[0][1])
        return ty('enum', values=vals)
    if fn == 'nativeEnum': return ty('any')
    if fn == 'literal':
        a = args[0] if args else ('opaque',)
        return ty('literal', value=a[1] if a[0] in ('str', 'num', 'bool') else None)
    if fn == 'array': return ty('array', elem=zod(args[0], env, depth + 1) if args else ty('any'))
    if fn == 'tuple': return ty('array', elem=ty('any'))
    if fn == 'set': return ty('array', elem=ty('any'))
    if fn in ('record', 'map'):
        v = zod(args[-1], env, depth + 1) if args else ty('any')
        return ty('record', value=v)
    if fn in ('object', 'strictObject', 'looseObject'):
        fields = {}
        order = []
        strict = 'strip'
        if fn == 'strictObject': strict = 'strict'
        if fn == 'looseObject': strict = 'loose'
        if args and args[0][0] == 'obj':
            for pr in args[0][1]:
                if pr[0] == 'spread':
                    sub = zod(pr[1], env, depth + 1)
                    if sub['kind'] == 'object':
                        for k2 in sub['order']: fields[k2] = sub['fields'][k2]; order.append(k2)
                    continue
                key = pr[0]
                if isinstance(key, tuple): continue
                fields[key] = zod(pr[1], env, depth + 1); order.append(key)
        return ty('object', fields=fields, order=order, mode=strict)
    if fn in ('union', 'discriminatedUnion', 'xor'):
        opts = []
        a = args[-1] if fn == 'discriminatedUnion' else (args[0] if args else None)
        if a is not None and a[0] == 'arr':
            for o in a[1]: opts.append(zod(o, env, depth + 1))
        return ty('union', options=opts)
    if fn == 'intersection':
        return ty('intersection', options=[zod(a, env, depth + 1) for a in args])
    if fn == 'custom': return ty('any')
    if fn in ('lazy',): return zod(args[0], env, depth + 1) if args else ty('any')
    if fn in ('function',): return ty('function')
    if fn in ('instanceof', 'file', 'blob'): return ty('any')
    if fn in ('preprocess', 'pipe'): return ty('any')
    return ty('ref', name='z.' + fn)

def apply_mod(t, m, args, env, depth):
    t = dict(t)
    if m in ('optional',): t['optional'] = True
    elif m == 'nullable': t['nullable'] = True
    elif m == 'nullish': t['optional'] = True; t['nullable'] = True
    elif m == 'default' or m == 'catch' or m == 'prefault': t['optional'] = True; t['default'] = True
    elif m == 'int': t['int'] = True
    elif m in ('min', 'max', 'gte', 'lte', 'gt', 'lt', 'positive', 'nonnegative', 'nonpositive', 'negative', 'length', 'nonempty', 'regex', 'startsWith', 'endsWith', 'includes', 'trim', 'toLowerCase', 'toUpperCase', 'describe', 'meta', 'brand', 'readonly', 'multipleOf', 'finite', 'safe', 'step', 'url', 'uuid', 'email', 'datetime', 'refine', 'superRefine', 'check'):
        if m == 'refine' or m == 'superRefine' or m == 'check': t['refined'] = True
        if m in ('min', 'max', 'gte', 'lte', 'gt', 'lt') and args and args[0][0] == 'num':
            t.setdefault('bounds', {})[m] = args[0][1]
    elif m == 'transform' or m == 'pipe' or m == 'overwrite': t['transform'] = True
    elif m == 'passthrough' or m == 'loose': t['mode'] = 'loose'
    elif m == 'strict': t['mode'] = 'strict'
    elif m == 'strip': t['mode'] = 'strip'
    elif m == 'catchall': t['mode'] = 'loose'
    elif m in ('extend', 'merge', 'safeExtend'):
        if t['kind'] == 'object' and args:
            sub = zod(args[0], env, depth + 1) if args[0][0] != 'obj' else apply_ctor('object', [args[0]], env, depth)
            if sub['kind'] == 'object':
                t['fields'] = dict(t['fields']); t['order'] = list(t['order'])
                for k in sub['order']:
                    if k not in t['fields']: t['order'].append(k)
                    t['fields'][k] = sub['fields'][k]
    elif m in ('pick', 'omit'):
        if t['kind'] == 'object' and args and args[0][0] == 'obj':
            names = [p[0] for p in args[0][1] if not isinstance(p[0], tuple) and p[0] != 'spread']
            t['fields'] = dict(t['fields'])
            if m == 'pick': t['order'] = [k for k in t['order'] if k in names]
            else: t['order'] = [k for k in t['order'] if k not in names]
            t['fields'] = {k: v for k, v in t['fields'].items() if k in t['order']}
    elif m in ('partial',):
        if t['kind'] == 'object':
            t['fields'] = {k: dict(v, optional=True) for k, v in t['fields'].items()}
    elif m == 'or':
        t = ty('union', options=[t, zod(args[0], env, depth + 1)]) if args else t
    elif m == 'and':
        t = ty('intersection', options=[t, zod(args[0], env, depth + 1)]) if args else t
    elif m == 'array':
        t = ty('array', elem=t)
    return t

def resolve_chain(node, env, depth=0):
    """zod(node) handling arbitrary modifier chains over z.xxx(...) base"""
    return zod_full(node, env, depth)

def zod_full(node, env, depth=0):
    if depth > 30: return ty('unknown_ref')
    # strip modifier chain
    if node[0] == 'call' and node[1][0] == 'member':
        base_obj = node[1][1]; meth = node[1][2]; args = node[2]
        if base_obj == ('id', 'z') or (base_obj[0] == 'id' and base_obj[1] == 'z'):
            return apply_ctor(meth, args, env, depth)
        if base_obj[0] == 'member' and base_obj[1] == ('id', 'z') and base_obj[2] == 'coerce':
            return ty('any')
        inner = zod_full(base_obj, env, depth + 1)
        return apply_mod(inner, meth, args, env, depth)
    if node[0] == 'call' and node[1][0] == 'id' and node[1][1] in ('lazySchema', 'zodSchema', 'lazyValidator', 'lazy', 'jsonSchema'):
        for a in node[2]:
            return zod_full(a, env, depth + 1)
    if node[0] == 'call' and node[1][0] == 'id' and node[1][1] in env.consts:
        return zod_full(env.consts[node[1][1]], env, depth + 1)
    if node[0] == 'fn':
        return zod_full(node[1], env, depth + 1)
    if node[0] == 'id':
        c = env.consts.get(node[1])
        if c is not None: return zod_full(c, env, depth + 1)
        return ty('ref', name=node[1])
    if node[0] == 'member' and node[1][0] == 'id' and node[1][1] == 'z':
        return ty('ref', name='z.' + node[2])
    return ty('ref', name=node[0])

zod = zod_full

# ---- file-level extraction ----
CONST_RE = re.compile(r'(?:^|\n)\s*(export\s+)?const\s+([A-Za-z_$][A-Za-z0-9_$]*)\s*(?::[^=]+)?=\s*', re.M)

def split_consts(src):
    """return [(name, exported, init_text)] by scanning top-level consts with balanced brackets"""
    out = []
    for m in CONST_RE.finditer(src):
        start = m.end(); i = start; d = 0; n = len(src)
        while i < n:
            c = src[i]
            if c in '\'"`':
                q = c; i += 1
                while i < n and src[i] != q:
                    if src[i] == '\\': i += 1
                    i += 1
            elif c in '([{': d += 1
            elif c in ')]}': d -= 1
            elif (c == ';' or c == '\n') and d <= 0:
                # statement end heuristics: newline ends only if next non-space isn't a continuation
                if c == ';': break
                j = i + 1
                while j < n and src[j] in ' \t\r\n': j += 1
                if j < n and (src[j] in '.?:|&+' and not src.startswith('//', j)):
                    i += 1; continue
                if src[start:i].rstrip().endswith(('=', '|', '&', ',', '(', '?', ':', '>')):
                    i += 1; continue
                break
            i += 1
        out.append((m.group(2), bool(m.group(1)), src[start:i]))
    return out

PKG_CONSTS = {}

def extract_file(path, src):
    src = strip_comments(src)
    consts_text = split_consts(src)
    env = Env(dict(PKG_CONSTS.get(path.split('/')[1], {})))
    for name, exp, init in consts_text:
        env.consts[name] = parse_expr(init.strip())
    out = []
    for name, exp, init in consts_text:
        if 'z.' not in init: continue
        if not exp: continue
        t = zod_full(env.consts[name], env)
        if t['kind'] == 'object' and t['order']:
            out.append({'file': path, 'name': name, 'type': t})
    return out

def main():
    files = git('ls-tree', '-r', '--name-only', COMMIT, 'packages').split('\n')
    sel = [f for f in files if re.match(r'^packages/[^/]+/src/.*\.ts$', f) and not re.search(r'\.test\.|\.test-d\.|__|/node_modules/|codemod|/test/|packages/(ai|provider|provider-utils|harness|workflow|mcp|react|rsc|otel|devtools|tui|policy|code-mode)', f)]
    # only provider packages
    res = []
    texts = {}
    srcs = []
    for f in sel:
        try: src = git('show', COMMIT + ':' + f)
        except Exception: continue
        pkg = f.split('/')[1]
        texts.setdefault(pkg, []).append((f, strip_comments(src)))
        srcs.append((f, src))
    # constants of every file of a package (an enum list or a sub-schema defined in a sibling file)
    for pkg, lst in texts.items():
        d = PKG_CONSTS.setdefault(pkg, {})
        for f, t in lst:
            if 'z.' not in t and 'as const' not in t and '[' not in t: continue
            for name, exp, init in split_consts(t):
                if name not in d: d[name] = parse_expr(init.strip())
    for f, src in srcs:
        if 'z.' not in src: continue
        res += extract_file(f, src)
    # is the schema applied at runtime? (`schema: NAME` in a parseProviderOptions / validateTypes call)
    for r in res:
        pkg = r['file'].split('/')[1]
        names = {r['name']}
        for _ in range(2):  # aliases: consts built from the schema (a validator wrapper)
            for f, t in texts.get(pkg, []):
                for cn, exp, init in split_consts(t):
                    if any(re.search(r'\b' + re.escape(n) + r'\b', init) for n in names) and 'lazySchema' in init or any(re.search(r'\b' + re.escape(n) + r'\b', init) for n in names) and 'zodSchema' in init:
                        names.add(cn)
        pat = re.compile(r'schema\s*:(?:\s*|[^;{}]{0,200}?[?:]\s*)(?:' + '|'.join(re.escape(n) for n in sorted(names)) + r')\b')
        use = []
        for f, t in texts.get(pkg, []):
            for m in pat.finditer(t):
                ctx = t[max(0, m.start() - 900):m.start()]
                after = t[m.end():m.end() + 200]
                pk = re.match(r'\s*\.\s*pick\s*\(\s*\{([^}]*)\}', after)
                picked = None
                if pk: picked = [x.split(':')[0].strip() for x in pk.group(1).split(',') if x.strip()]
                use.append({'file': f, 'picked': picked, 'parse': 'parseProviderOptions' in ctx or 'resolveProviderOptions' in ctx, 'validate': 'validateTypes' in ctx or 'safeValidateTypes' in ctx})
        r['uses'] = use
    json.dump(res, sys.stdout)
main()
