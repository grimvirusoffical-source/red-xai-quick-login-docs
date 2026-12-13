"""Catalogue of Data & Cloud providers: auth kinds, form fields (secret fields go to the OS keychain) and what each
one can sync. 'manual' is the 'Manual API token / connection string' option every provider has."""
from __future__ import annotations

from dataclasses import asdict, dataclass, field


@dataclass(frozen=True)
class F:
    key: str
    label: str
    secret: bool = False
    required: bool = True
    placeholder: str = ""
    help: str = ""
    kind: str = "text"          # text | password | textarea | select
    options: tuple = ()


@dataclass(frozen=True)
class Provider:
    id: str
    label: str
    category: str               # storage | database | vector | hub
    connector: str
    stores: tuple               # datasets / models / vectors (blobs) or records (metadata rows)
    fields: tuple = ()          # key/URL form
    manual: tuple = ()          # manual token / connection string form
    oauth: str = ""             # google | dropbox | hf
    oauth_fields: tuple = ()    # non-secret settings used with OAuth (bucket, project, ...)
    docs: str = ""
    notes: str = ""
    setup: str = ""             # guided "Set up new cloud DB" flow id

    def to_dict(self) -> dict:
        d = asdict(self)
        for k in ("fields", "manual", "oauth_fields"):
            d[k] = [asdict(x) for x in getattr(self, k)]
        d["auth_modes"] = (["oauth"] if self.oauth else []) + (["form"] if self.fields else []) + ["manual"]
        return d

    def all_fields(self, mode: str) -> tuple:
        return {"oauth": self.oauth_fields, "form": self.fields, "manual": self.manual}[mode]


def _pw(key, label, **kw):
    return F(key, label, secret=True, kind="password", **kw)


G_TOKEN = (_pw("access_token", "OAuth access token", required=False,
               help="e.g. `gcloud auth print-access-token` (expires after ~1 hour)"),
           F("service_account_json", "Service account key JSON", secret=True, required=False, kind="textarea",
             help="needs the google-auth package; preferred for unattended sync"))
S3_CONN = (_pw("connection_string", "Connection string",
               placeholder="s3://ACCESS_KEY:SECRET_KEY@bucket/prefix?region=us-east-1&endpoint=https://..."),)
AWS = (F("bucket", "Bucket"), F("region", "Region", placeholder="us-east-1"), F("access_key_id", "Access key ID"),
       _pw("secret_access_key", "Secret access key"), F("prefix", "Prefix", required=False, placeholder="lumiai/"))

