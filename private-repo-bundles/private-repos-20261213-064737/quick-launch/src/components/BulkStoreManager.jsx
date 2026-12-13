import { useState } from 'react';
import {
  CheckSquare,
  Square,
  Sparkles,
  Rocket,
  Layers,
  Loader2,
  CheckCircle2,
  PlusCircle,
} from 'lucide-react';
import { Button } from '@/components/ui/button';
import { Input } from '@/components/ui/input';

export default function BulkStoreManager({
  enabledStores,
  fullCatalog,
  submissions,
  onBulkStatus,
  onBulkVersion,
  onBulkGenerateListings,
  onBulkPublishAllReady,
  onAddAllCatalogStores,
}) {
  const [selectedKeys, setSelectedKeys] = useState([]);
  const [bulkVersionText, setBulkVersionText] = useState('');
  const [busyAction, setBusyAction] = useState('');

  const allSelected =
    enabledStores.length > 0 && selectedKeys.length === enabledStores.length;

  const toggleAll = () => {
    if (allSelected) {
      setSelectedKeys([]);
    } else {
      setSelectedKeys(enabledStores.map((s) => s.key));
    }
  };

  const toggleKey = (key) => {
    setSelectedKeys((prev) =>
      prev.includes(key) ? prev.filter((k) => k !== key) : [...prev, key]
    );
  };

  const targetKeys =
    selectedKeys.length > 0 ? selectedKeys : enabledStores.map((s) => s.key);

  const runAction = async (label, fn) => {
    setBusyAction(label);
    try {
      await fn(targetKeys);
    } finally {
      setBusyAction('');
    }
  };

  const unaddedCount = fullCatalog.length - enabledStores.length;

  return (
    <div className="rounded-2xl border border-white/10 bg-white/[0.03] p-4 mb-5 space-y-3">
      <div className="flex flex-col lg:flex-row lg:items-center lg:justify-between gap-3">
        <div className="flex items-center gap-2.5">
          <div className="grid place-items-center w-8 h-8 rounded-lg bg-violet-500/15 text-violet-300">
            <Layers className="w-4 h-4" />
          </div>
          <div>
            <h3 className="text-xs font-semibold uppercase tracking-wider text-neutral-200">
              Bulk Store Management
            </h3>
            <p className="text-[11px] text-neutral-400">
              Select stores below (or leave unselected to target all {enabledStores.length} active stores) and run actions in bulk.
            </p>
          </div>
        </div>

        <div className="flex flex-wrap items-center gap-2">
          <button
            type="button"
            onClick={toggleAll}
            className="inline-flex items-center gap-1.5 rounded-lg bg-white/5 hover:bg-white/10 border border-white/10 px-2.5 py-1.5 text-xs text-neutral-200 transition-colors"
          >
            {allSelected ? (
              <CheckSquare className="w-3.5 h-3.5 text-violet-400" />
            ) : (
              <Square className="w-3.5 h-3.5 text-neutral-400" />
            )}
            {allSelected ? 'Deselect All' : `Select All (${enabledStores.length})`}
          </button>

          {unaddedCount > 0 && (
            <button
              type="button"
              onClick={() => runAction('add_all', onAddAllCatalogStores)}
              disabled={Boolean(busyAction)}
              className="inline-flex items-center gap-1.5 rounded-lg bg-violet-500/15 hover:bg-violet-500/25 border border-violet-500/30 px-2.5 py-1.5 text-xs font-medium text-violet-200 transition-colors"
            >
              {busyAction === 'add_all' ? (
                <Loader2 className="w-3.5 h-3.5 animate-spin" />
              ) : (
                <PlusCircle className="w-3.5 h-3.5" />
              )}
              Add All {fullCatalog.length} Relevant Stores (+{unaddedCount})
            </button>
          )}
        </div>
      </div>

      {/* Store filter pills */}
      <div className="flex flex-wrap gap-1.5 pt-1">
        {enabledStores.map((s) => {
          const isSel = selectedKeys.includes(s.key);
          const sub = submissions[s.key];
          const Icon = s.icon;
          return (
            <button
              key={s.key}
              type="button"
              onClick={() => toggleKey(s.key)}
              className={`inline-flex items-center gap-1.5 rounded-lg px-2.5 py-1 text-[11px] font-medium border transition-all ${
                isSel
                  ? 'bg-violet-500/25 border-violet-400/60 text-white'
                  : 'bg-white/[0.03] border-white/10 text-neutral-400 hover:text-neutral-200'
              }`}
            >
              <Icon className="w-3 h-3" />
              <span>{s.shortLabel || s.label}</span>
              {sub?.build_version && (
                <span className="text-[9px] px-1 rounded bg-white/10 text-neutral-300">
                  v{sub.build_version.split(' ')[0]}
                </span>
              )}
            </button>
          );
        })}
      </div>

      {/* Bulk actions bar */}
      <div className="grid grid-cols-1 md:grid-cols-3 gap-2 pt-2 border-t border-white/5">
        <div className="flex items-center gap-1.5">
          <Input
            value={bulkVersionText}
            onChange={(e) => setBulkVersionText(e.target.value)}
            placeholder="Set version e.g. 1.2.0 (12)"
            className="h-8 text-xs bg-white/5 border-white/10"
          />
          <Button
            type="button"
            size="sm"
            disabled={!bulkVersionText.trim() || Boolean(busyAction)}
            onClick={() =>
              runAction('version', (keys) =>
                onBulkVersion(keys, bulkVersionText.trim())
              )
            }
            className="h-8 text-xs bg-white/10 hover:bg-white/15 text-white shrink-0"
          >
            {busyAction === 'version' ? (
              <Loader2 className="w-3.5 h-3.5 animate-spin" />
            ) : (
              'Sync Version'
            )}
          </Button>
        </div>

        <div className="flex items-center gap-1.5">
          <button
            type="button"
            disabled={Boolean(busyAction)}
            onClick={() => runAction('listings', onBulkGenerateListings)}
            className="flex-1 inline-flex items-center justify-center gap-1.5 rounded-lg bg-violet-600/80 hover:bg-violet-600 text-white text-xs font-medium h-8 px-3 transition-colors disabled:opacity-50"
          >
            {busyAction === 'listings' ? (
              <Loader2 className="w-3.5 h-3.5 animate-spin" />
            ) : (
              <Sparkles className="w-3.5 h-3.5" />
            )}
            Bulk Generate Listings ({targetKeys.length})
          </button>
        </div>

        <div className="flex items-center gap-1.5">
          <button
            type="button"
            disabled={Boolean(busyAction)}
            onClick={() => runAction('publish', onBulkPublishAllReady)}
            className="flex-1 inline-flex items-center justify-center gap-1.5 rounded-lg bg-emerald-600 hover:bg-emerald-500 text-white text-xs font-medium h-8 px-3 transition-colors disabled:opacity-50"
          >
            {busyAction === 'publish' ? (
              <Loader2 className="w-3.5 h-3.5 animate-spin" />
            ) : (
              <Rocket className="w-3.5 h-3.5" />
            )}
            Bulk Publish for Review ({targetKeys.length})
          </button>
          <button
            type="button"
            disabled={Boolean(busyAction)}
            onClick={() =>
              runAction('approve', (keys) => onBulkStatus(keys, 'approved'))
            }
            title="Mark selected stores Approved"
            className="inline-flex items-center justify-center gap-1 rounded-lg bg-white/5 hover:bg-white/10 border border-white/10 text-emerald-300 text-xs h-8 px-2.5 transition-colors disabled:opacity-50"
          >
            <CheckCircle2 className="w-3.5 h-3.5" />
          </button>
        </div>
      </div>
    </div>
  );
}