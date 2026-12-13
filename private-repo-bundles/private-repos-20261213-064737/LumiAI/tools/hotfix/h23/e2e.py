import keyring,requests,base64,hmac,hashlib,json,re,time
g=lambda f: keyring.get_password("LumiAI", f"twilio:{f}") or ""
tok,pub,frm=g("auth_token"),g("public_url"),g("from_number")
own=json.load(open("/Users/grim-virus/LumiAI/data/vtuber/sms/settings.json"))["owner_number"]
def sig(url,p): return base64.b64encode(hmac.new(tok.encode(),(url+"".join(f"{k}{p[k]}" for k in sorted(p))).encode(),hashlib.sha1).digest()).decode()
L="http://127.0.0.1:7860"; path="/api/vtuber/calls/sms"
t=time.time(); r=requests.post(L+"/api/vtuber/sms/text-me",json={"dry_run":True},timeout=180); print("opener dry-run",r.status_code,round(time.time()-t,1),"s:",r.json().get("text"))
form={"From":own,"To":frm,"Body":"yo lumi, what you been up to today?","MessageSid":"SMtest","AccountSid":g("account_sid")}
t=time.time(); r=requests.post(L+path,data=form,headers={"X-Twilio-Signature":sig(pub+path,form),"X-Lumi-Dry-Run":"1"},timeout=180)
print("owner reply (dry)",r.status_code,round(time.time()-t,1),"s:",re.sub(r'action="[^"]+"','action="<status-cb>"',r.text))
f2=dict(form,From="+15005550006"); r=requests.post(L+path,data=f2,headers={"X-Twilio-Signature":sig(pub+path,f2),"X-Lumi-Dry-Run":"1"},timeout=60); print("non-owner:",r.status_code,r.text)
r=requests.post(L+path,data=form,headers={"X-Twilio-Signature":"bad","X-Lumi-Dry-Run":"1"},timeout=60); print("bad signature:",r.status_code)
sp="/api/vtuber/calls/sms/status?m=none"; f3={"MessageSid":"SMtest","MessageStatus":"undelivered","ErrorCode":"30032"}
r=requests.post(L+sp,data=f3,headers={"X-Twilio-Signature":sig(pub+sp,f3)},timeout=30); print("status callback signed:",r.status_code)
r=requests.post(L+sp,data=f3,headers={"X-Twilio-Signature":"bad"},timeout=30); print("status callback unsigned:",r.status_code)
r=requests.get(pub+"/api/vtuber/calls/ping",timeout=20); print("public ping",r.status_code, "| public app API exposed?", requests.get(pub+"/api/vtuber/sms/thread",timeout=20).status_code)
th=requests.get(L+"/api/vtuber/sms/thread").json(); print("thread msgs after dry runs:",len(th["messages"]),"session",th["status"]["session"]["active"])