PROVIDERS: dict[str, Provider] = {p.id: p for p in [
    Provider("gcs", "Google Cloud Storage", "storage", "gcs", ("datasets", "models", "vectors"),
             oauth="google", oauth_fields=(F("project", "GCP project ID", required=False), F("bucket", "Bucket")),
             manual=(F("bucket", "Bucket"),) + G_TOKEN, setup="gcp",
             docs="https://cloud.google.com/storage/docs/creating-buckets"),
    Provider("bigquery", "BigQuery", "database", "bigquery", ("records",),
             oauth="google", oauth_fields=(F("project", "GCP project ID"), F("dataset", "Dataset", placeholder="lumiai")),
             manual=(F("project", "GCP project ID"), F("dataset", "Dataset")) + G_TOKEN,
             notes="Stores dataset manifests, model-version metadata and compare metrics as rows (not files)."),
    Provider("firestore", "Firestore", "database", "firestore", ("records",),
             oauth="google", oauth_fields=(F("project", "GCP project ID"), F("database", "Database", required=False,
                                                                            placeholder="(default)")),
             manual=(F("project", "GCP project ID"),) + G_TOKEN, setup="gcp",
             notes="Metadata rows only; pair it with a storage bucket for files."),
    Provider("s3", "AWS S3", "storage", "s3", ("datasets", "models", "vectors"), fields=AWS, manual=S3_CONN,
             docs="https://docs.aws.amazon.com/AmazonS3/latest/userguide/create-bucket-overview.html"),
    Provider("dynamodb", "AWS DynamoDB", "database", "dynamodb", ("records",),
             fields=(F("table", "Table", placeholder="lumiai"), F("region", "Region", placeholder="us-east-1"),
                     F("access_key_id", "Access key ID"), _pw("secret_access_key", "Secret access key")),
             manual=(_pw("connection_string", "Connection string",
                         placeholder="dynamodb://ACCESS_KEY:SECRET_KEY@table?region=us-east-1"),),
             notes="Metadata rows only (400 KB item limit); table is created on first sync if missing."),
    Provider("azure", "Azure Blob Storage", "storage", "azure", ("datasets", "models", "vectors"),
             fields=(_pw("sas_url", "Container SAS URL", placeholder="https://acct.blob.core.windows.net/lumiai?sv=..."),),
             manual=(_pw("connection_string", "Connection string", help="needs azure-storage-blob"),
                     F("container", "Container")),
             docs="https://learn.microsoft.com/azure/storage/common/storage-sas-overview"),
    Provider("r2", "Cloudflare R2", "storage", "s3", ("datasets", "models", "vectors"),
             fields=(F("account_id", "Account ID"), F("bucket", "Bucket"), F("access_key_id", "Access key ID"),
                     _pw("secret_access_key", "Secret access key"), F("prefix", "Prefix", required=False)),
             manual=S3_CONN, docs="https://developers.cloudflare.com/r2/api/s3/tokens/"),
    Provider("b2", "Backblaze B2", "storage", "s3", ("datasets", "models", "vectors"),
             fields=(F("bucket", "Bucket"), F("region", "Region", placeholder="us-west-004"),
                     F("access_key_id", "Key ID"), _pw("secret_access_key", "Application key"),
                     F("prefix", "Prefix", required=False)),
             manual=S3_CONN, docs="https://www.backblaze.com/docs/cloud-storage-s3-compatible-api"),
    Provider("supabase", "Supabase", "database", "supabase", ("datasets", "models", "vectors", "records"),
             fields=(F("url", "Project URL", placeholder="https://abcd.supabase.co"),
                     _pw("service_key", "Service-role key"), F("bucket", "Storage bucket", placeholder="lumiai")),
             manual=(_pw("connection_string", "Postgres connection string",
                         placeholder="postgresql://postgres:...@db.abcd.supabase.co:5432/postgres"),),
             setup="supabase", notes="Files in Supabase Storage, metadata in Postgres, vectors in pgvector."),
    Provider("firebase", "Firebase", "storage", "firebase", ("datasets", "models", "vectors", "records"),
             oauth="google", oauth_fields=(F("project", "Firebase project ID"),
                                           F("bucket", "Storage bucket", required=False,
                                             placeholder="<project>.firebasestorage.app")),
             manual=(F("project", "Firebase project ID"), F("bucket", "Storage bucket")) + G_TOKEN,
             notes="Firebase Storage (a GCS bucket) for files + Firestore for metadata."),
    Provider("mongodb", "MongoDB Atlas", "database", "mongodb", ("records", "vectors"),
             fields=(_pw("connection_string", "Connection string", placeholder="mongodb+srv://user:pass@cluster/..."),
                     F("database", "Database", placeholder="lumiai")),
             manual=(_pw("connection_string", "Connection string"),), notes="needs pymongo"),
    Provider("postgres", "PostgreSQL (Neon / any URL)", "database", "postgres", ("records", "vectors"),
             fields=(_pw("url", "Postgres URL", placeholder="postgresql://user:pass@ep-xyz.neon.tech/neondb?sslmode=require"),),
             manual=(_pw("url", "Postgres URL"),), notes="needs psycopg; uses pgvector when the extension exists"),
    Provider("pinecone", "Pinecone", "vector", "pinecone", ("vectors",),
             fields=(_pw("api_key", "API key"), F("index", "Index name", placeholder="lumiai-rag"),
                     F("cloud", "Serverless cloud", required=False, placeholder="aws"),
                     F("region", "Serverless region", required=False, placeholder="us-east-1")),
             manual=(_pw("api_key", "API key"), F("index", "Index name"))),
    Provider("qdrant", "Qdrant Cloud", "vector", "qdrant", ("vectors",),
             fields=(F("url", "Cluster URL", placeholder="https://xyz.cloud.qdrant.io:6333"), _pw("api_key", "API key"),
                     F("collection", "Collection", required=False, placeholder="lumiai_rag")),
             manual=(F("url", "Cluster URL"), _pw("api_key", "API key"))),
    Provider("weaviate", "Weaviate", "vector", "weaviate", ("vectors",),
             fields=(F("url", "Cluster URL", placeholder="https://xyz.weaviate.cloud"), _pw("api_key", "API key"),
                     F("class_name", "Collection", required=False, placeholder="LumiRag")),
             manual=(F("url", "Cluster URL"), _pw("api_key", "API key"))),
    Provider("hf", "Hugging Face Hub", "hub", "hf", ("datasets", "models"),
             oauth="hf", oauth_fields=(F("dataset_repo", "Dataset repo", required=False, placeholder="you/lumiai-data"),
                                       F("model_repo", "Model repo", required=False, placeholder="you/lumiai-models")),
             manual=(_pw("token", "Access token (write)", placeholder="hf_..."),
                     F("dataset_repo", "Dataset repo", required=False), F("model_repo", "Model repo", required=False)),
             notes="Repos are created private on first sync."),
    Provider("dropbox", "Dropbox", "storage", "dropbox", ("datasets", "models", "vectors"),
             oauth="dropbox", oauth_fields=(F("folder", "Folder", required=False, placeholder="/LumiAI"),),
             manual=(_pw("access_token", "Access token"), F("folder", "Folder", required=False))),
    Provider("gdrive", "Google Drive", "storage", "gdrive", ("datasets", "models", "vectors"),
             oauth="google", oauth_fields=(F("folder", "Folder name", required=False, placeholder="LumiAI"),),
             manual=(F("folder", "Folder name", required=False),) + G_TOKEN),
    Provider("custom", "Custom (S3-compatible or Postgres URL)", "storage", "custom",
             ("datasets", "models", "vectors", "records"),
             fields=(F("type", "Type", kind="select", options=("s3", "postgres")),
                     F("endpoint", "S3 endpoint URL", required=False, placeholder="https://minio.local:9000"),
                     F("bucket", "Bucket", required=False), F("region", "Region", required=False),
                     F("access_key_id", "Access key ID", required=False),
                     _pw("secret_access_key", "Secret access key", required=False),
                     _pw("url", "Postgres URL", required=False)),
             manual=S3_CONN + (_pw("url", "Postgres URL", required=False),)),
]}

