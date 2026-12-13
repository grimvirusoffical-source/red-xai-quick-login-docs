#!/usr/bin/env python3
"""Builds Portal-public/index.html (the web portal) from JF's beta portal source, swapping every
crypto/encoding layer for rsx: sealing/opening = rsx (RXAI v2 password containers, Argon2id +
ChaCha20-Poly1305 inside rsx.wasm), red-X images = JF's encoder (Pyodide) + rsx C++ decoder,
k-of-n parts = JF's fountain_encode. UI, chats, calls and everything else are kept as they are."""
import re, sys, pathlib
HERE = pathlib.Path(__file__).resolve().parent.parent
src = (HERE / "Portal-source/surge-live.html").read_text()
s = src

def cut(start, end, new, s):
    a = s.index(start); b = s.index(end, a)
    return s[:a] + new + s[b:]
def rep(old, new, s, count=1):
    assert old in s, old[:80]
    return s.replace(old, new, count)

CRYPTO = r'''  /* ================= crypto: rsx (RXAI v2 password containers) =================
     Everything here calls JF's rsx compiled to WebAssembly (rsx.wasm): Argon2id unlocks a keymap,
     rsx_seal3/rsx_open3 (ChaCha20-Poly1305) seal and open. Tokens are the SDK's "RXAI2." format, so
     the Red-SecretsXAI app and the Python/C++ SDKs open what the portal seals, and the other way round. */
  var subtle = {rsx:true};
  function rsxRand(arr){ var r=RSX.random(arr.length); arr.set(r); return arr; }
  function bytesToB64url(bytes){
    var s=""; for(var i=0;i<bytes.length;i+=0x8000){ s+=String.fromCharCode.apply(null, bytes.subarray(i,i+0x8000)); }
    return btoa(s).replace(/\+/g,"-").replace(/\//g,"_").replace(/=+$/,"");
  }
  function b64urlToBytes(str){
    str=str.replace(/-/g,"+").replace(/_/g,"/");
    while(str.length%4) str+="=";
    var bin=atob(str), out=new Uint8Array(bin.length);
    for(var i=0;i<bin.length;i++) out[i]=bin.charCodeAt(i);
    return out;
  }
  function rsxEngine(){ return window.RSXPortalReady || Promise.reject(new Error("The Red Secrets engine did not load. Reload the page.")); }
  function later(fn){ return new Promise(function(res,rej){ setTimeout(function(){ try{ res(fn()); }catch(e){ rej(e); } },30); }); }
  /* basic and full seal the same way (rsx); basic is delivered as a token, full as a red-X barcode */
  function sealBytes(payloadBytes,password,basic){
    return rsxEngine().then(function(){ return later(function(){
      if(!password) throw new Error("Set a chat password first.");
      return RSX.sealPassword(password,payloadBytes,{text:false,name:"files"});
    }); });
  }
  function sealFrame(plaintext,password,basic){
    return rsxEngine().then(function(){ return later(function(){
      if(!password) throw new Error("Set a chat password first.");
      return RSX.sealPassword(password,new TextEncoder().encode(plaintext),{text:true,name:"text"});
    }); });
  }
  function openFrameBytes(frame,password){
    return rsxEngine().then(function(){ return later(function(){
      var r;
      try{ r=RSX.openPassword(password,frame); }
      catch(e){ throw new Error(/Unlock|Open/.test(e.message)?"Wrong password, or this isn't for this chat.":e.message); }
      if(r.text) return new TextEncoder().encode(JSON.stringify({v:1,m:new TextDecoder().decode(r.bytes)}));
      return r.bytes;
    }); });
  }
  function openFrame(frame,password){
    return openFrameBytes(frame,password).then(function(bytes){
      var p=parsePayload(bytes);
      if(p.type!=="text") throw new Error("file payload");
      return p.text;
    });
  }

'''
s = cut("  /* ================= crypto: password mode, AES-256-GCM + PBKDF2", "  /* ---- payload envelope", CRYPTO, s)

