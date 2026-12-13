import { useState } from 'react';
import { Rocket, Upload, Loader2, X, FileArchive } from 'lucide-react';
import { base44 } from '@/api/base44Client';
import { useToast } from '@/components/ui/use-toast';

export default function GooglePlayPublish({ app, onPublished, onClose }) {
  const { toast } = useToast();
  const [packageName, setPackageName] = useState(app.google_play_package || '');
  const [file, setFile] = useState(null);
  const [track, setTrack] = useState('production');
  const [releaseNotes, setReleaseNotes] = useState('');
  const [busy, setBusy] = useState(false);
  const [stage, setStage] = useState('');

  const handlePublish = async () => {
    if (!packageName.trim()) {
      toast({ title: 'Package name required', variant: 'destructive' });
      return;
    }
    if (!file) {
      toast({ title: 'Build file required', variant: 'destructive' });
      return;
    }

    try {
      setBusy(true);
      setStage('Saving package name…');
      await base44.entities.App.update(app.id, { google_play_package: packageName.trim() });

      setStage('Uploading build (stored privately)…');
      const { file_uri } = await base44.integrations.Core.UploadPrivateFile({ file });

      setStage('Publishing to Google Play…');
      const res = await base44.functions.invoke('publishToGooglePlay', {
        appId: app.id,
        fileUri: file_uri,
        track,
        releaseNotes: releaseNotes.trim() || undefined,
      });
      toast({
        title: 'Published to Google Play',
        description: `Version ${res.data.versionCode} submitted to ${track}`,
      });
      onPublished();
    } catch (e) {
      toast({ title: 'Publish failed', description: e.message, variant: 'destructive' });
    } finally {
      setBusy(false);
      setStage('');
    }
  };

  return (
    <div
      className="fixed inset-0 z-50 flex items-center justify-center bg-black/60 backdrop-blur-sm p-4"
      onClick={onClose}
    >
      <div
        className="w-full max-w-md rounded-2xl border border-white/10 bg-[#131319] p-6 shadow-2xl"
        onClick={(e) => e.stopPropagation()}
      >
        <div className="flex items-center justify-between mb-5">
          <div className="flex items-center gap-2">
            <div className="grid place-items-center w-8 h-8 rounded-lg bg-green-500/15">
              <Rocket className="w-4 h-4 text-green-300" />
            </div>
            <h3 className="font-medium text-sm">Publish to Google Play</h3>
          </div>
          <button onClick={onClose} className="text-neutral-500 hover:text-white">
            <X className="w-4 h-4" />
          </button>
        </div>

        <div className="space-y-4">
          <div>
            <label className="text-[11px] font-medium uppercase tracking-wide text-neutral-500 mb-1.5 block">
              Package name
            </label>
            <input
              type="text"
              value={packageName}
              onChange={(e) => setPackageName(e.target.value)}
              placeholder="com.example.myapp"
              className="w-full rounded-lg bg-white/5 border border-white/10 px-3 py-2 text-sm text-neutral-200 placeholder-neutral-600 focus:outline-none focus:border-green-500/50"
            />
          </div>

          <div>
            <label className="text-[11px] font-medium uppercase tracking-wide text-neutral-500 mb-1.5 block">
              Build file (.aab or .apk)
            </label>
            <label className="flex items-center gap-2 rounded-lg border border-dashed border-white/10 bg-white/[0.02] px-3 py-3 cursor-pointer hover:border-white/20 transition-colors">
              {file ? (
                <>
                  <FileArchive className="w-4 h-4 text-green-400 shrink-0" />
                  <span className="text-sm text-neutral-300 truncate flex-1">{file.name}</span>
                  <span className="text-[11px] text-neutral-500 shrink-0">
                    {(file.size / 1024 / 1024).toFixed(1)} MB
                  </span>
                </>
              ) : (
                <>
                  <Upload className="w-4 h-4 text-neutral-500 shrink-0" />
                  <span className="text-sm text-neutral-500">Choose file…</span>
                </>
              )}
              <input
                type="file"
                accept=".aab,.apk"
                className="hidden"
                onChange={(e) => setFile(e.target.files[0])}
              />
            </label>
          </div>

          <div>
            <label className="text-[11px] font-medium uppercase tracking-wide text-neutral-500 mb-1.5 block">
              Track
            </label>
            <select
              value={track}
              onChange={(e) => setTrack(e.target.value)}
              className="w-full rounded-lg bg-white/5 border border-white/10 px-3 py-2 text-sm text-neutral-200 focus:outline-none focus:border-green-500/50"
            >
              <option value="production">Production</option>
              <option value="internal">Internal testing</option>
              <option value="alpha">Closed testing (alpha)</option>
              <option value="beta">Open testing (beta)</option>
            </select>
          </div>

          <div>
            <label className="text-[11px] font-medium uppercase tracking-wide text-neutral-500 mb-1.5 block">
              Release notes (optional)
            </label>
            <textarea
              value={releaseNotes}
              onChange={(e) => setReleaseNotes(e.target.value)}
              placeholder="What's new in this release…"
              rows={2}
              className="w-full rounded-lg bg-white/5 border border-white/10 px-3 py-2 text-sm text-neutral-200 placeholder-neutral-600 focus:outline-none focus:border-green-500/50 resize-none"
            />
          </div>

          <button
            onClick={handlePublish}
            disabled={busy}
            className="w-full inline-flex items-center justify-center gap-2 rounded-lg bg-green-600 text-white text-sm font-medium px-4 py-2.5 hover:bg-green-500 transition-colors disabled:opacity-50"
          >
            {busy ? (
              <>
                <Loader2 className="w-4 h-4 animate-spin" />
                {stage || 'Working…'}
              </>
            ) : (
              <>
                <Rocket className="w-4 h-4" />
                Upload &amp; Submit
              </>
            )}
          </button>
        </div>
      </div>
    </div>
  );
}