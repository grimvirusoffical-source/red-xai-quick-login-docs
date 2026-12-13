"""Guided 'Set up new cloud DB' flows. They act only with grim's own credentials:
  GCP      - Google OAuth (cloud-platform scope, his own OAuth client): enable APIs, create a private Cloud Storage
             bucket and a Firestore (native) database in an existing or new project -> GCS + Firestore connections.
  Supabase - his Supabase personal access token: create (or reuse) a project, wait until healthy, create the
             'lumiai' storage bucket, the lumi_records / lumi_vectors (pgvector) tables -> Supabase connection."""
from __future__ import annotations

import re
import secrets
import time

from .connectors import CloudError, _check, _json, schema_sql


def _wait_op(s, url, headers, what, timeout=180, sleep=3.0):
    t0 = time.time()
    while True:
        d = _json(_check(s.get(url, headers=headers, timeout=30), what))
        if d.get("done"):
            if d.get("error"):
                raise CloudError(f"{what}: {d['error'].get('message')}")
            return d
        if time.time() - t0 > timeout:
            raise CloudError(f"{what} is still running; check the Google Cloud console")
        time.sleep(sleep)


def gcp_setup(cloud, conn_id: str, project: str, bucket: str = "", location: str = "us-central1",
              create_project: bool = False, rep=None, sleep: float = 3.0) -> dict:
    if not re.fullmatch(r"[a-z][a-z0-9-]{4,28}[a-z0-9]", project or ""):
        raise ValueError("GCP project IDs are 6-30 chars: lowercase letters, digits and hyphens")
    bucket = bucket or f"{project}-lumiai"
    c = cloud.get(conn_id)
    s = cloud.session()
    bearer = cloud._oauth_bearer(c, s)
    if not bearer:
        raise ValueError("connect Google first (OAuth) - the setup uses your own Google account")
    h = lambda: {"Authorization": f"Bearer {bearer()}"}
    steps = []
    stage = (lambda n, t=None: rep.stage(n, t)) if rep else (lambda n, t=None: None)
    if create_project:
        stage(f"creating GCP project {project}")
        r = s.post("https://cloudresourcemanager.googleapis.com/v3/projects", headers=h(), timeout=30,
                   json={"projectId": project, "displayName": "LumiAI"})
        if r.status_code != 409:
            op = _json(_check(r, "create project"))
            if op.get("name"):
                _wait_op(s, f"https://cloudresourcemanager.googleapis.com/v3/{op['name']}", h(), "create project",
                         sleep=sleep)
        steps.append(f"project {project} created")
    stage("enabling Cloud Storage + Firestore APIs")
    r = s.post(f"https://serviceusage.googleapis.com/v1/projects/{project}/services:batchEnable", headers=h(),
               timeout=60, json={"serviceIds": ["storage.googleapis.com", "firestore.googleapis.com"]})
    op = _json(_check(r, "enable APIs (billing must be enabled on the project)"))
    if op.get("name") and not op.get("done"):
        _wait_op(s, f"https://serviceusage.googleapis.com/v1/{op['name']}", h(), "enable APIs", sleep=sleep)
    steps.append("APIs enabled")
    stage(f"creating bucket {bucket}")
    r = s.post("https://storage.googleapis.com/storage/v1/b", params={"project": project}, headers=h(), timeout=30,
               json={"name": bucket, "location": location, "storageClass": "STANDARD",
                     "iamConfiguration": {"uniformBucketLevelAccess": {"enabled": True},
                                          "publicAccessPrevention": "enforced"}})
    if r.status_code == 409:
        _check(s.get(f"https://storage.googleapis.com/storage/v1/b/{bucket}", headers=h(), timeout=30),
               f"bucket name {bucket} is taken by someone else; choose another")
        steps.append(f"bucket {bucket} already exists (yours)")
    else:
        _check(r, "create bucket")
        steps.append(f"bucket gs://{bucket} created (private)")
    stage("creating Firestore database")
    r = s.post(f"https://firestore.googleapis.com/v1/projects/{project}/databases", params={"databaseId": "(default)"},
               headers=h(), timeout=60, json={"type": "FIRESTORE_NATIVE", "locationId": location})
    if r.status_code == 409:
        steps.append("Firestore (default) database already exists")
    else:
        op = _json(_check(r, "create Firestore database"))
        if op.get("name") and not op.get("done"):
            _wait_op(s, f"https://firestore.googleapis.com/v1/{op['name']}", h(), "create Firestore", sleep=sleep)
        steps.append(f"Firestore database created in {location}")
    gcs = cloud.save("gcs", "oauth", {"project": project, "bucket": bucket}, f"GCS {bucket}", conn_id, require=False)
    cloud._patch(conn_id, pending_setup="")
    fs = cloud.save("firestore", "oauth", {"project": project}, f"Firestore {project}", require=False)
    cloud.copy_oauth(conn_id, fs["id"])
    return {"steps": steps, "connections": [gcs["id"], fs["id"]], "bucket": bucket, "project": project}


