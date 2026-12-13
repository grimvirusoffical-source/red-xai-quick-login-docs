import { useEffect, useMemo, useState, type ReactNode } from "react";
import {
  BadgeCheck,
  Fingerprint,
  MonitorSmartphone,
  Package,
  PenLine,
  RefreshCw,
  Shield,
  Unplug,
} from "lucide-react";
import {
  CATALOG,
  HOST_LABEL,
  OWNER_EMAILS,
  OWNER_SEAL,
  SIGN_MATRIX,
  TARGET_LABEL,
  bumpVersion,
  canSign,
  detectHost,
  isOwnerEmail,
  type Host,
  type Target,
} from "@/lib/rotten/model";
import { createCert, issueSignature, verifyCarrier } from "@/lib/rotten/seal";
import { useRotten } from "@/lib/rotten/store";

type Tab = "agent" | "library" | "sign" | "updates" | "cert" | "device";

const TABS: { id: Tab; label: string; icon: typeof Shield }[] = [
  { id: "agent", label: "Agent", icon: Shield },
  { id: "library", label: "Library", icon: Package },
  { id: "sign", label: "Sign", icon: PenLine },
  { id: "updates", label: "Updates", icon: RefreshCw },
  { id: "cert", label: "Certificate", icon: Fingerprint },
  { id: "device", label: "Device", icon: MonitorSmartphone },
];

function formatElapsed(ms: number): string {
  const s = Math.max(0, Math.floor(ms / 1000));
  const h = Math.floor(s / 3600);
  const m = Math.floor((s % 3600) / 60);
  const sec = s % 60;
  if (h > 0) return `${h}h ${m}m`;
  if (m > 0) return `${m}m ${sec}s`;
  return `${sec}s`;
}

export function RottenApp() {
  const [hydrated, setHydrated] = useState(false);
  const [tab, setTab] = useState<Tab>("agent");
  const [detected, setDetected] = useState<Host>("linux");
  const [now, setNow] = useState(() => Date.now());

  const session = useRotten((s) => s.session);
  const hostOverride = useRotten((s) => s.hostOverride);
  const setSession = useRotten((s) => s.setSession);
  const agentStartedAt = useRotten((s) => s.agentStartedAt);

  useEffect(() => {
    void Promise.resolve(useRotten.persist.rehydrate()).then(() => setHydrated(true));
    setDetected(detectHost(navigator.userAgent));
  }, []);

  useEffect(() => {
    const id = window.setInterval(() => setNow(Date.now()), 1000);
    return () => window.clearInterval(id);
  }, []);

  const host = hostOverride ?? detected;

  if (!hydrated || !session) {
    return <Gate />;
  }

  return (
    <div className="flex h-dvh flex-col bg-char text-bone">
      <header className="flex items-center gap-3 border-b border-line px-3 py-2 sm:px-4">
        <Mark />
        <div className="min-w-0">
          <p className="truncate text-sm font-semibold tracking-tight">Rotten Core</p>
          <p className="truncate font-mono text-xs text-mute">
            {HOST_LABEL[host]} · {session.role === "owner" ? "Owner" : "Developer"}
          </p>
        </div>
        <div className="ml-auto flex items-center gap-2">
          {session.idVerified ? (
            <span className="hidden items-center gap-1 rounded-full bg-raise px-2 py-1 font-mono text-xs text-amber sm:inline-flex">
              <BadgeCheck className="size-3.5" aria-hidden="true" />
              ID verified
            </span>
          ) : null}
          <button
            type="button"
            className="min-h-11 rounded-md px-3 text-sm text-mute hover:bg-raise hover:text-bone"
            onClick={() => setSession(null)}
          >
            Sign out
          </button>
        </div>
      </header>

      <nav className="flex gap-1 overflow-x-auto border-b border-line px-2 py-1" aria-label="Sections">
        {TABS.map((item) => {
          const Icon = item.icon;
          const on = tab === item.id;
          return (
            <button
              key={item.id}
              type="button"
              aria-current={on ? "page" : undefined}
              className={
                "flex min-h-11 shrink-0 items-center gap-2 rounded-md px-3 text-sm " +
                (on ? "bg-raise text-bone" : "text-mute hover:bg-panel hover:text-bone")
              }
              onClick={() => setTab(item.id)}
            >
              <Icon className="size-4" aria-hidden="true" />
              {item.label}
            </button>
          );
        })}
      </nav>

      <main className="min-h-0 flex-1 overflow-y-auto">
        <div className="mx-auto flex w-full max-w-3xl flex-col gap-4 p-3 sm:p-5">
          {tab === "agent" ? <AgentPanel now={now} /> : null}
          {tab === "library" ? <LibraryPanel /> : null}
          {tab === "sign" ? <SignPanel host={host} /> : null}
          {tab === "updates" ? <UpdatesPanel host={host} /> : null}
          {tab === "cert" ? <CertPanel /> : null}
          {tab === "device" ? <DevicePanel host={host} detected={detected} /> : null}
        </div>
      </main>

      <footer className="flex items-center justify-between gap-3 border-t border-line px-3 py-2 font-mono text-xs text-mute sm:px-4">
        <span>Agent live · {formatElapsed(now - agentStartedAt)}</span>
        <span className="truncate">{session.email}</span>
      </footer>
    </div>
  );
}