OAUTH = {
    "google": {"label": "Google", "auth_url": "https://accounts.google.com/o/oauth2/v2/auth",
               "token_url": "https://oauth2.googleapis.com/token",
               "scopes": {"gcs": "https://www.googleapis.com/auth/devstorage.read_write",
                          "bigquery": "https://www.googleapis.com/auth/bigquery",
                          "firestore": "https://www.googleapis.com/auth/datastore",
                          "firebase": "https://www.googleapis.com/auth/devstorage.read_write "
                                      "https://www.googleapis.com/auth/datastore",
                          "gdrive": "https://www.googleapis.com/auth/drive.file",
                          "setup": "https://www.googleapis.com/auth/cloud-platform"},
               "extra": {"access_type": "offline", "prompt": "consent"},
               "client_help": "Google Cloud console -> APIs & Services -> Credentials -> OAuth client ID -> "
                              "'Desktop app'. Paste its client ID and client secret (Google requires both for desktop "
                              "apps; the secret is not confidential for installed apps)."},
    "dropbox": {"label": "Dropbox", "auth_url": "https://www.dropbox.com/oauth2/authorize",
                "token_url": "https://api.dropboxapi.com/oauth2/token", "scopes": {},
                "extra": {"token_access_type": "offline"},
                "client_help": "dropbox.com/developers/apps -> Create app (Scoped, App folder) -> enable files.content."
                               "write/read -> add the redirect URI shown here -> paste the App key (PKCE, no secret)."},
    "hf": {"label": "Hugging Face", "auth_url": "https://huggingface.co/oauth/authorize",
           "token_url": "https://huggingface.co/oauth/token",
           "scopes": {"hf": "openid profile read-repos write-repos manage-repos"}, "extra": {},
           "client_help": "huggingface.co/settings/connected-applications -> Create OAuth app -> add the redirect "
                          "URI shown here -> paste the client ID (PKCE public app)."},
}


def provider(pid: str) -> Provider:
    if pid not in PROVIDERS:
        raise ValueError(f"unknown provider '{pid}'")
    return PROVIDERS[pid]


def catalog() -> list[dict]:
    out = []
    for p in PROVIDERS.values():
        d = p.to_dict()
        if p.oauth:
            o = OAUTH[p.oauth]
            d["oauth_info"] = {"label": o["label"], "client_help": o["client_help"]}
        out.append(d)
    return out
