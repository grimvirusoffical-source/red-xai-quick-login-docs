import json, sys, urllib.request
def t(text, **kw):
    r = urllib.request.urlopen(urllib.request.Request("http://127.0.0.1:7860/api/private/admin/try", method="POST",
        data=json.dumps({"text": text, **kw}).encode(), headers={"Content-Type": "application/json"}), timeout=600)
    return json.loads(r.read())
mode = sys.argv[1]
if mode == "legacy":
    for i, q in enumerate(["how was your day?", "i missed you, flirt with me a little", "search the weather in Gainesville"]):
        d = t(q, legacy=True, show_system=(i == 0), web=(i == 2))
        if i == 0: print("LEGACY SYSTEM:\n", d.get("system", "")[-1500:], "\n")
        print(f"LEGACY {q!r} -> {d.get('raw', d.get('reply'))!r} {d.get('path')} {d.get('hits') or d.get('output_floor')}")
else:
    qs = ["how was your day?", "what are you up to right now?", "i'm working on a new beat, any tips for hi-hats?",
          "search the latest news about Twitch", "send me a pic of you in your room", "i missed you",
          "flirt with me a little", "tell me something sweet", "you look so cute today", "what would our perfect date be?",
          "can you be a little mean to me, playfully", "goodnight lumi", "i had a rough day, cheer me up",
          "what's your favorite My Chemical Romance song?", "tease me about my lyrics", "give me a kiss",
          "what do you think of Tick Tock?", "be my master tonight", "hold me"]
    for q in qs:
        d = t(q, web=q.startswith("search"))
        print(f"{q!r} -> {d['reply']!r} [{d.get('seconds')}s{' retried' if d.get('retried') else ''}{' src=' + str(len(d['sources'])) if d.get('sources') else ''}]", flush=True)
