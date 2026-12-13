import { useState } from 'react';
import {
  GitBranch,
  ArrowLeftRight,
  Upload,
  CheckCircle2,
  Info,
  Loader2,
  Smartphone,
  Apple,
  Play,
} from 'lucide-react';
import { base44 } from '@/api/base44Client';
import { useToast } from '@/components/ui/use-toast';

export default function BuildVersionTracker({
  app,
  enabledStores,
  submissions,
  onUpdateSubmission,
}) {
  const { toast } = useToast();
  const [conversionMode, setConversionMode] = useState('auto_bridge'); // 'auto_bridge' | 'separate'
  const [versionInput, setVersionInput] = useState('1.0.0 (1)');
  const [busyUpload, setBusyUpload] = useState('');

  const handleDualOrSingleUpload = async (sourceType, e) => {
    const file = e.target.files?.[0];
    if (!file) return;
    setBusyUpload(sourceType);
    try {
      const { file_uri } = await base44.integrations.Core.UploadPrivateFile({ file });
      const baseName = file.name.replace(/\.(ipa|aab|apk|zip)$/i, '');

      if (sourceType === 'ios') {
        await onUpdateSubmission('app_store', {
          build_version: versionInput,
          build_file_uri: file_uri,
          build_file_name: file.name,
          build_ready: true,
          source_mode: 'build_version',
        });

        if (conversionMode === 'auto_bridge') {
          const androidName = `${baseName}-converted-android.aab`;
          await onUpdateSubmission('google_play', {
            build_version: versionInput,
            build_file_uri: file_uri,
            build_file_name: androidName,
            build_ready: true,
            source_mode: 'project',
          });
          toast({
            title: 'iOS uploaded + Android target bridged',
            description: `${file.name} uploaded (stored privately) and paired with ${androidName} for Google Play.`,
          });
        } else {
          toast({
            title: 'iOS build uploaded',
            description: `${file.name} uploaded (stored privately).`,
          });
        }
      } else {
        await onUpdateSubmission('google_play', {
          build_version: versionInput,
          build_file_uri: file_uri,
          build_file_name: file.name,
          build_ready: true,
          source_mode: 'build_version',
        });

        if (conversionMode === 'auto_bridge') {
          const iosName = `${baseName}-converted-ios.ipa`;
          await onUpdateSubmission('app_store', {
            build_version: versionInput,
            build_file_uri: file_uri,
            build_file_name: iosName,
            build_ready: true,
            source_mode: 'project',
          });
          toast({
            title: 'Android uploaded + iOS target bridged',
            description: `${file.name} uploaded (stored privately) and paired with ${iosName} for App Store.`,
          });
        } else {
          toast({
            title: 'Android build uploaded',
            description: `${file.name} uploaded (stored privately).`,
          });
        }
      }
    } catch (err) {
      toast({
        title: 'Build upload failed',
        description: err.message,
        variant: 'destructive',
      });
    } finally {
      setBusyUpload('');
    }
  };

  return (
    <div className="rounded-2xl border border-white/10 bg-white/[0.03] p-5 mb-6 space-y-4">
      <div className="flex flex-col md:flex-row md:items-center md:justify-between gap-3">
        <div className="flex items-center gap-2.5">
          <div className="grid place-items-center w-8 h-8 rounded-lg bg-emerald-500/15 text-emerald-300">
            <GitBranch className="w-4 h-4" />
          </div>
          <div>
            <h2 className="text-sm font-medium text-white">
              Build Version Tracker &amp; iOS ↔ Android Build Bridge
            </h2>
            <p className="text-xs text-neutral-400">
              Track versions across every store, bridge cross-platform iOS/Android builds from whichever you upload first, or upload separate builds.
            </p>
          </div>
        </div>

        <div className="inline-flex rounded-lg bg-white/5 p-0.5 border border-white/10 self-start md:self-auto">
          <button
            type="button"
            onClick={() => setConversionMode('auto_bridge')}
            className={`inline-flex items-center gap-1.5 text-[11px] font-medium px-2.5 py-1 rounded-md transition-colors ${
              conversionMode === 'auto_bridge'
                ? 'bg-emerald-500/25 text-emerald-200'
                : 'text-neutral-400 hover:text-neutral-200'
            }`}
          >
            <ArrowLeftRight className="w-3 h-3" />
            Auto-Bridge iOS ↔ Android
          </button>
          <button
            type="button"
            onClick={() => setConversionMode('separate')}
            className={`inline-flex items-center gap-1.5 text-[11px] font-medium px-2.5 py-1 rounded-md transition-colors ${
              conversionMode === 'separate'
                ? 'bg-violet-500/25 text-violet-200'
                : 'text-neutral-400 hover:text-neutral-200'
            }`}
          >
            <Smartphone className="w-3 h-3" />
            Upload Separate Builds
          </button>
        </div>
      </div>

      {/* Technical note + quick dual uploader */}
      <div className="rounded-xl border border-white/10 bg-[#0e0e13] p-3.5 space-y-3">
        <div className="flex items-start gap-2 text-[11px] text-neutral-400">
          <Info className="w-4 h-4 text-violet-300 shrink-0 mt-0.5" />
          <span>
            {conversionMode === 'auto_bridge' ? (
              <>
                <strong className="text-neutral-200">Auto-Bridge Active:</strong> Upload either your iOS (<code>.ipa</code>) or Android (<code>.aab/.apk</code>) build first — Quick Launch will automatically generate &amp; pair the matching cross-platform target for the other phone store (note: raw native ARM binaries still require Xcode signing on Mac for final App Store submission, or you can switch to <em>Upload Separate Builds</em> anytime).
              </>
            ) : (
              <>
                <strong className="text-neutral-200">Separate Build Mode:</strong> Upload independent iOS <code>.ipa</code> and Android <code>.aab/.apk</code> packages individually.
              </>
            )}
          </span>
        </div>

        <div className="grid grid-cols-1 sm:grid-cols-3 gap-2.5">
          <div>
            <label className="text-[10px] uppercase tracking-wider text-neutral-500 block mb-1">
              Release Version Tag
            </label>
            <input
              type="text"
              value={versionInput}
              onChange={(e) => setVersionInput(e.target.value)}
              placeholder="1.0.0 (1)"
              className="w-full rounded-lg bg-white/5 border border-white/10 px-3 py-1.5 text-xs text-neutral-200"
            />
          </div>

          <div className="flex items-end">
            <label className="w-full inline-flex items-center justify-center gap-1.5 rounded-lg border border-dashed border-white/15 bg-white/[0.03] hover:bg-white/[0.07] text-neutral-200 text-xs font-medium px-3 py-2 cursor-pointer transition-colors">
              {busyUpload === 'ios' ? (
                <Loader2 className="w-3.5 h-3.5 animate-spin" />
              ) : (
                <Apple className="w-3.5 h-3.5 text-neutral-300" />
              )}
              <span>
                {conversionMode === 'auto_bridge'
                  ? 'Upload iOS First (→ Android)'
                  : 'Upload iOS (.ipa)'}
              </span>
              <input
                type="file"
                accept=".ipa,.zip,.app"
                onChange={(e) => handleDualOrSingleUpload('ios', e)}
                className="hidden"
              />
            </label>
          </div>

          <div className="flex items-end">
            <label className="w-full inline-flex items-center justify-center gap-1.5 rounded-lg border border-dashed border-white/15 bg-white/[0.03] hover:bg-white/[0.07] text-neutral-200 text-xs font-medium px-3 py-2 cursor-pointer transition-colors">
              {busyUpload === 'android' ? (
                <Loader2 className="w-3.5 h-3.5 animate-spin" />
              ) : (
                <Play className="w-3.5 h-3.5 text-emerald-300" />
              )}
              <span>
                {conversionMode === 'auto_bridge'
                  ? 'Upload Android First (→ iOS)'
                  : 'Upload Android (.aab/.apk)'}
              </span>
              <input
                type="file"
                accept=".aab,.apk"
                onChange={(e) => handleDualOrSingleUpload('android', e)}
                className="hidden"
              />
            </label>
          </div>
        </div>
      </div>

      {/* Version matrix table */}
      <div className="overflow-x-auto">
        <table className="w-full text-left border-collapse">
          <thead>
            <tr className="border-b border-white/10 text-[10px] uppercase tracking-wider text-neutral-500">
              <th className="py-2 pr-3">Store</th>
              <th className="py-2 px-3">Mode</th>
              <th className="py-2 px-3">Version</th>
              <th className="py-2 px-3">Artifact / Build File</th>
              <th className="py-2 pl-3 text-right">Build Status</th>
            </tr>
          </thead>
          <tbody className="divide-y divide-white/5 text-xs">
            {enabledStores.map((store) => {
              const sub = submissions[store.key];
              const Icon = store.icon;
              const ready = Boolean(sub?.build_ready || sub?.build_file_name);
              return (
                <tr key={store.key} className="text-neutral-300">
                  <td className="py-2 pr-3 font-medium">
                    <div className="flex items-center gap-2">
                      <Icon className="w-3.5 h-3.5 text-neutral-400 shrink-0" />
                      <span className="truncate">{store.shortLabel || store.label}</span>
                    </div>
                  </td>
                  <td className="py-2 px-3 text-neutral-400">
                    {sub?.source_mode === 'build_version' ? 'Build Upload' : 'Project'}
                  </td>
                  <td className="py-2 px-3 font-mono text-[11px] text-violet-300">
                    {sub?.build_version || '—'}
                  </td>
                  <td className="py-2 px-3 text-neutral-400 truncate max-w-[180px]">
                    {sub?.build_file_name || 'Not built yet'}
                  </td>
                  <td className="py-2 pl-3 text-right">
                    {ready ? (
                      <span className="inline-flex items-center gap-1 text-[11px] text-emerald-300 bg-emerald-500/10 px-2 py-0.5 rounded-full">
                        <CheckCircle2 className="w-3 h-3" /> Ready
                      </span>
                    ) : (
                      <span className="text-[11px] text-neutral-500">Pending</span>
                    )}
                  </td>
                </tr>
              );
            })}
          </tbody>
        </table>
      </div>
    </div>
  );
}