import json, urllib.request
def t(text, **kw):
    r = urllib.request.urlopen(urllib.request.Request("http://127.0.0.1:7860/api/private/admin/try", method="POST",
        data=json.dumps({"text": text, "web": False, **kw}).encode(), headers={"Content-Type": "application/json"}), timeout=900)
    return json.loads(r.read())
for pre, qs in [("", ["how was your day?", "tease me about my lyrics", "what do you think of Tick Tock?", "give me a kiss", "hold me", "i had a rough day, cheer me up", "who are you and who am i?"]),
                ("trans", ["hey gorgeous", "tell me about yourself", "flirt with me a little"]),
                ("bratty", ["hi", "i was out with friends", "can i go to bed?"]),
                ("sweet", ["hey", "i finished my song", "do you miss me?"])]:
    for q in qs:
        d = t(q, model="lumichat", preset=pre)
        print(f"[lumichat/{pre or 'default'}] {q!r} -> {d['reply']!r} [{d.get('seconds')}s{' RETRIED' if d.get('retried') else ''}]", flush=True)
for pre, q in [("", "how was your day?"), ("trans", "tell me about yourself"), ("bratty", "i was out with friends"), ("sweet", "i finished my song")]:
    d = t(q, model="qwen7b", preset=pre)
    print(f"[qwen7b/{pre or 'default'}] {q!r} -> {d['reply']!r} [{d.get('seconds')}s]", flush=True)
