import { useState } from 'react';
import {
  Dialog,
  DialogContent,
  DialogHeader,
  DialogTitle,
  DialogFooter,
} from '@/components/ui/dialog';
import { Button } from '@/components/ui/button';
import { Input } from '@/components/ui/input';
import { Check, Plus, Sparkles, Copy, Loader2, Store } from 'lucide-react';

export default function MultiStoreListingModal({
  open,
  onOpenChange,
  mode = 'copy', // 'copy' (copy a specific listing to other stores) | 'manage' (add stores & optionally generate listings)
  sourcePlatformLabel,
  sourcePlatformKey,
  fullCatalog,
  enabledStoreKeys,
  submissions,
  onApplyToStores,
  onAddCustomStore,
}) {
  const [selected, setSelected] = useState(() => {
    if (mode === 'copy') {
      return enabledStoreKeys.filter((k) => k !== sourcePlatformKey);
    }
    return [];
  });
  const [actionType, setActionType] = useState(mode === 'copy' ? 'copy' : 'add_and_generate');
  const [customStoreName, setCustomStoreName] = useState('');
  const [busy, setBusy] = useState(false);

  const availableStores =
    mode === 'copy'
      ? fullCatalog.filter((s) => s.key !== sourcePlatformKey)
      : fullCatalog;

  const toggleStore = (key) => {
    setSelected((prev) =>
      prev.includes(key) ? prev.filter((k) => k !== key) : [...prev, key]
    );
  };

  const selectAll = () => {
    setSelected(availableStores.map((s) => s.key));
  };

  const clearAll = () => {
    setSelected([]);
  };

  const handleAddCustom = async () => {
    const trimmed = customStoreName.trim();
    if (!trimmed) return;
    const newStore = await onAddCustomStore(trimmed);
    setCustomStoreName('');
    if (newStore?.key && !selected.includes(newStore.key)) {
      setSelected((prev) => [...prev, newStore.key]);
    }
  };

  const handleSubmit = async () => {
    if (selected.length === 0) return;
    setBusy(true);
    try {
      await onApplyToStores(selected, mode === 'copy' ? 'copy' : actionType);
      onOpenChange(false);
    } finally {
      setBusy(false);
    }
  };

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="sm:max-w-lg bg-[#131319] border-white/10 text-neutral-100">
        <DialogHeader>
          <DialogTitle className="text-base">
            {mode === 'copy'
              ? `Add ${sourcePlatformLabel} Listing to Other Stores`
              : 'Add Stores & Generate Listings'}
          </DialogTitle>
          <p className="text-xs text-neutral-400 mt-1">
            {mode === 'copy'
              ? 'Select as many other stores as you want. This listing will be added to every selected store (and any unselected store not yet on your app will be added automatically).'
              : 'Pick as many stores as you want from the catalog or add your own custom store.'}
          </p>
        </DialogHeader>

        <div className="space-y-4 py-2">
          {/* Quick select bar */}
          <div className="flex items-center justify-between">
            <span className="text-xs text-neutral-400">
              <strong className="text-white">{selected.length}</strong> of {availableStores.length} stores selected
            </span>
            <div className="flex items-center gap-2">
              <button
                type="button"
                onClick={selectAll}
                className="text-xs text-violet-300 hover:text-violet-200 font-medium"
              >
                Select all ({availableStores.length})
              </button>
              <span className="text-neutral-600">•</span>
              <button
                type="button"
                onClick={clearAll}
                className="text-xs text-neutral-400 hover:text-white"
              >
                Clear
              </button>
            </div>
          </div>

          {/* Store grid */}
          <div className="grid grid-cols-2 sm:grid-cols-2 gap-2 max-h-[260px] overflow-y-auto pr-1">
            {availableStores.map((store) => {
              const Icon = store.icon || Store;
              const isSelected = selected.includes(store.key);
              const isEnabled = enabledStoreKeys.includes(store.key);
              const hasListing = Boolean(submissions?.[store.key]?.listing);

              return (
                <button
                  key={store.key}
                  type="button"
                  onClick={() => toggleStore(store.key)}
                  className={`flex items-center justify-between rounded-xl border px-3 py-2.5 text-left transition-all ${
                    isSelected
                      ? 'border-violet-500/60 bg-violet-500/15 text-white'
                      : 'border-white/10 bg-white/[0.03] text-neutral-300 hover:bg-white/[0.06]'
                  }`}
                >
                  <div className="flex items-center gap-2.5 min-w-0">
                    <div
                      className={`grid place-items-center w-7 h-7 rounded-lg shrink-0 ${
                        isSelected ? 'bg-violet-500/30 text-violet-200' : 'bg-white/5 text-neutral-400'
                      }`}
                    >
                      <Icon className="w-3.5 h-3.5" />
                    </div>
                    <div className="min-w-0">
                      <div className="text-xs font-medium truncate">{store.label}</div>
                      <div className="text-[10px] text-neutral-500">
                        {hasListing
                          ? 'Has listing'
                          : isEnabled
                          ? 'Active on app'
                          : 'Will add to app'}
                      </div>
                    </div>
                  </div>
                  <div
                    className={`grid place-items-center w-4 h-4 rounded border shrink-0 ml-2 ${
                      isSelected
                        ? 'bg-violet-500 border-violet-400 text-white'
                        : 'border-white/20 bg-transparent'
                    }`}
                  >
                    {isSelected && <Check className="w-3 h-3" />}
                  </div>
                </button>
              );
            })}
          </div>

          {/* Add custom store */}
          <div className="pt-2 border-t border-white/10">
            <label className="text-[11px] font-medium uppercase tracking-wide text-neutral-400 block mb-1.5">
              Need another store? Add custom store
            </label>
            <div className="flex gap-2">
              <Input
                value={customStoreName}
                onChange={(e) => setCustomStoreName(e.target.value)}
                onKeyDown={(e) => {
                  if (e.key === 'Enter') {
                    e.preventDefault();
                    handleAddCustom();
                  }
                }}
                placeholder="e.g. GOG, Opera Add-ons, Snap Store, Uptodown…"
                className="bg-white/5 border-white/10 text-xs h-8"
              />
              <Button
                type="button"
                size="sm"
                variant="secondary"
                onClick={handleAddCustom}
                disabled={!customStoreName.trim()}
                className="h-8 text-xs bg-white/10 hover:bg-white/15 text-white shrink-0"
              >
                <Plus className="w-3.5 h-3.5 mr-1" />
                Add Store
              </Button>
            </div>
          </div>

          {mode === 'manage' && (
            <div className="pt-2 border-t border-white/10 space-y-1.5">
              <label className="text-[11px] font-medium uppercase tracking-wide text-neutral-400 block">
                Action for selected stores
              </label>
              <div className="grid grid-cols-2 gap-2">
                <button
                  type="button"
                  onClick={() => setActionType('add_and_generate')}
                  className={`flex items-center justify-center gap-1.5 rounded-lg border px-3 py-2 text-xs font-medium transition-colors ${
                    actionType === 'add_and_generate'
                      ? 'border-violet-500/60 bg-violet-500/20 text-violet-200'
                      : 'border-white/10 bg-white/5 text-neutral-400 hover:text-white'
                  }`}
                >
                  <Sparkles className="w-3.5 h-3.5" />
                  Add &amp; Generate AI Listings
                </button>
                <button
                  type="button"
                  onClick={() => setActionType('add_only')}
                  className={`flex items-center justify-center gap-1.5 rounded-lg border px-3 py-2 text-xs font-medium transition-colors ${
                    actionType === 'add_only'
                      ? 'border-violet-500/60 bg-violet-500/20 text-violet-200'
                      : 'border-white/10 bg-white/5 text-neutral-400 hover:text-white'
                  }`}
                >
                  <Plus className="w-3.5 h-3.5" />
                  Add Store Cards Only
                </button>
              </div>
            </div>
          )}
        </div>

        <DialogFooter className="gap-2">
          <Button
            type="button"
            variant="ghost"
            onClick={() => onOpenChange(false)}
            disabled={busy}
            className="text-neutral-300 hover:text-white text-xs"
          >
            Cancel
          </Button>
          <Button
            type="button"
            onClick={handleSubmit}
            disabled={busy || selected.length === 0}
            className="bg-violet-600 hover:bg-violet-500 text-white text-xs"
          >
            {busy ? (
              <>
                <Loader2 className="w-3.5 h-3.5 mr-1.5 animate-spin" />
                Working on {selected.length} {selected.length === 1 ? 'store' : 'stores'}…
              </>
            ) : mode === 'copy' ? (
              <>
                <Copy className="w-3.5 h-3.5 mr-1.5" />
                Add Listing to {selected.length} {selected.length === 1 ? 'Store' : 'Stores'}
              </>
            ) : actionType === 'add_and_generate' ? (
              <>
                <Sparkles className="w-3.5 h-3.5 mr-1.5" />
                Generate Listings for {selected.length} {selected.length === 1 ? 'Store' : 'Stores'}
              </>
            ) : (
              <>
                <Plus className="w-3.5 h-3.5 mr-1.5" />
                Add {selected.length} {selected.length === 1 ? 'Store' : 'Stores'}
              </>
            )}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}