function Mark() {
  return (
    <img
      src="/icon.png"
      alt=""
      width={36}
      height={36}
      className="size-9 shrink-0 rounded-md"
    />
  );
}

function Gate() {
  const [email, setEmail] = useState<string>(OWNER_EMAILS[0]);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const setSession = useRotten((s) => s.setSession);
  const setLifetime = useRotten((s) => s.setLifetime);
  const setDevCert = useRotten((s) => s.setDevCert);

  async function enter(raw: string) {
    const next = raw.trim().toLowerCase();
    if (!next.includes("@")) {
      setError("Use the email on the Red-XAI account.");
      return;
    }
    setBusy(true);
    setError("");
    try {
      const owner = isOwnerEmail(next);
      if (owner) {
        if (!useRotten.getState().lifetime) {
          setLifetime(await createCert({ kind: "owner", email: next }));
        }
      } else if (!useRotten.getState().devCerts[next]) {
        setDevCert(next, await createCert({ kind: "developer", email: next }));
      }
      setSession({
        email: next,
        role: owner ? "owner" : "developer",
        idVerified: owner,
        signedInAt: new Date().toISOString(),
      });
      useRotten.getState().pushLog(
        owner
          ? `Owner ${next} signed in. Lifetime certificate unlocked. ID verified.`
          : `Developer ${next} signed in. Poison Apple launcher is required to sign.`,
      );
    } catch (err) {
      setError(err instanceof Error ? err.message : "Sign-in failed");
    } finally {
      setBusy(false);
    }
  }

  return (
    <div className="flex h-dvh flex-col bg-char text-bone">
      <div className="mx-auto flex w-full max-w-md flex-1 flex-col justify-center gap-6 px-4 py-8">
        <div className="flex items-center gap-3">
          <Mark />
          <div>
            <h1 className="text-xl font-semibold tracking-tight">Rotten Core</h1>
            <p className="text-sm text-mute">Red-XAI Accounts</p>
          </div>
        </div>
        <p className="text-sm leading-relaxed text-mute">
          Owner accounts are already verified. Everyone else signs in as a developer and can sign only
          with the Poison Apple launcher installed.
        </p>
        <form
          className="flex flex-col gap-3"
          onSubmit={(e) => {
            e.preventDefault();
            void enter(email);
          }}
        >
          <label className="flex flex-col gap-1 text-sm">
            Account email
            <input
              className="min-h-11 rounded-md border border-line bg-panel px-3 font-mono text-sm text-bone outline-none focus:border-crimson"
              value={email}
              autoComplete="username"
              onChange={(e) => setEmail(e.target.value)}
            />
          </label>
          {error ? <p className="text-sm text-crimson">{error}</p> : null}
          <button
            type="submit"
            disabled={busy}
            className="min-h-11 rounded-md bg-crimson px-4 text-sm font-semibold text-bone disabled:opacity-40"
          >
            {busy ? "Checking account…" : "Continue"}
          </button>
        </form>
        <div className="flex flex-col gap-2">
          <p className="font-mono text-xs text-mute">Quick login</p>
          {OWNER_EMAILS.map((addr) => (
            <button
              key={addr}
              type="button"
              className="min-h-11 rounded-md border border-line bg-panel px-3 text-left font-mono text-xs text-bone hover:border-crimson"
              onClick={() => {
                setEmail(addr);
                void enter(addr);
              }}
            >
              {addr}
              <span className="mt-0.5 block text-amber">Owner · ID verified</span>
            </button>
          ))}
          <button
            type="button"
            className="min-h-11 rounded-md border border-line px-3 text-left font-mono text-xs text-mute hover:border-line hover:text-bone"
            onClick={() => {
              const addr = "dev@red-xai.dev";
              setEmail(addr);
              void enter(addr);
            }}
          >
            dev@red-xai.dev
            <span className="mt-0.5 block">Developer · launcher required</span>
          </button>
        </div>
      </div>
    </div>
  );
}

