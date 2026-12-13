import json
exec(open("g.py").read().split("if __name__")[0])
j=json.load(open("current_tuning.json"))
c,d=get("https://"+j["host"]+"/v1beta1/"+j["job"])
print(c,json.dumps({k:d.get(k) for k in ("state","error","startTime","updateTime","endTime","outputUri","tuningDataStats","tunedModel")})[:1500])
