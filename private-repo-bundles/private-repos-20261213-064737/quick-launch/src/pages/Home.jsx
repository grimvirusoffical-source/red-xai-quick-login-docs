import { useEffect, useState, useCallback } from 'react';
import { Link } from 'react-router-dom';
import { ArrowRight, Sparkles, Loader2, Cloud, Apple, Network } from 'lucide-react';
import { base44 } from '@/api/base44Client';
import AddAppDialog from '@/components/AddAppDialog';
import ProgressAnalytics from '@/components/ProgressAnalytics';
import TempDragoonZipUploader from '@/components/TempDragoonZipUploader';
import GoogleDriveBrowserModal from '@/components/GoogleDriveBrowserModal';
import { STORE_CATALOG, getAllStoresForApp, getStoreMeta } from '@/lib/storesCatalog';

const statusStyles = {
  approved: 'bg-emerald-500/15 text-emerald-300',
  in_review: 'bg-amber-500/15 text-amber-300',
  not_started: 'bg-white/5 text-neutral-500',
  rejected: 'bg-rose-500/15 text-rose-300',
};

const statusLabel = {
  approved: 'Approved',
  in_review: 'In review',
  not_started: 'Not started',
  rejected: 'Rejected',
};

function StatCard({ value, label, tone }) {
  return (
    <div className="rounded-2xl border border-white/5 bg-white/[0.03] px-5 py-4">
      <div className={`text-2xl font-semibold tracking-tight ${tone}`}>{value}</div>
      <div className="text-xs text-neutral-500 mt-1">{label}</div>
    </div>
  );
}