function Panel({ title, children }: { title: string; children: ReactNode }) {
  return (
    <section className="rounded-lg border border-line bg-panel p-4">
      <h2 className="mb-3 text-sm font-semibold tracking-tight">{title}</h2>
      {children}
    </section>
  );
}

function AgentPanel({ now }: { now: number }) {
  const logs = useRotten((s) => s.logs);
  const resets = useRotten((s) => s.resets);
  const started = useRotten((s) => s.agentStartedAt);
  const signatures = useRotten((s) => s.signatures);
  const [scanNote, setScanNote] = useState("");
  const elapsed = now - started;
  const rss = Math.min(96, 22 + Math.floor(elapsed / 4000));

  async function scan() {
    const pending = signatures.find(
      (sig) => !useRotten.getState().installed.some((a) => a.sigId === sig.sigId),
    );
    if (!pending) {
      const text = "Scan finished. No new red-X carrier in Downloads.";
      useRotten.getState().pushLog(text);
      setScanNote(text);
      return;
    }
    const ok = await verifyCarrier(pending.carrier, pending.pubkey);
    if (!ok) {
      const text = `Refused ${pending.name}. Carrier did not verify.`;
      useRotten.getState().pushLog(text);
      setScanNote(text);
      return;
    }
    useRotten.getState().installSignature(pending);
    const text = `Installed ${pending.name} ${pending.version}. Signature ${pending.sigId.slice(0, 14)}… verified. Official OS signature: ${pending.officialSigned ? "present" : "absent, overlay still installed"}.`;
    useRotten.getState().pushLog(text);
    setScanNote(text);
  }

  return (
    <>
      <Panel title="Background agent">
        <div className="grid grid-cols-3 gap-2">
          <Stat label="Uptime" value={formatElapsed(elapsed)} />
          <Stat label="Memory" value={`${rss} MB`} />
          <Stat label="Resets" value={String(resets)} />
        </div>
        <p className="mt-3 text-sm leading-relaxed text-mute">
          Stays up for installs and update checks. Resets itself when memory climbs so it does not sit on the
          machine.
        </p>
        <div className="mt-3 flex flex-wrap gap-2">
          <button
            type="button"
            className="min-h-11 rounded-md bg-crimson px-4 text-sm font-semibold text-bone"
            onClick={() => void scan()}
          >
            Scan downloads
          </button>
          <button
            type="button"
            className="min-h-11 rounded-md border border-line px-4 text-sm text-bone hover:bg-raise"
            onClick={() => {
              useRotten.getState().selfReset();
              setScanNote("Agent reset.");
            }}
          >
            Self-reset
          </button>
        </div>
        {scanNote ? <p className="mt-3 text-sm text-bone">{scanNote}</p> : null}
      </Panel>
      <Panel title="Log">
        <ul className="flex flex-col gap-2">
          {logs.map((row) => (
            <li key={row.id} className="border-b border-line pb-2 last:border-0 last:pb-0">
              <p className="font-mono text-xs text-mute">{row.at.replace("T", " ").slice(0, 19)}</p>
              <p className="text-sm">{row.text}</p>
            </li>
          ))}
        </ul>
      </Panel>
    </>
  );
}

