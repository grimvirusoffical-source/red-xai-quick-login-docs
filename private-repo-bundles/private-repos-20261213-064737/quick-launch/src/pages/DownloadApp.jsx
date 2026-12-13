import { useState } from 'react';
import {
  Download,
  Apple,
  Monitor,
  CheckCircle2,
  FolderArchive,
  Terminal,
  Sparkles,
  Copy,
  Check,
  ShieldCheck,
} from 'lucide-react';
import { Button } from '@/components/ui/button';
import { useToast } from '@/components/ui/use-toast';
import {
  buildWindowsZip,
  buildMacOSZip,
  getMacOneLineInstallCommand,
  PUBLISHED_APP_URL,
} from '@/lib/desktopZipBuilder';

export default function DownloadApp() {
  const { toast } = useToast();
  const [downloadingOS, setDownloadingOS] = useState('');
  const [copiedCmd, setCopiedCmd] = useState(false);

  const macInstallCmd = getMacOneLineInstallCommand(PUBLISHED_APP_URL);

  const handleCopyMacInstaller = async () => {
    await navigator.clipboard.writeText(macInstallCmd);
    setCopiedCmd(true);
    toast({
      title: 'Copied 1-Step Mac Installer Command!',
      description:
        'Open Terminal on your Mac (Cmd + Space -> type Terminal), paste (Cmd + V), and press Return. It installs and opens /Applications/Quick Launch.app immediately.',
    });
    setTimeout(() => setCopiedCmd(false), 3000);
  };

  const handleDownload = (os) => {
    setDownloadingOS(os);
    try {
      const blob =
        os === 'mac'
          ? buildMacOSZip(PUBLISHED_APP_URL)
          : buildWindowsZip(PUBLISHED_APP_URL);
      const filename =
        os === 'mac'
          ? 'Quick-Launch-macOS-Installer.zip'
          : 'Quick-Launch-Windows-x64.zip';

      const url = URL.createObjectURL(blob);
      const a = document.createElement('a');
      a.href = url;
      a.download = filename;
      document.body.appendChild(a);
      a.click();
      a.remove();
      URL.revokeObjectURL(url);

      toast({
        title:
          os === 'mac'
            ? 'Downloaded Quick-Launch-macOS-Installer.zip'
            : 'Downloaded Quick-Launch-Windows-x64.zip',
        description:
          os === 'mac'
            ? 'Unzip and open "Install & Open Quick Launch.command" (or use the Instant Terminal Installer below to bypass macOS Gatekeeper quarantine).'
            : 'Unzip and double-click "Quick Launch Desktop.bat" or "Quick Launch.exe".',
      });
    } finally {
      setTimeout(() => setDownloadingOS(''), 500);
    }
  };

  return (
    <div className="px-6 md:px-10 py-8 max-w-5xl mx-auto">
      <div className="mb-8">
        <div className="inline-flex items-center gap-1.5 text-xs font-medium text-violet-300 bg-violet-500/10 border border-violet-500/20 rounded-full px-2.5 py-1 mb-3">
          <Sparkles className="w-3.5 h-3.5" /> Native Desktop App &amp; Installer
        </div>
        <h1 className="text-3xl font-semibold tracking-tight">Download Quick Launch</h1>
        <p className="text-sm text-neutral-400 mt-1.5 max-w-2xl">
          Install and open <strong className="text-white">Quick Launch</strong> on macOS or Windows.
          For macOS, use the <strong className="text-emerald-300">Instant Mac Installer Command</strong> below
          (which bypasses macOS browser ZIP quarantine and creates + signs{' '}
          <code className="text-neutral-200">/Applications/Quick Launch.app</code> directly) or download the{' '}
          <code className="text-neutral-200">.zip</code> bundle.
        </p>
      </div>

      {/* Instant Mac Installer Banner (Zero Gatekeeper Block) */}
      <div className="rounded-2xl border-2 border-emerald-500/40 bg-emerald-500/[0.07] p-6 mb-8">
        <div className="flex flex-col md:flex-row md:items-center justify-between gap-4 mb-4">
          <div className="flex items-start gap-3.5">
            <div className="w-11 h-11 rounded-2xl bg-emerald-500/20 border border-emerald-500/40 grid place-items-center text-emerald-300 shrink-0">
              <ShieldCheck className="w-6 h-6" />
            </div>
            <div>
              <div className="flex items-center gap-2 flex-wrap">
                <h2 className="text-base font-semibold text-white">
                  Recommended for Mac: 1-Click Terminal Auto-Installer (Opens Immediately)
                </h2>
                <span className="text-[10px] font-semibold uppercase tracking-wider px-2 py-0.5 rounded-full bg-emerald-500/20 text-emerald-300 border border-emerald-500/30">
                  Bypasses macOS Gatekeeper Block
                </span>
              </div>
              <p className="text-xs text-neutral-300 mt-1 leading-relaxed">
                macOS blocks unsigned <code className="text-emerald-200">.app</code> files inside downloaded{' '}
                <code className="text-emerald-200">.zip</code> archives with a quarantine flag. Click{' '}
                <strong className="text-white">Copy Mac Installer Command</strong>, open{' '}
                <strong className="text-white">Terminal</strong> on your Mac, paste it, and hit{' '}
                <strong className="text-white">Return</strong> — it builds, signs, and opens{' '}
                <code className="text-emerald-200">/Applications/Quick Launch.app</code> in 1 second!
              </p>
            </div>
          </div>

          <Button
            type="button"
            onClick={handleCopyMacInstaller}
            className="bg-emerald-500 hover:bg-emerald-400 text-black font-semibold text-xs h-11 px-5 shrink-0"
          >
            {copiedCmd ? (
              <>
                <Check className="w-4 h-4 mr-2" />
                Copied! Paste into Mac Terminal
              </>
            ) : (
              <>
                <Copy className="w-4 h-4 mr-2" />
                Copy Mac Installer Command
              </>
            )}
          </Button>
        </div>

        <div className="rounded-xl bg-black/70 border border-white/10 p-3 font-mono text-[11px] text-emerald-300 overflow-x-auto whitespace-nowrap">
          {macInstallCmd}
        </div>
      </div>

      <div className="grid grid-cols-1 md:grid-cols-2 gap-5 mb-8">
        {/* macOS ZIP Card */}
        <div className="rounded-2xl border border-white/10 bg-white/[0.03] p-6 flex flex-col justify-between">
          <div>
            <div className="flex items-center justify-between mb-4">
              <div className="w-12 h-12 rounded-2xl bg-gradient-to-br from-neutral-700 to-neutral-900 border border-white/15 grid place-items-center text-white">
                <Apple className="w-6 h-6" />
              </div>
              <span className="text-[11px] font-medium px-2.5 py-1 rounded-full bg-emerald-500/15 text-emerald-300 border border-emerald-500/30">
                macOS .app + Gatekeeper Unlocker
              </span>
            </div>

            <h2 className="text-xl font-semibold text-white">macOS ZIP Package (Apple Silicon &amp; Intel)</h2>
            <p className="text-xs text-neutral-400 mt-1 mb-4">
              Includes <strong className="text-neutral-200">Quick Launch.app</strong>, native Cocoa WKWebView source, and{' '}
              <strong className="text-neutral-200">Install &amp; Open Quick Launch.command</strong>.
            </p>

            <div className="rounded-xl border border-white/10 bg-[#0d0d13] p-3.5 mb-5 space-y-2">
              <div className="text-[11px] font-medium text-neutral-300 flex items-center gap-1.5">
                <FolderArchive className="w-3.5 h-3.5 text-violet-400" />
                How to open from the ZIP on Mac:
              </div>
              <ul className="space-y-1.5 text-xs text-neutral-400">
                <li className="flex items-start gap-2">
                  <CheckCircle2 className="w-3.5 h-3.5 text-emerald-400 shrink-0 mt-0.5" />
                  <span>
                    1. Unzip <strong className="text-neutral-200">Quick-Launch-macOS-Installer.zip</strong>
                  </span>
                </li>
                <li className="flex items-start gap-2">
                  <CheckCircle2 className="w-3.5 h-3.5 text-emerald-400 shrink-0 mt-0.5" />
                  <span>
                    2. <strong className="text-neutral-200">Right-click</strong>{' '}
                    <code className="text-emerald-300">Install &amp; Open Quick Launch.command</code> &rarr; click{' '}
                    <strong className="text-neutral-200">Open</strong>
                  </span>
                </li>
                <li className="flex items-start gap-2">
                  <CheckCircle2 className="w-3.5 h-3.5 text-emerald-400 shrink-0 mt-0.5" />
                  <span>
                    3. Or in Terminal inside the unzipped folder run:{' '}
                    <code className="text-neutral-200">{'xattr -cr "Quick Launch.app" && open "Quick Launch.app"'}</code>
                  </span>
                </li>
              </ul>
            </div>
          </div>

          <Button
            type="button"
            onClick={() => handleDownload('mac')}
            disabled={downloadingOS === 'mac'}
            className="w-full h-11 bg-white hover:bg-neutral-200 text-black font-semibold text-xs"
          >
            <Download className="w-4 h-4 mr-2" />
            Download for macOS (.zip with Installer &amp; .app)
          </Button>
        </div>

        {/* Windows Card */}
        <div className="rounded-2xl border border-white/10 bg-white/[0.03] p-6 flex flex-col justify-between">
          <div>
            <div className="flex items-center justify-between mb-4">
              <div className="w-12 h-12 rounded-2xl bg-gradient-to-br from-sky-500/30 to-blue-600/30 border border-sky-400/30 grid place-items-center text-sky-300">
                <Monitor className="w-6 h-6" />
              </div>
              <span className="text-[11px] font-medium px-2.5 py-1 rounded-full bg-sky-500/15 text-sky-300 border border-sky-500/30">
                Windows .exe inside .zip
              </span>
            </div>

            <h2 className="text-xl font-semibold text-white">Windows 10 / 11 (64-bit)</h2>
            <p className="text-xs text-neutral-400 mt-1 mb-4">
              Includes the Windows <code className="text-neutral-200">Quick Launch.exe</code> binary and standalone desktop app launcher.
            </p>

            <div className="rounded-xl border border-white/10 bg-[#0d0d13] p-3.5 mb-5 space-y-2">
              <div className="text-[11px] font-medium text-neutral-300 flex items-center gap-1.5">
                <FolderArchive className="w-3.5 h-3.5 text-sky-400" />
                Inside <code className="text-sky-300">Quick-Launch-Windows-x64.zip</code>:
              </div>
              <ul className="space-y-1.5 text-xs text-neutral-400">
                <li className="flex items-center gap-2">
                  <CheckCircle2 className="w-3.5 h-3.5 text-emerald-400 shrink-0" />
                  <span>
                    <strong className="text-neutral-200">Quick Launch Desktop.bat</strong> — Opens standalone desktop window
                  </span>
                </li>
                <li className="flex items-center gap-2">
                  <CheckCircle2 className="w-3.5 h-3.5 text-emerald-400 shrink-0" />
                  <span>
                    <strong className="text-neutral-200">Quick Launch.exe</strong> — Windows 64-bit executable binary
                  </span>
                </li>
                <li className="flex items-center gap-2">
                  <CheckCircle2 className="w-3.5 h-3.5 text-emerald-400 shrink-0" />
                  <span>
                    <strong className="text-neutral-200">local-bridge/server.js</strong> — Local port 4455 build &amp; cloud SSD bridge
                  </span>
                </li>
              </ul>
            </div>
          </div>

          <Button
            type="button"
            onClick={() => handleDownload('windows')}
            disabled={downloadingOS === 'windows'}
            className="w-full h-11 bg-sky-500 hover:bg-sky-400 text-black font-semibold text-xs"
          >
            <Download className="w-4 h-4 mr-2" />
            Download for Windows (.zip with .exe)
          </Button>
        </div>
      </div>

      {/* Quick Instructions */}
      <div className="rounded-2xl border border-white/10 bg-white/[0.02] p-5">
        <div className="flex items-center gap-2 text-xs font-semibold text-neutral-200 mb-2">
          <Terminal className="w-4 h-4 text-violet-400" />
          Why macOS Was Blocking the Old ZIP &amp; How It’s Fixed
        </div>
        <div className="grid grid-cols-1 md:grid-cols-2 gap-4 text-xs text-neutral-400 leading-relaxed">
          <div>
            <strong className="text-neutral-200 block mb-1">1. Fixed 404 URL &amp; Bundle Permissions:</strong>
            The Mac launcher now always points to your live published URL (<code className="text-neutral-300">{PUBLISHED_APP_URL}</code>) instead of the temporary preview sandbox URL, and includes UNIX <code className="text-neutral-300">040755</code> folder headers so macOS Archive Utility extracts <code className="text-neutral-300">Quick Launch.app</code> cleanly.
          </div>
          <div>
            <strong className="text-neutral-200 block mb-1">2. Automatic Gatekeeper Unlock + Ad-Hoc Signing:</strong>
            Using the <strong className="text-emerald-300">Copy Mac Installer Command</strong> button above (or running <code className="text-neutral-300">Install &amp; Open Quick Launch.command</code> from the ZIP) clears <code className="text-neutral-300">com.apple.quarantine</code>, signs the bundle with <code className="text-neutral-300">codesign</code>, and opens <code className="text-neutral-300">/Applications/Quick Launch.app</code> right away.
          </div>
        </div>
      </div>
    </div>
  );
}