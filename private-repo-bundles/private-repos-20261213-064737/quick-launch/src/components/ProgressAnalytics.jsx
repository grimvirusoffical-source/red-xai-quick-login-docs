import { BarChart3, CheckCircle2, Clock, FileText, PackageCheck } from 'lucide-react';

export default function ProgressAnalytics({ apps, subMap, storeProgress }) {
  // Compute overall metrics across all apps and submissions
  let totalSubmissions = 0;
  let listingsReady = 0;
  let buildsReady = 0;
  let inReviewTotal = 0;
  let approvedTotal = 0;
  let rejectedTotal = 0;

  Object.values(subMap).forEach((appSubs) => {
    Object.values(appSubs).forEach((sub) => {
      totalSubmissions++;
      const status = typeof sub === 'string' ? sub : sub?.status;
      if (status === 'in_review') inReviewTotal++;
      if (status === 'approved') approvedTotal++;
      if (status === 'rejected') rejectedTotal++;
      if (typeof sub === 'object' && sub) {
        if (sub.listing) listingsReady++;
        if (sub.build_ready || sub.build_file_name) buildsReady++;
      }
    });
  });

  const denom = Math.max(totalSubmissions, apps.length * 4, 1);
  const completionPct = Math.min(
    100,
    Math.round(((approvedTotal * 1 + inReviewTotal * 0.75 + buildsReady * 0.5 + listingsReady * 0.25) / denom) * 100)
  );

  return (
    <div className="rounded-2xl border border-white/10 bg-white/[0.03] p-5 mb-10 space-y-4">
      <div className="flex flex-col sm:flex-row sm:items-center sm:justify-between gap-2">
        <div className="flex items-center gap-2.5">
          <div className="grid place-items-center w-8 h-8 rounded-lg bg-violet-500/15 text-violet-300">
            <BarChart3 className="w-4 h-4" />
          </div>
          <div>
            <h2 className="text-sm font-medium text-white">Launch Progress Analytics</h2>
            <p className="text-xs text-neutral-400">
              End-to-end funnel across AI listings, build readiness, store reviews, and approvals
            </p>
          </div>
        </div>
        <div className="text-right">
          <span className="text-xs text-neutral-400 mr-2">Overall Launch Readiness</span>
          <span className="text-lg font-semibold text-violet-300">{completionPct}%</span>
        </div>
      </div>

      {/* Overall progress bar */}
      <div className="w-full h-2.5 rounded-full bg-white/5 overflow-hidden">
        <div
          className="h-full bg-gradient-to-r from-violet-500 via-indigo-400 to-emerald-400 transition-all duration-500"
          style={{ width: `${Math.max(completionPct, 4)}%` }}
        />
      </div>

      {/* Funnel metrics */}
      <div className="grid grid-cols-2 sm:grid-cols-4 gap-3 pt-1">
        <div className="rounded-xl border border-white/5 bg-[#0e0e13] p-3">
          <div className="flex items-center justify-between text-xs text-neutral-400 mb-1">
            <span>AI Listings Ready</span>
            <FileText className="w-3.5 h-3.5 text-violet-400" />
          </div>
          <div className="text-xl font-semibold text-white">{listingsReady}</div>
        </div>

        <div className="rounded-xl border border-white/5 bg-[#0e0e13] p-3">
          <div className="flex items-center justify-between text-xs text-neutral-400 mb-1">
            <span>Builds Uploaded / Built</span>
            <PackageCheck className="w-3.5 h-3.5 text-sky-400" />
          </div>
          <div className="text-xl font-semibold text-sky-300">{buildsReady}</div>
        </div>

        <div className="rounded-xl border border-white/5 bg-[#0e0e13] p-3">
          <div className="flex items-center justify-between text-xs text-neutral-400 mb-1">
            <span>Submitted In Review</span>
            <Clock className="w-3.5 h-3.5 text-amber-400" />
          </div>
          <div className="text-xl font-semibold text-amber-300">{inReviewTotal}</div>
        </div>

        <div className="rounded-xl border border-white/5 bg-[#0e0e13] p-3">
          <div className="flex items-center justify-between text-xs text-neutral-400 mb-1">
            <span>Approved Live</span>
            <CheckCircle2 className="w-3.5 h-3.5 text-emerald-400" />
          </div>
          <div className="text-xl font-semibold text-emerald-300">{approvedTotal}</div>
        </div>
      </div>

      {/* Per-store breakdown bars */}
      {storeProgress.length > 0 && (
        <div className="space-y-2 pt-2 border-t border-white/5">
          <div className="text-[11px] font-medium uppercase tracking-wider text-neutral-500">
            Store Distribution
          </div>
          <div className="grid grid-cols-1 sm:grid-cols-2 gap-2.5">
            {storeProgress.slice(0, 8).map((s) => {
              const total = Math.max(apps.length, 1);
              const activePct = Math.min(100, Math.round(((s.inReview + s.approved) / total) * 100));
              const Icon = s.icon;
              return (
                <div key={s.key} className="rounded-lg bg-white/[0.02] border border-white/5 px-3 py-2">
                  <div className="flex items-center justify-between text-xs mb-1">
                    <span className="flex items-center gap-1.5 text-neutral-200 font-medium">
                      <Icon className="w-3.5 h-3.5 text-neutral-400" />
                      {s.label}
                    </span>
                    <span className="text-[11px] text-neutral-400">
                      {s.approved} live • {s.inReview} review
                    </span>
                  </div>
                  <div className="w-full h-1.5 rounded-full bg-white/5 overflow-hidden">
                    <div
                      className="h-full bg-emerald-400 transition-all"
                      style={{ width: `${activePct}%` }}
                    />
                  </div>
                </div>
              );
            })}
          </div>
        </div>
      )}
    </div>
  );
}