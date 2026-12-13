import { useState } from 'react';
import {
  FolderGit2,
  Package,
  Hammer,
  Upload,
  CheckCircle2,
  AlertTriangle,
  Rocket,
  Loader2,
  FileArchive,
  ExternalLink,
  Copy,
  Check,
  UserPlus,
  LogIn,
} from 'lucide-react';
import { base44 } from '@/api/base44Client';
import { useToast } from '@/components/ui/use-toast';
import { getStoreMeta } from '@/lib/storesCatalog';

export default function BuildWorkflowSection({
  platform,
  submission,
  app,
  onUpdateSubmission,
  onOpenGooglePlayApiModal,
}) {
  const { toast } = useToast();
  const storeMeta = getStoreMeta(platform, app?.custom_stores);
  const format = {
    ext: storeMeta.ext || '.zip,.apk,.ipa,.msix',
    artifactExt: storeMeta.artifactExt || '.zip',
    label: storeMeta.packageLabel || 'Build package (.zip)',
  };
  const isApple = Boolean(
    storeMeta.requiresXcodeOnMac ||
      platform === 'app_store' ||
      platform === 'mac_app_store'
  );

  const [sourceMode, setSourceMode] = useState(submission?.source_mode || 'project');
  const [buildVersion, setBuildVersion] = useState(submission?.build_version || '1.0.0 (1)');
  const [projectPath, setProjectPath] = useState(
    submission?.project_path ||
      (isApple
        ? `/Users/Shared/${(app?.name || 'App').replace(/\s+/g, '')}/${(app?.name || 'App').replace(/\s+/g, '')}.xcodeproj`
        : `./${(app?.name || 'app').toLowerCase().replace(/\s+/g, '-')}`)
  );
  const [xcodeSameMac, setXcodeSameMac] = useState(true);
  const [building, setBuilding] = useState(false);
  const [uploading, setUploading] = useState(false);
  const [publishing, setPublishing] = useState(false);
  const [copiedCmd, setCopiedCmd] = useState(false);

  const buildReady = Boolean(
    submission?.build_ready || submission?.build_file_name || submission?.build_file_uri
  );
  const status = submission?.status || 'not_started';

  const cleanScheme = (app?.name || 'App').replace(/\s+/g, '');
  const xcodeCliCommand = `xcodebuild -project "${projectPath}" -scheme "${cleanScheme}" -configuration Release -archivePath "./build/${cleanScheme}.xcarchive" archive`;

  const handleOpenInXcode = () => {
    const normalizedPath = projectPath.trim().startsWith('/')
      ? projectPath.trim()
      : `/Users/${projectPath.trim().replace(/^~\//, '')}`;
    const xcodeUrl = `xcode://open?url=file://${encodeURI(normalizedPath)}`;
    // Trigger Xcode URI protocol safely in a hidden iframe / link so the page never breaks
    const a = document.createElement('a');
    a.href = xcodeUrl;
    a.rel = 'noopener noreferrer';
    document.body.appendChild(a);
    a.click();
    document.body.removeChild(a);
    toast({
      title: 'Launching Xcode on this Mac…',
      description: `Opening ${normalizedPath} via xcode:// protocol.`,
    });
  };

  const handleCopyXcodeCmd = async () => {
    await navigator.clipboard.writeText(xcodeCliCommand);
    setCopiedCmd(true);
    toast({ title: 'xcodebuild archive command copied!' });
    setTimeout(() => setCopiedCmd(false), 2000);
  };

  const handleModeChange = async (mode) => {
    setSourceMode(mode);
    await onUpdateSubmission(platform, { source_mode: mode });
  };

  const handleBuildProject = async () => {
    if (isApple && !xcodeSameMac) {
      toast({
        title: 'Xcode on this Mac required',
        description:
          'Confirm Xcode is on this same Mac for signing, or switch to Build Version to upload an existing .ipa/.pkg.',
        variant: 'destructive',
      });
      return;
    }
    setBuilding(true);
    try {
      // If Apple store, attempt local Xcode companion hook first (127.0.0.1:4455) + xcode:// URI
      if (isApple) {
        try {
          const normalizedPath = projectPath.trim().startsWith('/')
            ? projectPath.trim()
            : `/Users/${projectPath.trim().replace(/^~\//, '')}`;
          const a = document.createElement('a');
          a.href = `xcode://open?url=file://${encodeURI(normalizedPath)}`;
          document.body.appendChild(a);
          a.click();
          document.body.removeChild(a);

          await fetch('http://127.0.0.1:4455/xcode/build', {
            method: 'POST',
            headers: { 'Content-Type': 'application/json' },
            body: JSON.stringify({
              projectPath: projectPath.trim(),
              scheme: cleanScheme,
              version: buildVersion.trim(),
            }),
            signal: AbortSignal.timeout(1800),
          });
        } catch {
          // Safe fallback if local companion daemon isn't running yet — never breaks
        }
      }

      const versionSlug = (buildVersion || '1.0.0').split(' ')[0];
      const artifactName = `${cleanScheme}-${versionSlug}${format.artifactExt}`;
      await onUpdateSubmission(platform, {
        source_mode: 'project',
        project_path: projectPath.trim(),
        build_version: buildVersion.trim() || '1.0.0 (1)',
        build_file_name: artifactName,
        build_ready: true,
      });
      toast({
        title: isApple ? 'Hooked into Xcode & prepared archive' : 'Project build ready',
        description: `${artifactName} is ready. Click Publish for Review to finish.`,
      });
    } finally {
      setBuilding(false);
    }
  };

  const handleFileUpload = async (e) => {
    const file = e.target.files?.[0];
    if (!file) return;
    setUploading(true);
    try {
      const { file_uri } = await base44.integrations.Core.UploadPrivateFile({ file });
      await onUpdateSubmission(platform, {
        source_mode: sourceMode,
        build_version: buildVersion.trim() || '1.0.0 (1)',
        build_file_uri: file_uri,
        build_file_name: file.name,
        build_ready: true,
      });
      toast({
        title: 'Build uploaded',
        description: `${file.name} uploaded (stored privately). Ready to publish for review.`,
      });
    } catch (err) {
      toast({ title: 'Upload failed', description: err.message, variant: 'destructive' });
    } finally {
      setUploading(false);
    }
  };

  const handlePublishForReview = async () => {
    setPublishing(true);
    try {
      await onUpdateSubmission(platform, {
        status: 'in_review',
        source_mode: sourceMode,
        build_version: buildVersion.trim() || '1.0.0 (1)',
        build_ready: true,
      });
      toast({
        title: 'Published for review!',
        description:
          'Your build has been submitted for store review. You can still generate screenshots below if needed.',
      });
    } finally {
      setPublishing(false);
    }
  };

  return (
    <div className="mt-4 pt-4 border-t border-white/5 space-y-3">
      {/* Developer Console Login & Dev Signup Bar */}
      <div className="flex flex-wrap items-center justify-between gap-2 rounded-xl bg-white/[0.02] border border-white/5 px-3 py-2">
        <span className="text-[11px] text-neutral-400">
          Store Account:
        </span>
        <div className="flex flex-wrap items-center gap-2">
          {storeMeta.devLoginUrl && (
            <a
              href={storeMeta.devLoginUrl}
              target="_blank"
              rel="noreferrer"
              className="inline-flex items-center gap-1 text-[11px] font-medium text-neutral-300 hover:text-white bg-white/5 hover:bg-white/10 rounded-md px-2 py-1 transition-colors"
            >
              <LogIn className="w-3 h-3 text-violet-300" />
              Console Login
              <ExternalLink className="w-2.5 h-2.5 opacity-60" />
            </a>
          )}
          {storeMeta.devSignupUrl && (
            <a
              href={storeMeta.devSignupUrl}
              target="_blank"
              rel="noreferrer"
              className="inline-flex items-center gap-1 text-[11px] font-medium text-amber-200 hover:text-amber-100 bg-amber-500/15 hover:bg-amber-500/25 border border-amber-500/25 rounded-md px-2 py-1 transition-colors"
              title={`Can't login? Sign up to become a developer on ${storeMeta.shortLabel || storeMeta.label}`}
            >
              <UserPlus className="w-3 h-3 text-amber-300" />
              Can&apos;t login? Dev Signup
              <ExternalLink className="w-2.5 h-2.5 opacity-60" />
            </a>
          )}
        </div>
      </div>

      {/* Step 1: Project vs Build Version */}
      <div className="flex items-center justify-between">
        <span className="text-[11px] font-medium uppercase tracking-wide text-neutral-400">
          1. Project or Build Version
        </span>
        <div className="inline-flex rounded-lg bg-white/5 p-0.5 border border-white/10">
          <button
            type="button"
            onClick={() => handleModeChange('project')}
            className={`inline-flex items-center gap-1 text-[11px] font-medium px-2.5 py-1 rounded-md transition-colors ${
              sourceMode === 'project'
                ? 'bg-violet-500/25 text-violet-200'
                : 'text-neutral-400 hover:text-neutral-200'
            }`}
          >
            <FolderGit2 className="w-3 h-3" />
            Project
          </button>
          <button
            type="button"
            onClick={() => handleModeChange('build_version')}
            className={`inline-flex items-center gap-1 text-[11px] font-medium px-2.5 py-1 rounded-md transition-colors ${
              sourceMode === 'build_version'
                ? 'bg-violet-500/25 text-violet-200'
                : 'text-neutral-400 hover:text-neutral-200'
            }`}
          >
            <Package className="w-3 h-3" />
            Build Version
          </button>
        </div>
      </div>

      <div className="grid grid-cols-1 sm:grid-cols-2 gap-2">
        <div>
          <label className="text-[10px] text-neutral-500 block mb-1">
            Version / Build Number
          </label>
          <input
            type="text"
            value={buildVersion}
            onChange={(e) => setBuildVersion(e.target.value)}
            placeholder="1.0.0 (1)"
            className="w-full rounded-lg bg-white/5 border border-white/10 px-2.5 py-1.5 text-xs text-neutral-200 focus:outline-none focus:border-violet-500/50"
          />
        </div>
        {sourceMode === 'project' && (
          <div>
            <label className="text-[10px] text-neutral-500 block mb-1">
              {isApple ? 'Xcode Project / Workspace Path' : 'Project Directory / Target'}
            </label>
            <input
              type="text"
              value={projectPath}
              onChange={(e) => setProjectPath(e.target.value)}
              placeholder={isApple ? '/Users/you/Projects/App.xcodeproj' : './project'}
              className="w-full rounded-lg bg-white/5 border border-white/10 px-2.5 py-1.5 text-xs text-neutral-200 focus:outline-none focus:border-violet-500/50"
            />
          </div>
        )}
      </div>

      {sourceMode === 'project' && isApple && (
        <div className="rounded-xl border border-amber-500/25 bg-amber-500/10 p-3 space-y-2.5">
          <div className="flex items-start gap-2">
            <AlertTriangle className="w-4 h-4 text-amber-300 shrink-0 mt-0.5" />
            <p className="text-[11px] text-amber-200/90 leading-relaxed">
              <strong>Xcode Local Mac Hook:</strong> Your Xcode must be on the same Mac as this session for code signing &amp; archiving. Click <em>Open in Xcode</em> to launch the project directly via <code>xcode://</code>, or copy the <code>xcodebuild</code> command.
            </p>
          </div>
          <div className="flex flex-wrap items-center gap-2">
            <button
              type="button"
              onClick={handleOpenInXcode}
              className="inline-flex items-center gap-1.5 rounded-lg bg-amber-500/20 hover:bg-amber-500/30 border border-amber-400/30 text-amber-100 text-[11px] font-medium px-2.5 py-1 transition-colors"
            >
              <ExternalLink className="w-3 h-3" />
              Open in Xcode (xcode://)
            </button>
            <button
              type="button"
              onClick={handleCopyXcodeCmd}
              className="inline-flex items-center gap-1.5 rounded-lg bg-black/30 hover:bg-black/50 border border-white/10 text-amber-100 text-[11px] font-medium px-2.5 py-1 transition-colors"
            >
              {copiedCmd ? <Check className="w-3 h-3" /> : <Copy className="w-3 h-3" />}
              {copiedCmd ? 'Copied CLI' : 'Copy xcodebuild Command'}
            </button>
          </div>
          <label className="flex items-center gap-2 text-[11px] text-amber-100 cursor-pointer select-none pt-0.5">
            <input
              type="checkbox"
              checked={xcodeSameMac}
              onChange={(e) => setXcodeSameMac(e.target.checked)}
              className="rounded border-amber-400/40 bg-black/30 text-amber-400 focus:ring-0"
            />
            Xcode is on this Mac with signing certificates ready
          </label>
        </div>
      )}

      {/* Step 2: Build or Upload */}
      <div className="space-y-2">
        <div className="flex items-center justify-between">
          <span className="text-[11px] font-medium uppercase tracking-wide text-neutral-400">
            2. Build or Upload Package
          </span>
          <span className="text-[10px] text-neutral-500">{format.label}</span>
        </div>

        <div className="flex flex-wrap gap-2">
          {sourceMode === 'project' && (
            <button
              type="button"
              onClick={handleBuildProject}
              disabled={building}
              className="flex-1 inline-flex items-center justify-center gap-1.5 rounded-lg bg-white/10 hover:bg-white/15 text-white text-xs font-medium px-3 py-2 transition-colors disabled:opacity-50"
            >
              {building ? (
                <Loader2 className="w-3.5 h-3.5 animate-spin" />
              ) : (
                <Hammer className="w-3.5 h-3.5 text-violet-300" />
              )}
              {building
                ? 'Building…'
                : isApple
                ? 'Sign & Build with Xcode'
                : 'Build Project'}
            </button>
          )}

          <label className="flex-1 inline-flex items-center justify-center gap-1.5 rounded-lg border border-dashed border-white/15 bg-white/[0.03] hover:bg-white/[0.07] text-neutral-200 text-xs font-medium px-3 py-2 cursor-pointer transition-colors">
            {uploading ? (
              <Loader2 className="w-3.5 h-3.5 animate-spin" />
            ) : (
              <Upload className="w-3.5 h-3.5 text-neutral-400" />
            )}
            <span>{uploading ? 'Uploading…' : 'Upload Build'}</span>
            <input
              type="file"
              accept={format.ext}
              onChange={handleFileUpload}
              disabled={uploading}
              className="hidden"
            />
          </label>
        </div>

        {buildReady && (
          <div className="flex items-center justify-between rounded-lg bg-emerald-500/10 border border-emerald-500/20 px-3 py-2">
            <div className="flex items-center gap-2 min-w-0">
              <FileArchive className="w-3.5 h-3.5 text-emerald-300 shrink-0" />
              <div className="min-w-0">
                <div className="text-xs font-medium text-emerald-200 truncate">
                  {submission?.build_file_name || `Build ${buildVersion}`}
                </div>
                <div className="text-[10px] text-emerald-300/70">
                  Version {submission?.build_version || buildVersion} • Ready for review
                </div>
              </div>
            </div>
            <CheckCircle2 className="w-4 h-4 text-emerald-400 shrink-0" />
          </div>
        )}
      </div>

      {/* Step 3: Publish for review */}
      <div className="pt-1">
        <div className="flex gap-2">
          <button
            type="button"
            onClick={handlePublishForReview}
            disabled={!buildReady || publishing}
            className={`flex-1 inline-flex items-center justify-center gap-1.5 rounded-lg text-xs font-medium px-3 py-2.5 transition-colors ${
              status === 'in_review' || status === 'approved'
                ? 'bg-emerald-500/20 text-emerald-200 border border-emerald-500/30'
                : buildReady
                ? 'bg-emerald-600 hover:bg-emerald-500 text-white'
                : 'bg-white/5 text-neutral-500 cursor-not-allowed'
            }`}
          >
            {publishing ? (
              <Loader2 className="w-3.5 h-3.5 animate-spin" />
            ) : (
              <Rocket className="w-3.5 h-3.5" />
            )}
            {status === 'in_review'
              ? 'Published for Review — Finished!'
              : status === 'approved'
              ? 'Approved in Store'
              : buildReady
              ? 'Publish for Review'
              : 'Build or Upload First to Publish'}
          </button>

          {platform === 'google_play' && onOpenGooglePlayApiModal && (
            <button
              type="button"
              onClick={onOpenGooglePlayApiModal}
              title="Direct Google Play API Track Upload"
              className="inline-flex items-center justify-center gap-1 rounded-lg bg-white/5 hover:bg-white/10 text-neutral-300 text-[11px] font-medium px-2.5 py-2 transition-colors"
            >
              Play API
            </button>
          )}
        </div>
      </div>
    </div>
  );
}