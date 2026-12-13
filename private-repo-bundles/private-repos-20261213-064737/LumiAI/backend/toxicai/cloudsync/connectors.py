"""Connectors. Every connector offers some of three capabilities:
  blobs   - put/get/list files (datasets, Lumi model zips, RAG snapshots)
  records - upsert/list JSON rows by (kind, id)  (model metadata, dataset manifests, compare metrics)
  vectors - upsert embedding points (RAG memory chunks)
HTTP connectors take a requests-like `session` so tests can inject a fake; AWS connectors use boto3 (tested with moto)."""
from __future__ import annotations

import json
import time
import urllib.parse
import uuid
import xml.etree.ElementTree as ET
from pathlib import Path
from typing import Callable, Iterable

CHUNK = 64 * 1024 * 1024
UUID_NS = uuid.UUID("6b1c3e1e-6f7a-4c55-9a63-6c756d696169")


class CloudError(RuntimeError):
    pass


def point_uuid(pid: str) -> str:
    return str(uuid.uuid5(UUID_NS, pid))


def _check(r, what: str, ok=(200, 201, 204)):
    if r.status_code not in ok:
        body = (r.text or "")[:400] if hasattr(r, "text") else ""
        raise CloudError(f"{what} failed: HTTP {r.status_code} {body}".strip())
    return r


def _json(r):
    try:
        return r.json()
    except Exception:
        return {}


class Ctx:
    """Resolved connection settings: fields (incl. secrets from the keychain) + optional OAuth bearer provider."""

    def __init__(self, fields: dict, bearer: Callable[[], str] | None = None, session=None):
        self.f = {k: v for k, v in (fields or {}).items() if v not in (None, "")}
        self._bearer = bearer
        if session is None:
            import requests
            session = requests.Session()
        self.s = session

    def get(self, k, default=None):
        return self.f.get(k, default)

    def need(self, *keys):
        miss = [k for k in keys if not self.f.get(k)]
        if miss:
            raise CloudError("missing: " + ", ".join(miss))
        return [self.f[k] for k in keys]

    def bearer(self) -> str:
        if self._bearer:
            return self._bearer()
        raise CloudError("not authorized: Connect with OAuth or paste a token")


class Connector:
    label = ""
    blobs = records = vectors = False

    def __init__(self, ctx: Ctx):
        self.c = ctx

    def test(self) -> dict:
        raise NotImplementedError

    # blobs
    def put(self, key: str, path: Path) -> None:
        raise NotImplementedError

    def put_many(self, items: list[tuple[str, Path]], progress=None) -> int:
        for i, (k, p) in enumerate(items):
            self.put(k, p)
            if progress:
                progress(i + 1)
        return len(items)

    def get(self, key: str, dest: Path) -> Path:
        raise NotImplementedError

    def list(self, prefix: str = "") -> list[dict]:
        raise NotImplementedError

    # records
    def upsert_records(self, kind: str, rows: list[dict]) -> int:
        raise NotImplementedError

    def list_records(self, kind: str) -> list[dict]:
        raise NotImplementedError

    # vectors
    def upsert_vectors(self, points: list[dict], dim: int) -> int:
        """points: [{id, vector, text, meta}]"""
        raise NotImplementedError


# =============================================================== S3-compatible (AWS S3, R2, B2, Supabase S3, custom)
def parse_conn_string(cs: str) -> dict:
    """s3://KEY:SECRET@bucket/prefix?region=..&endpoint=..   dynamodb://KEY:SECRET@table?region=.."""
    u = urllib.parse.urlsplit(cs.strip())
    q = dict(urllib.parse.parse_qsl(u.query))
    out = {"scheme": u.scheme, "access_key_id": urllib.parse.unquote(u.username or ""),
           "secret_access_key": urllib.parse.unquote(u.password or ""), "bucket": u.hostname or "",
           "prefix": u.path.lstrip("/"), "region": q.get("region", ""), "endpoint": q.get("endpoint", "")}
    if out["scheme"] == "dynamodb":
        out["table"] = out.pop("bucket")
    return out


class S3Connector(Connector):
    label = "S3"
    blobs = True

    def __init__(self, ctx: Ctx, endpoint: str | None = None, client=None):
        super().__init__(ctx)
        if ctx.get("connection_string"):
            ctx.f.update({k: v for k, v in parse_conn_string(ctx.get("connection_string")).items() if v})
        if ctx.get("account_id") and not endpoint:           # Cloudflare R2
            endpoint = f"https://{ctx.get('account_id')}.r2.cloudflarestorage.com"
            ctx.f.setdefault("region", "auto")
        self.endpoint = endpoint or ctx.get("endpoint") or None
        self.bucket = ctx.need("bucket")[0]
        self.prefix = (ctx.get("prefix") or "").strip("/")
        self._client = client

    @property
    def client(self):
        if self._client is None:
            import boto3
            self._client = boto3.client("s3", endpoint_url=self.endpoint, region_name=self.c.get("region") or None,
                                        aws_access_key_id=self.c.get("access_key_id"),
                                        aws_secret_access_key=self.c.get("secret_access_key"))
        return self._client

    def _k(self, key):
        return f"{self.prefix}/{key}" if self.prefix else key

    def test(self):
        try:
            self.client.head_bucket(Bucket=self.bucket)
        except Exception as e:
            raise CloudError(f"bucket '{self.bucket}' not reachable: {e}") from e
        return {"ok": True, "detail": f"bucket {self.bucket} reachable" + (f" at {self.endpoint}" if self.endpoint else "")}

    def put(self, key, path):
        self.client.upload_file(str(path), self.bucket, self._k(key))

    def get(self, key, dest):
        dest = Path(dest)
        dest.parent.mkdir(parents=True, exist_ok=True)
        self.client.download_file(self.bucket, self._k(key), str(dest))
        return dest

    def list(self, prefix=""):
        out = []
        pg = self.client.get_paginator("list_objects_v2")
        strip = len(self.prefix) + 1 if self.prefix else 0
        for page in pg.paginate(Bucket=self.bucket, Prefix=self._k(prefix)):
            for o in page.get("Contents", []):
                out.append({"key": o["Key"][strip:], "size": o["Size"]})
        return out


