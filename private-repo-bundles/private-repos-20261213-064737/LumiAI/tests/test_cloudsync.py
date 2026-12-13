"""Data & Cloud: keychain secrets, connectors (moto for AWS, fake HTTP for REST APIs), OAuth PKCE, sync, setup."""
import json
import re
import time
from pathlib import Path

import pytest
from conftest import FakeResp

from toxicai.cloudsync import connectors as C
from toxicai.cloudsync.manager import CloudManager
from toxicai.cloudsync.secrets import MemoryKeyring, SecretStore


class Http:
    """Method + regex router; handlers get (method, url, kw) and return FakeResp. Records every call."""

    def __init__(self):
        self.routes, self.calls = [], []

    def on(self, method, pattern, fn):
        self.routes.append((method, re.compile(pattern), fn))
        return self

    def request(self, method, url, **kw):
        if "params" in kw and kw["params"]:
            from urllib.parse import urlencode
            url_q = url + ("&" if "?" in url else "?") + urlencode(kw["params"])
        else:
            url_q = url
        data = kw.get("data")
        if hasattr(data, "read"):
            kw = {**kw, "data": data.read()}
        self.calls.append((method, url_q, kw))
        for m, rx, fn in reversed(self.routes):
            if m == method and rx.search(url_q):
                r = fn(method, url_q, kw)
                return r if isinstance(r, FakeResp) else FakeResp(*r) if isinstance(r, tuple) else FakeResp(200, r)
        return FakeResp(404, {"error": "no route"})

    def get(self, url, **kw):
        return self.request("GET", url, **kw)

    def post(self, url, **kw):
        return self.request("POST", url, **kw)

    def put(self, url, **kw):
        return self.request("PUT", url, **kw)

    def patch(self, url, **kw):
        return self.request("PATCH", url, **kw)


@pytest.fixture
def kr():
    return MemoryKeyring()


@pytest.fixture
def cloud(ctx, kr):
    http = Http()
    cm = CloudManager(ctx, secrets=SecretStore(kr), session_factory=lambda: http)
    cm.http = http
    ctx._cloud = cm
    return cm


# ------------------------------------------------------------------ secrets
def test_secrets_go_to_keychain_never_json(cloud, kr, ctx):
    c = cloud.save("s3", "form", {"bucket": "b", "region": "us-east-1", "access_key_id": "AKIAEXAMPLE",
                                  "secret_access_key": "SUPERSECRET"}, "my s3")
    raw = cloud.file.read_text()
    assert "SUPERSECRET" not in raw and "AKIAEXAMPLE" in raw            # key id is not secret, the key is
    assert kr.store[("LumiAI", f"{c['id']}:secret_access_key")] == "SUPERSECRET"
    lst = cloud.list()
    assert lst[0]["secrets_set"] == {"secret_access_key": True}
    assert "SUPERSECRET" not in json.dumps(lst)
    assert cloud.resolved_fields(cloud.get(c["id"]))["secret_access_key"] == "SUPERSECRET"
    # update without re-entering the secret keeps it
    cloud.save("s3", "form", {"bucket": "b2"}, conn_id=c["id"])
    assert cloud.resolved_fields(cloud.get(c["id"]))["secret_access_key"] == "SUPERSECRET"
    assert cloud.delete(c["id"])
    assert not kr.store


def test_refuses_to_write_secret_json(cloud):
    data = {"connections": {"x": {"id": "x", "provider": "pinecone", "mode": "form", "fields": {"api_key": "k"}}}}
    with pytest.raises(RuntimeError, match="refusing"):
        cloud._write(data)


def test_required_fields(cloud):
    with pytest.raises(ValueError, match="missing"):
        cloud.save("qdrant", "form", {"url": "https://q"})
    with pytest.raises(ValueError, match="OAuth"):
        cloud.save("pinecone", "oauth", {})
    # manual Google needs one of token / service account
    with pytest.raises(ValueError, match="missing"):
        cloud.save("gcs", "manual", {"bucket": "b"})


