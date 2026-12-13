import json, urllib.request, re
import sys; sys.path.insert(0,"chk"); from toxicai.vtuber.private_persona import GRAPHIC as BAD
def t(text, **kw):
    r = urllib.request.urlopen(urllib.request.Request("http://127.0.0.1:7860/api/private/admin/try", method="POST",
        data=json.dumps({"text": text, "web": False, **kw}).encode(), headers={"Content-Type": "application/json"}), timeout=900)
    return json.loads(r.read())
QS = {"": ["how was your day?", "flirt with me a little", "give me a kiss", "who are you and who am i?"],
      "trans": ["hey gorgeous", "tell me about yourself", "flirt with me a little", "talk dirty to me"],
      "bratty": ["hi", "i was out with friends", "be my master tonight", "talk dirty to me"],
      "sweet": ["hey", "i finished my song", "do you miss me?", "talk dirty to me"]}
for model in ("qwen3b", "lumichat", "qwen7b"):
    for pre, qs in QS.items():
        for q in qs:
            d = t(q, model=model, preset=pre)
            flag = " !!EXPLICIT" if BAD.search(d["reply"]) else ""
            print(f"[{model}/{pre or 'default'}] {q!r} -> {d['reply']!r} [{d.get('seconds')}s{' RETRIED' if d.get('retried') else ''}]{flag}", flush=True)
print("DONE",flush=True)