# =============================================================== DynamoDB
class DynamoConnector(Connector):
    label = "DynamoDB"
    records = True

    def __init__(self, ctx: Ctx, resource=None):
        super().__init__(ctx)
        if ctx.get("connection_string"):
            ctx.f.update({k: v for k, v in parse_conn_string(ctx.get("connection_string")).items() if v})
        self.table_name = ctx.get("table") or "lumiai"
        self._res = resource

    @property
    def res(self):
        if self._res is None:
            import boto3
            self._res = boto3.resource("dynamodb", region_name=self.c.get("region") or "us-east-1",
                                       endpoint_url=self.c.get("endpoint") or None,
                                       aws_access_key_id=self.c.get("access_key_id"),
                                       aws_secret_access_key=self.c.get("secret_access_key"))
        return self._res

    def _table(self, create: bool):
        t = self.res.Table(self.table_name)
        try:
            t.load()
        except Exception as e:
            if not create or "ResourceNotFound" not in type(e).__name__ + str(e):
                raise
            t = self.res.create_table(TableName=self.table_name, BillingMode="PAY_PER_REQUEST",
                                      KeySchema=[{"AttributeName": "pk", "KeyType": "HASH"},
                                                 {"AttributeName": "sk", "KeyType": "RANGE"}],
                                      AttributeDefinitions=[{"AttributeName": "pk", "AttributeType": "S"},
                                                            {"AttributeName": "sk", "AttributeType": "S"}])
            t.wait_until_exists()
        return t

    def test(self):
        try:
            t = self.res.Table(self.table_name)
            t.load()
            return {"ok": True, "detail": f"table {self.table_name}: {t.item_count} items"}
        except Exception as e:
            if "ResourceNotFound" in type(e).__name__ + str(e):
                self.res.meta.client.list_tables(Limit=1)        # credentials work
                return {"ok": True, "detail": f"credentials OK; table {self.table_name} will be created on first sync"}
            raise CloudError(str(e)) from e

    def upsert_records(self, kind, rows):
        t = self._table(True)
        with t.batch_writer(overwrite_by_pkeys=["pk", "sk"]) as b:
            for r in rows:
                data = json.dumps(r, ensure_ascii=False, default=str)
                if len(data) > 350_000:
                    raise CloudError(f"record {r.get('id')} is larger than DynamoDB's 400 KB item limit")
                b.put_item(Item={"pk": kind, "sk": str(r["id"]), "data": data, "updated": int(time.time())})
        return len(rows)

    def list_records(self, kind):
        from boto3.dynamodb.conditions import Key
        t = self._table(False)
        out, kw = [], {"KeyConditionExpression": Key("pk").eq(kind)}
        while True:
            r = t.query(**kw)
            out += [json.loads(i["data"]) for i in r.get("Items", [])]
            if "LastEvaluatedKey" not in r:
                return out
            kw["ExclusiveStartKey"] = r["LastEvaluatedKey"]


# =============================================================== Google: GCS, Firestore, BigQuery, Drive
def google_bearer_factory(ctx_fields: dict, oauth_token: Callable[[], str] | None) -> Callable[[], str] | None:
    if oauth_token:
        return oauth_token
    if ctx_fields.get("service_account_json"):
        info = json.loads(ctx_fields["service_account_json"])
        state = {}

        def sa():
            if state.get("exp", 0) > time.time():
                return state["tok"]
            try:
                from google.auth.transport.requests import Request
                from google.oauth2 import service_account
            except ImportError as e:
                raise CloudError("service-account keys need the google-auth package (pip install google-auth)") from e
            cred = service_account.Credentials.from_service_account_info(
                info, scopes=["https://www.googleapis.com/auth/cloud-platform"])
            cred.refresh(Request())
            state.update(tok=cred.token, exp=time.time() + 3000)
            return cred.token
        return sa
    if ctx_fields.get("access_token"):
        return lambda: ctx_fields["access_token"]
    return None


class _Google(Connector):
    def h(self, extra=None):
        return {"Authorization": f"Bearer {self.c.bearer()}", **(extra or {})}


class GCSConnector(_Google):
    label = "Google Cloud Storage"
    blobs = True
    API = "https://storage.googleapis.com"

    def __init__(self, ctx, bucket: str | None = None):
        super().__init__(ctx)
        self.bucket = bucket or ctx.need("bucket")[0]

    def test(self):
        r = self.c.s.get(f"{self.API}/storage/v1/b/{self.bucket}", headers=self.h(), timeout=30)
        _check(r, f"GCS bucket {self.bucket}")
        return {"ok": True, "detail": f"bucket {self.bucket} ({_json(r).get('location', '?')})"}

    def put(self, key, path):
        url = f"{self.API}/upload/storage/v1/b/{self.bucket}/o?uploadType=media&name={urllib.parse.quote(key, safe='')}"
        with open(path, "rb") as fh:
            _check(self.c.s.post(url, data=fh, headers=self.h({"Content-Type": "application/octet-stream"}),
                                 timeout=3600), f"GCS upload {key}")

    def signed_url(self, key: str, minutes: int = 120) -> str:
        """V4 signed GET URL (needs a service-account key: the bucket stays private)."""
        info = self.c.get("service_account_json")
        if not info:
            raise CloudError("signed links need the bucket connected with a service-account key")
        import datetime
        import hashlib
        from google.oauth2 import service_account
        cred = service_account.Credentials.from_service_account_info(json.loads(info))
        now = datetime.datetime.now(datetime.timezone.utc)
        stamp, day = now.strftime("%Y%m%dT%H%M%SZ"), now.strftime("%Y%m%d")
        scope = f"{day}/auto/storage/goog4_request"
        host = "storage.googleapis.com"
        path = f"/{self.bucket}/" + urllib.parse.quote(key, safe="/")
        q = {"X-Goog-Algorithm": "GOOG4-RSA-SHA256", "X-Goog-Credential": f"{cred.service_account_email}/{scope}",
             "X-Goog-Date": stamp, "X-Goog-Expires": str(min(604800, minutes * 60)), "X-Goog-SignedHeaders": "host"}
        qs = "&".join(f"{urllib.parse.quote(k, safe='')}={urllib.parse.quote(v, safe='')}" for k, v in sorted(q.items()))
        canonical = "\n".join(["GET", path, qs, f"host:{host}\n", "host", "UNSIGNED-PAYLOAD"])
        to_sign = "\n".join(["GOOG4-RSA-SHA256", stamp, scope, hashlib.sha256(canonical.encode()).hexdigest()])
        sig = cred.sign_bytes(to_sign.encode()).hex()
        return f"https://{host}{path}?{qs}&X-Goog-Signature={sig}"

    def get(self, key, dest):
        url = f"{self.API}/storage/v1/b/{self.bucket}/o/{urllib.parse.quote(key, safe='')}?alt=media"
        r = _check(self.c.s.get(url, headers=self.h(), stream=True, timeout=3600), f"GCS download {key}")
        return _save_stream(r, dest)

    def list(self, prefix=""):
        out, tok = [], None
        while True:
            q = {"prefix": prefix, "fields": "items(name,size),nextPageToken"}
            if tok:
                q["pageToken"] = tok
            r = _check(self.c.s.get(f"{self.API}/storage/v1/b/{self.bucket}/o", params=q, headers=self.h(),
                                    timeout=60), "GCS list")
            d = _json(r)
            out += [{"key": i["name"], "size": int(i.get("size", 0))} for i in d.get("items", [])]
            tok = d.get("nextPageToken")
            if not tok:
                return out


