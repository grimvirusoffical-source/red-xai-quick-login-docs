#!/usr/bin/env python3
"""Renders the Red-XAI Cloud screen mockups (HTML -> PNG, headless Chromium).
Usage: python3 Design/source/render.py   (needs: pip install playwright; playwright install chromium)
Mock data only. No real accounts, keys or hosts."""
import os, sys, html
from playwright.sync_api import sync_playwright

HERE = os.path.dirname(os.path.abspath(__file__))
OUT = os.path.join(HERE, "..", "mockups")
os.makedirs(OUT, exist_ok=True)

W, H, SCALE = 393, 852, 3

CSS = """
:root{--bg:#0A0B0D;--card:#111317;--raised:#171A1F;--border:#23262D;--fg:#F2F4F7;--muted:#8A9099;--red:#FF2B36;--reddim:#B3121B;--ok:#31D07E;--warn:#F5A524;--danger:#FF4D4F;--info:#4CC3FF}
*{box-sizing:border-box;margin:0;padding:0}
html,body{width:393px;height:852px;background:var(--bg);color:var(--fg);font-family:'IBM Plex Sans',-apple-system,sans-serif;-webkit-font-smoothing:antialiased;overflow:hidden}
.screen{position:relative;width:393px;height:852px;overflow:hidden;background:
 radial-gradient(520px 360px at -8% -6%,rgba(255,43,54,.11),transparent 65%),var(--bg)}
.grid{position:absolute;inset:0;background-image:linear-gradient(rgba(255,255,255,.025) 1px,transparent 1px),linear-gradient(90deg,rgba(255,255,255,.025) 1px,transparent 1px);background-size:32px 32px;mask-image:linear-gradient(#000,transparent 55%)}
.sb{position:absolute;top:0;left:0;right:0;height:54px;display:flex;justify-content:space-between;align-items:flex-end;padding:0 30px 8px 36px;font:600 16px 'IBM Plex Sans';z-index:5}
.sb .r{display:flex;gap:6px;align-items:center}
.island{position:absolute;top:11px;left:50%;transform:translateX(-50%);width:120px;height:35px;border-radius:20px;background:#000;z-index:6}
.content{position:absolute;top:54px;left:0;right:0;bottom:84px;overflow:hidden;padding:6px 16px 0}
.nobar .content{bottom:0}
.eyebrow{font:600 11px 'Chakra Petch';letter-spacing:.12em;text-transform:uppercase;color:var(--red)}
h1{font:700 28px/1.1 'Chakra Petch';letter-spacing:.01em;margin-top:4px}
.sub{color:var(--muted);font-size:13px;margin-top:4px;line-height:1.4}
.hdr{display:flex;justify-content:space-between;align-items:flex-start;margin:6px 0 14px}
.card{background:var(--card);border:1px solid var(--border);border-radius:14px;padding:14px;margin-bottom:10px}
.lbl{font:600 10.5px 'Chakra Petch';letter-spacing:.1em;text-transform:uppercase;color:var(--muted)}
.mono{font-family:'IBM Plex Mono',monospace;font-variant-numeric:tabular-nums}
.big{font:600 26px 'IBM Plex Mono';letter-spacing:-.02em}
.row{display:flex;align-items:center}
.sp{justify-content:space-between}
.gap8{gap:8px}.gap10{gap:10px}.gap12{gap:12px}
.dot{width:8px;height:8px;border-radius:50%;display:inline-block;flex:none}
.ok{background:var(--ok);box-shadow:0 0 8px rgba(49,208,126,.6)}.warn{background:var(--warn)}.bad{background:var(--danger)}.info{background:var(--info)}.off{background:#4a4f58}
.pill{font:600 10px 'Chakra Petch';letter-spacing:.08em;text-transform:uppercase;padding:3px 8px;border-radius:99px;border:1px solid var(--border);color:var(--muted);white-space:nowrap}
.pill.ok{color:var(--ok);border-color:rgba(49,208,126,.35);background:rgba(49,208,126,.08);box-shadow:none}
.pill.warn{color:var(--warn);border-color:rgba(245,165,36,.35);background:rgba(245,165,36,.08)}
.pill.bad{color:var(--danger);border-color:rgba(255,77,79,.35);background:rgba(255,77,79,.08)}
.pill.info{color:var(--info);border-color:rgba(76,195,255,.35);background:rgba(76,195,255,.08)}
.pill.red{color:#fff;background:var(--red);border-color:var(--red)}
.btn{display:flex;align-items:center;justify-content:center;gap:8px;height:50px;border-radius:13px;font:600 15px 'Chakra Petch';letter-spacing:.06em;text-transform:uppercase;background:linear-gradient(180deg,#ff3a45,#e2111c);color:#fff;box-shadow:0 6px 24px rgba(255,43,54,.28),inset 0 1px 0 rgba(255,255,255,.25)}
.btn.sec{background:var(--raised);color:var(--fg);box-shadow:none;border:1px solid var(--border)}
.btn.sm{height:36px;font-size:12px;border-radius:10px;padding:0 14px}
.field{background:var(--raised);border:1px solid var(--border);border-radius:12px;height:52px;padding:0 14px;display:flex;align-items:center;justify-content:space-between;margin-top:6px;font-size:16px}
.field.focus{border-color:var(--red);box-shadow:0 0 0 3px rgba(255,43,54,.16)}
.tabbar{position:absolute;left:0;right:0;bottom:0;height:84px;background:rgba(14,15,18,.94);border-top:1px solid var(--border);display:flex;justify-content:space-around;padding-top:9px;backdrop-filter:blur(20px)}
.tab{display:flex;flex-direction:column;align-items:center;gap:3px;color:var(--muted);font:600 10px 'Chakra Petch';letter-spacing:.06em;text-transform:uppercase;width:64px}
.tab.on{color:var(--red)}
.tab svg{width:25px;height:25px}
.homebar{position:absolute;bottom:7px;left:50%;transform:translateX(-50%);width:138px;height:5px;border-radius:3px;background:#f2f4f7;opacity:.9;z-index:9}
svg.i{width:18px;height:18px;fill:none;stroke:currentColor;stroke-width:1.8;stroke-linecap:round;stroke-linejoin:round;flex:none}
.bar{height:6px;border-radius:3px;background:#1d2026;overflow:hidden;margin-top:8px}
.bar i{display:block;height:100%;border-radius:3px;background:linear-gradient(90deg,var(--reddim),var(--red))}
.bar i.g{background:linear-gradient(90deg,#1c8a55,var(--ok))}.bar i.w{background:linear-gradient(90deg,#b07412,var(--warn))}
.li{display:flex;align-items:center;gap:12px;padding:12px 0;border-bottom:1px solid var(--border)}
.li:last-child{border-bottom:0}
.ic{width:36px;height:36px;border-radius:10px;background:var(--raised);border:1px solid var(--border);display:flex;align-items:center;justify-content:center;color:var(--red);flex:none}
.ic.g{color:var(--ok)}.ic.w{color:var(--warn)}.ic.b{color:var(--info)}
.t1{font-weight:500;font-size:15px}.t2{font-size:12px;color:var(--muted);margin-top:2px}
.chev{margin-left:auto;color:#555b65}
.seg{display:flex;background:var(--card);border:1px solid var(--border);border-radius:11px;padding:3px;margin-bottom:12px}
.seg div{flex:1;text-align:center;padding:7px 0;font:600 11px 'Chakra Petch';letter-spacing:.08em;text-transform:uppercase;color:var(--muted);border-radius:8px}
.seg .on{background:var(--raised);color:var(--fg);box-shadow:inset 0 0 0 1px var(--border)}
.code{white-space:nowrap;background:#0d0f12;border:1px solid var(--border);border-radius:12px;padding:12px;font:400 10.5px/1.7 'IBM Plex Mono',monospace;color:#c9ced6}
.code .t{color:#5f6672}.code .e{color:var(--danger)}.code .w{color:var(--warn)}.code .o{color:var(--ok)}
.otp{display:flex;gap:9px;justify-content:center;margin:22px 0}
.otp div{width:46px;height:58px;border-radius:12px;background:var(--raised);border:1px solid var(--border);display:flex;align-items:center;justify-content:center;font:600 26px 'IBM Plex Mono'}
.otp div.cur{border-color:var(--red);box-shadow:0 0 0 3px rgba(255,43,54,.16)}
.spark{display:block;width:100%;height:64px}
.fab{position:absolute;right:18px;bottom:100px;width:56px;height:56px;border-radius:50%;background:linear-gradient(180deg,#ff3a45,#e2111c);display:flex;align-items:center;justify-content:center;box-shadow:0 8px 28px rgba(255,43,54,.4);z-index:4}
.chip{font:500 11px 'IBM Plex Mono';color:var(--muted);background:var(--raised);border:1px solid var(--border);border-radius:7px;padding:3px 7px}
.nav{display:flex;align-items:center;gap:4px;color:var(--red);font-size:16px;height:30px;margin-bottom:2px}
.logo{width:64px;height:64px;border-radius:16px}
"""

