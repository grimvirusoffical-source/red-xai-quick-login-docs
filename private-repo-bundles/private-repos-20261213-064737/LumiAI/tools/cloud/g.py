# tiny GCP REST helper using ADC (token never printed)
import sys, json
sys.path.insert(0,"/Applications/LumiAI.app/Contents/Resources/backend")
from toxicai.gcp.features import adc_token
import requests
P="lumi-ai-reviews-c046c0"
S=requests.Session(); _t=[None]
def H():
    if not _t[0]: _t[0]=adc_token()
    return {"Authorization":"Bearer "+_t[0],"X-Goog-User-Project":P}
def get(u,**k): r=S.get(u,headers=H(),timeout=120,**k); return r.status_code, (r.json() if r.text.strip().startswith(("{","[")) else r.text[:500])
def post(u,body=None,**k): r=S.post(u,headers=H(),json=body,timeout=300,**k); return r.status_code, (r.json() if r.text.strip().startswith(("{","[")) else r.text[:500])
if __name__=="__main__":
    exec(sys.argv[1])