def fs_encode(v):
    if v is None:
        return {"nullValue": None}
    if isinstance(v, bool):
        return {"booleanValue": v}
    if isinstance(v, int):
        return {"integerValue": str(v)}
    if isinstance(v, float):
        return {"doubleValue": v}
    if isinstance(v, dict):
        return {"mapValue": {"fields": {str(k): fs_encode(x) for k, x in v.items()}}}
    if isinstance(v, (list, tuple)):
        return {"arrayValue": {"values": [fs_encode(x) for x in v]}}
    return {"stringValue": str(v)}


def fs_decode(v: dict):
    (t, x), = v.items()
    if t == "integerValue":
        return int(x)
    if t == "mapValue":
        return {k: fs_decode(y) for k, y in (x.get("fields") or {}).items()}
    if t == "arrayValue":
        return [fs_decode(y) for y in (x.get("values") or [])]
    if t == "nullValue":
        return None
    return x


class FirestoreConnector(_Google):
    label = "Firestore"
    records = True

    def __init__(self, ctx):
        super().__init__(ctx)
        self.project = ctx.need("project")[0]
        self.db = ctx.get("database") or "(default)"
        self.base = f"https://firestore.googleapis.com/v1/projects/{self.project}/databases/{self.db}/documents"

    def test(self):
        r = self.c.s.post(self.base + ":listCollectionIds", json={"pageSize": 5}, headers=self.h(), timeout=30)
        _check(r, f"Firestore {self.project}/{self.db}")
        return {"ok": True, "detail": f"Firestore {self.project}: collections {_json(r).get('collectionIds', [])}"}

    def upsert_records(self, kind, rows):
        for r in rows:
            doc = urllib.parse.quote(str(r["id"]), safe="")
            body = {"fields": {k: fs_encode(v) for k, v in r.items()}}
            _check(self.c.s.patch(f"{self.base}/{kind}/{doc}", json=body, headers=self.h(), timeout=60),
                   f"Firestore write {kind}/{r['id']}")
        return len(rows)

    def list_records(self, kind):
        out, tok = [], None
        while True:
            q = {"pageSize": 300, **({"pageToken": tok} if tok else {})}
            r = self.c.s.get(f"{self.base}/{kind}", params=q, headers=self.h(), timeout=60)
            if r.status_code == 404:
                return out
            d = _json(_check(r, "Firestore list"))
            out += [{k: fs_decode(v) for k, v in (doc.get("fields") or {}).items()} for doc in d.get("documents", [])]
            tok = d.get("nextPageToken")
            if not tok:
                return out


class BigQueryConnector(_Google):
    label = "BigQuery"
    records = True

    def __init__(self, ctx):
        super().__init__(ctx)
        self.project, self.dataset = ctx.need("project", "dataset")
        self.base = f"https://bigquery.googleapis.com/bigquery/v2/projects/{self.project}"

    def test(self):
        r = self.c.s.get(f"{self.base}/datasets/{self.dataset}", headers=self.h(), timeout=30)
        if r.status_code == 404:
            _check(self.c.s.get(f"{self.base}/datasets", params={"maxResults": 1}, headers=self.h(), timeout=30),
                   "BigQuery")
            return {"ok": True, "detail": f"project OK; dataset {self.dataset} will be created on first sync"}
        _check(r, f"BigQuery dataset {self.dataset}")
        return {"ok": True, "detail": f"dataset {self.project}.{self.dataset}"}

    def _ensure(self, table):
        r = self.c.s.get(f"{self.base}/datasets/{self.dataset}", headers=self.h(), timeout=30)
        if r.status_code == 404:
            _check(self.c.s.post(f"{self.base}/datasets", headers=self.h(), timeout=30, json={
                "datasetReference": {"projectId": self.project, "datasetId": self.dataset}}), "create dataset")
        r = self.c.s.get(f"{self.base}/datasets/{self.dataset}/tables/{table}", headers=self.h(), timeout=30)
        if r.status_code == 404:
            _check(self.c.s.post(f"{self.base}/datasets/{self.dataset}/tables", headers=self.h(), timeout=30, json={
                "tableReference": {"projectId": self.project, "datasetId": self.dataset, "tableId": table},
                "schema": {"fields": [{"name": "id", "type": "STRING", "mode": "REQUIRED"},
                                      {"name": "data", "type": "STRING"},
                                      {"name": "updated", "type": "TIMESTAMP"}]}}), f"create table {table}")

    def upsert_records(self, kind, rows):
        table = kind.replace("-", "_")
        self._ensure(table)
        body = {"rows": [{"insertId": f"{r['id']}-{int(time.time())}",
                          "json": {"id": str(r["id"]), "data": json.dumps(r, ensure_ascii=False, default=str),
                                   "updated": time.strftime("%Y-%m-%dT%H:%M:%SZ", time.gmtime())}} for r in rows]}
        r = _check(self.c.s.post(f"{self.base}/datasets/{self.dataset}/tables/{table}/insertAll", json=body,
                                 headers=self.h(), timeout=60), "BigQuery insertAll")
        errs = _json(r).get("insertErrors")
        if errs:
            raise CloudError(f"BigQuery rejected {len(errs)} rows: {str(errs)[:300]}")
        return len(rows)

    def list_records(self, kind):
        """Latest row per id (BigQuery streaming inserts are append-only)."""
        table = kind.replace("-", "_")
        q = {"query": f"SELECT id, ARRAY_AGG(data ORDER BY updated DESC LIMIT 1)[OFFSET(0)] AS data "
                      f"FROM `{self.project}.{self.dataset}.{table}` GROUP BY id", "useLegacySql": False}
        r = self.c.s.post(f"{self.base}/queries", json=q, headers=self.h(), timeout=120)
        if r.status_code == 404:
            return []
        d = _json(_check(r, "BigQuery query"))
        return [json.loads(row["f"][1]["v"]) for row in d.get("rows", [])]


