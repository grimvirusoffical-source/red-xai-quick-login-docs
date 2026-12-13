import { useState } from 'react';
import {
  Cloud,
  HardDrive,
  Database,
  Server,
  Terminal,
  Copy,
  Check,
  ExternalLink,
  Link2,
  Sparkles,
  Lock,
} from 'lucide-react';
import {
  Dialog,
  DialogContent,
  DialogHeader,
  DialogTitle,
} from '@/components/ui/dialog';
import { Button } from '@/components/ui/button';
import { Input } from '@/components/ui/input';
import { Textarea } from '@/components/ui/textarea';
import { useToast } from '@/components/ui/use-toast';
import GoogleDriveBrowserModal from '@/components/GoogleDriveBrowserModal';

const GPT_COMPANION_PROMPT = `You are a senior systems & cross-platform engineer. I have a Quick Launch multi-store app publishing dashboard (React + Vite + Tailwind + Base44 backend) and I want to turn it into a full native desktop & local build companion app (Electron / Tauri / macOS Swift bridge) so it is NOT just a web-based app.

Please build the complete local native bridge + desktop companion with the following capabilities:
1. Local Xcode Signing & Archive Daemon (http://127.0.0.1:4455/xcode/build):
   - Hooks directly into Xcode on the same Mac via \`xcodebuild -workspace / -project ... -scheme ... -configuration Release archive\` and \`xcodebuild -exportArchive\`.
   - Verifies local Apple Developer signing certificates & provisioning profiles via \`security find-identity -v -p codesigning\` and \`xcrun altool\` / \`xcrun notarytool\`.
   - If the user is not logged into a store's developer account, opens the store's specific Developer Signup / Enrollment URL automatically.
2. Cross-Platform iOS <-> Android Build Pipeline:
   - Detects React Native, Flutter, Capacitor, Unity, or Kotlin Multiplatform source folders and compiles both \`.ipa\` (via Xcode on Mac) and \`.aab/.apk\` (via Gradle) from a single version tag, or lets the user upload separate builds.
3. Cloud Drive & Gen Dragoon Cloud SSD Mount Linking:
   - Native filesystem & OAuth mount support for Google Drive, Microsoft OneDrive, Apple iCloud Drive (\`~/Library/Mobile Documents/com~apple~CloudDocs\`), and my custom Gen Dragoon Cloud SSD storage protocol (configurable endpoint, mount path, and API token) to pull project folders and push signed build artifacts directly.
4. Store API Uploaders & Stripe Billing Hook:
   - Automated CLI/API uploaders for App Store Connect API, Google Play Android Publisher API, Microsoft Partner Center API, Steamworks \`steamcmd\`, Epic BuildPatchTool, and itch.io \`butler\`.
   - Stripe subscription & license verification webhook handler.
5. Future hooks reserved for RED-XAI Hosting and RED-XAI-DB endpoints.

Provide the complete local Node/Rust/Swift bridge server code, the desktop packaging config, and step-by-step setup instructions.`;