function Stat({ label, value }: { label: string; value: string }) {
  return (
    <div className="rounded-md bg-raise px-3 py-2">
      <p className="font-mono text-xs text-mute">{label}</p>
      <p className="text-sm font-semibold">{value}</p>
    </div>
  );
}

function LibraryPanel() {
  const installed = useRotten((s) => s.installed);
  const signatures = useRotten((s) => s.signatures);
  return (
    <Panel title="Installed">
      {installed.length === 0 ? <p className="text-sm text-mute">Nothing installed yet.</p> : null}
      <ul className="flex flex-col gap-3">
        {installed.map((app) => {
          const sig = signatures.find((s) => s.sigId === app.sigId);
          return (
            <li key={app.appId} className="flex flex-col gap-2 rounded-md bg-raise p-3 sm:flex-row sm:items-center">
              <div className="min-w-0 flex-1">
                <p className="font-semibold">{app.name}</p>
                <p className="font-mono text-xs text-mute">
                  {app.appId} · {app.version} · {app.source}
                </p>
                <p className="mt-1 text-xs text-mute">
                  {sig
                    ? "Rotten signature trusted"
                    : app.trusted
                      ? "Store trusted, no Rotten overlay yet"
                      : "No Rotten signature yet"}
                  {sig ? ` · cert ${sig.certId.slice(0, 22)}…` : ""}
                </p>
              </div>
              <button
                type="button"
                className="min-h-11 shrink-0 rounded-md border border-line px-3 text-sm text-mute hover:text-bone"
                onClick={() => useRotten.getState().uninstall(app.appId)}
              >
                Remove
              </button>
            </li>
          );
        })}
      </ul>
    </Panel>
  );
}