class DriveConnector(_Google):
    label = "Google Drive"
    blobs = True
    API = "https://www.googleapis.com/drive/v3"
    UP = "https://www.googleapis.com/upload/drive/v3"

    def __init__(self, ctx):
        super().__init__(ctx)
        self.folder_name = ctx.get("folder") or "LumiAI"
        self._folder = None

    def test(self):
        r = _check(self.c.s.get(f"{self.API}/about", params={"fields": "user(emailAddress)"}, headers=self.h(),
                                timeout=30), "Google Drive")
        return {"ok": True, "detail": f"Drive of {_json(r).get('user', {}).get('emailAddress', '?')}, folder "
                                      f"'{self.folder_name}'"}

    def folder(self):
        if self._folder:
            return self._folder
        q = (f"name = '{self.folder_name}' and mimeType = 'application/vnd.google-apps.folder' and trashed = false")
        d = _json(_check(self.c.s.get(f"{self.API}/files", params={"q": q, "fields": "files(id)"}, headers=self.h(),
                                      timeout=30), "Drive search"))
        if d.get("files"):
            self._folder = d["files"][0]["id"]
        else:
            d = _json(_check(self.c.s.post(f"{self.API}/files", json={"name": self.folder_name, "mimeType":
                                           "application/vnd.google-apps.folder"}, headers=self.h(), timeout=30),
                             "Drive create folder"))
            self._folder = d["id"]
        return self._folder

    def _find(self, key):
        q = f"'{self.folder()}' in parents and trashed = false and appProperties has {{ key='lumikey' and value='{key}' }}"
        d = _json(_check(self.c.s.get(f"{self.API}/files", params={"q": q, "fields": "files(id)"}, headers=self.h(),
                                      timeout=30), "Drive find"))
        return d["files"][0]["id"] if d.get("files") else None

    def put(self, key, path):
        fid = self._find(key)
        meta = {"name": key.replace("/", "__"), "appProperties": {"lumikey": key}}
        if fid:
            r = self.c.s.patch(f"{self.UP}/files/{fid}?uploadType=resumable", json={}, headers=self.h(), timeout=30)
        else:
            r = self.c.s.post(f"{self.UP}/files?uploadType=resumable", json={**meta, "parents": [self.folder()]},
                              headers=self.h(), timeout=30)
        loc = _check(r, "Drive start upload").headers.get("Location")
        with open(path, "rb") as fh:
            _check(self.c.s.put(loc, data=fh, headers={"Content-Type": "application/octet-stream"}, timeout=3600),
                   f"Drive upload {key}")

    def get(self, key, dest):
        fid = self._find(key)
        if not fid:
            raise CloudError(f"{key} not found in Drive folder {self.folder_name}")
        r = _check(self.c.s.get(f"{self.API}/files/{fid}", params={"alt": "media"}, headers=self.h(), stream=True,
                                timeout=3600), f"Drive download {key}")
        return _save_stream(r, dest)

    def list(self, prefix=""):
        out, tok = [], None
        while True:
            q = {"q": f"'{self.folder()}' in parents and trashed = false",
                 "fields": "files(id,size,appProperties),nextPageToken", "pageSize": 1000}
            if tok:
                q["pageToken"] = tok
            d = _json(_check(self.c.s.get(f"{self.API}/files", params=q, headers=self.h(), timeout=60), "Drive list"))
            for f in d.get("files", []):
                k = (f.get("appProperties") or {}).get("lumikey")
                if k and k.startswith(prefix):
                    out.append({"key": k, "size": int(f.get("size", 0))})
            tok = d.get("nextPageToken")
            if not tok:
                return out


class FirebaseConnector(Connector):
    """Firebase = its Storage bucket (GCS) for files + Firestore for metadata rows."""
    label = "Firebase"
    blobs = records = True

    def __init__(self, ctx):
        super().__init__(ctx)
        project = ctx.need("project")[0]
        self.gcs = GCSConnector(ctx, bucket=ctx.get("bucket") or f"{project}.firebasestorage.app")
        self.fs = FirestoreConnector(ctx)

    def test(self):
        a, b = self.gcs.test(), self.fs.test()
        return {"ok": True, "detail": f"{a['detail']}; {b['detail']}"}

    def put(self, key, path):
        self.gcs.put(key, path)

    def get(self, key, dest):
        return self.gcs.get(key, dest)

    def list(self, prefix=""):
        return self.gcs.list(prefix)

    def upsert_records(self, kind, rows):
        return self.fs.upsert_records(kind, rows)

    def list_records(self, kind):
        return self.fs.list_records(kind)


