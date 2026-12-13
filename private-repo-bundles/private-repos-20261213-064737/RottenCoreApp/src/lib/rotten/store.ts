import { create } from "zustand";
import { persist } from "zustand/middleware";
import type { AgentLog, CertRecord, Host, InstalledApp, Session, SignatureRecord } from "./model";

type RottenState = {
  session: Session | null;
  hostOverride: Host | null;
  launcherInstalled: boolean;
  lifetime: CertRecord | null;
  devCerts: Record<string, CertRecord>;
  signatures: SignatureRecord[];
  installed: InstalledApp[];
  logs: AgentLog[];
  agentStartedAt: number;
  resets: number;
  setSession: (session: Session | null) => void;
  setHostOverride: (host: Host | null) => void;
  setLauncherInstalled: (value: boolean) => void;
  setLifetime: (cert: CertRecord) => void;
  setDevCert: (email: string, cert: CertRecord) => void;
  addSignature: (sig: SignatureRecord) => void;
  installSignature: (sig: SignatureRecord) => void;
  uninstall: (appId: string) => void;
  pushLog: (text: string) => void;
  selfReset: () => void;
};

const seedInstalled: InstalledApp[] = [
  {
    appId: "com.redx.app",
    name: "RedX",
    version: "0.4.3",
    trusted: false,
    source: "github",
    installedAt: "2026-10-19T06:41:22Z",
    sigId: null,
  },
  {
    appId: "org.rottenapple.store",
    name: "Rotten Apple",
    version: "2.0.1",
    trusted: true,
    source: "store",
    installedAt: "2026-10-23T05:29:14Z",
    sigId: null,
  },
];

export const useRotten = create<RottenState>()(
  persist(
    (set) => ({
      session: null,
      hostOverride: null,
      launcherInstalled: true,
      lifetime: null,
      devCerts: {},
      signatures: [],
      installed: seedInstalled,
      logs: [
        {
          id: "boot",
          at: "2026-10-26T18:59:00Z",
          text: "Agent armed. Watching Downloads for red-X carriers.",
        },
      ],
      agentStartedAt: Date.now(),
      resets: 0,
      setSession: (session) => set({ session }),
      setHostOverride: (hostOverride) => set({ hostOverride }),
      setLauncherInstalled: (launcherInstalled) => set({ launcherInstalled }),
      setLifetime: (lifetime) => set({ lifetime }),
      setDevCert: (email, cert) =>
        set((s) => ({ devCerts: { ...s.devCerts, [email.trim().toLowerCase()]: cert } })),
      addSignature: (sig) => set((s) => ({ signatures: [sig, ...s.signatures].slice(0, 40) })),
      installSignature: (sig) =>
        set((s) => {
          const next: InstalledApp = {
            appId: sig.appId,
            name: sig.name,
            version: sig.version,
            trusted: true,
            source: sig.launcherRequired ? "poison-apple" : "owner-direct",
            installedAt: new Date().toISOString(),
            sigId: sig.sigId,
          };
          const installed = s.installed.some((a) => a.appId === sig.appId)
            ? s.installed.map((a) => (a.appId === sig.appId ? next : a))
            : [next, ...s.installed];
          return { installed };
        }),
      uninstall: (appId) => set((s) => ({ installed: s.installed.filter((a) => a.appId !== appId) })),
      pushLog: (text) =>
        set((s) => ({
          logs: [{ id: crypto.randomUUID(), at: new Date().toISOString(), text }, ...s.logs].slice(0, 30),
        })),
      selfReset: () =>
        set((s) => ({
          agentStartedAt: Date.now(),
          resets: s.resets + 1,
          logs: [
            {
              id: crypto.randomUUID(),
              at: new Date().toISOString(),
              text: "Agent reset itself. Memory released. Watch resumed.",
            },
            ...s.logs,
          ].slice(0, 30),
        })),
    }),
    {
      name: "rotten-core",
      skipHydration: true,
      partialize: (s) => ({
        session: s.session,
        hostOverride: s.hostOverride,
        launcherInstalled: s.launcherInstalled,
        lifetime: s.lifetime,
        devCerts: s.devCerts,
        signatures: s.signatures,
        installed: s.installed,
        logs: s.logs,
        agentStartedAt: s.agentStartedAt,
        resets: s.resets,
      }),
    },
  ),
);