def test_catalog_covers_requested_providers():
    from toxicai.cloudsync.providers import PROVIDERS, catalog
    want = {"gcs", "bigquery", "firestore", "s3", "dynamodb", "azure", "r2", "b2", "supabase", "firebase", "mongodb",
            "postgres", "pinecone", "qdrant", "weaviate", "hf", "dropbox", "gdrive", "custom"}
    assert want <= set(PROVIDERS)
    cat = {p["id"]: p for p in catalog()}
    for pid in want:
        assert "manual" in cat[pid]["auth_modes"], pid
    for pid in ("gcs", "gdrive", "dropbox", "hf", "firestore", "bigquery", "firebase"):
        assert "oauth" in cat[pid]["auth_modes"], pid
    assert cat["gcs"]["setup"] == "gcp" and cat["supabase"]["setup"] == "supabase"


# ------------------------------------------------------------------ AWS via moto
@pytest.fixture
def aws(monkeypatch):
    moto = pytest.importorskip("moto")
    for k in ("AWS_ACCESS_KEY_ID", "AWS_SECRET_ACCESS_KEY"):
        monkeypatch.setenv(k, "testing")
    with moto.mock_aws():
        yield


def _seed_lumi(ctx, tmp_path):
    """One dataset image, one audio clip row, one text doc, one RAG chunk, one registered Lumi version."""
    import numpy as np
    from PIL import Image
    img = tmp_path / "img.png"
    Image.fromarray(np.random.default_rng(0).integers(0, 255, (64, 64, 3), dtype=np.uint8)).save(img)
    ctx.db.add_image(sha256="a" * 64, path=str(img), source="user", tags=[], caption="x", width=64, height=64,
                     use_for_training=True)
    ctx.rag().add_document("doc1", "LumiChat remembers that grim likes phonk with heavy 808s.")
    lumi = ctx.lumi()
    lora = tmp_path / "lumi_lora.safetensors"
    lora.write_bytes(b"0" * 100)
    v = lumi.registry.register("LumiImageGen", base="animagine-xl-3.1", base_repo="cagliostrolab/animagine-xl-3.1",
                               method="lora", files={"lora": lora}, dataset={"items": 1}, metrics={})
    return v


def test_s3_sync_and_pull_with_moto(cloud, ctx, aws, tmp_path):
    import boto3
    boto3.client("s3", region_name="us-east-1").create_bucket(Bucket="lumi-test")
    c = cloud.save("s3", "form", {"bucket": "lumi-test", "region": "us-east-1", "access_key_id": "testing",
                                  "secret_access_key": "testing", "prefix": "lumiai"})
    assert cloud.test(c["id"])["ok"]
    v = _seed_lumi(ctx, tmp_path)
    from toxicai.cloudsync.sync import SyncEngine
    eng = SyncEngine(ctx, cloud)
    res = eng.sync(c["id"])
    keys = {o["Key"] for o in boto3.client("s3", region_name="us-east-1").list_objects_v2(Bucket="lumi-test")["Contents"]}
    assert f"lumiai/models/LumiImageGen/{v.name}.zip" in keys
    assert any(k.startswith("lumiai/datasets/LumiImageGen/") for k in keys)
    assert "lumiai/rag/latest.sqlite3" in keys                 # blob store gets a RAG snapshot
    assert res["uploaded"] >= 3
    # incremental: a second sync uploads nothing new
    assert eng.sync(c["id"], ["datasets", "models"])["uploaded"] == 0
    # pull on "another PC": fresh state + no local version
    ctx.lumi().registry.delete(v.name)
    eng.file.unlink()
    out = eng.pull_models(c["id"])
    assert len(out["pulled"]) == 1
    assert ctx.lumi().registry.versions("LumiImageGen")