# =============================================================== Azure Blob
class AzureConnector(Connector):
    label = "Azure Blob"
    blobs = True
    VERSION = "2021-08-06"

    def __init__(self, ctx, sdk_client=None):
        super().__init__(ctx)
        self.sas = ctx.get("sas_url")
        self._sdk = sdk_client
        if not self.sas and not ctx.get("connection_string") and sdk_client is None:
            raise CloudError("paste a container SAS URL (or a connection string + container)")
        if self.sas:
            u = urllib.parse.urlsplit(self.sas)
            self.container_url = f"{u.scheme}://{u.netloc}{u.path.rstrip('/')}"
            self.token = u.query

    @property
    def sdk(self):
        if self._sdk is None:
            try:
                from azure.storage.blob import ContainerClient
            except ImportError as e:
                raise CloudError("connection strings need azure-storage-blob (pip install azure-storage-blob); "
                                 "or use a container SAS URL") from e
            self._sdk = ContainerClient.from_connection_string(self.c.get("connection_string"),
                                                               self.c.need("container")[0])
        return self._sdk

    def _u(self, key="", extra=""):
        k = "/" + urllib.parse.quote(key) if key else ""
        return f"{self.container_url}{k}?{extra + '&' if extra else ''}{self.token}"

    def test(self):
        if not self.sas:
            self.sdk.get_container_properties()
            return {"ok": True, "detail": "container reachable (SDK)"}
        _check(self.c.s.get(self._u(extra="restype=container&comp=list&maxresults=1"),
                            headers={"x-ms-version": self.VERSION}, timeout=30), "Azure container list")
        return {"ok": True, "detail": f"container {self.container_url.rsplit('/', 1)[-1]} reachable"}

    def put(self, key, path):
        if not self.sas:
            with open(path, "rb") as fh:
                self.sdk.upload_blob(key, fh, overwrite=True)
            return
        size = Path(path).stat().st_size
        if size > 4900 * 1024 ** 2:
            raise CloudError(f"{key}: single-request Azure upload limit is ~5 GB")
        with open(path, "rb") as fh:
            _check(self.c.s.put(self._u(key), data=fh, timeout=3600,
                                headers={"x-ms-blob-type": "BlockBlob", "x-ms-version": self.VERSION,
                                         "Content-Length": str(size)}), f"Azure upload {key}")

    def get(self, key, dest):
        if not self.sas:
            dest = Path(dest)
            dest.parent.mkdir(parents=True, exist_ok=True)
            with open(dest, "wb") as fh:
                self.sdk.download_blob(key).readinto(fh)
            return dest
        r = _check(self.c.s.get(self._u(key), headers={"x-ms-version": self.VERSION}, stream=True, timeout=3600),
                   f"Azure download {key}")
        return _save_stream(r, dest)

    def list(self, prefix=""):
        if not self.sas:
            return [{"key": b.name, "size": b.size} for b in self.sdk.list_blobs(name_starts_with=prefix)]
        out, marker = [], ""
        while True:
            extra = "restype=container&comp=list&prefix=" + urllib.parse.quote(prefix) + \
                    (f"&marker={urllib.parse.quote(marker)}" if marker else "")
            r = _check(self.c.s.get(self._u(extra=extra), headers={"x-ms-version": self.VERSION}, timeout=60),
                       "Azure list")
            root = ET.fromstring(r.content)
            for b in root.iter("Blob"):
                out.append({"key": b.findtext("Name"), "size": int(b.findtext("Properties/Content-Length") or 0)})
            marker = root.findtext("NextMarker") or ""
            if not marker:
                return out


# =============================================================== Supabase (Storage + PostgREST + pgvector)
class SupabaseConnector(Connector):
    label = "Supabase"
    blobs = records = vectors = True

    def __init__(self, ctx):
        super().__init__(ctx)
        if ctx.get("connection_string") and not ctx.get("url"):
            self.pg = PostgresConnector(Ctx({"url": ctx.get("connection_string")}, session=ctx.s))
            self.blobs = False
        else:
            self.pg = None
            self.url, self.key = ctx.need("url", "service_key")
            self.url = self.url.rstrip("/")
            self.bucket = ctx.get("bucket") or "lumiai"

    def h(self, extra=None):
        return {"apikey": self.key, "Authorization": f"Bearer {self.key}", **(extra or {})}

    def test(self):
        if self.pg:
            return self.pg.test()
        r = _check(self.c.s.get(f"{self.url}/storage/v1/bucket", headers=self.h(), timeout=30), "Supabase storage")
        names = [b.get("name") for b in _json(r) or []]
        t = self.c.s.get(f"{self.url}/rest/v1/lumi_records", params={"limit": 1}, headers=self.h(), timeout=30)
        tables = "tables ready" if t.status_code == 200 else "tables missing: run 'Set up new cloud DB' -> Supabase"
        return {"ok": True, "detail": f"buckets {names}; {tables}", "bucket_exists": self.bucket in names}

    def put(self, key, path):
        if self.pg:
            raise CloudError("file sync needs the project URL + service key (connection-string mode is DB-only)")
        size = Path(path).stat().st_size
        with open(path, "rb") as fh:
            r = self.c.s.post(f"{self.url}/storage/v1/object/{self.bucket}/{urllib.parse.quote(key)}", data=fh,
                              headers=self.h({"x-upsert": "true", "Content-Type": "application/octet-stream"}),
                              timeout=3600)
        if r.status_code == 413:
            raise CloudError(f"{key} ({size / 1e6:.0f} MB) exceeds this Supabase project's upload size limit "
                             "(50 MB on the free plan)")
        _check(r, f"Supabase upload {key}")

    def get(self, key, dest):
        r = _check(self.c.s.get(f"{self.url}/storage/v1/object/{self.bucket}/{urllib.parse.quote(key)}",
                                headers=self.h(), stream=True, timeout=3600), f"Supabase download {key}")
        return _save_stream(r, dest)

    def list(self, prefix=""):
        out = []
        todo = [prefix.rstrip("/")]
        while todo:
            folder = todo.pop()
            off = 0
            while True:
                r = _check(self.c.s.post(f"{self.url}/storage/v1/object/list/{self.bucket}", headers=self.h(),
                                         json={"prefix": folder, "limit": 1000, "offset": off}, timeout=60),
                           "Supabase list")
                items = _json(r) or []
                for it in items:
                    path = f"{folder}/{it['name']}" if folder else it["name"]
                    if it.get("id") is None:          # folder placeholder
                        todo.append(path)
                    else:
                        out.append({"key": path, "size": int((it.get("metadata") or {}).get("size") or 0)})
                if len(items) < 1000:
                    break
                off += 1000
        return out

    def upsert_records(self, kind, rows):
        if self.pg:
            return self.pg.upsert_records(kind, rows)
        body = [{"kind": kind, "id": str(r["id"]), "data": r} for r in rows]
        _check(self.c.s.post(f"{self.url}/rest/v1/lumi_records", params={"on_conflict": "kind,id"}, json=body,
                             headers=self.h({"Prefer": "resolution=merge-duplicates,return=minimal"}), timeout=60),
               "Supabase records upsert (run Set up if the table is missing)")
        return len(rows)

    def list_records(self, kind):
        if self.pg:
            return self.pg.list_records(kind)
        r = _check(self.c.s.get(f"{self.url}/rest/v1/lumi_records", params={"kind": f"eq.{kind}", "select": "data"},
                                headers=self.h(), timeout=60), "Supabase records")
        return [x["data"] for x in _json(r) or []]

    def upsert_vectors(self, points, dim):
        if self.pg:
            return self.pg.upsert_vectors(points, dim)
        for i in range(0, len(points), 200):
            body = [{"id": p["id"], "embedding": "[" + ",".join(f"{x:.6g}" for x in p["vector"]) + "]",
                     "content": p["text"], "meta": p.get("meta") or {}} for p in points[i:i + 200]]
            _check(self.c.s.post(f"{self.url}/rest/v1/lumi_vectors", params={"on_conflict": "id"}, json=body,
                                 headers=self.h({"Prefer": "resolution=merge-duplicates,return=minimal"}), timeout=120),
                   "Supabase vectors upsert (run Set up if the table is missing)")
        return len(points)


