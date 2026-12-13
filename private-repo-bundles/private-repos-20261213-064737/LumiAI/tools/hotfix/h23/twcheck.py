import keyring, requests, json, re
g=lambda f: keyring.get_password("LumiAI", f"twilio:{f}") or ""
sid,tok,frm=g("account_sid"),g("auth_token"),g("from_number")
A=(sid,tok); API=f"https://api.twilio.com/2010-04-01/Accounts/{sid}"
mask=lambda n: (n[:2]+"•"*(len(n)-6)+n[-4:]) if n else ""
r=requests.get(API+".json",auth=A,timeout=30); j=r.json()
print("auth test HTTP",r.status_code,"| status:",j.get("status"),"| type:",j.get("type"), "| msg:", j.get("message"))
if r.status_code!=200: raise SystemExit
r=requests.get(API+"/IncomingPhoneNumbers.json",params={"PhoneNumber":frm},auth=A,timeout=30).json()
for n in r.get("incoming_phone_numbers",[]):
    print("number",mask(n["phone_number"]),"caps",n.get("capabilities"),"sms_url:",(n.get("sms_url") or "")[:60],"| voice_url:",(n.get("voice_url") or "")[:60],"| sms_app",n.get("sms_application_sid"),"| status",n.get("status"))
    num_sid=n["sid"]
# toll-free?
print("toll-free?", bool(re.match(r"^\+1(800|888|877|866|855|844|833)",frm)))
# messaging services
try:
    m=requests.get("https://messaging.twilio.com/v1/Services",auth=A,timeout=30).json()
    for s in m.get("services",[]): 
        print("msg service",s.get("friendly_name"),"usecase",s.get("usecase"),"a2p",s.get("us_app_to_person_registered"))
        ph=requests.get(f"https://messaging.twilio.com/v1/Services/{s['sid']}/PhoneNumbers",auth=A,timeout=30).json()
        print("   numbers:",[mask(p.get("phone_number","")) for p in ph.get("phone_numbers",[])])
        c=requests.get(f"https://messaging.twilio.com/v1/Services/{s['sid']}/Compliance/Usa2p",auth=A,timeout=30).json()
        for x in c.get("compliance",[]): print("   campaign status",x.get("campaign_status"),x.get("us_app_to_person_usecase"))
    if not m.get("services"): print("messaging services: none", m.get("message",""))
except Exception as e: print("msg svc err",e)
try:
    b=requests.get("https://messaging.twilio.com/v1/a2p/BrandRegistrations",auth=A,timeout=30).json()
    print("A2P brands:",[(x.get("status"),x.get("brand_type"),x.get("failure_reason")) for x in b.get("data",[])] or b.get("message","none"))
except Exception as e: print("brand err",e)
try:
    t=requests.get("https://messaging.twilio.com/v1/Tollfree/Verifications",auth=A,timeout=30).json()
    print("toll-free verifications:",[(x.get("status"),mask(x.get("tollfree_phone_number_sid",""))) for x in t.get("verifications",[])] or "none")
except Exception as e: print("tf err",e)
# recent messages delivery
ms=requests.get(API+"/Messages.json",params={"PageSize":10},auth=A,timeout=30).json()
for x in ms.get("messages",[]):
    print("msg",x.get("date_sent") or x.get("date_created"),x.get("direction"),"to",mask(x.get("to","")),"status",x.get("status"),"err",x.get("error_code"),x.get("error_message"))
# verified caller ids (trial)
v=requests.get(API+"/OutgoingCallerIds.json",auth=A,timeout=30).json()
print("verified caller IDs:",[mask(x.get("phone_number","")) for x in v.get("outgoing_caller_ids",[])])
bal=requests.get(API+"/Balance.json",auth=A,timeout=30).json(); print("balance",bal.get("balance"),bal.get("currency"))