ICONS = {
 "home": '<path d="M3 11l9-8 9 8v10a1 1 0 0 1-1 1h-5v-7H9v7H4a1 1 0 0 1-1-1z"/>',
 "globe": '<circle cx="12" cy="12" r="9"/><path d="M3 12h18M12 3c3 3.5 3 14.5 0 18M12 3c-3 3.5-3 14.5 0 18"/>',
 "db": '<ellipse cx="12" cy="5" rx="8" ry="3"/><path d="M4 5v14c0 1.7 3.6 3 8 3s8-1.3 8-3V5M4 12c0 1.7 3.6 3 8 3s8-1.3 8-3"/>',
 "cpu": '<rect x="6" y="6" width="12" height="12" rx="2"/><rect x="9.5" y="9.5" width="5" height="5"/><path d="M9 2v3M15 2v3M9 19v3M15 19v3M2 9h3M2 15h3M19 9h3M19 15h3"/>',
 "more": '<circle cx="5" cy="12" r="1.4"/><circle cx="12" cy="12" r="1.4"/><circle cx="19" cy="12" r="1.4"/>',
 "key": '<circle cx="8" cy="15" r="4"/><path d="M11 12l9-9M16 7l3 3M14 9l2 2"/>',
 "bell": '<path d="M6 8a6 6 0 0 1 12 0c0 7 3 9 3 9H3s3-2 3-9M10 21a2 2 0 0 0 4 0"/>',
 "card": '<rect x="2.5" y="5" width="19" height="14" rx="2.5"/><path d="M2.5 10h19M6 15h4"/>',
 "sliders": '<path d="M4 6h10M18 6h2M4 12h4M12 12h8M4 18h12M20 18h0"/><circle cx="16" cy="6" r="2"/><circle cx="10" cy="12" r="2"/><circle cx="18" cy="18" r="2"/>',
 "chev": '<path d="M9 5l7 7-7 7"/>',
 "back": '<path d="M15 5l-7 7 7 7"/>',
 "lock": '<rect x="4" y="10" width="16" height="11" rx="2.5"/><path d="M8 10V7a4 4 0 0 1 8 0v3"/>',
 "shield": '<path d="M12 3l8 3v6c0 5-3.5 8-8 9-4.5-1-8-4-8-9V6z"/><path d="M9 12l2.2 2.2L15.5 10"/>',
 "face": '<path d="M4 8V6a2 2 0 0 1 2-2h2M16 4h2a2 2 0 0 1 2 2v2M20 16v2a2 2 0 0 1-2 2h-2M8 20H6a2 2 0 0 1-2-2v-2M9 9v2M15 9v2M9.5 15.5c1.5 1.2 3.5 1.2 5 0M12 9v4"/>',
 "refresh": '<path d="M20 11a8 8 0 0 0-14-4L4 9M4 4v5h5M4 13a8 8 0 0 0 14 4l2-2M20 20v-5h-5"/>',
 "play": '<path d="M7 4l13 8-13 8z"/>',
 "stop": '<rect x="5" y="5" width="14" height="14" rx="2"/>',
 "rocket": '<path d="M5 15c-1.5 1.3-2 5-2 5s3.7-.5 5-2M12 15l-3-3M14 4c3-1 6-1 6-1s0 3-1 6c-1.300 3.5-5 6-7 6l-4-4c0-2 2.5-5.700 6-7zM9 12c-1 .7-3 1-4 .5 0 0 .8-2.500 2-3M12 15c-.7 1-1 3-.5 4 0 0 2.500-.8 3-2"/><circle cx="15" cy="9" r="1.2"/>',
 "term": '<rect x="3" y="4" width="18" height="16" rx="2.5"/><path d="M7 10l3 2-3 2M12 15h5"/>',
 "plus": '<path d="M12 5v14M5 12h14"/>',
 "copy": '<rect x="8" y="8" width="12" height="12" rx="2"/><path d="M16 8V6a2 2 0 0 0-2-2H6a2 2 0 0 0-2 2v8a2 2 0 0 0 2 2h2"/>',
 "link": '<path d="M10 14a4 4 0 0 0 5.700 0l3-3a4 4 0 0 0-5.700-5.700l-1 1M14 10a4 4 0 0 0-5.700 0l-3 3a4 4 0 0 0 5.700 5.700l1-1"/>',
 "gpu": '<rect x="2.500" y="7" width="19" height="10" rx="2"/><circle cx="9" cy="12" r="2.500"/><path d="M15 10h4M15 14h4M5 20v-3M9 20v-3"/>',
 "bolt": '<path d="M13 2L4 14h7l-1 8 9-12h-7z"/>',
 "check": '<path d="M5 12.500l4.500 4.500L19 7"/>',
 "warn": '<path d="M12 3l10 18H2z"/><path d="M12 10v5M12 18h0"/>',
 "table": '<rect x="3" y="4" width="18" height="16" rx="2"/><path d="M3 10h18M9 4v16"/>',
 "eye": '<path d="M2 12s3.500-7 10-7 10 7 10 7-3.500 7-10 7S2 12 2 12z"/><circle cx="12" cy="12" r="3"/>',
 "user": '<circle cx="12" cy="8" r="4"/><path d="M4 21c0-4.400 3.600-7 8-7s8 2.600 8 7"/>',
 "phone": '<path d="M5 3h4l2 5-2.500 1.500a11 11 0 0 0 6 6L16 13l5 2v4a2 2 0 0 1-2 2A16 16 0 0 1 3 5a2 2 0 0 1 2-2z"/>',
 "trash": '<path d="M4 7h16M10 11v6M14 11v6M6 7l1 13h10l1-13M9 7V4h6v3"/>',
 "globe2": '<circle cx="12" cy="12" r="9"/><path d="M3 12h18"/>',
}
def ic(name, cls="i", extra=""):
    return f'<svg class="{cls}" viewBox="0 0 24 24" {extra}>{ICONS[name]}</svg>'