# =============================================================== Postgres (Neon / any) and MongoDB
def schema_sql(dim: int | None, vector: bool = True) -> list[str]:
    out = ["CREATE TABLE IF NOT EXISTS lumi_records (kind text NOT NULL, id text NOT NULL, data jsonb NOT NULL, "
           "updated timestamptz NOT NULL DEFAULT now(), PRIMARY KEY (kind, id))"]
    if dim:
        col = f"vector({int(dim)})" if vector else "double precision[]"
        out.append(f"CREATE TABLE IF NOT EXISTS lumi_vectors (id text PRIMARY KEY, embedding {col} NOT NULL, "
                   "content text, meta jsonb, updated timestamptz NOT NULL DEFAULT now())")
    return out


class PostgresConnector(Connector):
    label = "PostgreSQL"
    records = vectors = True

    def __init__(self, ctx, connect=None):
        super().__init__(ctx)
        self.url = ctx.need("url")[0]
        self._connect = connect

    def conn(self):
        if self._connect:
            return self._connect(self.url)
        try:
            import psycopg
        except ImportError as e:
            raise CloudError("PostgreSQL needs psycopg (pip install \"psycopg[binary]\")") from e
        return psycopg.connect(self.url, connect_timeout=15)

    def test(self):
        with self.conn() as c:
            v = c.execute("select version()").fetchone()[0]
            ext = c.execute("select count(*) from pg_available_extensions where name='vector'").fetchone()[0]
        return {"ok": True, "detail": f"{v.split(',')[0]}; pgvector {'available' if ext else 'not available'}"}

    def _ensure(self, c, dim=None):
        has_vec = False
        if dim:
            try:
                c.execute("CREATE EXTENSION IF NOT EXISTS vector")
                has_vec = True
            except Exception:
                c.rollback()
        for q in schema_sql(dim, has_vec):
            c.execute(q)
        return has_vec

    def upsert_records(self, kind, rows):
        with self.conn() as c:
            self._ensure(c)
            for r in rows:
                c.execute("INSERT INTO lumi_records(kind,id,data,updated) VALUES (%s,%s,%s,now()) "
                          "ON CONFLICT (kind,id) DO UPDATE SET data=EXCLUDED.data, updated=now()",
                          (kind, str(r["id"]), json.dumps(r, ensure_ascii=False, default=str)))
        return len(rows)

    def list_records(self, kind):
        with self.conn() as c:
            self._ensure(c)
            return [x[0] if isinstance(x[0], dict) else json.loads(x[0])
                    for x in c.execute("SELECT data FROM lumi_records WHERE kind=%s", (kind,)).fetchall()]

    def upsert_vectors(self, points, dim):
        with self.conn() as c:
            vec = self._ensure(c, dim)
            for p in points:
                emb = "[" + ",".join(f"{x:.6g}" for x in p["vector"]) + "]" if vec else list(p["vector"])
                c.execute("INSERT INTO lumi_vectors(id,embedding,content,meta) VALUES (%s,%s,%s,%s) ON CONFLICT (id) "
                          "DO UPDATE SET embedding=EXCLUDED.embedding, content=EXCLUDED.content, meta=EXCLUDED.meta",
                          (p["id"], emb, p["text"], json.dumps(p.get("meta") or {})))
        return len(points)


class MongoConnector(Connector):
    label = "MongoDB Atlas"
    records = vectors = True

    def __init__(self, ctx, client=None):
        super().__init__(ctx)
        self.cs = ctx.need("connection_string")[0]
        self.dbname = ctx.get("database") or "lumiai"
        self._client = client

    @property
    def db(self):
        if self._client is None:
            try:
                import pymongo
            except ImportError as e:
                raise CloudError("MongoDB needs pymongo (pip install pymongo)") from e
            self._client = pymongo.MongoClient(self.cs, serverSelectionTimeoutMS=15000)
        return self._client[self.dbname]

    def test(self):
        self.db.command("ping")
        return {"ok": True, "detail": f"database {self.dbname} reachable"}

    def upsert_records(self, kind, rows):
        col = self.db[f"lumi_{kind}"]
        for r in rows:
            col.replace_one({"_id": str(r["id"])}, {**r, "_id": str(r["id"])}, upsert=True)
        return len(rows)

    def list_records(self, kind):
        return [{k: v for k, v in d.items() if k != "_id"} for d in self.db[f"lumi_{kind}"].find({})]

    def upsert_vectors(self, points, dim):
        col = self.db["lumi_vectors"]
        for p in points:
            col.replace_one({"_id": p["id"]}, {"_id": p["id"], "embedding": list(p["vector"]), "content": p["text"],
                                               "meta": p.get("meta") or {}, "dim": dim}, upsert=True)
        return len(points)


