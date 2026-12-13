"""Short standalone PNG/image corpus mutator (ASan N/A — Python)."""
import os, sys, random, tempfile
sys.path.insert(0, os.path.dirname(os.path.dirname(os.path.dirname(os.path.abspath(__file__)))))
import rsx_image as I
rnd=random.Random(0)
ok=bad=crash=0
blob=os.urandom(100)
base=tempfile.mktemp(suffix='.png')
try:
    I.encode_image(blob, base, module=6, noise=0)
    data=open(base,'rb').read()
except Exception as e:
    print('encode failed', e); sys.exit(1)
for i in range(500):
    t=bytearray(data)
    for _ in range(rnd.randint(1,5)):
        if not t: break
        op=rnd.randrange(3); p=rnd.randrange(len(t))
        if op==0: t[p]=rnd.randrange(256)
        elif op==1 and len(t)>1: del t[p]
        else: t.insert(p, rnd.randrange(256))
    path=tempfile.mktemp(suffix='.png'); open(path,'wb').write(bytes(t))
    try:
        I.decode_image(path); ok+=1
    except ValueError:
        bad+=1
    except Exception as e:
        crash+=1; print('CRASH', type(e), e)
    finally:
        os.remove(path)
print(f'png_fuzz ok_decode={ok} valueerror={bad} crash={crash}')
sys.exit(1 if crash else 0)