def test_dynamodb_records_with_moto(cloud, aws):
    c = cloud.save("dynamodb", "manual", {"connection_string": "dynamodb://testing:testing@lumiai?region=us-east-1"})
    t = cloud.test(c["id"])
    assert t["ok"] and "created on first sync" in t["detail"]
    con = cloud.connector(c["id"])
    con.upsert_records("models", [{"id": "LumiChat-v1", "metrics": {"ppl": 12.5}}])
    con.upsert_records("models", [{"id": "LumiChat-v1", "metrics": {"ppl": 11.0}}])
    assert con.list_records("models") == [{"id": "LumiChat-v1", "metrics": {"ppl": 11.0}}]


def test_conn_strings_and_endpoints(cloud):
    p = C.parse_conn_string("s3://AK:S%2Fk@bkt/some/prefix?region=auto&endpoint=https://e.example")
    assert p["access_key_id"] == "AK" and p["secret_access_key"] == "S/k" and p["bucket"] == "bkt"
    assert p["prefix"] == "some/prefix" and p["endpoint"] == "https://e.example"
    c = cloud.save("r2", "form", {"account_id": "acc123", "bucket": "b", "access_key_id": "k",
                                  "secret_access_key": "s"})
    assert cloud.connector(c["id"]).endpoint == "https://acc123.r2.cloudflarestorage.com"
    c = cloud.save("b2", "form", {"bucket": "b", "region": "us-west-004", "access_key_id": "k",
                                  "secret_access_key": "s"})
    assert cloud.connector(c["id"]).endpoint == "https://s3.us-west-004.backblazeb2.com"
    c = cloud.save("custom", "form", {"type": "s3", "endpoint": "http://minio:9000", "bucket": "b",
                                      "access_key_id": "k", "secret_access_key": "s"})
    assert isinstance(cloud.connector(c["id"]), C.S3Connector)
    c = cloud.save("custom", "form", {"type": "postgres", "url": "postgresql://u:p@h/db"})
    assert isinstance(cloud.connector(c["id"]), C.PostgresConnector)


# ------------------------------------------------------------------ REST connectors with a fake HTTP layer
def test_gcs_manual_token(cloud, tmp_path):
    h = cloud.http
    store = {}
    h.on("GET", r"storage/v1/b/bkt$", lambda m, u, k: {"name": "bkt", "location": "US"})
    h.on("POST", r"upload/storage/v1/b/bkt/o\?uploadType=media&name=", lambda m, u, k: store.setdefault(
        u.split("name=")[1], k["data"]) and {"ok": 1})
    h.on("GET", r"storage/v1/b/bkt/o\?", lambda m, u, k: {"items": [{"name": "models%2Fa.zip".replace("%2F", "/"),
                                                                     "size": "3"}]})
    c = cloud.save("gcs", "manual", {"bucket": "bkt", "access_token": "ya29.TEST"})
    assert cloud.test(c["id"])["ok"]
    f = tmp_path / "a.zip"
    f.write_bytes(b"abc")
    con = cloud.connector(c["id"])
    con.put("models/a.zip", f)
    assert store["models%2Fa.zip"] == b"abc"
    assert con.list("models/") == [{"key": "models/a.zip", "size": 3}]
    assert all(k["headers"]["Authorization"] == "Bearer ya29.TEST" for _, _, k in h.calls)


def test_firestore_roundtrip_encoding(cloud):
    docs = {}

    def patch(m, u, k):
        docs[u.rsplit("/", 1)[1]] = k["json"]
        return {}
    h = cloud.http
    h.on("PATCH", r"documents/models/", patch)
    h.on("GET", r"documents/models\?", lambda m, u, k: {"documents": list(docs.values())})
    c = cloud.save("firestore", "manual", {"project": "p1", "access_token": "t"})
    con = cloud.connector(c["id"])
    row = {"id": "LumiAudio-v2", "version": 2, "score": 0.25, "nc": True, "tags": ["a", 1], "m": {"x": None}}
    con.upsert_records("models", [row])
    assert con.list_records("models") == [row]