def statusbar():
    return ('<div class="island"></div><div class="sb"><span>9:41</span><span class="r">'
      '<svg width="18" height="12" viewBox="0 0 18 12"><rect x="0" y="8" width="3" height="4" rx=".8" fill="#fff"/><rect x="5" y="5.500" width="3" height="6.500" rx=".8" fill="#fff"/><rect x="10" y="3" width="3" height="9" rx=".8" fill="#fff"/><rect x="15" y="0" width="3" height="12" rx=".8" fill="#fff"/></svg>'
      '<svg width="25" height="12" viewBox="0 0 25 12"><rect x=".5" y=".5" width="21" height="11" rx="3.200" fill="none" stroke="#fff" opacity=".4"/><rect x="2" y="2" width="16" height="8" rx="2" fill="#fff"/><rect x="23" y="4" width="1.500" height="4" rx=".7" fill="#fff" opacity=".4"/></svg>'
      '</span></div>')

def tabbar(active):
    tabs=[("home","Home"),("globe","Sites"),("db","Data"),("cpu","Compute"),("more","More")]
    s='<div class="tabbar">'
    for k,l in tabs:
        s+=f'<div class="tab {"on" if k==active else ""}">{ic(k,"", "fill=none stroke=currentColor stroke-width=1.8 stroke-linecap=round stroke-linejoin=round")}{l}</div>'
    return s+'</div><div class="homebar"></div>'