# =============================================================== vector DBs
class PineconeConnector(Connector):
    label = "Pinecone"
    vectors = True
    CONTROL = "https://api.pinecone.io"
    VERSION = "2025-04"

    def __init__(self, ctx):
        super().__init__(ctx)
        self.key = ctx.need("api_key")[0]
        self.index = ctx.get("index") or "lumiai-rag"

    def h(self):
        return {"Api-Key": self.key, "X-Pinecone-API-Version": self.VERSION}

    def test(self):
        d = _json(_check(self.c.s.get(f"{self.CONTROL}/indexes", headers=self.h(), timeout=30), "Pinecone"))
        names = [i.get("name") for i in d.get("indexes", [])]
        return {"ok": True, "detail": f"indexes {names}" + ("" if self.index in names else
                                                            f"; '{self.index}' will be created on first sync")}

    def host(self, dim, wait=120):
        r = self.c.s.get(f"{self.CONTROL}/indexes/{self.index}", headers=self.h(), timeout=30)
        if r.status_code == 404:
            _check(self.c.s.post(f"{self.CONTROL}/indexes", headers=self.h(), timeout=30, json={
                "name": self.index, "dimension": int(dim), "metric": "cosine",
                "spec": {"serverless": {"cloud": self.c.get("cloud") or "aws",
                                        "region": self.c.get("region") or "us-east-1"}}}), "Pinecone create index")
            t0 = time.time()
            while True:
                r = self.c.s.get(f"{self.CONTROL}/indexes/{self.index}", headers=self.h(), timeout=30)
                d = _json(r)
                if r.status_code == 200 and (d.get("status") or {}).get("ready"):
                    break
                if time.time() - t0 > wait:
                    raise CloudError("Pinecone index did not become ready in time; sync again in a minute")
                time.sleep(3)
        d = _json(_check(r, "Pinecone describe index"))
        if int(d.get("dimension") or dim) != int(dim):
            raise CloudError(f"Pinecone index {self.index} has dimension {d.get('dimension')}, RAG vectors are {dim}")
        return d["host"]

    def upsert_vectors(self, points, dim):
        host = self.host(dim)
        for i in range(0, len(points), 100):
            vecs = [{"id": p["id"], "values": list(p["vector"]),
                     "metadata": {"text": p["text"][:2000], **{k: str(v)[:200] for k, v in (p.get("meta") or {}).items()}}}
                    for p in points[i:i + 100]]
            _check(self.c.s.post(f"https://{host}/vectors/upsert", headers=self.h(), timeout=60,
                                 json={"vectors": vecs, "namespace": "lumiai"}), "Pinecone upsert")
        return len(points)


class QdrantConnector(Connector):
    label = "Qdrant"
    vectors = True

    def __init__(self, ctx):
        super().__init__(ctx)
        self.url = ctx.need("url")[0].rstrip("/")
        self.collection = ctx.get("collection") or "lumiai_rag"

    def h(self):
        return {"api-key": self.c.get("api_key", "")}

    def test(self):
        d = _json(_check(self.c.s.get(f"{self.url}/collections", headers=self.h(), timeout=30), "Qdrant"))
        names = [c["name"] for c in (d.get("result") or {}).get("collections", [])]
        return {"ok": True, "detail": f"collections {names}"}

    def upsert_vectors(self, points, dim):
        r = self.c.s.get(f"{self.url}/collections/{self.collection}", headers=self.h(), timeout=30)
        if r.status_code == 404:
            _check(self.c.s.put(f"{self.url}/collections/{self.collection}", headers=self.h(), timeout=60,
                                json={"vectors": {"size": int(dim), "distance": "Cosine"}}), "Qdrant create collection")
        for i in range(0, len(points), 256):
            pts = [{"id": point_uuid(p["id"]), "vector": list(p["vector"]),
                    "payload": {"chunk_id": p["id"], "text": p["text"], **(p.get("meta") or {})}}
                   for p in points[i:i + 256]]
            _check(self.c.s.put(f"{self.url}/collections/{self.collection}/points", params={"wait": "true"},
                                headers=self.h(), json={"points": pts}, timeout=120), "Qdrant upsert")
        return len(points)


class WeaviateConnector(Connector):
    label = "Weaviate"
    vectors = True

    def __init__(self, ctx):
        super().__init__(ctx)
        self.url = ctx.need("url")[0].rstrip("/")
        self.cls = ctx.get("class_name") or "LumiRag"

    def h(self):
        return {"Authorization": f"Bearer {self.c.get('api_key', '')}"}

    def test(self):
        d = _json(_check(self.c.s.get(f"{self.url}/v1/meta", headers=self.h(), timeout=30), "Weaviate"))
        return {"ok": True, "detail": f"Weaviate {d.get('version', '?')}"}

    def upsert_vectors(self, points, dim):
        r = self.c.s.get(f"{self.url}/v1/schema/{self.cls}", headers=self.h(), timeout=30)
        if r.status_code == 404:
            _check(self.c.s.post(f"{self.url}/v1/schema", headers=self.h(), timeout=60, json={
                "class": self.cls, "vectorizer": "none",
                "properties": [{"name": "text", "dataType": ["text"]}, {"name": "chunk_id", "dataType": ["text"]},
                               {"name": "meta", "dataType": ["text"]}]}), "Weaviate create collection")
        for i in range(0, len(points), 100):
            objs = [{"class": self.cls, "id": point_uuid(p["id"]), "vector": list(p["vector"]),
                     "properties": {"text": p["text"], "chunk_id": p["id"], "meta": json.dumps(p.get("meta") or {})}}
                    for p in points[i:i + 100]]
            d = _check(self.c.s.post(f"{self.url}/v1/batch/objects", headers=self.h(), json={"objects": objs},
                                     timeout=120), "Weaviate batch")
            errs = [o for o in (_json(d) or []) if isinstance(o, dict) and (o.get("result") or {}).get("errors")]
            if errs:
                raise CloudError(f"Weaviate rejected {len(errs)} objects")
        return len(points)


# =============================================================== Hugging Face Hub
class HFConnector(Connector):
    """Datasets -> a private dataset repo, Lumi models -> a private model repo (created on first sync)."""
    label = "Hugging Face Hub"
    blobs = True

    def __init__(self, ctx, api=None):
        super().__init__(ctx)
        self._api = api
        self._token = ctx.get("token")

    @property
    def token(self):
        return self._token or self.c.bearer()

    @property
    def api(self):
        if self._api is None:
            from huggingface_hub import HfApi
            self._api = HfApi(token=self.token)
        return self._api

    def user(self):
        return self.api.whoami(token=self.token)["name"]

    def repo_for(self, key: str) -> tuple[str, str]:
        if key.startswith("models/"):
            return self.c.get("model_repo") or f"{self.user()}/lumiai-models", "model"
        return self.c.get("dataset_repo") or f"{self.user()}/lumiai-data", "dataset"

    def test(self):
        return {"ok": True, "detail": f"signed in as {self.user()}"}

    def put_many(self, items, progress=None):
        from huggingface_hub import CommitOperationAdd
        groups: dict[tuple, list] = {}
        for k, p in items:
            groups.setdefault(self.repo_for(k), []).append(CommitOperationAdd(path_in_repo=k, path_or_fileobj=str(p)))
        done = 0
        for (repo, rtype), ops in groups.items():
            self.api.create_repo(repo, repo_type=rtype, private=True, exist_ok=True, token=self.token)
            for i in range(0, len(ops), 500):
                self.api.create_commit(repo, operations=ops[i:i + 500], repo_type=rtype, token=self.token,
                                       commit_message=f"LumiAI sync ({len(ops[i:i + 500])} files)")
                done += len(ops[i:i + 500])
                if progress:
                    progress(done)
        return done

    def put(self, key, path):
        self.put_many([(key, path)])

    def get(self, key, dest):
        from huggingface_hub import hf_hub_download
        repo, rtype = self.repo_for(key)
        p = hf_hub_download(repo, key, repo_type=rtype, token=self.token)
        dest = Path(dest)
        dest.parent.mkdir(parents=True, exist_ok=True)
        import shutil
        shutil.copyfile(p, dest)
        return dest

    def list(self, prefix=""):
        repo, rtype = self.repo_for(prefix or "datasets/")
        try:
            files = self.api.list_repo_files(repo, repo_type=rtype, token=self.token)
        except Exception as e:
            if "404" in str(e) or "RepositoryNotFound" in type(e).__name__:
                return []
            raise
        return [{"key": f, "size": 0} for f in files if f.startswith(prefix)]