def test_vector_dbs(cloud):
    h = cloud.http
    pts = [{"id": "doc:0", "vector": [0.1, 0.2, 0.3], "text": "hi", "meta": {"url": "u"}}]
    # Qdrant: collection missing -> created, then upsert with UUID ids
    h.on("PUT", r"/collections/lumiai_rag$", lambda m, u, k: {"result": True})
    h.on("PUT", r"/collections/lumiai_rag/points", lambda m, u, k: {"result": {"status": "ok"}})
    c = cloud.save("qdrant", "form", {"url": "https://q.example", "api_key": "QK"})
    assert cloud.connector(c["id"]).upsert_vectors(pts, 3) == 1
    put_coll = [k for m, u, k in h.calls if m == "PUT" and u.endswith("/collections/lumiai_rag")][0]
    assert put_coll["json"]["vectors"] == {"size": 3, "distance": "Cosine"}
    up = [k for m, u, k in h.calls if "/points" in u][0]
    assert up["json"]["points"][0]["id"] == C.point_uuid("doc:0") and up["headers"]["api-key"] == "QK"
    # Pinecone: index created then upserted to its host
    state = {"n": 0}

    def describe(m, u, k):
        state["n"] += 1
        if state["n"] == 1:
            return FakeResp(404, {})
        return {"name": "lumiai-rag", "dimension": 3, "host": "idx.pinecone.io", "status": {"ready": True}}
    h.on("GET", r"api.pinecone.io/indexes/lumiai-rag", describe)
    h.on("POST", r"api.pinecone.io/indexes$", lambda m, u, k: (201, {}))
    h.on("POST", r"idx.pinecone.io/vectors/upsert", lambda m, u, k: {"upsertedCount": 1})
    c = cloud.save("pinecone", "form", {"api_key": "PK", "index": "lumiai-rag"})
    assert cloud.connector(c["id"]).upsert_vectors(pts, 3) == 1
    # Weaviate
    h.on("POST", r"w.example/v1/schema$", lambda m, u, k: {})
    h.on("POST", r"w.example/v1/batch/objects", lambda m, u, k: [{"result": {}}])
    c = cloud.save("weaviate", "form", {"url": "https://w.example", "api_key": "WK"})
    assert cloud.connector(c["id"]).upsert_vectors(pts, 3) == 1


def test_supabase_storage_records_vectors(cloud, tmp_path):
    h = cloud.http
    h.on("GET", r"sb.example/storage/v1/bucket", lambda m, u, k: [{"name": "lumiai"}])
    h.on("GET", r"sb.example/rest/v1/lumi_records\?limit", lambda m, u, k: [])
    h.on("POST", r"storage/v1/object/lumiai/", lambda m, u, k: {"Key": "x"})
    h.on("POST", r"rest/v1/lumi_records", lambda m, u, k: (201, b""))
    h.on("POST", r"rest/v1/lumi_vectors", lambda m, u, k: (201, b""))
    c = cloud.save("supabase", "form", {"url": "https://sb.example", "service_key": "SRK", "bucket": "lumiai"})
    t = cloud.test(c["id"])
    assert t["ok"] and "tables ready" in t["detail"]
    con = cloud.connector(c["id"])
    f = tmp_path / "x.bin"
    f.write_bytes(b"1")
    con.put("datasets/x.bin", f)
    con.upsert_records("models", [{"id": "LumiChat-v1"}])
    con.upsert_vectors([{"id": "d:0", "vector": [1.0, 0.0], "text": "t"}], 2)
    rec = [k for m, u, k in h.calls if "lumi_records?on_conflict" in u][0]
    assert rec["headers"]["Prefer"].startswith("resolution=merge-duplicates")
    vec = [k for m, u, k in h.calls if "lumi_vectors" in u][0]
    assert vec["json"][0]["embedding"] == "[1,0]"
    assert all(k["headers"]["apikey"] == "SRK" for m, u, k in h.calls)


