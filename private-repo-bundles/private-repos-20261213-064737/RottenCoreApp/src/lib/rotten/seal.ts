import type { CertRecord, SignatureRecord, Target, Host } from "./model";
import { CARRIER_KEY, OWNER_SEAL } from "./model";

const ED = { name: "Ed25519" } as Algorithm;

function hex(bytes: Uint8Array): string {
  return [...bytes].map((b) => b.toString(16).padStart(2, "0")).join("");
}

function fromHex(value: string): Uint8Array<ArrayBuffer> {
  const out = new Uint8Array(value.length / 2);
  for (let i = 0; i < out.length; i++) out[i] = Number.parseInt(value.slice(i * 2, i * 2 + 2), 16);
  return out;
}

function b64(bytes: Uint8Array): string {
  let s = "";
  for (const b of bytes) s += String.fromCharCode(b);
  return btoa(s).replaceAll("+", "-").replaceAll("/", "_").replace(/=+$/, "");
}

function fromB64(value: string): Uint8Array<ArrayBuffer> {
  const pad = value.length % 4 === 0 ? "" : "=".repeat(4 - (value.length % 4));
  const bin = atob(value.replaceAll("-", "+").replaceAll("_", "/") + pad);
  const out = new Uint8Array(bin.length);
  for (let i = 0; i < bin.length; i++) out[i] = bin.charCodeAt(i);
  return out;
}

export function canonical(value: unknown): string {
  if (value === null || typeof value !== "object") return JSON.stringify(value);
  if (Array.isArray(value)) return `[${value.map((item) => canonical(item)).join(",")}]`;
  const obj = value as Record<string, unknown>;
  return `{${Object.keys(obj)
    .sort()
    .map((key) => `${JSON.stringify(key)}:${canonical(obj[key])}`)
    .join(",")}}`;
}

async function randomHex(bytes: number): Promise<string> {
  const buf = new Uint8Array(bytes);
  crypto.getRandomValues(buf);
  return hex(buf);
}

function asBuffer(bytes: Uint8Array): BufferSource {
  const copy = new Uint8Array(bytes.byteLength);
  copy.set(bytes);
  return copy;
}

async function derive(password: string, salt: Uint8Array): Promise<CryptoKey> {
  const base = await crypto.subtle.importKey("raw", new TextEncoder().encode(password), "PBKDF2", false, [
    "deriveKey",
  ]);
  return crypto.subtle.deriveKey(
    { name: "PBKDF2", salt: asBuffer(salt), iterations: 120_000, hash: "SHA-256" },
    base,
    { name: "AES-GCM", length: 256 },
    false,
    ["encrypt", "decrypt"],
  );
}

/** AES-GCM envelope. Stands in for redxai.encrypt_text — Red-SecretsXAI is not modified. */
export async function seal(data: Uint8Array, password: string): Promise<string> {
  const salt = crypto.getRandomValues(new Uint8Array(16));
  const iv = crypto.getRandomValues(new Uint8Array(12));
  const key = await derive(password, salt);
  const ct = new Uint8Array(await crypto.subtle.encrypt({ name: "AES-GCM", iv: asBuffer(iv) }, key, asBuffer(data)));
  return `RXAI2.${b64(salt)}.${b64(iv)}.${b64(ct)}`;
}

export async function openSeal(token: string, password: string): Promise<Uint8Array> {
  const parts = token.split(".");
  if (parts.length !== 4 || parts[0] !== "RXAI2") throw new Error("Not a red-X carrier");
  const salt = fromB64(parts[1] ?? "");
  const iv = fromB64(parts[2] ?? "");
  const ct = fromB64(parts[3] ?? "");
  const key = await derive(password, salt);
  const plain = await crypto.subtle.decrypt({ name: "AES-GCM", iv: asBuffer(iv) }, key, asBuffer(ct));
  return new Uint8Array(plain);
}

