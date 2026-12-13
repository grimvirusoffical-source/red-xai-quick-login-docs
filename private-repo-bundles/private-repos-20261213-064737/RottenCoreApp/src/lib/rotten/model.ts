export type Host = "mac" | "windows" | "linux" | "ios" | "android";
export type Target = "macos" | "ios" | "android" | "windows" | "linux";
export type Role = "owner" | "developer";

export const OWNER_EMAILS = [
  "support@infected-nation.com",
  "grimvirusoffical@gmail.com",
] as const;

export const OWNER_SEAL = "red-xai-owner-lifetime";
export const CARRIER_KEY = "rotten-core-installer";

export const HOST_LABEL: Record<Host, string> = {
  mac: "Mac",
  windows: "Windows",
  linux: "Linux",
  ios: "iOS",
  android: "Android",
};

export const TARGET_LABEL: Record<Target, string> = {
  macos: "Mac",
  ios: "iOS",
  android: "Android",
  windows: "Windows",
  linux: "Linux",
};

/** What this device is allowed to sign. Phones install only. */
export const SIGN_MATRIX: Record<Host, Target[]> = {
  mac: ["macos", "ios", "android", "windows", "linux"],
  windows: ["windows", "macos", "ios", "linux", "android"],
  linux: ["linux", "windows", "android", "macos"],
  ios: [],
  android: [],
};

export type CatalogApp = {
  appId: string;
  name: string;
  version: string;
  kind: string;
};

export const CATALOG: CatalogApp[] = [
  { appId: "com.redx.app", name: "RedX", version: "0.4.3", kind: "dmg" },
  { appId: "com.redx.quicklaunch", name: "QuickLaunch", version: "1.1.0", kind: "app" },
  { appId: "com.redx.gendragoon", name: "Gendragoon", version: "0.9.2", kind: "zip" },
  { appId: "org.rottenapple.store", name: "Rotten Apple", version: "2.0.1", kind: "dmg" },
  { appId: "app.sideload.sample", name: "SideTool", version: "3.0.0", kind: "apk" },
];

export type Session = {
  email: string;
  role: Role;
  idVerified: boolean;
  signedInAt: string;
};

export type CertRecord = {
  certId: string;
  pubkey: string;
  privateEnc: string;
  issued: string;
  issuer: string;
  ownerEmails: string[];
  idVerified: boolean;
  randomized: true;
};

export type SignatureRecord = {
  sigId: string;
  appId: string;
  name: string;
  version: string;
  certId: string;
  pubkey: string;
  hash: string;
  sig: string;
  nonce: string;
  prevSigId: string | null;
  target: Target;
  launcherRequired: boolean;
  carrier: string;
  officialSigned: boolean;
  createdAt: string;
  host: Host;
  signer: string;
};

export type InstalledApp = {
  appId: string;
  name: string;
  version: string;
  trusted: boolean;
  source: string;
  installedAt: string;
  sigId: string | null;
};

export type AgentLog = { id: string; at: string; text: string };

export function isOwnerEmail(email: string): boolean {
  const folded = email.trim().toLowerCase();
  return OWNER_EMAILS.some((e) => e === folded);
}

export function detectHost(ua: string): Host {
  if (/android/i.test(ua)) return "android";
  if (/iphone|ipad|ipod/i.test(ua)) return "ios";
  if (/mac os x|macintosh/i.test(ua)) return "mac";
  if (/windows/i.test(ua)) return "windows";
  return "linux";
}

export function bumpVersion(version: string): string {
  const m = version.match(/^(\d+)\.(\d+)\.(\d+)/);
  if (!m) return `${version}.1`;
  return `${m[1]}.${m[2]}.${Number(m[3]) + 1}`;
}

export function canSign(host: Host, target: Target, role: Role, launcherInstalled: boolean, withLauncher: boolean) {
  if (SIGN_MATRIX[host].length === 0) {
    return { ok: false, reason: `${HOST_LABEL[host]} installs signed apps. Signing runs on Mac, Windows, or Linux.` };
  }
  if (!SIGN_MATRIX[host].includes(target)) {
    return { ok: false, reason: `${HOST_LABEL[host]} cannot sign ${TARGET_LABEL[target]} apps.` };
  }
  if (role === "developer") {
    if (!launcherInstalled) {
      return { ok: false, reason: "Developers must have the Poison Apple launcher installed." };
    }
    if (!withLauncher) {
      return { ok: false, reason: "Only an owner can sign without the launcher." };
    }
  }
  if (role === "owner" && withLauncher && !launcherInstalled) {
    return { ok: false, reason: "Launcher is not installed on this device. Sign without it, or install Poison Apple." };
  }
  return { ok: true, reason: "" };
}
