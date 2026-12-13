import sys,json,collections,urllib.parse
sys.path.insert(0,"/Applications/LumiAI.app/Contents/Resources/backend")
from pathlib import Path
from toxicai.context import AppContext
data=Path.home()/"LumiAI/data"
con=AppContext(data).cloud().connector("gcs-4f77db")
out,tok=[],None
while True:
    q={"fields":"items(name,size,md5Hash,metadata),nextPageToken"}
    if tok:q["pageToken"]=tok
    r=con.c.s.get(f"{con.API}/storage/v1/b/{con.bucket}/o",params=q,headers=con.h(),timeout=60);r.raise_for_status();d=r.json()
    out+=d.get("items",[]);tok=d.get("nextPageToken")
    if not tok:break
json.dump(out,open(Path.home()/"LumiAI/hotfix/tools/bucket.json","w"))
print(con.bucket,len(out),"objects",round(sum(int(i["size"]) for i in out)/1e9,2),"GB")
c=collections.Counter();s=collections.Counter()
for i in out:
    k="/".join(i["name"].split("/")[:3]);c[k]+=1;s[k]+=int(i["size"])
for k,v in sorted(s.items(),key=lambda x:-x[1])[:60]:print(f"{v/1e9:8.2f}GB {c[k]:5d}  {k}")