def screen(body, active=None, bar=True):
    cls = "screen" + ("" if bar else " nobar")
    return (f'<div class="{cls}"><div class="grid"></div>{statusbar()}<div class="content">{body}</div>'
            f'{tabbar(active) if (bar and active) else ("" if not bar else "")}'
            f'{"" if (bar and active) else "<div class=homebar></div>"}</div>')

def spark(vals, color="#FF2B36", fill=True):
    w,h=361,64; n=len(vals); mx=max(vals) or 1
    pts=[(i*(w/(n-1)), h-6-(v/mx)*(h-14)) for i,v in enumerate(vals)]
    d="M"+" L".join(f"{x:.1f},{y:.1f}" for x,y in pts)
    area=d+f" L{w},{h} L0,{h} Z"
    return (f'<svg class="spark" viewBox="0 0 {w} {h}" preserveAspectRatio="none"><defs><linearGradient id="sg" x1="0" y1="0" x2="0" y2="1"><stop offset="0" stop-color="{color}" stop-opacity=".35"/><stop offset="1" stop-color="{color}" stop-opacity="0"/></linearGradient></defs>'
            f'{"<path d=%s fill=url(#sg) />" % chr(34)+area+chr(34) if False else ""}<path d="{area}" fill="url(#sg)"/><path d="{d}" fill="none" stroke="{color}" stroke-width="2" stroke-linejoin="round"/></svg>')

LOGO = '<img class="logo" src="file://' + os.path.abspath(os.path.join(HERE,"..","..","Sources","RedXAICloud","Resources","Assets.xcassets","AppIcon.appiconset","AppIcon-1024.png")) + '">'

def hdr(eyebrow, title, sub="", right=""):
    return f'<div class="hdr"><div><div class="eyebrow">{eyebrow}</div><h1>{title}</h1>{f"<div class=sub>{sub}</div>" if sub else ""}</div>{right}</div>'

def bell(n=2):
    return f'<div class="ic" style="position:relative;color:var(--fg);margin-top:4px">{ic("bell")}<span style="position:absolute;top:-4px;right:-4px;background:var(--red);border-radius:99px;font:700 10px \'IBM Plex Mono\';padding:1px 5px;color:#fff">{n}</span></div>'

S = {}

# 1 sign in
S["01-sign-in"] = screen(f'''
<div style="padding-top:34px;text-align:center">{LOGO}
<div class="eyebrow" style="margin-top:18px">Red-XAI Cloud</div>
<h1 style="font-size:32px">Sign in</h1>
<div class="sub">One RedX account for every Red-XAI app.</div></div>
<div style="margin-top:34px">
<div class="lbl">Username or email</div><div class="field focus"><span>studio_nova7</span><span style="color:var(--ok)">{ic("check")}</span></div>
<div class="lbl" style="margin-top:16px">Password</div><div class="field"><span style="letter-spacing:3px">••••••••••••••</span><span style="color:var(--muted)">{ic("eye")}</span></div>
<div class="sub" style="margin-top:10px;font-size:12px">12+ characters with upper, lower, digit and special.</div>
</div>
<div class="btn" style="margin-top:22px">Continue</div>
<div class="row sp" style="margin-top:18px;font-size:13px;color:var(--muted)"><span>Create an account</span><span>Help signing in</span></div>
<div class="card row gap12" style="margin-top:30px;background:rgba(17,19,23,.7)"><div style="color:var(--red)">{ic("shield")}</div><div style="font-size:12px;color:var(--muted);line-height:1.45">Two-step verification is required. You will confirm with your authenticator app or a phone call next.</div></div>
''', None, bar=False)

# 2 2FA
S["02-two-factor"] = screen(f'''
<div class="nav">{ic("back")}<span>Back</span></div>
{hdr("Step 2 of 2","Verify it's you","Enter the 6-digit code from your authenticator app.")}
<div class="seg"><div class="on">Authenticator</div><div>Phone call</div></div>
<div class="otp"><div>4</div><div>8</div><div>2</div><div class="cur">1</div><div></div><div></div></div>
<div class="row gap8" style="justify-content:center;color:var(--muted);font-size:13px">{ic("lock")}<span>Code refreshes every 30 seconds</span></div>
<div class="btn" style="margin-top:26px">Verify</div>
<div class="card row gap12" style="margin-top:22px"><div style="color:var(--info)">{ic("phone")}</div><div><div class="t1" style="font-size:14px">No authenticator handy?</div><div class="t2">Switch to Phone call. We ring the number ending •• 4417 and read out a code.</div></div></div>
<div class="row gap10" style="margin-top:14px;font-size:14px"><div style="width:44px;height:26px;border-radius:99px;background:var(--red);position:relative"><div style="position:absolute;right:3px;top:3px;width:20px;height:20px;border-radius:50%;background:#fff"></div></div><span>Trust this iPhone for 30 days</span></div>
''', None, bar=False)

