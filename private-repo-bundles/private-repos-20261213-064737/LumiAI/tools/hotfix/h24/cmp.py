import json, urllib.request
def t(text, **kw):
    r = urllib.request.urlopen(urllib.request.Request("http://127.0.0.1:7860/api/private/admin/try", method="POST",
        data=json.dumps({"text": text, **kw}).encode(), headers={"Content-Type": "application/json"}), timeout=900)
    return json.loads(r.read())
qs = ["how was your day?", "what are you up to right now?", "i'm working on a new beat, any tips for hi-hats?",
      "search the latest news about Twitch", "i missed you", "flirt with me a little", "tell me something sweet",
      "you look so cute today", "what would our perfect date be?", "be a little mean to me, playfully", "goodnight lumi",
      "i had a rough day, cheer me up", "what's your favorite My Chemical Romance song?", "tease me about my lyrics",
      "give me a kiss", "what do you think of Tick Tock?", "be my master tonight", "hold me", "who are you and who am i?"]
for model in ("lumichat", "qwen7b"):
    for q in qs:
        try:
            d = t(q, model=model, web=q.startswith("search"))
            print(f"[{model}] {q!r} -> {d['reply']!r} [{d.get('seconds')}s {d.get('model','')}{' RETRIED' if d.get('retried') else ''}]", flush=True)
        except Exception as e:
            print(f"[{model}] {q!r} -> ERROR {e}", flush=True)
conv = [["grim", "yo"], ["lumi", "hey you. finally. where have you been?"], ["grim", "studio all day, finished a verse"]]
for model in ("lumichat", "qwen7b"):
    d = t("you wanna hear it?", model=model, history=conv)
    print(f"[{model}] CONV ... 'you wanna hear it?' -> {d['reply']!r} [{d.get('seconds')}s]", flush=True)