export default function CloudAndInfraBar({
  app,
  enabledStores = [],
  onSaveCloudLinks,
  onBulkSyncDriveBuilds,
}) {
  const { toast } = useToast();
  const [cloudModal, setCloudModal] = useState(null); // 'gdrive' | 'onedrive' | 'icloud' | 'dragoon' | 'gpt_prompt'
  const [driveBrowserOpen, setDriveBrowserOpen] = useState(false);
  const [copiedPrompt, setCopiedPrompt] = useState(false);

  const existingLinks = app?.cloud_links || {};
  const [linksForm, setLinksForm] = useState({
    google_drive_url: existingLinks.google_drive_url || '',
    onedrive_url: existingLinks.onedrive_url || '',
    icloud_url: existingLinks.icloud_url || '',
    dragoon_endpoint: existingLinks.dragoon_endpoint || '',
    dragoon_config: existingLinks.dragoon_config || '',
  });

  const handleSave = async () => {
    await onSaveCloudLinks?.(linksForm);
    toast({
      title: 'Cloud & SSD linking saved',
      description: 'Your cloud build folders and Gen Dragoon Cloud SSD settings are linked.',
    });
    setCloudModal(null);
  };

  const handleCopyGptPrompt = async () => {
    await navigator.clipboard.writeText(GPT_COMPANION_PROMPT);
    setCopiedPrompt(true);
    toast({ title: 'GPT prompt copied to clipboard!' });
    setTimeout(() => setCopiedPrompt(false), 2500);
  };

  return (
    <div className="rounded-2xl border border-white/10 bg-white/[0.03] p-5 mb-6 space-y-4">
      <div>
        <h2 className="text-sm font-medium text-white">
          Cloud Build Storage, Gen Dragoon SSD &amp; Infrastructure
        </h2>
        <p className="text-xs text-neutral-400">
          Link Google Drive, OneDrive, Apple iCloud, or your Gen Dragoon Cloud SSD project config for builds.
        </p>
      </div>

      {/* Cloud & Infra buttons grid */}
      <div className="grid grid-cols-2 sm:grid-cols-3 lg:grid-cols-6 gap-2.5">
        <button
          type="button"
          onClick={() => setDriveBrowserOpen(true)}
          className="flex flex-col items-start gap-1.5 rounded-xl border border-sky-500/30 bg-sky-500/[0.06] hover:bg-sky-500/[0.12] p-3 text-left transition-colors"
        >
          <div className="flex items-center justify-between w-full">
            <Cloud className="w-4 h-4 text-sky-400" />
            <span className="text-[10px] text-emerald-300 font-medium">
              Connected • Browse
            </span>
          </div>
          <div className="text-xs font-medium text-neutral-100">Google Drive</div>
          <div className="text-[10px] text-sky-200/70 truncate w-full">
            {linksForm.google_drive_url || 'Browse files & bulk sync'}
          </div>
        </button>

        <button
          type="button"
          onClick={() => setCloudModal('onedrive')}
          className="flex flex-col items-start gap-1.5 rounded-xl border border-white/10 bg-white/[0.03] hover:bg-white/[0.07] p-3 text-left transition-colors"
        >
          <div className="flex items-center justify-between w-full">
            <Cloud className="w-4 h-4 text-blue-400" />
            <span className="text-[10px] text-blue-300">
              {linksForm.onedrive_url ? 'Linked' : 'Link'}
            </span>
          </div>
          <div className="text-xs font-medium text-neutral-200">OneDrive</div>
          <div className="text-[10px] text-neutral-500 truncate w-full">
            {linksForm.onedrive_url || 'Connect OneDrive'}
          </div>
        </button>

        <button
          type="button"
          onClick={() => setCloudModal('icloud')}
          className="flex flex-col items-start gap-1.5 rounded-xl border border-white/10 bg-white/[0.03] hover:bg-white/[0.07] p-3 text-left transition-colors"
        >
          <div className="flex items-center justify-between w-full">
            <Cloud className="w-4 h-4 text-indigo-300" />
            <span className="text-[10px] text-indigo-300">
              {linksForm.icloud_url ? 'Linked' : 'Link'}
            </span>
          </div>
          <div className="text-xs font-medium text-neutral-200">Apple iCloud</div>
          <div className="text-[10px] text-neutral-500 truncate w-full">
            {linksForm.icloud_url || 'iCloud Drive path'}
          </div>
        </button>

        <button
          type="button"
          onClick={() => setCloudModal('dragoon')}
          className="flex flex-col items-start gap-1.5 rounded-xl border border-amber-500/30 bg-amber-500/[0.06] hover:bg-amber-500/[0.12] p-3 text-left transition-colors"
        >
          <div className="flex items-center justify-between w-full">
            <HardDrive className="w-4 h-4 text-amber-300" />
            <span className="text-[10px] text-amber-200">
              {linksForm.dragoon_endpoint || linksForm.dragoon_config ? 'Configured' : 'Configure'}
            </span>
          </div>
          <div className="text-xs font-medium text-amber-100">Gen Dragoon SSD</div>
          <div className="text-[10px] text-amber-200/70 truncate w-full">
            {linksForm.dragoon_endpoint || 'Drop SSD project specs'}
          </div>
        </button>

        {/* RED-XAI Hosting (disabled / offline for now per user request) */}
        <button
          type="button"
          onClick={() =>
            toast({
              title: 'RED-XAI Hosting (Offline for now)',
              description: 'Placeholder button added — RED-XAI Hosting integration will be enabled when your endpoint is live.',
            })
          }
          className="flex flex-col items-start gap-1.5 rounded-xl border border-rose-500/20 bg-rose-500/[0.04] p-3 text-left opacity-70 hover:opacity-90 transition-opacity"
        >
          <div className="flex items-center justify-between w-full">
            <Server className="w-4 h-4 text-rose-400" />
            <Lock className="w-3 h-3 text-rose-400/70" />
          </div>
          <div className="text-xs font-medium text-rose-200">RED-XAI Hosting</div>
          <div className="text-[10px] text-rose-300/60 truncate w-full">
            Offline for now
          </div>
        </button>

        {/* RED-XAI-DB (disabled / offline for now per user request) */}
        <button
          type="button"
          onClick={() =>
            toast({
              title: 'RED-XAI-DB (Offline for now)',
              description: 'Placeholder button added — RED-XAI-DB connection is reserved and inactive for now.',
            })
          }
          className="flex flex-col items-start gap-1.5 rounded-xl border border-rose-500/20 bg-rose-500/[0.04] p-3 text-left opacity-70 hover:opacity-90 transition-opacity"
        >
          <div className="flex items-center justify-between w-full">
            <Database className="w-4 h-4 text-rose-400" />
            <Lock className="w-3 h-3 text-rose-400/70" />
          </div>
          <div className="text-xs font-medium text-rose-200">RED-XAI-DB</div>
          <div className="text-[10px] text-rose-300/60 truncate w-full">
            Offline for now
          </div>
        </button>
      </div>

      {/* Cloud Linking Modal */}
      <Dialog
        open={Boolean(cloudModal && cloudModal !== 'gpt_prompt')}
        onOpenChange={(o) => !o && setCloudModal(null)}
      >
        <DialogContent className="sm:max-w-md bg-[#131319] border-white/10 text-neutral-100">
          <DialogHeader>
            <DialogTitle className="text-base">
              {cloudModal === 'gdrive' && 'Link Google Drive Build Folder'}
              {cloudModal === 'onedrive' && 'Link Microsoft OneDrive Folder'}
              {cloudModal === 'icloud' && 'Link Apple iCloud Drive'}
              {cloudModal === 'dragoon' && 'Gen Dragoon Cloud SSD Linking'}
            </DialogTitle>
          </DialogHeader>

          <div className="space-y-3 py-2">
            {cloudModal === 'gdrive' && (
              <div className="space-y-2">
                <label className="text-xs text-neutral-400 block">
                  Google Drive Folder URL or Shared Build Link
                </label>
                <Input
                  value={linksForm.google_drive_url}
                  onChange={(e) =>
                    setLinksForm((f) => ({ ...f, google_drive_url: e.target.value }))
                  }
                  placeholder="https://drive.google.com/drive/folders/..."
                  className="bg-white/5 border-white/10 text-xs"
                />
                {linksForm.google_drive_url && (
                  <a
                    href={linksForm.google_drive_url}
                    target="_blank"
                    rel="noreferrer"
                    className="inline-flex items-center gap-1 text-xs text-sky-400 hover:underline"
                  >
                    Open Google Drive folder <ExternalLink className="w-3 h-3" />
                  </a>
                )}
              </div>
            )}

            {cloudModal === 'onedrive' && (
              <div className="space-y-2">
                <label className="text-xs text-neutral-400 block">
                  OneDrive Folder URL or Share Link
                </label>
                <Input
                  value={linksForm.onedrive_url}
                  onChange={(e) =>
                    setLinksForm((f) => ({ ...f, onedrive_url: e.target.value }))
                  }
                  placeholder="https://1drv.ms/f/..."
                  className="bg-white/5 border-white/10 text-xs"
                />
                {linksForm.onedrive_url && (
                  <a
                    href={linksForm.onedrive_url}
                    target="_blank"
                    rel="noreferrer"
                    className="inline-flex items-center gap-1 text-xs text-blue-400 hover:underline"
                  >
                    Open OneDrive folder <ExternalLink className="w-3 h-3" />
                  </a>
                )}
              </div>
            )}

            {cloudModal === 'icloud' && (
              <div className="space-y-2">
                <label className="text-xs text-neutral-400 block">
                  iCloud Drive Link or Local Mac iCloud Path
                </label>
                <Input
                  value={linksForm.icloud_url}
                  onChange={(e) =>
                    setLinksForm((f) => ({ ...f, icloud_url: e.target.value }))
                  }
                  placeholder="~/Library/Mobile Documents/com~apple~CloudDocs/Builds"
                  className="bg-white/5 border-white/10 text-xs"
                />
              </div>
            )}

            {cloudModal === 'dragoon' && (
              <div className="space-y-3">
                <div>
                  <label className="text-xs text-neutral-400 block mb-1">
                    Gen Dragoon Cloud SSD Endpoint / Mount URI
                  </label>
                  <Input
                    value={linksForm.dragoon_endpoint}
                    onChange={(e) =>
                      setLinksForm((f) => ({ ...f, dragoon_endpoint: e.target.value }))
                    }
                    placeholder="dragoon://ssd.gendragoon.cloud/mount/builds"
                    className="bg-white/5 border-white/10 text-xs"
                  />
                </div>
                <div>
                  <label className="text-xs text-neutral-400 block mb-1">
                    Paste Gen Dragoon Cloud SSD Project / Linking Docs or JSON Config
                  </label>
                  <Textarea
                    value={linksForm.dragoon_config}
                    onChange={(e) =>
                      setLinksForm((f) => ({ ...f, dragoon_config: e.target.value }))
                    }
                    placeholder="Drop your Gen Dragoon Cloud SSD linking config, README, or auth handshake details here…"
                    className="bg-white/5 border-white/10 text-xs min-h-[120px]"
                  />
                </div>
              </div>
            )}

            <div className="flex justify-end gap-2 pt-2">
              <Button
                type="button"
                variant="ghost"
                onClick={() => setCloudModal(null)}
                className="text-xs text-neutral-400"
              >
                Cancel
              </Button>
              <Button
                type="button"
                onClick={handleSave}
                className="text-xs bg-violet-600 hover:bg-violet-500 text-white"
              >
                <Link2 className="w-3.5 h-3.5 mr-1.5" />
                Save Link
              </Button>
            </div>
          </div>
        </DialogContent>
      </Dialog>

      <GoogleDriveBrowserModal
        open={driveBrowserOpen}
        onOpenChange={setDriveBrowserOpen}
        app={app}
        enabledStores={enabledStores}
        onBulkSyncBuilds={onBulkSyncDriveBuilds}
        onSaveDriveLink={async (url) => {
          const next = { ...linksForm, google_drive_url: url };
          setLinksForm(next);
          await onSaveCloudLinks?.(next);
        }}
      />

      {/* GPT Prompt Modal */}
      <Dialog
        open={cloudModal === 'gpt_prompt'}
        onOpenChange={(o) => !o && setCloudModal(null)}
      >
        <DialogContent className="sm:max-w-xl bg-[#131319] border-white/10 text-neutral-100">
          <DialogHeader>
            <DialogTitle className="flex items-center gap-2 text-base">
              <Terminal className="w-4 h-4 text-violet-400" />
              Prompt for GPT — Native Desktop &amp; Local Xcode Companion
            </DialogTitle>
            <p className="text-xs text-neutral-400">
              Copy and paste this prompt into GPT to generate the native macOS/Windows desktop wrapper, local Xcode signing bridge, and Gen Dragoon Cloud SSD mount daemon.
            </p>
          </DialogHeader>

          <div className="space-y-3">
            <pre className="rounded-xl bg-[#0b0b0f] border border-white/10 p-3.5 text-[11px] text-neutral-300 whitespace-pre-wrap max-h-[300px] overflow-y-auto font-mono leading-relaxed">
              {GPT_COMPANION_PROMPT}
            </pre>
            <div className="flex justify-end gap-2">
              <Button
                type="button"
                onClick={handleCopyGptPrompt}
                className="bg-violet-600 hover:bg-violet-500 text-white text-xs"
              >
                {copiedPrompt ? (
                  <>
                    <Check className="w-3.5 h-3.5 mr-1.5" /> Copied Prompt!
                  </>
                ) : (
                  <>
                    <Copy className="w-3.5 h-3.5 mr-1.5" /> Copy Prompt for GPT
                  </>
                )}
              </Button>
            </div>
          </div>
        </DialogContent>
      </Dialog>
    </div>
  );
}