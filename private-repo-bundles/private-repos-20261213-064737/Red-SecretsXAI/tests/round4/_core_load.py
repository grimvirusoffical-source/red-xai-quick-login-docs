"""Locate and load librsx (ctypes) once built. Returns None until the shared lib exists."""
import os, ctypes, glob
ROOT = os.path.dirname(os.path.dirname(os.path.dirname(os.path.abspath(__file__))))
CORE = os.path.join(ROOT, 'core')

def find_lib():
    cands = []
    for pat in ('librsx.so', 'librsx.dylib', 'rsx.dll', 'build/librsx.so', 'build/lib/librsx.so',
                'build/*/librsx.so', 'out/librsx.so'):
        cands += glob.glob(os.path.join(CORE, pat))
    # also check LD_LIBRARY_PATH / cwd
    for p in cands:
        if os.path.isfile(p): return p
    return None

def load():
    path = find_lib()
    if not path: return None
    lib = ctypes.CDLL(path)
    lib.rsx_abi_version.restype = ctypes.c_uint32
    return lib

def sources():
    out = []
    for dp, dn, fn in os.walk(os.path.join(CORE, 'src')):
        for f in fn:
            if f.endswith(('.cpp', '.cc', '.c')): out.append(os.path.join(dp, f))
    return sorted(out)