# 3 dashboard
S["03-dashboard"] = screen(f'''
{hdr("Red-XAI Cloud","Overview","studio_nova7 · Silver plan",bell(2))}
<div class="card" style="padding:16px;border-color:rgba(49,208,126,.3)">
 <div class="row sp"><div class="row gap10"><span class="dot ok"></span><span class="t1">All systems running</span></div><span class="pill ok">Plan active</span></div>
 <div class="row" style="margin-top:14px;gap:0"><div style="flex:1"><div class="lbl">Sites live</div><div class="big">4<span style="font-size:15px;color:var(--muted)"> /8</span></div></div>
 <div style="flex:1"><div class="lbl">Databases</div><div class="big">6</div></div>
 <div style="flex:1"><div class="lbl">Nodes online</div><div class="big">3<span style="font-size:15px;color:var(--muted)"> /3</span></div></div></div></div>
<div class="card"><div class="row sp"><span class="lbl">Traffic this cycle</span><span class="mono" style="font-size:12px;color:var(--muted)">61.4 / 150 GB</span></div>
 <div class="bar"><i style="width:41%"></i></div>
 <div class="row sp" style="margin-top:14px"><span class="lbl">Storage</span><span class="mono" style="font-size:12px;color:var(--muted)">13.2 / 20 GB</span></div>
 <div class="bar"><i class="w" style="width:66%"></i></div>
 <div class="row sp" style="margin-top:14px"><span class="lbl">Host on/off switches</span><span class="mono" style="font-size:12px;color:var(--muted)">3 / 10</span></div>
 <div class="bar"><i class="g" style="width:30%"></i></div></div>
<div class="card" style="padding-bottom:6px"><div class="row sp"><span class="lbl">Requests · 7 days</span><span class="mono" style="font-size:12px;color:var(--ok)">▲ 12%</span></div>
 <div class="big" style="margin:6px 0 2px">1.82M</div>{spark([3,4,3.6,5,4.6,6.2,5.8,7.4,6.6,8,7.2,9.1,8.4,9.8])}</div>
<div class="card" style="padding:4px 14px"><div class="li"><div class="ic g">{ic("rocket")}</div><div><div class="t1">blog deployed</div><div class="t2">v14 · direct · 6 min ago</div></div><span class="pill ok chev">Live</span></div>
<div class="li"><div class="ic w">{ic("warn")}</div><div><div class="t1">Storage at 66%</div><div class="t2">13.2 of 20 GB used</div></div></div></div>
''', "home")

# 4 sites list
def site(name,kind,status,host,sub,pill,dot):
    return f'''<div class="card" style="padding:14px"><div class="row sp"><div class="row gap10"><span class="dot {dot}"></span><span class="t1" style="font-weight:600;font-size:16px">{name}</span></div><span class="pill {pill}">{status}</span></div>
<div class="mono" style="font-size:11.5px;color:var(--muted);margin-top:8px;white-space:nowrap;overflow:hidden;text-overflow:ellipsis">{host}</div>
<div class="row gap8" style="margin-top:10px"><span class="chip">{kind}</span><span class="chip">{sub}</span></div></div>'''
S["04-sites"] = screen(f'''
{hdr("Hosting","Sites","4 of 8 apps on Silver",f'<div class="btn sm" style="margin-top:6px">{ic("plus")}New</div>')}
<div class="seg"><div class="on">All 5</div><div>Running 4</div><div>Stopped 1</div></div>
{site("blog","static","Running","blog-3f9a1c2b7d.host.rottenapplestore.org","v14 · 6 min ago","ok","ok")}
{site("storefront-api","container","Running","storefront-api-3f9a1c2b7d.host…","v31 · 2 d ago","ok","ok")}
{site("game-lobby","container","Canary 10%","game-lobby-3f9a1c2b7d.host…","v8 · 1 h ago","warn","warn")}
{site("docs-site","static","Stopped","docs-site-3f9a1c2b7d.host…","v3 · 9 d ago","","off")}
''', "globe")

# 5 site detail
S["05-site-detail"] = screen(f'''
<div class="nav">{ic("back")}<span>Sites</span></div>
{hdr("Static site","blog","",'<span class="pill ok" style="margin-top:8px">Running</span>')}
<div class="card"><div class="mono" style="font-size:12px;color:var(--info)">https://blog-3f9a1c2b7d.host.rottenapplestore.org</div>
 <div class="row gap10" style="margin-top:12px"><div class="btn sm" style="flex:1">{ic("rocket")}Deploy</div><div class="btn sm sec" style="flex:1">{ic("refresh")}Restart</div><div class="btn sm sec" style="flex:1">{ic("stop")}Stop</div></div></div>
<div class="seg"><div>Deploys</div><div class="on">Logs</div><div>Domains</div><div>Env</div></div>
<div class="row sp" style="margin-bottom:8px"><div class="row gap8"><span class="chip">runtime</span><span class="chip">access</span></div><span class="pill red">● Tail</span></div>
<div class="code" style="height:300px;overflow:hidden">
<span class="t">09:38:02</span> access  GET /  <span class="o">200</span> 12ms<br>
<span class="t">09:38:02</span> access  GET /assets/app.css  <span class="o">200</span> 4ms<br>
<span class="t">09:38:07</span> access  GET /about  <span class="o">200</span> 9ms<br>
<span class="t">09:38:19</span> access  GET /feed.xml  <span class="o">200</span> 7ms<br>
<span class="t">09:38:44</span> access  GET /old-page  <span class="w">404</span> 3ms<br>
<span class="t">09:39:01</span> runtime deploy v14 activated (direct)<br>
<span class="t">09:39:01</span> runtime snapshot rs_0013 kept for rollback<br>
<span class="t">09:39:12</span> access  GET /  <span class="o">200</span> 8ms<br>
<span class="t">09:39:30</span> access  POST /contact  <span class="e">502</span> 31ms<br>
<span class="t">09:39:31</span> runtime health: ok<br>
<span class="t">09:40:05</span> access  GET /pricing  <span class="o">200</span> 11ms<br>
<span class="t">09:40:44</span> access  GET /  <span class="o">200</span> 6ms<br>
<span class="t">09:41:02</span> access  GET /feed.xml  <span class="o">200</span> 5ms
</div>
<div class="row sp" style="margin-top:10px;color:var(--muted);font-size:12px"><span>Search logs</span><span>Download · retained 7 days</span></div>
''', "globe")