async function sha256Hex(text: string): Promise<string> {
  const buf = await crypto.subtle.digest("SHA-256", asBuffer(new TextEncoder().encode(text)));
  return hex(new Uint8Array(buf));
}

export async function createCert(opts: {
  kind: "owner" | "developer";
  email: string;
}): Promise<CertRecord> {
  const pair = (await crypto.subtle.generateKey(ED, true, ["sign", "verify"])) as CryptoKeyPair;
  const pub = new Uint8Array(await crypto.subtle.exportKey("raw", pair.publicKey));
  const priv = new Uint8Array(await crypto.subtle.exportKey("pkcs8", pair.privateKey));
  const stamp = await randomHex(8);
  const certId = opts.kind === "owner" ? `rcert_lifetime_owner_${stamp}` : `rcert_dev_${stamp}`;
  const password = opts.kind === "owner" ? OWNER_SEAL : opts.email.trim().toLowerCase();
  return {
    certId,
    pubkey: hex(pub),
    privateEnc: await seal(priv, password),
    issued: new Date().toISOString(),
    issuer: opts.kind === "owner" ? "red-x-accounts-owner" : "red-x-accounts-developer",
    ownerEmails:
      opts.kind === "owner"
        ? ["support@infected-nation.com", "grimvirusoffical@gmail.com"]
        : [opts.email.trim().toLowerCase()],
    idVerified: opts.kind === "owner",
    randomized: true,
  };
}

export async function issueSignature(opts: {
  cert: CertRecord;
  sealPassword: string;
  appId: string;
  name: string;
  version: string;
  target: Target;
  host: Host;
  signer: string;
  launcherRequired: boolean;
  officialSigned: boolean;
  prevSigId: string | null;
}): Promise<SignatureRecord> {
  const priv = await openSeal(opts.cert.privateEnc, opts.sealPassword);
  const key = await crypto.subtle.importKey("pkcs8", asBuffer(priv), ED, false, ["sign"]);
  const hash = await sha256Hex(`${opts.appId}\n${opts.version}\n${opts.target}`);
  const body = {
    type: "rotten_core_signed",
    sig_id: `rsig_${await randomHex(16)}`,
    app_id: opts.appId,
    version: opts.version,
    cert: {
      id: opts.cert.certId,
      pubkey: opts.cert.pubkey,
      issuer: opts.cert.issuer,
    },
    hash,
    nonce: await randomHex(16),
    prev_sig_id: opts.prevSigId,
    platforms: [opts.target],
    launcher_required: opts.launcherRequired,
    official_signed: opts.officialSigned,
  };
  const sigBytes = new Uint8Array(
    await crypto.subtle.sign(ED, key, asBuffer(new TextEncoder().encode(canonical(body)))),
  );
  const full = { ...body, sig: hex(sigBytes) };
  const carrier = await seal(new TextEncoder().encode(JSON.stringify(full)), CARRIER_KEY);
  return {
    sigId: body.sig_id,
    appId: opts.appId,
    name: opts.name,
    version: opts.version,
    certId: opts.cert.certId,
    pubkey: opts.cert.pubkey,
    hash,
    sig: hex(sigBytes),
    nonce: body.nonce,
    prevSigId: opts.prevSigId,
    target: opts.target,
    launcherRequired: opts.launcherRequired,
    carrier,
    officialSigned: opts.officialSigned,
    createdAt: new Date().toISOString(),
    host: opts.host,
    signer: opts.signer,
  };
}

export async function verifyCarrier(carrier: string, pubkeyHex: string): Promise<boolean> {
  const json = new TextDecoder().decode(await openSeal(carrier, CARRIER_KEY));
  const full = JSON.parse(json) as { sig: string } & Record<string, unknown>;
  const { sig, ...body } = full;
  const key = await crypto.subtle.importKey("raw", asBuffer(fromHex(pubkeyHex)), ED, false, ["verify"]);
  return crypto.subtle.verify(ED, key, asBuffer(fromHex(sig)), asBuffer(new TextEncoder().encode(canonical(body))));
}