s = rep('''  function frameToToken(frame){ return "RXAI2."+bytesToB64url(frame); }''',
        '''  function frameToToken(frame){ return RSX.toToken(frame); }''', s)
s = rep('''    var m=String(token).match(/RXAI2\\.[A-Za-z0-9\\-_]+/);
    if(!m) throw new Error("No RXAI2. token found in that text.");
    return b64urlToBytes(m[0].slice(6));''',
        '''    var m=String(token).match(/RXAI2\\.[A-Za-z0-9+\\/=\\-_]+/);
    if(!m) throw new Error("No RXAI2. token found in that text.");
    return RSX.fromToken(m[0]);''', s)

CARRIER = r'''  /* ================= red-X barcodes: JF's encoder + rsx decoder =================
     carrierCanvas() draws with redsecretsxai._image.encode_image (Pyodide) and returns a canvas-like
     object (toDataURL / toBlob) holding the exact PNG bytes; carrierFromImage() reads them with rsx's
     C++ rsxi_decode_image. Always send the PNG as a file so it stays lossless. */
  var crcTable=null;
  function crc32(bytes){
    if(!crcTable){ crcTable=[]; for(var n=0;n<256;n++){ var c=n; for(var k=0;k<8;k++) c=(c&1)?(0xEDB88320^(c>>>1)):(c>>>1); crcTable[n]=c>>>0; } }
    var crc=0xFFFFFFFF;
    for(var i=0;i<bytes.length;i++) crc=crcTable[(crc^bytes[i])&0xFF]^(crc>>>8);
    return (crc^0xFFFFFFFF)>>>0;
  }
  function put32(a,o,v){ a[o]=(v>>>24)&255; a[o+1]=(v>>>16)&255; a[o+2]=(v>>>8)&255; a[o+3]=v&255; }
  function get32(a,o){ return ((a[o]<<24)|(a[o+1]<<16)|(a[o+2]<<8)|a[o+3])>>>0; }
  function pngCanvas(png){
    var blob=new Blob([png],{type:"image/png"}), url=null;
    return {png:png,width:png.length>24?get32(png,16):0,height:png.length>24?get32(png,20):0,
      toDataURL:function(){ if(!url) url=URL.createObjectURL(blob); return url; },
      toBlob:function(cb){ cb(blob); }};
  }
  function carrierCanvas(inner,modulePx,noise){
    if(!window.RedX || !RedX.ready()) throw new Error("The red-X engine is still loading. Try again in a moment.");
    return pngCanvas(RedX.encode(inner));
  }
  function carrierFromImage(img){
    if(img.__png){
      try{ return RSX.decodeImage(img.__png); }catch(e){ /* not a red-X PNG; try a plain QR below */ }
    }
    /* plain QR codes carrying an RXAI2. token (read with jsQR) */
    if(typeof jsQR==="function"){
      var w=img.naturalWidth||img.width, h=img.naturalHeight||img.height;
      var scale=Math.min(1,1800/Math.max(w,h));
      var c=document.createElement("canvas");
      c.width=Math.max(1,Math.round(w*scale)); c.height=Math.max(1,Math.round(h*scale));
      var cx2=c.getContext("2d",{willReadFrequently:true});
      cx2.drawImage(img,0,0,c.width,c.height);
      var data=cx2.getImageData(0,0,c.width,c.height);
      var res=jsQR(data.data,c.width,c.height,{inversionAttempts:"attemptBoth"});
      if(res && res.data && /RXAI2\./.test(res.data)) return tokenToFrame(res.data);
    }
    throw new Error("No red-X barcode found in that image. Send the PNG as a file so it stays lossless — a recompressed photo won't read.");
  }

'''
s = cut("  /* ================= the repo's red-X PNG carrier", "  /* ================= split / join (k-of-n)", CARRIER, s)