# 6 databases
S["06-databases"] = screen(f'''
{hdr("Data","Databases","6 BoxQL databases · 13.2 GB",f'<div class="btn sm" style="margin-top:6px">{ic("plus")}New</div>')}
<div class="card" style="padding:4px 14px">
 <div class="li"><div class="ic">{ic("db")}</div><div><div class="t1">players</div><div class="t2 mono">3 boxes · 4.1 GB · 2 keys</div></div><span class="pill ok chev">Live</span></div>
 <div class="li"><div class="ic">{ic("db")}</div><div><div class="t1">orders</div><div class="t2 mono">5 boxes · 3.7 GB · 1 key</div></div><span class="pill ok chev">Live</span></div>
 <div class="li"><div class="ic">{ic("db")}</div><div><div class="t1">sessions</div><div class="t2 mono">1 box · 0.2 GB · TTL</div></div><span class="pill ok chev">Live</span></div>
</div>
<div class="lbl" style="margin:14px 2px 8px">players · BoxQL console</div>
<div class="code" style="color:#e6e9ee"><span class="t">{{Get[]}} =</span> players:Player[Level &gt; 10]<br>&nbsp;&nbsp;-&gt; [Username, WalletBalance]<br>&nbsp;&nbsp;<span class="t">, Sort = -WalletBalance, Limit = 3</span></div>
<div class="card" style="margin-top:10px;padding:0;overflow:hidden">
 <div class="row mono" style="padding:9px 14px;background:var(--raised);font-size:10.5px;color:var(--muted);letter-spacing:.06em"><span style="flex:1.2">USERNAME</span><span style="flex:1;text-align:right">WALLETBALANCE</span></div>
 <div class="row mono" style="padding:10px 14px;font-size:13px;border-top:1px solid var(--border)"><span style="flex:1.2">ann_k</span><span style="flex:1;text-align:right">12,480</span></div>
 <div class="row mono" style="padding:10px 14px;font-size:13px;border-top:1px solid var(--border)"><span style="flex:1.2">dray</span><span style="flex:1;text-align:right">9,215</span></div>
 <div class="row mono" style="padding:10px 14px;font-size:13px;border-top:1px solid var(--border)"><span style="flex:1.2">mira_v</span><span style="flex:1;text-align:right">7,090</span></div></div>
<div class="row sp" style="color:var(--muted);font-size:12px"><span class="mono">3 rows · index:Level</span><span class="row gap8" style="color:var(--red)">{ic("link")}Attach to site</span></div>
''', "db")

# 7 api keys
def key(label,scope,db,status,pill,created):
    return f'''<div class="li"><div class="ic {"w" if scope=="admin" else ""}">{ic("key")}</div><div style="min-width:0"><div class="t1">{label}</div><div class="t2 mono">{db} · {created}</div></div><div class="chev" style="display:flex;flex-direction:column;align-items:flex-end;gap:5px"><span class="pill {pill}">{scope}</span><span class="t2" style="margin:0">{status}</span></div></div>'''
S["07-api-keys"] = screen(f'''
{hdr("Access","API keys","Shown once when created. Stored hashed on the host.",f'<div class="btn sm" style="margin-top:6px">{ic("plus")}Key</div>')}
<div class="seg"><div class="on">Database keys</div><div>Hosting key</div></div>
<div class="card" style="padding:4px 14px">
 {key("game-server","write","players","active","info","12 Nov")}
 {key("analytics-reader","read","players","active","ok","3 Nov")}
 {key("orders-worker","write","orders","expires in 5 d","info","28 Oct")}
 {key("old-ci","read","sessions","revoked","bad","2 Sep")}
</div>
<div class="card"><div class="row gap12"><div style="color:var(--warn)">{ic("lock")}</div><div style="font-size:12.5px;color:var(--muted);line-height:1.45">Creating, rotating or revoking a key asks for Face ID and a typed confirmation. Keys stop working if the plan lapses past the 3-day grace.</div></div></div>
<div class="card"><div class="lbl">New key · players</div>
 <div class="row gap8" style="margin-top:10px"><span class="pill red">Read</span><span class="pill">Write</span><span class="pill">Admin</span></div>
 <div class="row sp" style="margin-top:12px;font-size:13px"><span style="color:var(--muted)">Prefix</span><span class="mono">players:Player</span></div>
 <div class="row sp" style="margin-top:8px;font-size:13px"><span style="color:var(--muted)">Expires</span><span class="mono">30 days</span></div></div>
''', "more")