SB_API = "https://api.supabase.com/v1"


def supabase_setup(cloud, access_token: str, name: str = "lumiai", region: str = "us-east-1", org_id: str = "",
                   project_ref: str = "", dim: int | None = None, rep=None, sleep: float = 5.0,
                   timeout: float = 600) -> dict:
    if not access_token:
        raise ValueError("paste a Supabase personal access token (supabase.com/dashboard/account/tokens)")
    s = cloud.session()
    h = {"Authorization": f"Bearer {access_token}"}
    stage = (lambda n, t=None: rep.stage(n, t)) if rep else (lambda n, t=None: None)
    steps, db_pass = [], ""
    if not project_ref:
        orgs = _json(_check(s.get(f"{SB_API}/organizations", headers=h, timeout=30), "Supabase organizations"))
        if not orgs:
            raise CloudError("this Supabase account has no organization; create one in the dashboard first")
        org = org_id or orgs[0]["id"]
        db_pass = secrets.token_urlsafe(24)
        stage(f"creating Supabase project {name} in {region}")
        p = _json(_check(s.post(f"{SB_API}/projects", headers=h, timeout=60, json={
            "name": name, "organization_id": org, "region": region, "db_pass": db_pass}), "create project"))
        project_ref = p.get("id") or p.get("ref")
        steps.append(f"project {project_ref} created")
    stage("waiting for the project to be healthy")
    t0 = time.time()
    while True:
        p = _json(_check(s.get(f"{SB_API}/projects/{project_ref}", headers=h, timeout=30), "project status"))
        if p.get("status") == "ACTIVE_HEALTHY":
            break
        if time.time() - t0 > timeout:
            raise CloudError(f"project {project_ref} is still {p.get('status')}; run setup again with this project ref")
        time.sleep(sleep)
    keys = _json(_check(s.get(f"{SB_API}/projects/{project_ref}/api-keys", params={"reveal": "true"}, headers=h,
                              timeout=30), "API keys"))
    service = next((k.get("api_key") for k in keys if k.get("name") == "service_role"), None) or \
        next((k.get("api_key") for k in keys if k.get("type") == "secret"), None)
    if not service:
        raise CloudError("could not read the project's service-role key")
    url = f"https://{project_ref}.supabase.co"
    stage("creating tables (lumi_records, lumi_vectors with pgvector)")
    sql = ["CREATE EXTENSION IF NOT EXISTS vector"] + schema_sql(dim or 384, True) + [
        "ALTER TABLE lumi_records ENABLE ROW LEVEL SECURITY", "ALTER TABLE lumi_vectors ENABLE ROW LEVEL SECURITY"]
    _check(s.post(f"{SB_API}/projects/{project_ref}/database/query", headers=h, timeout=60,
                  json={"query": ";\n".join(sql) + ";"}), "create tables")
    steps.append("tables lumi_records + lumi_vectors created (RLS on; LumiAI uses the service-role key)")
    stage("creating private storage bucket 'lumiai'")
    sh = {"apikey": service, "Authorization": f"Bearer {service}"}
    r = s.post(f"{url}/storage/v1/bucket", headers=sh, timeout=30,
               json={"id": "lumiai", "name": "lumiai", "public": False})
    if r.status_code not in (200, 201) and "already exists" not in (r.text or "").lower():
        _check(r, "create bucket")
    steps.append("bucket 'lumiai' ready")
    vals = {"url": url, "service_key": service, "bucket": "lumiai"}
    c = cloud.save("supabase", "form", vals, f"Supabase {name}")
    if db_pass:
        cloud.secrets.set(c["id"], "db_password", db_pass)
        steps.append("database password saved to the OS credential store")
    return {"steps": steps, "connections": [c["id"]], "project_ref": project_ref, "url": url}