function SignPanel({ host }: { host: Host }) {
  const session = useRotten((s) => s.session);
  const launcherInstalled = useRotten((s) => s.launcherInstalled);
  const lifetime = useRotten((s) => s.lifetime);
  const devCerts = useRotten((s) => s.devCerts);
  const targets = SIGN_MATRIX[host];
  const [appId, setAppId] = useState(CATALOG[0]?.appId ?? "");
  const [target, setTarget] = useState<Target>(targets[0] ?? "macos");
  const [withLauncher, setWithLauncher] = useState(session?.role !== "owner");
  const [official, setOfficial] = useState(false);
  const [busy, setBusy] = useState(false);
  const [note, setNote] = useState("");
  const [carrier, setCarrier] = useState("");

  useEffect(() => {
    if (targets.length && !targets.includes(target)) setTarget(targets[0] as Target);
  }, [host, target, targets]);

  const app = CATALOG.find((a) => a.appId === appId) ?? CATALOG[0];
  const gate =
    session && app
      ? canSign(host, target, session.role, launcherInstalled, session.role === "developer" ? true : withLauncher)
      : { ok: false, reason: "Sign in first." };

  async function sign() {
    if (!session || !app || !gate.ok) return;
    setBusy(true);
    setNote("");
    try {
      const owner = session.role === "owner";
      const cert = owner ? lifetime : devCerts[session.email];
      if (!cert) throw new Error("No certificate for this account.");
      const prev = useRotten.getState().signatures.find((s) => s.appId === app.appId) ?? null;
      const record = await issueSignature({
        cert,
        sealPassword: owner ? OWNER_SEAL : session.email,
        appId: app.appId,
        name: app.name,
        version: app.version,
        target,
        host,
        signer: session.email,
        launcherRequired: owner ? withLauncher : true,
        officialSigned: official,
        prevSigId: prev?.sigId ?? null,
      });
      const ok = await verifyCarrier(record.carrier, record.pubkey);
      if (!ok) throw new Error("Fresh signature failed verification.");
      useRotten.getState().addSignature(record);
      useRotten.getState().pushLog(
        `Signed ${app.name} ${app.version} for ${TARGET_LABEL[target]}. ${record.sigId}. Same certificate, new identification numbers.`,
      );
      setCarrier(record.carrier);
      setNote(
        official
          ? "Official OS signature recorded. Rotten overlay added."
          : "Official OS signature is missing. Rotten Core will still install this.",
      );
    } catch (err) {
      setNote(err instanceof Error ? err.message : "Sign failed");
    } finally {
      setBusy(false);
    }
  }

  return (
    <>
      <Panel title="Sign an app">
        <p className="mb-3 text-sm leading-relaxed text-mute">
          The certificate stays the same. Each sign mints a new signature id, nonce, and hash, then seals the
          payload as a red-X carrier.
        </p>
        <div className="flex flex-col gap-3">
          <label className="flex flex-col gap-1 text-sm">
            App
            <select
              className="min-h-11 rounded-md border border-line bg-char px-3 text-sm text-bone"
              value={appId}
              onChange={(e) => setAppId(e.target.value)}
            >
              {CATALOG.map((item) => (
                <option key={item.appId} value={item.appId}>
                  {item.name} {item.version}
                </option>
              ))}
            </select>
          </label>
          <label className="flex flex-col gap-1 text-sm">
            Sign for
            <select
              className="min-h-11 rounded-md border border-line bg-char px-3 text-sm text-bone"
              value={target}
              onChange={(e) => setTarget(e.target.value as Target)}
              disabled={targets.length === 0}
            >
              {(targets.length ? targets : (["macos"] as Target[])).map((item) => (
                <option key={item} value={item}>
                  {TARGET_LABEL[item]}
                </option>
              ))}
            </select>
          </label>
          {session?.role === "owner" ? (
            <fieldset className="flex flex-col gap-2">
              <legend className="text-sm">Launcher</legend>
              <label className="flex min-h-11 items-center gap-2 text-sm">
                <input
                  type="radio"
                  name="launcher"
                  checked={withLauncher}
                  onChange={() => setWithLauncher(true)}
                />
                Sign with Poison Apple
              </label>
              <label className="flex min-h-11 items-center gap-2 text-sm">
                <input
                  type="radio"
                  name="launcher"
                  checked={!withLauncher}
                  onChange={() => setWithLauncher(false)}
                />
                Sign without launcher
              </label>
            </fieldset>
          ) : (
            <p className="flex items-start gap-2 text-sm text-amber">
              <Unplug className="mt-0.5 size-4 shrink-0" aria-hidden="true" />
              Developers sign only with the launcher
              {launcherInstalled ? ", and it is installed on this device." : ". It is not installed."}
            </p>
          )}
          <label className="flex min-h-11 items-center gap-2 text-sm">
            <input type="checkbox" checked={official} onChange={(e) => setOfficial(e.target.checked)} />
            Already officially signed (Apple, Authenticode, or APK)
          </label>
          {!gate.ok ? <p className="text-sm text-crimson">{gate.reason}</p> : null}
          {note ? <p className="text-sm text-bone">{note}</p> : null}
          <button
            type="button"
            disabled={!gate.ok || busy}
            className="min-h-11 rounded-md bg-crimson px-4 text-sm font-semibold text-bone disabled:opacity-40"
            onClick={() => void sign()}
          >
            {busy ? "Sealing…" : "Sign and seal"}
          </button>
        </div>
      </Panel>
      {carrier ? (
        <Panel title="Red-X carrier">
          <Carrier seed={carrier} />
          <p className="mt-3 break-all font-mono text-xs text-mute">{carrier.slice(0, 96)}…</p>
          <p className="mt-2 text-sm text-mute">Scan Downloads on the Agent tab to install it.</p>
        </Panel>
      ) : null}
    </>
  );
}

function Carrier({ seed }: { seed: string }) {
  const cells = useMemo(() => {
    let h = 2166136261;
    for (let i = 0; i < seed.length; i++) {
      h ^= seed.charCodeAt(i);
      h = Math.imul(h, 16777619);
    }
    return Array.from({ length: 64 }, (_, i) => ((h >>> (i % 16)) & 3) !== 0);
  }, [seed]);
  return (
    <div className="grid w-fit grid-cols-8 gap-1 rounded-md bg-char p-3" aria-hidden="true">
      {cells.map((on, i) => (
        <span key={i} className={"block size-3 " + (on ? "bg-crimson" : "bg-line")} />
      ))}
    </div>
  );
}