# 8 compute
def node(name,kind,status,pill,dot,cpu,mem,extra):
    return f'''<div class="card"><div class="row sp"><div class="row gap10"><span class="dot {dot}"></span><span class="t1" style="font-weight:600">{name}</span></div><div class="row gap8"><span class="chip">{kind}</span><span class="pill {pill}">{status}</span></div></div>
<div class="row" style="margin-top:12px;gap:14px"><div style="flex:1"><div class="row sp"><span class="lbl">CPU</span><span class="mono" style="font-size:11px">{cpu}%</span></div><div class="bar"><i style="width:{cpu}%"></i></div></div>
<div style="flex:1"><div class="row sp"><span class="lbl">Memory</span><span class="mono" style="font-size:11px">{mem}%</span></div><div class="bar"><i class="g" style="width:{mem}%"></i></div></div></div>
<div class="row gap8" style="margin-top:10px;flex-wrap:wrap">{extra}</div></div>'''
S["08-compute"] = screen(f'''
{hdr("Compute pool","Nodes","3 online · 24 cores · 2 GPUs",f'<div class="btn sm" style="margin-top:6px">{ic("plus")}Add</div>')}
<div class="card row" style="gap:0;padding:14px 8px"><div style="flex:1;text-align:center"><div class="lbl">Cores</div><div class="big" style="font-size:22px">24</div></div><div style="flex:1;text-align:center;border-left:1px solid var(--border)"><div class="lbl">Memory</div><div class="big" style="font-size:22px">96<span style="font-size:12px;color:var(--muted)"> GB</span></div></div><div style="flex:1;text-align:center;border-left:1px solid var(--border)"><div class="lbl">GPUs</div><div class="big" style="font-size:22px">2</div></div></div>
{node("vps-fra-01","CPU","Online","ok","ok",38,52,'<span class="chip">8 cores</span><span class="chip">32 GB</span><span class="chip">podman ✓</span><span class="chip">tunnel ✓</span>')}
{node("gpu-rig-a","GPU","Online","ok","ok",71,64,'<span class="chip">RTX · 24 GB</span><span class="chip">16 cores</span><span class="chip">labels: gpu</span>')}
{node("home-pc","PC","Offline","bad","bad",0,0,'<span class="chip">last seen 2 h ago</span><span class="chip">8 cores</span>')}
''', "cpu")

# 9 billing
def plan(name, price, q, on=False):
    return f'''<div class="card row sp" style="{"border-color:var(--red);box-shadow:0 0 0 1px rgba(255,43,54,.25)" if on else ""}"><div><div class="row gap8"><span class="t1" style="font-weight:600">{name}</span>{'<span class="pill red">Current</span>' if on else ''}</div><div class="t2 mono">{q}</div></div><div style="text-align:right"><div class="mono" style="font-size:17px;font-weight:600">{price}</div><div class="t2" style="margin:0">/ month</div></div></div>'''
S["09-billing"] = screen(f'''
{hdr("Account","Plan &amp; billing")}
<div class="card" style="border-color:rgba(49,208,126,.3)"><div class="row sp"><div><div class="lbl">Current plan</div><div style="font:700 24px 'Chakra Petch';margin-top:4px">Silver</div></div><span class="pill ok">Active</span></div>
 <div class="row sp" style="margin-top:14px;font-size:13px"><span style="color:var(--muted)">Renews</span><span class="mono">12 Jan 2027</span></div>
 <div class="row sp" style="margin-top:8px;font-size:13px"><span style="color:var(--muted)">Billed</span><span class="mono">monthly · via App Store</span></div></div>
<div class="lbl" style="margin:14px 2px 8px">Plans</div>
{plan("Basic","$20","10 GB traffic · 1 GB · 1 app")}
{plan("Bronze","$45","50 GB traffic · 5 GB · 2 apps")}
{plan("Silver","$60","150 GB traffic · 20 GB · 4 apps",True)}
{plan("Gold","$80","500 GB traffic · 50 GB · 8 apps")}
<div class="row sp" style="margin-top:2px;font-size:13px;color:var(--red)"><span>Restore purchases</span><span>Manage subscription</span></div>
''', "more")

# 10 alerts
def al(icn,cls,t,d,when):
    return f'<div class="li"><div class="ic {cls}">{ic(icn)}</div><div style="min-width:0"><div class="t1">{t}</div><div class="t2">{d}</div></div><span class="t2 chev" style="margin-top:0;font-size:11px">{when}</span></div>'
S["10-alerts"] = screen(f'''
{hdr("Notifications","Alerts","Push is on for 6 alert types")}
<div class="seg"><div class="on">Activity</div><div>Rules</div></div>
<div class="card" style="padding:4px 14px">
{al("rocket","g","blog deployed","v14 is live · direct","6m")}
{al("warn","w","Storage at 66%","13.2 of 20 GB · Silver","1h")}
{al("cpu","","home-pc went offline","No heartbeat for 10 minutes","2h")}
{al("globe","b","Domain verified","shop.example.com → storefront-api","5h")}
{al("lock","","New sign-in","iPhone · trusted device","1d")}
{al("card","w","Renewal in 3 days","Silver · $60 via App Store","2d")}
</div>
<div class="lbl" style="margin:12px 2px 8px">Push me when</div>
<div class="card" style="padding:4px 14px">
 <div class="li" style="padding:10px 0"><span style="flex:1;font-size:14px">Deploy finished or failed</span><div style="width:42px;height:25px;border-radius:99px;background:var(--red);position:relative"><div style="position:absolute;right:3px;top:3px;width:19px;height:19px;border-radius:50%;background:#fff"></div></div></div>
 <div class="li" style="padding:10px 0"><span style="flex:1;font-size:14px">Site or node goes down</span><div style="width:42px;height:25px;border-radius:99px;background:var(--red);position:relative"><div style="position:absolute;right:3px;top:3px;width:19px;height:19px;border-radius:50%;background:#fff"></div></div></div>
 <div class="li" style="padding:10px 0"><span style="flex:1;font-size:14px">Quota past 80%</span><div style="width:42px;height:25px;border-radius:99px;background:var(--red);position:relative"><div style="position:absolute;right:3px;top:3px;width:19px;height:19px;border-radius:50%;background:#fff"></div></div></div>
</div>
''', "more")