export default function Home() {
  const [apps, setApps] = useState([]);
  const [subMap, setSubMap] = useState({});
  const [loading, setLoading] = useState(true);
  const [driveOpen, setDriveOpen] = useState(false);

  const load = useCallback(async () => {
    setLoading(true);
    try {
      const { items } = await base44.entities.App.filter({}, { sort: '-created_date', limit: 50 });
      setApps(items);
      if (items.length) {
        const appIds = items.map((a) => a.id);
        const { items: subs } = await base44.entities.Submission.filter({ app: { $in: appIds } }, { limit: 300 });
        const map = {};
        subs.forEach((s) => {
          if (!map[s.app]) map[s.app] = {};
          map[s.app][s.platform] = s;
        });
        setSubMap(map);
      }
    } catch {
      // ignore — dashboard still renders
    } finally {
      setLoading(false);
    }
  }, []);

  useEffect(() => { load(); }, [load]);

  useEffect(() => {
    const unsubApps = base44.entities.App.subscribe(() => load());
    const unsubSubs = base44.entities.Submission.subscribe(() => load());
    return () => { unsubApps(); unsubSubs(); };
  }, [load]);

  const getStatus = (entry) => (typeof entry === 'string' ? entry : entry?.status || 'not_started');

  const inReviewCount = Object.values(subMap).filter((p) =>
    Object.values(p).some((s) => getStatus(s) === 'in_review')
  ).length;
  const approvedCount = Object.values(subMap).filter((p) =>
    Object.values(p).some((s) => getStatus(s) === 'approved')
  ).length;

  const activeStoreKeys = new Set(['app_store', 'google_play', 'microsoft_store', 'steam']);
  apps.forEach((a) => {
    (a.enabled_stores || []).forEach((k) => activeStoreKeys.add(k));
  });
  Object.values(subMap).forEach((appSubs) => {
    Object.keys(appSubs).forEach((k) => activeStoreKeys.add(k));
  });

  const storeProgress = Array.from(activeStoreKeys).map((key) => {
    const meta = getStoreMeta(key);
    let inReview = 0, approved = 0, rejected = 0;
    Object.values(subMap).forEach((appSubs) => {
      const status = getStatus(appSubs[key]);
      if (status === 'in_review') inReview++;
      else if (status === 'approved') approved++;
      else if (status === 'rejected') rejected++;
    });
    return { key, label: meta.shortLabel || meta.label, icon: meta.icon, inReview, approved, rejected };
  });

  return (
    <div className="px-6 md:px-10 py-8 max-w-6xl mx-auto">
      <div className="flex flex-col sm:flex-row sm:items-end sm:justify-between gap-4 mb-8">
        <div>
          <div className="inline-flex items-center gap-1.5 text-xs font-medium text-violet-300 bg-violet-500/10 border border-violet-500/20 rounded-full px-2.5 py-1 mb-3">
            <Sparkles className="w-3 h-3" /> AI-assisted store launch
          </div>
          <h1 className="text-3xl font-semibold tracking-tight">Dashboard</h1>
          <p className="text-sm text-neutral-400 mt-1.5">
            Generate store-ready listings and track every submission in one place.
          </p>
        </div>
        <div className="flex flex-wrap items-center gap-2.5">
          <Link
            to="/connections"
            className="inline-flex items-center gap-2 rounded-xl border border-violet-500/30 bg-violet-500/10 hover:bg-violet-500/20 text-violet-200 text-xs font-medium px-3.5 py-2.5 transition-colors"
          >
            <Network className="w-4 h-4 text-violet-400" />
            Base44 + ChatGPT &amp; Grok
          </Link>
          <Link
            to="/download"
            className="inline-flex items-center gap-2 rounded-xl border border-emerald-500/30 bg-emerald-500/10 hover:bg-emerald-500/20 text-emerald-200 text-xs font-medium px-3.5 py-2.5 transition-colors"
          >
            <Apple className="w-4 h-4 text-emerald-400" />
            Install Mac App
          </Link>
          <button
            type="button"
            onClick={() => setDriveOpen(true)}
            className="inline-flex items-center gap-2 rounded-xl border border-sky-500/30 bg-sky-500/10 hover:bg-sky-500/20 text-sky-200 text-xs font-medium px-3.5 py-2.5 transition-colors"
          >
            <Cloud className="w-4 h-4 text-sky-400" />
            Google Drive Files
          </button>
          <AddAppDialog onCreated={load} />
        </div>
      </div>

      <GoogleDriveBrowserModal open={driveOpen} onOpenChange={setDriveOpen} />

      <TempDragoonZipUploader />

      <div className="grid grid-cols-2 md:grid-cols-4 gap-3 mb-10">
        <StatCard value={apps.length} label="Apps in launch" tone="text-white" />
        <StatCard value={inReviewCount} label="In review" tone="text-amber-300" />
        <StatCard value={approvedCount} label="Approved" tone="text-emerald-300" />
        <StatCard value={`${STORE_CATALOG.length}+`} label="Stores supported" tone="text-violet-300" />
      </div>

      <ProgressAnalytics apps={apps} subMap={subMap} storeProgress={storeProgress} />

      <div className="mb-10">
        <h2 className="text-sm font-medium text-neutral-300 mb-3">Store progress</h2>
        <div className="grid grid-cols-2 md:grid-cols-4 gap-3">
          {storeProgress.map((s) => {
            const Icon = s.icon;
            return (
              <div key={s.key} className="rounded-2xl border border-white/5 bg-white/[0.03] p-4">
                <div className="flex items-center gap-2 mb-3">
                  <Icon className="w-4 h-4 text-neutral-400" />
                  <span className="text-xs font-medium text-neutral-300">{s.label}</span>
                </div>
                <div className="flex items-center gap-3">
                  <div>
                    <div className="text-lg font-semibold text-amber-300">{s.inReview}</div>
                    <div className="text-[10px] text-neutral-500">In review</div>
                  </div>
                  <div className="w-px h-8 bg-white/5" />
                  <div>
                    <div className="text-lg font-semibold text-emerald-300">{s.approved}</div>
                    <div className="text-[10px] text-neutral-500">Approved</div>
                  </div>
                  {s.rejected > 0 && (
                    <>
                      <div className="w-px h-8 bg-white/5" />
                      <div>
                        <div className="text-lg font-semibold text-rose-300">{s.rejected}</div>
                        <div className="text-[10px] text-neutral-500">Rejected</div>
                      </div>
                    </>
                  )}
                </div>
              </div>
            );
          })}
        </div>
      </div>

      <div className="flex items-center justify-between mb-4">
        <h2 className="text-lg font-semibold tracking-tight">Your apps</h2>
        <Link to="/apps" className="text-xs text-neutral-400 hover:text-white inline-flex items-center gap-1">
          View all <ArrowRight className="w-3 h-3" />
        </Link>
      </div>

      {loading ? (
        <div className="grid place-items-center h-40">
          <Loader2 className="w-6 h-6 animate-spin text-neutral-500" />
        </div>
      ) : apps.length === 0 ? (
        <div className="rounded-2xl border border-white/5 bg-white/[0.03] p-12 text-center">
          <p className="text-neutral-400 text-sm">No apps yet. Click <span className="text-white font-medium">New App</span> to get started.</p>
        </div>
      ) : (
        <div className="grid grid-cols-1 md:grid-cols-2 lg:grid-cols-3 gap-4">
          {apps.map((app) => {
            const subs = subMap[app.id] || {};
            return (
              <Link
                key={app.id}
                to={`/apps/${app.id}`}
                className="group rounded-2xl border border-white/5 bg-white/[0.03] p-5 hover:border-white/10 hover:bg-white/[0.05] transition-colors"
              >
                <div className="flex items-start gap-3 mb-4">
                  <div className={`grid place-items-center w-11 h-11 rounded-xl bg-gradient-to-br ${app.accent || 'from-violet-500 to-indigo-500'} text-white font-semibold text-lg shrink-0`}>
                    {app.name?.[0]}
                  </div>
                  <div className="min-w-0 flex-1">
                    <div className="font-medium truncate">{app.name}</div>
                    <div className="text-xs text-neutral-400 truncate">{app.tagline || 'No tagline'}</div>
                  </div>
                </div>
                {app.category && <div className="text-[11px] text-neutral-500 mb-3">{app.category}</div>}
                <div className="flex flex-wrap gap-1.5">
                  {getAllStoresForApp(app, subs).enabledStores.map((p) => {
                    const status = getStatus(subs[p.key]);
                    const Icon = p.icon;
                    return (
                      <span
                        key={p.key}
                        className={`inline-flex items-center gap-1 text-[10px] px-1.5 py-1 rounded-md ${statusStyles[status]}`}
                        title={`${p.label}: ${statusLabel[status]}`}
                      >
                        <Icon className="w-3 h-3" />
                        {p.shortLabel || p.label}: {statusLabel[status]}
                      </span>
                    );
                  })}
                </div>
              </Link>
            );
          })}
        </div>
      )}
    </div>
  );
}