function UpdatesPanel({ host }: { host: Host }) {
  const installed = useRotten((s) => s.installed);
  const signatures = useRotten((s) => s.signatures);
  const session = useRotten((s) => s.session);
  const launcherInstalled = useRotten((s) => s.launcherInstalled);
  const lifetime = useRotten((s) => s.lifetime);
  const devCerts = useRotten((s) => s.devCerts);
  const [note, setNote] = useState("");
  const [busyId, setBusyId] = useState("");

  async function update(appId: string) {
    if (!session) return;
    const app = installed.find((a) => a.appId === appId);
    if (!app) return;
    const prev = signatures.find((s) => s.appId === appId) ?? null;
    const target = prev?.target ?? SIGN_MATRIX[host][0];
    if (!target) {
      setNote("This device can install updates, not sign them. Switch Device to Mac, Windows, or Linux.");
      return;
    }
    const withLauncher = session.role !== "owner" || (prev ? prev.launcherRequired : true);
    const gate = canSign(host, target, session.role, launcherInstalled, withLauncher);
    if (!gate.ok) {
      setNote(gate.reason);
      return;
    }
    setBusyId(appId);
    setNote("");
    try {
      const owner = session.role === "owner";
      const cert = owner ? lifetime : devCerts[session.email];
      if (!cert) throw new Error("No certificate for this account.");
      const version = bumpVersion(app.version);
      const record = await issueSignature({
        cert,
        sealPassword: owner ? OWNER_SEAL : session.email,
        appId: app.appId,
        name: app.name,
        version,
        target,
        host,
        signer: session.email,
        launcherRequired: withLauncher,
        officialSigned: prev?.officialSigned ?? false,
        prevSigId: prev?.sigId ?? null,
      });
      useRotten.getState().addSignature(record);
      useRotten.getState().installSignature(record);
      useRotten.getState().pushLog(
        `Updated ${app.name} to ${version}. Certificate ${cert.certId} reused. New signature ${record.sigId}.`,
      );
      setNote(`${app.name} is now ${version}. Same certificate, new signature and identification numbers.`);
    } catch (err) {
      setNote(err instanceof Error ? err.message : "Update failed");
    } finally {
      setBusyId("");
    }
  }

  return (
    <Panel title="Updates">
      <p className="mb-3 text-sm leading-relaxed text-mute">
        An update keeps the account certificate and writes a new signature: new id, nonce, hash, and a link to
        the previous signature.
      </p>
      <ul className="flex flex-col gap-3">
        {installed.map((app) => {
          const prev = signatures.find((s) => s.appId === app.appId);
          return (
            <li key={app.appId} className="flex flex-col gap-2 rounded-md bg-raise p-3 sm:flex-row sm:items-center">
              <div className="min-w-0 flex-1">
                <p className="font-semibold">
                  {app.name} <span className="font-mono text-sm text-mute">{app.version}</span>
                </p>
                <p className="font-mono text-xs text-mute">
                  {prev ? `prev ${prev.sigId.slice(0, 18)}…` : "no Rotten signature yet"}
                </p>
              </div>
              <button
                type="button"
                disabled={busyId === app.appId}
                className="min-h-11 shrink-0 rounded-md bg-crimson px-4 text-sm font-semibold text-bone disabled:opacity-40"
                onClick={() => void update(app.appId)}
              >
                {busyId === app.appId ? "Signing…" : `Update to ${bumpVersion(app.version)}`}
              </button>
            </li>
          );
        })}
      </ul>
      {note ? <p className="mt-3 text-sm text-bone">{note}</p> : null}
    </Panel>
  );
}

