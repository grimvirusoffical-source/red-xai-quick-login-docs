import sys
exec(open("g.py").read().split("if __name__")[0])
B="lumi-ai-reviews-c046c0-lumi"
def gup(f,k):
    r=S.post(f"https://storage.googleapis.com/upload/storage/v1/b/{B}/o",params={"uploadType":"media","name":k},data=open(f,"rb").read(),headers={**H(),"Content-Type":"application/octet-stream"},timeout=900)
    print(k,r.status_code,r.json().get("size") if r.ok else r.text[:200])
if __name__=="__main__":
    for a in sys.argv[1:]: f,k=a.split("=",1); gup(f,k)