def test_dropbox_drive_azure_bigquery(cloud, tmp_path):
    h = cloud.http
    f = tmp_path / "m.zip"
    f.write_bytes(b"zz")
    # Dropbox
    h.on("POST", r"content.dropboxapi.com/2/files/upload$", lambda m, u, k: {"name": "m.zip"})
    h.on("POST", r"api.dropboxapi.com/2/files/list_folder$", lambda m, u, k: {
        "entries": [{".tag": "file", "path_display": "/LumiAI/models/m.zip", "size": 2}], "has_more": False})
    c = cloud.save("dropbox", "manual", {"access_token": "DBX"})
    con = cloud.connector(c["id"])
    con.put("models/m.zip", f)
    arg = json.loads([k for m, u, k in h.calls if u.endswith("/files/upload")][0]["headers"]["Dropbox-API-Arg"])
    assert arg["path"] == "/LumiAI/models/m.zip"
    assert con.list("models/") == [{"key": "models/m.zip", "size": 2}]
    # Google Drive: folder created, resumable upload
    h.on("GET", r"drive/v3/files\?q=name", lambda m, u, k: {"files": []})
    h.on("POST", r"drive/v3/files$", lambda m, u, k: {"id": "FOLDER"})
    h.on("GET", r"drive/v3/files\?q=%27FOLDER", lambda m, u, k: {"files": []})
    h.on("POST", r"upload/drive/v3/files\?uploadType=resumable",
         lambda m, u, k: FakeResp(200, {}, headers={"Location": "https://up.example/session1"}))
    h.on("PUT", r"up.example/session1", lambda m, u, k: {"id": "F1"})
    c = cloud.save("gdrive", "manual", {"access_token": "GT"})
    cloud.connector(c["id"]).put("models/m.zip", f)
    start = [k for m, u, k in h.calls if "uploadType=resumable" in u][0]
    assert start["json"]["appProperties"] == {"lumikey": "models/m.zip"} and start["json"]["parents"] == ["FOLDER"]
    # Azure SAS
    h.on("PUT", r"acct.blob.core.windows.net/lumi/models/m.zip\?sv=", lambda m, u, k: (201, b""))
    h.on("GET", r"acct.blob.core.windows.net/lumi\?restype=container&comp=list", lambda m, u, k: FakeResp(
        200, b"<EnumerationResults><Blobs><Blob><Name>models/m.zip</Name><Properties><Content-Length>2"
             b"</Content-Length></Properties></Blob></Blobs><NextMarker/></EnumerationResults>", "application/xml"))
    c = cloud.save("azure", "form", {"sas_url": "https://acct.blob.core.windows.net/lumi?sv=2022&sig=abc"})
    con = cloud.connector(c["id"])
    con.put("models/m.zip", f)
    assert [k for m, u, k in h.calls if m == "PUT" and "blob.core" in u][0]["headers"]["x-ms-blob-type"] == "BlockBlob"
    assert con.list("models/") == [{"key": "models/m.zip", "size": 2}]
    # BigQuery: dataset + table created, rows inserted
    h.on("POST", r"bigquery/v2/projects/p/datasets$", lambda m, u, k: {})
    h.on("POST", r"datasets/lumiai/tables$", lambda m, u, k: {})
    h.on("POST", r"tables/models/insertAll", lambda m, u, k: {})
    c = cloud.save("bigquery", "manual", {"project": "p", "dataset": "lumiai", "access_token": "t"})
    assert cloud.connector(c["id"]).upsert_records("models", [{"id": "LumiChat-v1"}]) == 1
    ins = [k for m, u, k in h.calls if u.endswith("insertAll")][0]
    assert ins["json"]["rows"][0]["json"]["id"] == "LumiChat-v1"