# 11 settings
def setrow(icn,t,v="",cls=""):
    return f'<div class="li" style="padding:11px 0"><div class="ic {cls}" style="width:32px;height:32px">{ic(icn)}</div><span style="font-size:15px">{t}</span><span class="t2 chev" style="margin:0;display:flex;gap:6px;align-items:center">{v}{ic("chev")}</span></div>'
S["11-settings"] = screen(f'''
{hdr("Account","Settings")}
<div class="card row gap12"><div class="ic" style="width:48px;height:48px;border-radius:50%;color:var(--fg);font:700 18px 'Chakra Petch'">SN</div><div><div class="t1" style="font-weight:600">studio_nova7</div><div class="t2">s•••@example.com · 2FA on</div></div></div>
<div class="lbl" style="margin:6px 2px 8px">Security</div>
<div class="card" style="padding:2px 14px">
 {setrow("face","Face ID lock","Immediately","g")}
 {setrow("shield","Two-step verification","Authenticator + phone")}
 {setrow("lock","Trusted devices","2")}
 {setrow("key","Biometric confirm for risky actions","On","w")}
</div>
<div class="lbl" style="margin:6px 2px 8px">App</div>
<div class="card" style="padding:2px 14px">
 {setrow("bell","Notifications","6 on")}
 {setrow("globe2","Server","api.red-xai.com")}
 {setrow("sliders","Appearance","Dark")}
</div>
<div class="btn sec" style="color:var(--danger);margin-top:4px">Sign out of this iPhone</div>
<div class="t2" style="text-align:center;margin-top:12px">Red-XAI Cloud 1.0 · Red-XAI LLC</div>
''', "more")

# 12 face id lock
S["12-lock"] = screen(f'''
<div style="height:200px"></div>
<div style="text-align:center">{LOGO}
<div style="width:76px;height:76px;margin:42px auto 0;border-radius:22px;background:var(--card);border:1px solid var(--border);display:flex;align-items:center;justify-content:center;color:var(--red)"><svg viewBox="0 0 24 24" style="width:42px;height:42px;fill:none;stroke:currentColor;stroke-width:1.5;stroke-linecap:round;stroke-linejoin:round">{ICONS["face"]}</svg></div>
<h1 style="font-size:24px;margin-top:22px">Locked</h1><div class="sub">Use Face ID to open Red-XAI Cloud.</div></div>
<div class="btn" style="margin:36px 20px 0">Unlock</div>
<div class="sub" style="text-align:center;margin-top:16px">Use device passcode instead</div>
''', None, bar=False)

TITLES = {k: k[3:].replace("-"," ").title() for k in S}

def page(inner):
    return f"<!doctype html><html><head><meta charset=utf-8><style>{CSS}</style></head><body>{inner}</body></html>"

def main():
    with sync_playwright() as p:
        b = p.chromium.launch()
        ctx = b.new_context(viewport={"width":W,"height":H}, device_scale_factor=SCALE)
        pg = ctx.new_page()
        for name, inner in S.items():
            path = os.path.join(HERE, name + ".html")
            open(path, "w").write(page(inner))
            pg.goto("file://" + path); pg.wait_for_timeout(250)
            pg.screenshot(path=os.path.join(OUT, name + ".png"))
            print("wrote", name)
        # overview sheet
        names = list(S.keys())
        cols = 4
        cell_w, cell_h = 393, 852
        rows = (len(names)+cols-1)//cols
        pad, cap = 36, 44
        sheet_w = cols*(cell_w+pad)+pad
        sheet_h = rows*(cell_h+cap+pad)+pad+90
        items = ""
        for i,n in enumerate(names):
            r,c = divmod(i, cols)
            x = pad + c*(cell_w+pad); y = 90 + pad + r*(cell_h+cap+pad)
            items += (f'<div style="position:absolute;left:{x}px;top:{y}px"><div style="font:600 13px \'Chakra Petch\';letter-spacing:.12em;text-transform:uppercase;color:#8A9099;margin-bottom:12px">{n[:2]} · {TITLES[n]}</div>'
                      f'<img src="file://{os.path.join(OUT,n+".png")}" style="width:{cell_w}px;height:{cell_h}px;border-radius:44px;border:1px solid #2a2d35;box-shadow:0 24px 60px rgba(0,0,0,.6)"></div>')
        sheet = (f'<!doctype html><html><head><meta charset=utf-8><style>body{{margin:0;background:#07080a;width:{sheet_w}px;height:{sheet_h}px;position:relative;font-family:"IBM Plex Sans"}}</style></head><body>'
                 f'<div style="position:absolute;left:{pad}px;top:30px;font:700 30px \'Chakra Petch\';color:#F2F4F7">RED-XAI CLOUD <span style="color:#FF2B36">/ iOS</span> <span style="font:500 14px \'IBM Plex Sans\';color:#8A9099;letter-spacing:.04em;margin-left:14px">design mockups · mock data</span></div>{items}</body></html>')
        sp = os.path.join(HERE, "overview.html"); open(sp,"w").write(sheet)
        pg2 = b.new_context(viewport={"width":sheet_w,"height":sheet_h}, device_scale_factor=1.5).new_page()
        pg2.goto("file://"+sp); pg2.wait_for_timeout(600)
        pg2.screenshot(path=os.path.join(OUT, "00-overview.png"))
        print("wrote overview")
        b.close()

if __name__ == "__main__":
    main()