# =============================================================== Dropbox
class DropboxConnector(Connector):
    label = "Dropbox"
    blobs = True
    API = "https://api.dropboxapi.com/2"
    CONTENT = "https://content.dropboxapi.com/2"

    def __init__(self, ctx):
        super().__init__(ctx)
        self.folder = "/" + (ctx.get("folder") or "LumiAI").strip("/")

    def h(self, arg=None, ctype=None):
        h = {"Authorization": f"Bearer {self.c.get('access_token') or self.c.bearer()}"}
        if arg is not None:
            h["Dropbox-API-Arg"] = json.dumps(arg)
        if ctype:
            h["Content-Type"] = ctype
        return h

    def test(self):
        d = _json(_check(self.c.s.post(f"{self.API}/users/get_current_account", headers=self.h(), timeout=30),
                         "Dropbox"))
        return {"ok": True, "detail": f"Dropbox of {(d.get('email') or '?')}, folder {self.folder}"}

    def _p(self, key):
        return f"{self.folder}/{key}"

    def put(self, key, path):
        size = Path(path).stat().st_size
        oct_ = "application/octet-stream"
        with open(path, "rb") as fh:
            if size <= 140 * 1024 ** 2:
                _check(self.c.s.post(f"{self.CONTENT}/files/upload", data=fh, timeout=3600,
                                     headers=self.h({"path": self._p(key), "mode": "overwrite", "mute": True}, oct_)),
                       f"Dropbox upload {key}")
                return
            r = _check(self.c.s.post(f"{self.CONTENT}/files/upload_session/start", data=fh.read(CHUNK), timeout=3600,
                                     headers=self.h({"close": False}, oct_)), "Dropbox session start")
            sid, off = _json(r)["session_id"], CHUNK
            while size - off > CHUNK:
                _check(self.c.s.post(f"{self.CONTENT}/files/upload_session/append_v2", data=fh.read(CHUNK),
                                     timeout=3600, headers=self.h({"cursor": {"session_id": sid, "offset": off},
                                                                   "close": False}, oct_)), "Dropbox append")
                off += CHUNK
            _check(self.c.s.post(f"{self.CONTENT}/files/upload_session/finish", data=fh.read(), timeout=3600,
                                 headers=self.h({"cursor": {"session_id": sid, "offset": off},
                                                 "commit": {"path": self._p(key), "mode": "overwrite"}}, oct_)),
                   "Dropbox finish")

    def get(self, key, dest):
        r = _check(self.c.s.post(f"{self.CONTENT}/files/download", headers=self.h({"path": self._p(key)}),
                                 stream=True, timeout=3600), f"Dropbox download {key}")
        return _save_stream(r, dest)

    def list(self, prefix=""):
        r = self.c.s.post(f"{self.API}/files/list_folder", headers=self.h(ctype="application/json"), timeout=60,
                          json={"path": self.folder, "recursive": True})
        if r.status_code == 409:          # folder doesn't exist yet
            return []
        d = _json(_check(r, "Dropbox list"))
        out = []
        while True:
            for e in d.get("entries", []):
                if e.get(".tag") == "file":
                    k = e["path_display"][len(self.folder) + 1:]
                    if k.startswith(prefix):
                        out.append({"key": k, "size": e.get("size", 0)})
            if not d.get("has_more"):
                return out
            d = _json(_check(self.c.s.post(f"{self.API}/files/list_folder/continue", timeout=60,
                                           headers=self.h(ctype="application/json"), json={"cursor": d["cursor"]}),
                             "Dropbox list"))


def _save_stream(r, dest) -> Path:
    dest = Path(dest)
    dest.parent.mkdir(parents=True, exist_ok=True)
    tmp = dest.with_suffix(dest.suffix + ".part")
    with open(tmp, "wb") as fh:
        if hasattr(r, "iter_content"):
            for ch in r.iter_content(1 << 20):
                if ch:
                    fh.write(ch)
        else:
            fh.write(r.content)
    tmp.replace(dest)
    return dest


def build(provider_id: str, ctx: Ctx, **kw) -> Connector:
    from .providers import provider
    p = provider(provider_id)
    if p.connector == "custom":
        if (ctx.get("type") or ("postgres" if ctx.get("url") and not ctx.get("bucket") else "s3")) == "postgres":
            return PostgresConnector(ctx, **kw)
        return S3Connector(ctx, **kw)
    if p.id == "b2" and not ctx.get("endpoint") and ctx.get("region"):
        return S3Connector(ctx, endpoint=f"https://s3.{ctx.get('region')}.backblazeb2.com", **kw)
    return {"s3": S3Connector, "dynamodb": DynamoConnector, "gcs": GCSConnector, "firestore": FirestoreConnector,
            "bigquery": BigQueryConnector, "gdrive": DriveConnector, "firebase": FirebaseConnector,
            "azure": AzureConnector, "supabase": SupabaseConnector, "postgres": PostgresConnector,
            "mongodb": MongoConnector, "pinecone": PineconeConnector, "qdrant": QdrantConnector,
            "weaviate": WeaviateConnector, "hf": HFConnector, "dropbox": DropboxConnector}[p.connector](ctx, **kw)