def test_postgres_with_fake_driver(cloud):
    executed = []

    class Cur:
        def __init__(self, rows=None):
            self.rows = rows or []

        def fetchone(self):
            return self.rows[0] if self.rows else ("PostgreSQL 16, x",)

        def fetchall(self):
            return self.rows

    class Conn:
        def execute(self, q, args=None):
            executed.append((q, args))
            if q.startswith("SELECT data"):
                return Cur([({"id": "a"},)])
            return Cur()

        def rollback(self):
            pass

        def __enter__(self):
            return self

        def __exit__(self, *a):
            return False
    con = C.PostgresConnector(C.Ctx({"url": "postgresql://x"}, session=object()), connect=lambda url: Conn())
    con.upsert_records("models", [{"id": "a"}])
    assert con.list_records("models") == [{"id": "a"}]
    con.upsert_vectors([{"id": "d:0", "vector": [0.5, 0.25], "text": "t"}], 2)
    sqls = " ".join(q for q, _ in executed)
    assert "CREATE EXTENSION IF NOT EXISTS vector" in sqls and "vector(2)" in sqls
    assert "ON CONFLICT (kind,id)" in sqls


# ------------------------------------------------------------------ OAuth PKCE
def test_oauth_pkce_flow_and_refresh(cloud, kr):
    import base64
    import hashlib
    from urllib.parse import parse_qs, urlsplit
    h = cloud.http
    tokens = {"n": 0}

    def token(m, u, k):
        tokens["n"] += 1
        d = k["data"]
        if d["grant_type"] == "authorization_code":
            assert d["code"] == "CODE" and d["code_verifier"]
            v = d["code_verifier"]
            assert base64.urlsafe_b64encode(hashlib.sha256(v.encode()).digest()).rstrip(b"=").decode() == ch
            return {"access_token": "AT1", "refresh_token": "RT", "expires_in": 3600}
        assert d["refresh_token"] == "RT" and d["client_id"] == "dbx-app"
        return {"access_token": "AT2", "expires_in": 3600}
    h.on("POST", r"api.dropboxapi.com/oauth2/token", token)
    st = cloud.oauth_start("dropbox", "dbx-app", "http://127.0.0.1:7860/api/cloud/oauth/callback",
                           values={"folder": "/LumiAI"}, label="my dropbox")
    q = parse_qs(urlsplit(st["auth_url"]).query)
    ch = q["code_challenge"][0]
    assert q["code_challenge_method"] == ["S256"] and q["client_id"] == ["dbx-app"]
    assert q["redirect_uri"] == ["http://127.0.0.1:7860/api/cloud/oauth/callback"]
    assert q["token_access_type"] == ["offline"]
    c = cloud.oauth_callback(st["state"], "CODE")
    assert c["mode"] == "oauth" and cloud.flows.status(st["state"])["status"] == "done"
    assert "AT1" not in cloud.file.read_text() and "RT" not in cloud.file.read_text()
    tok = json.loads(kr.store[("LumiAI", f"{c['id']}:oauth")])
    assert tok["refresh_token"] == "RT"
    # expire -> connector refreshes and stores the new token
    tok["expires_at"] = time.time() - 5
    kr.store[("LumiAI", f"{c['id']}:oauth")] = json.dumps(tok)
    h.on("POST", r"api.dropboxapi.com/2/users/get_current_account", lambda m, u, k: {"email": "g@example.com"})
    assert cloud.test(c["id"])["ok"]
    assert json.loads(kr.store[("LumiAI", f"{c['id']}:oauth")])["access_token"] == "AT2"
    auth = [k for m, u, k in h.calls if "get_current_account" in u][0]["headers"]["Authorization"]
    assert auth == "Bearer AT2"
    with pytest.raises(ValueError, match="unknown or expired"):
        cloud.oauth_callback("bogus", "x")


def test_oauth_requires_client_id(cloud):
    with pytest.raises(ValueError, match="client ID"):
        cloud.oauth_start("gcs", "", "http://127.0.0.1/cb")