SPLIT = r'''  /* ================= split / join (k-of-n): JF's fountain_encode (RXFC) =================
     scheme 0 = split, every part needed; scheme 1 = LT fountain, any k of n parts rebuild it. */
  function splitFrame(frame,k,n,scheme){
    if(scheme===0) n=k;
    var chunks=RedX.pack(frame,k,n,scheme);
    return chunks.map(function(c,idx){ return {index:idx,k:k,n:chunks.length,scheme:scheme,data:c}; });
  }
  function parsePart(bytes){
    if(!RedX.isChunk(bytes)) throw new Error("One of those files is not a split-part red-X barcode.");
    return {chunk:bytes};
  }
  function joinParts(parts){
    if(!parts.length) throw new Error("No part PNGs chosen.");
    try{ return RedX.unpack(parts.map(function(p){ return p.chunk; })); }
    catch(e){ throw new Error("Those parts can't rebuild it yet — add more parts, or check they come from the same split."); }
  }
'''
s = cut("  /* ================= split / join (k-of-n)", "  /* ---- sequential barcode parts", SPLIT, s)
s = rep('''    return bytes.length>=25 && bytes[0]===0x52&&bytes[1]===0x53&&bytes[2]===0x58&&bytes[3]===0x53;''',
        '''    return window.RedX && RedX.isChunk(bytes);''', s)
s = rep("var BARCODE_CHUNK=49152;                 /* ~48 KB of sealed data per barcode */",
        "var BARCODE_CHUNK=16384;                 /* 16 KB of sealed data per red-X barcode (same as the app) */", s)
s = rep('''      var size=192, canvas=document.createElement("canvas");''', '''      var size=96, canvas=document.createElement("canvas");''', s)
s = rep('''      return canvas.toDataURL("image/jpeg",0.78);''', '''      return canvas.toDataURL("image/jpeg",0.7);''', s)
s = rep('''    if(profile.avatar && profile.avatar.length<42000) p.avatar=profile.avatar;''',
        '''    if(profile.avatar && profile.avatar.length<9000) p.avatar=profile.avatar;''', s)
# keep original PNG bytes on loaded images so rsx decodes the exact file
s = rep('''  function loadImageFile(file){
    return new Promise(function(resolve,reject){
      var url=URL.createObjectURL(file), img=new Image();
      img.onload=function(){ resolve(img); };''', '''  function loadImageFile(file){
    return (file.arrayBuffer?file.arrayBuffer():Promise.resolve(null)).then(function(buf){ return new Promise(function(resolve,reject){
      var url=URL.createObjectURL(file), img=new Image();
      if(buf) img.__png=new Uint8Array(buf);
      img.onload=function(){ resolve(img); };''', s)
s = rep('''      img.src=url;
    });
  }
  function loadImageBytes''', '''      img.src=url;
    }); });
  }
  function loadImageBytes''', s)
s = s.replace("crypto.getRandomValues(", "rsxRand(")

# drop the Muse bridge and the private assistant sections
a = s.index("  /* ================= your Muse bridge")
b = s.index("  setSignupEmailReal(true);", a)
s = s[:a] + s[b:]
s = rep('''  if(!subtle) $("authErr").textContent="WebCrypto isn't available on this page, so sealing is disabled here. Open the portal over https.";''', "", s)
s = s.replace("WebCrypto isn't available here, so sealing is disabled. Open the portal over https.", "The Red Secrets engine is still loading. Try again in a moment.")
s = s.replace("WebCrypto isn't available here, so decrypting is disabled.", "The Red Secrets engine is still loading. Try again in a moment.")


# scrub the removed sections' leftovers (dead branches, but their words must not ship)
s = re.sub(r'\s*<li><b>Your Muse bridge</b>.*?</li>', '', s, count=1, flags=re.S)
s = rep("""        (c.isAI?' <span style="color:var(--red);font-size:.78rem;font-weight:800">Muse · Bridge</span>':"")+
        (c.isRedXAI?' <span style="color:var(--red);font-size:.78rem;font-weight:800">Private · Only you</span>':"")+""", "", s)