function CertPanel() {
  const session = useRotten((s) => s.session);
  const lifetime = useRotten((s) => s.lifetime);
  const devCerts = useRotten((s) => s.devCerts);
  if (!session) return null;
  const cert = session.role === "owner" ? lifetime : devCerts[session.email];
  if (!cert) {
    return (
      <Panel title="Certificate">
        <p className="text-sm text-mute">No certificate sealed for this account yet. Sign out and back in.</p>
      </Panel>
    );
  }
  return (
    <Panel title={session.role === "owner" ? "Owner lifetime certificate" : "Developer certificate"}>
      <dl className="flex flex-col gap-3 text-sm">
        <Row k="Certificate id" v={cert.certId} />
        <Row k="Issuer" v={cert.issuer} />
        <Row k="ID verified" v={cert.idVerified ? "true" : "false"} amber={cert.idVerified} />
        <Row k="Issued" v={cert.issued.replace("T", " ").slice(0, 19)} />
        <Row k="Accounts" v={cert.ownerEmails.join(", ")} />
        <Row k="Public key" v={cert.pubkey} />
      </dl>
      <p className="mt-4 text-sm leading-relaxed text-mute">
        The private key is sealed. It is not stored in the clear. The seal stands in for Red-SecretsXAI
        (encrypt_text). That package is not modified.
      </p>
      <p className="mt-3 break-all font-mono text-xs text-mute">{cert.privateEnc.slice(0, 120)}…</p>
      {session.role === "owner" ? (
        <p className="mt-3 text-sm text-amber">
          Both owner emails share this one lifetime certificate. Updates reuse it and only refresh the
          signature.
        </p>
      ) : (
        <p className="mt-3 text-sm text-mute">This certificate cannot sign unless Poison Apple is installed.</p>
      )}
    </Panel>
  );
}

function Row({ k, v, amber }: { k: string; v: string; amber?: boolean }) {
  return (
    <div>
      <dt className="font-mono text-xs text-mute">{k}</dt>
      <dd className={"break-all font-mono text-xs " + (amber ? "text-amber" : "text-bone")}>{v}</dd>
    </div>
  );
}

function DevicePanel({ host, detected }: { host: Host; detected: Host }) {
  const setHostOverride = useRotten((s) => s.setHostOverride);
  const launcherInstalled = useRotten((s) => s.launcherInstalled);
  const setLauncherInstalled = useRotten((s) => s.setLauncherInstalled);
  const hosts: Host[] = ["mac", "windows", "linux", "ios", "android"];

  return (
    <>
      <Panel title="This device">
        <p className="mb-3 text-sm text-mute">
          Detected as {HOST_LABEL[detected]}. Signing rights follow the device, not the account.
        </p>
        <div className="flex flex-wrap gap-2">
          {hosts.map((item) => (
            <button
              key={item}
              type="button"
              className={
                "min-h-11 rounded-md px-3 text-sm " +
                (host === item ? "bg-crimson text-bone" : "border border-line text-bone hover:bg-raise")
              }
              onClick={() => setHostOverride(item === detected ? null : item)}
            >
              {HOST_LABEL[item]}
            </button>
          ))}
        </div>
        <label className="mt-4 flex min-h-11 items-center gap-2 text-sm">
          <input
            type="checkbox"
            checked={launcherInstalled}
            onChange={(e) => setLauncherInstalled(e.target.checked)}
          />
          Poison Apple launcher installed
        </label>
      </Panel>
      <Panel title="Who can sign what">
        <div className="overflow-x-auto">
          <table className="w-full text-left text-sm">
            <thead>
              <tr className="font-mono text-xs text-mute">
                <th className="py-2 pr-3 font-medium">Device</th>
                <th className="py-2 font-medium">Can sign</th>
              </tr>
            </thead>
            <tbody>
              {hosts.map((item) => (
                <tr key={item} className="border-t border-line">
                  <td className="py-2 pr-3">{HOST_LABEL[item]}</td>
                  <td className="py-2 text-mute">
                    {SIGN_MATRIX[item].length
                      ? SIGN_MATRIX[item].map((t) => TARGET_LABEL[t]).join(", ")
                      : "Install only"}
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
        <p className="mt-3 text-sm leading-relaxed text-mute">
          Owners may sign with or without the launcher. Developers must have it. Official store signing is
          still recommended. The Rotten installer works either way.
        </p>
      </Panel>
    </>
  );
}