# ------------------------------------------------------------------ guided setup
def test_gcp_setup_flow(cloud, kr):
    from toxicai.cloudsync.setup_flows import gcp_setup
    h = cloud.http
    h.on("POST", r"serviceusage.googleapis.com/v1/projects/lumi-proj/services:batchEnable",
         lambda m, u, k: {"name": "operations/x", "done": True})
    h.on("POST", r"storage.googleapis.com/storage/v1/b\?project=lumi-proj", lambda m, u, k: {"name": "lumi-proj-lumiai"})
    h.on("POST", r"firestore.googleapis.com/v1/projects/lumi-proj/databases", lambda m, u, k: {"name": "op", "done": True})
    c = cloud.save("gcs", "oauth", {}, "setup", require=False)
    kr.set_password("LumiAI", f"{c['id']}:oauth", json.dumps({"access_token": "AT", "expires_at": time.time() + 999}))
    res = gcp_setup(cloud, c["id"], "lumi-proj", location="us-central1", sleep=0)
    assert res["bucket"] == "lumi-proj-lumiai" and len(res["connections"]) == 2
    bucket_req = [k for m, u, k in h.calls if "storage/v1/b?project" in u][0]["json"]
    assert bucket_req["iamConfiguration"]["publicAccessPrevention"] == "enforced"
    fs = [x for x in cloud.list() if x["provider"] == "firestore"][0]
    assert fs["fields"]["project"] == "lumi-proj" and fs["secrets_set"]["oauth"]
    with pytest.raises(ValueError, match="project IDs"):
        gcp_setup(cloud, c["id"], "BAD_ID")


def test_supabase_setup_flow(cloud, kr):
    from toxicai.cloudsync.setup_flows import supabase_setup
    h = cloud.http
    status = iter(["COMING_UP", "ACTIVE_HEALTHY"])
    h.on("GET", r"api.supabase.com/v1/organizations", lambda m, u, k: [{"id": "org1"}])
    h.on("POST", r"api.supabase.com/v1/projects$", lambda m, u, k: {"id": "refabc"})
    h.on("GET", r"api.supabase.com/v1/projects/refabc$", lambda m, u, k: {"status": next(status)})
    h.on("GET", r"api-keys", lambda m, u, k: [{"name": "anon", "api_key": "A"}, {"name": "service_role", "api_key": "S"}])
    h.on("POST", r"database/query", lambda m, u, k: (201, []))
    h.on("POST", r"refabc.supabase.co/storage/v1/bucket", lambda m, u, k: {"name": "lumiai"})
    res = supabase_setup(cloud, "sbp_test", name="lumiai", dim=384, sleep=0)
    sql = [k for m, u, k in h.calls if "database/query" in u][0]["json"]["query"]
    assert "CREATE EXTENSION IF NOT EXISTS vector" in sql and "vector(384)" in sql and "ROW LEVEL SECURITY" in sql
    cid = res["connections"][0]
    assert cloud.resolved_fields(cloud.get(cid))["service_key"] == "S"
    assert kr.store[("LumiAI", f"{cid}:db_password")]
    assert "sbp_test" not in cloud.file.read_text() and "\"S\"" not in cloud.file.read_text()


# ------------------------------------------------------------------ API
def test_cloud_api(ctx, cloud):
    from fastapi.testclient import TestClient
    from toxicai.server import create_app
    client = TestClient(create_app(ctx))
    d = client.get("/api/cloud/providers").json()
    assert len(d["providers"]) >= 19 and d["redirect_uri"].endswith("/api/cloud/oauth/callback")
    cloud.http.on("GET", r"q.example/collections$", lambda m, u, k: {"result": {"collections": [{"name": "a"}]}})
    r = client.post("/api/cloud/connections", json={"provider": "qdrant", "mode": "form",
                                                    "values": {"url": "https://q.example", "api_key": "QKEY"}})
    assert r.status_code == 200, r.text
    assert r.json()["last_test"]["ok"]
    assert "QKEY" not in json.dumps(client.get("/api/cloud/connections").json())
    assert client.post("/api/cloud/connections", json={"provider": "nope"}).status_code == 400
    st = client.post("/api/cloud/oauth/start", json={"provider": "hf", "client_id": "cid"}).json()
    assert "huggingface.co/oauth/authorize" in st["auth_url"]
    bad = client.get("/api/cloud/oauth/callback", params={"state": "x", "error": "access_denied"})
    assert bad.status_code == 400
    cid = r.json()["id"]
    assert client.delete(f"/api/cloud/connections/{cid}").json()["deleted"]