s = cut('    if(c.isRedXAI) st=c.redxaiTyping', '    else if(c.number===account.number) st="Your site number";', '    if(false) st="";\n', s)
s = rep("""      esc(chat.isRedXAI?"Red-XAI · private to "+fmtNumber(account.number)
        :chat.isAI?"Your Muse bridge · @"+account.username:fmtNumber(chat.number));""", """      esc(fmtNumber(chat.number));""", s)
s = re.sub(r'e\.innerHTML=chat\.isRedXAI\s*\?\s*"Ask Red-XAI[^\n]*\n\s*:\s*', 'e.innerHTML=', s, count=1)
s = cut('    if(chat.isRedXAI){\n      var outs=', '    } else if(chat.status==="request"){', '    if(false){\n', s)
s = re.sub(r"""\s*'<h3 style="margin-top:18px">Your Muse Bridge</h3>'\+\s*'<p class="sub">Link your own Muse.*?\n\s*'<div class="menu" id="aiSettingsMenu"></div>'\+\s*'<div id="redxaiSettings"></div>'\+""", "", s, count=1, flags=re.S)
s = rep("""    if(chat.isRedXAI){ toast("Red-XAI is a text assistant — calling works with people."); return; }
    if(chat.isAI){ toast("Your Muse bridge is a text chat — calling works with people."); return; }""", "", s)
s = rep("""    if(chat && chat.isRedXAI && typeof openRedXAISheet==="function"){
      openRedXAISheet();""", """    if(false){""", s)
s = re.sub(r'\n\s*if\(chat && chat\.isAI && typeof openMuseLinkSheet==="function"\)\{\s*openMuseLinkSheet\(\);', '\n    if(false){', s, count=1)
s = re.sub(r'\s*<div class="requests" id="redxaiBox" hidden></div>', '', s, count=1)
s = re.sub(r'\s*<div class="requests" id="aiBox"></div>', '', s, count=1)

s = s.replace('      if(typeof redxaiHandleOutgoing==="function") redxaiHandleOutgoing(chat,msg);\n', '')
s = s.replace('      if(typeof museHandleOutgoing==="function") museHandleOutgoing(chat,msg);\n', '')
s = s.replace('    if(typeof renderRedXAISection==="function") renderRedXAISection();\n', '')
s = s.replace('    if(typeof renderMuseSection==="function") renderMuseSection();\n', '')
s = s.replace('    if(typeof renderMuseSettings==="function") renderMuseSettings();\n', '')
s = s.replace('    if(typeof renderRedXAISettings==="function") renderRedXAISettings();\n', '')
s = s.replace(".musebridge", ".linkcard").replace(".redxaibridge", ".brandcard")
# head: local jsQR, rsx engine, boot overlay; install bar; footer links
s = rep('<script src="https://cdn.jsdelivr.net/npm/jsqr@1.4.0/dist/jsQR.js"></script>',
        '<script src="/vendor/jsQR.js"></script>\n<script src="/rsx/rsx.js"></script>\n<script src="/rsx/rsx-api.js"></script>\n<script src="/rsx/redx.js"></script>\n<link rel="icon" href="/icon.png" />\n<meta name="apple-itunes-app" content="app-id=6845204878" />', s)
s = s.replace('<link rel="icon" href="data:," />', '')
BOOT = (HERE / "Portal-build/boot-snippet.html").read_text()
i = s.index("<body"); j = s.index(">", i) + 1
s = s[:j] + "\n" + BOOT + s[j:]
out = HERE / "Portal-public/index.html"
out.parent.mkdir(exist_ok=True)
out.write_text(s)
left = re.findall(r'(?i)muse|grok|\bAI\b|\bbots?\b|assistant|openai|chatgpt', s)
print("ok", len(src), "->", len(s), "leftover words:", sorted(set(left)))
