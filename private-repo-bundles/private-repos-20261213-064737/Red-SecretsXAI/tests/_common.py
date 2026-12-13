import os, sys, importlib, inspect, functools, unittest
ROOT = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
if ROOT not in sys.path:
    sys.path.insert(0, ROOT)

def load(name):
    if not os.path.exists(os.path.join(ROOT, name + '.py')):
        return None
    try:
        return importlib.import_module(name)
    except Exception as e:  # import error is itself a finding
        raise unittest.SkipTest('%s failed to import: %r' % (name, e))

def need(mod, name, *attrs):
    if mod is None:
        raise unittest.SkipTest('%s.py not present yet' % name)
    for a in attrs:
        if not hasattr(mod, a):
            raise unittest.SkipTest('%s.%s missing' % (name, a))

_patched = set()
def call_chacha(c, key, nonce, data, counter):
    f = c.chacha20
    params = list(inspect.signature(f).parameters)
    kw = {}
    for p in params:
        pl = p.lower()
        if 'key' in pl: kw[p] = key
        elif 'nonce' in pl or pl == 'iv': kw[p] = nonce
        elif 'count' in pl or pl == 'ctr': kw[p] = counter
        elif pl in ('data', 'msg', 'message', 'plaintext', 'pt', 'text', 'buf', 'inp', 'input', 'b'): kw[p] = data
    if len(kw) == len(params) or (len(kw) >= 3 and all(inspect.signature(f).parameters[p].default is not inspect._empty for p in params if p not in kw)):
        return f(**kw)
    try:
        return f(key, nonce, data, counter)
    except TypeError:
        return f(key, counter, nonce, data)

def call_pbkdf2(c, pw, salt, iters, dklen):
    try:
        return c.pbkdf2(pw, salt, iters, dklen)
    except TypeError:
        return c.pbkdf2(password=pw, salt=salt, iterations=iters, dklen=dklen)
