import { useEffect, useState, useCallback } from 'react';
import { useParams, Link, useNavigate } from 'react-router-dom';
import { ArrowLeft, Trash2, Loader2, Plus, Sparkles } from 'lucide-react';
import { base44 } from '@/api/base44Client';
import { useToast } from '@/components/ui/use-toast';
import PlatformCard from '@/components/PlatformCard';
import AiDescriptionCard from '@/components/AiDescriptionCard';
import MultiStoreListingModal from '@/components/MultiStoreListingModal';
import BulkStoreManager from '@/components/BulkStoreManager';
import BuildVersionTracker from '@/components/BuildVersionTracker';
import CloudAndInfraBar from '@/components/CloudAndInfraBar';
import { getAllStoresForApp, getStoreMeta } from '@/lib/storesCatalog';

export default function AppDetail() {
  const { id } = useParams();
  const navigate = useNavigate();
  const { toast } = useToast();
  const [app, setApp] = useState(null);
  const [submissions, setSubmissions] = useState({});
  const [loading, setLoading] = useState(true);
  const [multiModal, setMultiModal] = useState({
    open: false,
    mode: 'manage',
    sourcePlatformKey: null,
    sourcePlatformLabel: '',
    sourceListing: null,
  });

  const loadData = useCallback(async () => {
    setLoading(true);
    try {
      const appData = await base44.entities.App.get(id);
      setApp(appData);
      const { items } = await base44.entities.Submission.filter({ app: id }, { limit: 50 });
      const map = {};
      items.forEach((s) => { map[s.platform] = s; });
      setSubmissions(map);
    } catch (e) {
      toast({ title: 'Failed to load app', description: e.message, variant: 'destructive' });
    } finally {
      setLoading(false);
    }
  }, [id]);

  useEffect(() => { loadData(); }, [loadData]);

  useEffect(() => {
    const unsub = base44.entities.Submission.subscribe(() => loadData());
    return unsub;
  }, [loadData]);

  const upsertSubmission = async (platform, patch) => {
    const existing = submissions[platform];
    if (existing) {
      const updated = await base44.entities.Submission.update(existing.id, patch);
      setSubmissions((s) => ({ ...s, [platform]: updated }));
    } else {
      const created = await base44.entities.Submission.create({ app: id, platform, status: 'not_started', ...patch });
      setSubmissions((s) => ({ ...s, [platform]: created }));
    }
  };

  const handleSaveAiDescription = async (ai_description) => {
    try {
      const updated = await base44.entities.App.update(id, { ai_description });
      setApp(updated);
      toast({ title: 'AI description saved', description: 'Future listings and screenshots will use this context.' });
    } catch (e) {
      toast({ title: 'Failed to save AI description', description: e.message, variant: 'destructive' });
    }
  };

  const handleSaveCloudLinks = async (cloud_links) => {
    try {
      const updated = await base44.entities.App.update(id, { cloud_links });
      setApp(updated);
    } catch (e) {
      toast({ title: 'Failed to save cloud links', description: e.message, variant: 'destructive' });
    }
  };

  const handleBulkStatus = async (keys, status) => {
    for (const k of keys) {
      await upsertSubmission(k, { status });
    }
    toast({ title: `Updated ${keys.length} stores to ${status.replace('_', ' ')}` });
  };

  const handleBulkVersion = async (keys, build_version) => {
    for (const k of keys) {
      await upsertSubmission(k, { build_version });
    }
    toast({ title: `Synced version ${build_version} across ${keys.length} stores` });
  };

  const handleBulkGenerateListings = async (keys) => {
    for (const k of keys) {
      const meta = getStoreMeta(k, app?.custom_stores);
      const res = await base44.functions.invoke('generateListing', {
        appId: id,
        platform: k,
        platformLabel: meta.label,
        aiDescription: app.ai_description || '',
      });
      await upsertSubmission(k, { listing: res.data.listing });
    }
    toast({ title: `Generated AI listings for ${keys.length} stores` });
  };

  const handleBulkPublishAllReady = async (keys) => {
    for (const k of keys) {
      await upsertSubmission(k, { status: 'in_review', build_ready: true });
    }
    toast({ title: `Published ${keys.length} stores for review!` });
  };

  const handleAddAllCatalogStores = async () => {
    const { fullCatalog } = getAllStoresForApp(app, submissions);
    const allKeys = fullCatalog.map((s) => s.key);
    const updated = await base44.entities.App.update(id, { enabled_stores: allKeys });
    setApp(updated);
    toast({ title: `All ${allKeys.length} relevant stores enabled!` });
  };

  const handleGenerateListing = async (platform) => {
    try {
      const storeMeta = getStoreMeta(platform, app?.custom_stores);
      const res = await base44.functions.invoke('generateListing', {
        appId: id,
        platform,
        platformLabel: storeMeta.label,
        aiDescription: app.ai_description || '',
      });
      const listing = res.data.listing;
      await upsertSubmission(platform, { listing });
      toast({ title: `${storeMeta.label} listing generated`, description: 'Generated using your app details and AI description.' });
    } catch (e) {
      toast({ title: 'Generation failed', description: e.message, variant: 'destructive' });
    }
  };

  const ensureStoresEnabled = async (storeKeysToAdd) => {
    const { enabledStores } = getAllStoresForApp(app, submissions);
    const currentKeys = enabledStores.map((s) => s.key);
    const merged = Array.from(new Set([...currentKeys, ...storeKeysToAdd]));
    if (merged.length !== currentKeys.length) {
      const updated = await base44.entities.App.update(id, { enabled_stores: merged });
      setApp(updated);
    }
  };

  const handleAddCustomStore = async (label) => {
    const key = label
      .toLowerCase()
      .replace(/[^a-z0-9]+/g, '_')
      .replace(/^_|_$/g, '');
    if (!key) return null;
    const existingCustom = Array.isArray(app?.custom_stores) ? app.custom_stores : [];
    const alreadyExists = existingCustom.some((c) => c.key === key);
    const nextCustom = alreadyExists ? existingCustom : [...existingCustom, { key, label }];
    const { enabledStores } = getAllStoresForApp(app, submissions);
    const nextEnabled = Array.from(new Set([...enabledStores.map((s) => s.key), key]));
    const updated = await base44.entities.App.update(id, {
      custom_stores: nextCustom,
      enabled_stores: nextEnabled,
    });
    setApp(updated);
    toast({ title: `${label} added`, description: 'Custom store added to your app.' });
    return { key, label };
  };

  const handleApplyToStores = async (targetStoreKeys, action) => {
    await ensureStoresEnabled(targetStoreKeys);

    if (action === 'copy' && multiModal.sourceListing) {
      for (const targetKey of targetStoreKeys) {
        const meta = getStoreMeta(targetKey, app?.custom_stores);
        await upsertSubmission(targetKey, {
          listing: {
            ...multiModal.sourceListing,
            category: multiModal.sourceListing.category || app?.category || 'Apps',
          },
        });
      }
      toast({
        title: `Listing added to ${targetStoreKeys.length} ${targetStoreKeys.length === 1 ? 'store' : 'stores'}`,
        description: 'All selected stores now have this listing ready.',
      });
    } else if (action === 'add_and_generate') {
      for (const targetKey of targetStoreKeys) {
        const meta = getStoreMeta(targetKey, app?.custom_stores);
        const res = await base44.functions.invoke('generateListing', {
          appId: id,
          platform: targetKey,
          platformLabel: meta.label,
          aiDescription: app.ai_description || '',
        });
        await upsertSubmission(targetKey, { listing: res.data.listing });
      }
      toast({
        title: `Generated listings for ${targetStoreKeys.length} ${targetStoreKeys.length === 1 ? 'store' : 'stores'}`,
        description: 'Tailored store listings are ready below.',
      });
    } else {
      for (const targetKey of targetStoreKeys) {
        if (!submissions[targetKey]) {
          await upsertSubmission(targetKey, { status: 'not_started' });
        }
      }
      toast({
        title: `Added ${targetStoreKeys.length} ${targetStoreKeys.length === 1 ? 'store' : 'stores'}`,
      });
    }
  };

  const handleGenerateScreenshot = async (platform, device) => {
    try {
      const combinedDescription = [app.ai_description, app.description, app.tagline].filter(Boolean).join(' — ');
      const res = await base44.functions.invoke('generateScreenshot', {
        appName: app.name,
        description: combinedDescription,
        device,
      });
      const url = res.data.url;
      const existing = submissions[platform];
      const current = existing?.screenshots || [];
      await upsertSubmission(platform, { screenshots: [...current, url] });
      toast({ title: 'Device screenshot generated' });
    } catch (e) {
      toast({ title: 'Screenshot failed', description: e.message, variant: 'destructive' });
    }
  };

  const handleStatusChange = async (platform, status) => {
    try {
      await upsertSubmission(platform, { status });
    } catch (e) {
      toast({ title: 'Update failed', description: e.message, variant: 'destructive' });
    }
  };

  const handleDelete = async () => {
    try {
      await base44.entities.App.delete(id);
      toast({ title: 'App deleted' });
      navigate('/apps');
    } catch (e) {
      toast({ title: 'Delete failed', description: e.message, variant: 'destructive' });
    }
  };

  if (loading) {
    return (
      <div className="grid place-items-center h-64">
        <Loader2 className="w-6 h-6 animate-spin text-neutral-500" />
      </div>
    );
  }

  if (!app) {
    return (
      <div className="px-6 py-10 text-center text-neutral-400">
        App not found. <Link to="/apps" className="underline">Back to apps</Link>
      </div>
    );
  }

  return (
    <div className="px-6 md:px-10 py-8 max-w-5xl mx-auto">
      <Link to="/apps" className="inline-flex items-center gap-1.5 text-xs text-neutral-400 hover:text-white mb-6">
        <ArrowLeft className="w-3.5 h-3.5" /> All apps
      </Link>

      <div className="flex items-start gap-4 mb-8">
        <div className={`grid place-items-center w-14 h-14 rounded-2xl bg-gradient-to-br ${app.accent || 'from-violet-500 to-indigo-500'} text-white font-semibold text-2xl shrink-0`}>
          {app.name?.[0]}
        </div>
        <div className="flex-1 min-w-0">
          <h1 className="text-2xl font-semibold tracking-tight">{app.name}</h1>
          {app.tagline && <p className="text-sm text-neutral-400 mt-0.5">{app.tagline}</p>}
          {app.description && <p className="text-sm text-neutral-500 mt-2 max-w-2xl leading-relaxed">{app.description}</p>}
          {app.category && <span className="inline-block mt-2 text-[11px] text-neutral-400 bg-white/5 rounded-md px-2 py-0.5">{app.category}</span>}
        </div>
        <button onClick={handleDelete} className="text-neutral-500 hover:text-rose-400 transition-colors p-2">
          <Trash2 className="w-4 h-4" />
        </button>
      </div>

      <AiDescriptionCard app={app} onSave={handleSaveAiDescription} />

      {(() => {
        const { enabledStores, fullCatalog } = getAllStoresForApp(app, submissions);
        const enabledKeys = enabledStores.map((s) => s.key);
        const handleBulkSyncDriveBuilds = async (driveFiles, versionTag) => {
          const primaryFile = driveFiles[0];
          const imageFiles = driveFiles.filter((f) => (f.mimeType || '').startsWith('image/'));
          for (const store of enabledStores) {
            const existing = submissions[store.key];
            const patch = {
              source_mode: 'build_version',
              build_version: versionTag || existing?.build_version || '1.0.0',
              build_file_name: primaryFile.name,
              build_file_uri: primaryFile.webViewLink || `gdrive://${primaryFile.id}`,
              build_ready: true,
            };
            if (imageFiles.length > 0) {
              const existingShots = existing?.screenshots || [];
              const newShots = imageFiles
                .map((img) => img.thumbnailLink || img.webContentLink || img.webViewLink)
                .filter(Boolean);
              patch.screenshots = Array.from(new Set([...existingShots, ...newShots]));
            }
            await upsertSubmission(store.key, patch);
          }
        };
        return (
          <>
            <CloudAndInfraBar
              app={app}
              enabledStores={enabledStores}
              onSaveCloudLinks={handleSaveCloudLinks}
              onBulkSyncDriveBuilds={handleBulkSyncDriveBuilds}
            />

            <BuildVersionTracker
              app={app}
              enabledStores={enabledStores}
              submissions={submissions}
              onUpdateSubmission={upsertSubmission}
            />

            <BulkStoreManager
              enabledStores={enabledStores}
              fullCatalog={fullCatalog}
              submissions={submissions}
              onBulkStatus={handleBulkStatus}
              onBulkVersion={handleBulkVersion}
              onBulkGenerateListings={handleBulkGenerateListings}
              onBulkPublishAllReady={handleBulkPublishAllReady}
              onAddAllCatalogStores={handleAddAllCatalogStores}
            />

            <div className="flex flex-col sm:flex-row sm:items-center sm:justify-between gap-2 mb-3">
              <div>
                <h2 className="text-sm font-medium text-neutral-200">
                  Store submissions ({enabledStores.length} {enabledStores.length === 1 ? 'store' : 'stores'})
                </h2>
                <p className="text-xs text-neutral-500">
                  Add as many stores as you want, or copy/generate listings across multiple stores at once.
                </p>
              </div>
              <div className="flex items-center gap-2">
                <button
                  type="button"
                  onClick={() =>
                    setMultiModal({
                      open: true,
                      mode: 'manage',
                      sourcePlatformKey: null,
                      sourcePlatformLabel: '',
                      sourceListing: null,
                    })
                  }
                  className="inline-flex items-center gap-1.5 rounded-lg bg-violet-600 hover:bg-violet-500 text-white text-xs font-medium px-3 py-2 transition-colors"
                >
                  <Plus className="w-3.5 h-3.5" />
                  Add Stores / Multi-Store Listing
                </button>
              </div>
            </div>

            <div className="grid grid-cols-1 md:grid-cols-2 gap-4">
              {enabledStores.map((store) => (
                <PlatformCard
                  key={store.key}
                  platform={store.key}
                  storeMeta={store}
                  submission={submissions[store.key]}
                  app={app}
                  onGenerateListing={handleGenerateListing}
                  onGenerateScreenshot={handleGenerateScreenshot}
                  onStatusChange={handleStatusChange}
                  onUpdateSubmission={upsertSubmission}
                  onOpenCopyListingModal={(platformKey, platformLabel, listing) =>
                    setMultiModal({
                      open: true,
                      mode: 'copy',
                      sourcePlatformKey: platformKey,
                      sourcePlatformLabel: platformLabel,
                      sourceListing: listing,
                    })
                  }
                />
              ))}
            </div>

            {multiModal.open && (
              <MultiStoreListingModal
                open={multiModal.open}
                onOpenChange={(open) => setMultiModal((m) => ({ ...m, open }))}
                mode={multiModal.mode}
                sourcePlatformKey={multiModal.sourcePlatformKey}
                sourcePlatformLabel={multiModal.sourcePlatformLabel}
                fullCatalog={fullCatalog}
                enabledStoreKeys={enabledKeys}
                submissions={submissions}
                onApplyToStores={handleApplyToStores}
                onAddCustomStore={handleAddCustomStore}
              />
            )}
          </>
        );
      })()}
    </div>
  );
}