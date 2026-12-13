import keyring,requests,re,json,sys
g=lambda f: keyring.get_password("LumiAI", f"twilio:{f}") or ""
sid,tok,pub=g("account_sid"),g("auth_token"),g("public_url"); A=(sid,tok); API=f"https://api.twilio.com/2010-04-01/Accounts/{sid}"
acct=requests.get(API+".json",auth=A,timeout=30).json(); print("account type:",acct.get("type"),acct.get("status"))
TF=re.compile(r"^\+1(800|888|877|866|855|844|833)")
have=[n for n in requests.get(API+"/IncomingPhoneNumbers.json",params={"PageSize":100},auth=A,timeout=30).json()["incoming_phone_numbers"] if TF.match(n["phone_number"])]
if have: print("already has toll-free:", ["…"+n["phone_number"][-4:] for n in have]); sys.exit(0)
av=requests.get(API+"/AvailablePhoneNumbers/US/TollFree.json",params={"SmsEnabled":"true","PageSize":5},auth=A,timeout=30).json().get("available_phone_numbers",[])
if not av: print("no toll-free available"); sys.exit(1)
num=av[0]["phone_number"]
assert pub.startswith("https://")
r=requests.post(API+"/IncomingPhoneNumbers.json",auth=A,timeout=60,data={"PhoneNumber":num,"FriendlyName":"Lumi AI toll-free","SmsUrl":pub+"/api/vtuber/calls/sms","SmsMethod":"POST"})
j=r.json(); print("buy HTTP",r.status_code,"sid",j.get("sid"),"number …"+str(j.get("phone_number",""))[-4:],"area",str(j.get("phone_number",""))[2:5],"caps",j.get("capabilities"),"sms_url set:",bool(j.get("sms_url")),"msg",j.get("message"))
