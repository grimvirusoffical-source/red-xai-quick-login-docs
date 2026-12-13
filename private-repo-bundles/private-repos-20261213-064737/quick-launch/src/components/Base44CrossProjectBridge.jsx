import { useState, useEffect, useCallback } from 'react';
import {
  Network,
  KeyRound,
  Copy,
  Check,
  RefreshCw,
  Plus,
  Trash2,
  ExternalLink,
  Terminal,
  Sparkles,
  ShieldCheck,
  Loader2,
} from 'lucide-react';
import { base44 } from '@/api/base44Client';
import { Button } from '@/components/ui/button';
import { Input } from '@/components/ui/input';
import { useToast } from '@/components/ui/use-toast';
import { PUBLISHED_APP_URL } from '@/lib/desktopZipBuilder';

export default function Base44CrossProjectBridge() {
  const { toast } = useToast();
  const [bridgeToken, setBridgeToken] = useState('');
  const [projects, setProjects] = useState([]);
  const [loading, setLoading] = useState(true);
  const [rotating, setRotating] = useState(false);

  const [newProjName, setNewProjName] = useState('');
  const [newProjUrl, setNewProjUrl] = useState('');
  const [addingProj, setAddingProj] = useState(false);

  const [copiedField, setCopiedField] = useState('');

  const endpointUrl = `${PUBLISHED_APP_URL}/functions/crossProjectVaultBridge`;

  const loadBridge = useCallback(async () => {
    setLoading(true);
    try {
      const res = await base44.functions.invoke('crossProjectVaultBridge', {
        action: 'getBridgeState',
      });
      setBridgeToken(res.data?.bridgeToken || '');
      setProjects(res.data?.projects || []);
    } catch (e) {
      toast({
        title: 'Failed to load Cross-Project Bridge',
        description: e.message,
        variant: 'destructive',
      });
    } finally {
      setLoading(false);
    }
  }, []);

  useEffect(() => {
    loadBridge();
  }, [loadBridge]);

  const handleCopy = async (key, text, label) => {
    await navigator.clipboard.writeText(text);
    setCopiedField(key);
    toast({ title: `${label} copied to clipboard` });
    setTimeout(() => setCopiedField(''), 2500);
  };

  const handleRotateToken = async () => {
    setRotating(true);
    try {
      const res = await base44.functions.invoke('crossProjectVaultBridge', {
        action: 'rotateBridgeToken',
      });
      setBridgeToken(res.data?.bridgeToken || '');
      toast({
        title: 'Master Bridge Token rotated',
        description: 'Update QUICKLAUNCH_BRIDGE_TOKEN in any connected external projects.',
      });
    } catch (e) {
      toast({ title: 'Rotation failed', description: e.message, variant: 'destructive' });
    } finally {
      setRotating(false);
    }
  };

  const handleAddProject = async (e) => {
    e.preventDefault();
    if (!newProjName.trim()) return;
    setAddingProj(true);
    try {
      const res = await base44.functions.invoke('crossProjectVaultBridge', {
        action: 'addProject',
        name: newProjName.trim(),
        projectUrl: newProjUrl.trim(),
      });
      if (res.data?.project) {
        setProjects((prev) => [res.data.project, ...prev]);
        setNewProjName('');
        setNewProjUrl('');
        toast({ title: `Connected "${res.data.project.name}" to your shared vault` });
      }
    } catch (err) {
      toast({ title: 'Could not add project', description: err.message, variant: 'destructive' });
    } finally {
      setAddingProj(false);
    }
  };

  const handleRemoveProject = async (id, name) => {
    try {
      await base44.functions.invoke('crossProjectVaultBridge', {
        action: 'removeProject',
        id,
      });
      setProjects((prev) => prev.filter((p) => p.id !== id));
      toast({ title: `Removed ${name}` });
    } catch (err) {
      toast({ title: 'Remove failed', description: err.message, variant: 'destructive' });
    }
  };

  // Ready-to-paste prompt for ANY other Base44 project so it automatically connects to Quick Launch
  const base44AiPromptForOtherProjects = `Connect this Base44 project to my central Quick Launch Secret Vault so all my secrets (OpenAI, Grok, Stripe, Google Play, etc.) are shared automatically without re-entering them.

 Endpoint URL: ${endpointUrl}
 Bridge Token: ${bridgeToken || '<YOUR_BRIDGE_TOKEN>'}

In backend functions that need shared secrets, fetch them from ${endpointUrl} using:
\`\`\`js
const res = await fetch("${endpointUrl}", {
  method: "POST",
  headers: {
    "Content-Type": "application/json",
    "Authorization": "Bearer ${bridgeToken || '<YOUR_BRIDGE_TOKEN>'}"
  },
  body: JSON.stringify({ action: "fetchSecrets" })
});
const { secrets } = await res.json();
// Now use secrets.OPENAI_API_KEY, secrets.XAI_API_KEY, secrets.STRIPE_SECRET_KEY, etc.
\`\`\`
Also allow pushing new secrets back with \`action: "upsertExternalSecret", var_name, value\`.`;

  const codeSnippet = `// Fetch all shared secrets from Quick Launch in any Base44 project:
const vaultRes = await fetch("${endpointUrl}", {
  method: "POST",
  headers: {
    "Content-Type": "application/json",
    "Authorization": "Bearer ${bridgeToken || 'ql_bridge_...'}"
  },
  body: JSON.stringify({ action: "fetchSecrets" })
});
const { secrets } = await vaultRes.json();
// Example: secrets.OPENAI_API_KEY, secrets.XAI_API_KEY, secrets.STRIPE_SECRET_KEY`;

  return (
    <div className="rounded-2xl border border-violet-500/30 bg-violet-500/[0.05] p-6 space-y-6">
      <div className="flex flex-col lg:flex-row lg:items-center justify-between gap-4">
        <div className="flex items-start gap-3.5">
          <div className="w-11 h-11 rounded-2xl bg-violet-500/20 border border-violet-500/40 grid place-items-center text-violet-300 shrink-0">
            <Network className="w-5 h-5" />
          </div>
          <div>
            <div className="flex items-center gap-2 flex-wrap">
              <h2 className="text-lg font-semibold text-white">
                Base44 Cross-Project Secret Bridge
              </h2>
              <span className="text-[10px] font-semibold uppercase tracking-wider px-2 py-0.5 rounded-full bg-emerald-500/20 text-emerald-300 border border-emerald-500/30">
                Use All Secrets Across Every Base44 Project
              </span>
            </div>
            <p className="text-xs text-neutral-300 mt-1 max-w-2xl leading-relaxed">
              Every secret and variable saved in your <strong className="text-white">Quick API Keys</strong> vault is now accessible across <strong className="text-white">all of your Base44 projects</strong>. Paste the 1-Click Prompt below into the chat of any other Base44 project to link it in seconds.
            </p>
          </div>
        </div>

        <Button
          type="button"
          onClick={() =>
            handleCopy(
              'b44_prompt',
              base44AiPromptForOtherProjects,
              'Base44 Cross-Project Prompt'
            )
          }
          className="bg-violet-600 hover:bg-violet-500 text-white text-xs font-semibold h-10 px-4 shrink-0"
        >
          {copiedField === 'b44_prompt' ? (
            <>
              <Check className="w-4 h-4 mr-1.5 text-emerald-300" />
              Copied Prompt! Paste in Any Base44 Project
            </>
          ) : (
            <>
              <Sparkles className="w-4 h-4 mr-1.5" />
              Copy Prompt for Any Base44 Project
            </>
          )}
        </Button>
      </div>

      {/* Bridge Endpoint & Master Token */}
      <div className="grid grid-cols-1 md:grid-cols-2 gap-4">
        <div className="rounded-xl border border-white/10 bg-[#0d0d14] p-4 space-y-2">
          <div className="flex items-center justify-between">
            <span className="text-xs font-medium text-neutral-300 flex items-center gap-1.5">
              <ShieldCheck className="w-3.5 h-3.5 text-emerald-400" />
              Master Vault Bridge URL
            </span>
            <button
              type="button"
              onClick={() => handleCopy('url', endpointUrl, 'Bridge URL')}
              className="inline-flex items-center gap-1 text-[11px] text-violet-300 hover:text-white"
            >
              {copiedField === 'url' ? <Check className="w-3 h-3" /> : <Copy className="w-3 h-3" />}
              Copy URL
            </button>
          </div>
          <div className="font-mono text-xs text-neutral-200 bg-black/50 border border-white/10 rounded-lg px-3 py-2 truncate">
            {endpointUrl}
          </div>
        </div>

        <div className="rounded-xl border border-white/10 bg-[#0d0d14] p-4 space-y-2">
          <div className="flex items-center justify-between">
            <span className="text-xs font-medium text-neutral-300 flex items-center gap-1.5">
              <KeyRound className="w-3.5 h-3.5 text-amber-400" />
              Master Cross-Project Token (<code className="text-amber-300">QUICKLAUNCH_BRIDGE_TOKEN</code>)
            </span>
            <div className="flex items-center gap-2">
              <button
                type="button"
                onClick={() => handleCopy('token', bridgeToken, 'Bridge Token')}
                disabled={!bridgeToken}
                className="inline-flex items-center gap-1 text-[11px] text-amber-300 hover:text-white"
              >
                {copiedField === 'token' ? (
                  <Check className="w-3 h-3" />
                ) : (
                  <Copy className="w-3 h-3" />
                )}
                Copy Token
              </button>
              <button
                type="button"
                onClick={handleRotateToken}
                disabled={rotating}
                className="inline-flex items-center gap-1 text-[11px] text-neutral-400 hover:text-rose-300"
                title="Rotate token"
              >
                <RefreshCw className={`w-3 h-3 ${rotating ? 'animate-spin' : ''}`} />
                Rotate
              </button>
            </div>
          </div>
          <div className="font-mono text-xs text-emerald-300 bg-black/50 border border-white/10 rounded-lg px-3 py-2 truncate">
            {loading ? 'Loading token...' : bridgeToken}
          </div>
        </div>
      </div>

      {/* Code Snippet for Backend Functions */}
      <div className="rounded-xl border border-white/10 bg-[#0b0b10] p-4 space-y-2">
        <div className="flex items-center justify-between">
          <span className="text-xs font-medium text-neutral-300 flex items-center gap-1.5">
            <Terminal className="w-3.5 h-3.5 text-sky-400" />
            1-Call Snippet to Use All Your Secrets Inside Any Other Base44 Project
          </span>
          <button
            type="button"
            onClick={() => handleCopy('snippet', codeSnippet, 'Code snippet')}
            className="inline-flex items-center gap-1 text-[11px] text-sky-300 hover:text-white"
          >
            {copiedField === 'snippet' ? (
              <Check className="w-3 h-3" />
            ) : (
              <Copy className="w-3 h-3" />
            )}
            Copy Snippet
          </button>
        </div>
        <pre className="font-mono text-[11px] text-neutral-300 overflow-x-auto leading-relaxed">
          {codeSnippet}
        </pre>
      </div>

      {/* Connected Base44 Projects Registry */}
      <div className="space-y-3 pt-2 border-t border-white/10">
        <div className="flex flex-col sm:flex-row sm:items-center justify-between gap-2">
          <div>
            <h3 className="text-sm font-semibold text-white">
              Your Linked Base44 Projects ({projects.length})
            </h3>
            <p className="text-xs text-neutral-400">
              Add your other Base44 project URLs here to jump between projects and track which apps share this vault.
            </p>
          </div>
        </div>

        <form onSubmit={handleAddProject} className="flex flex-col sm:flex-row gap-2">
          <Input
            value={newProjName}
            onChange={(e) => setNewProjName(e.target.value)}
            placeholder="Project name (e.g. GenDragoon SSD, Vocal Lab)"
            className="bg-white/5 border-white/10 text-xs sm:w-64"
            required
          />
          <Input
            value={newProjUrl}
            onChange={(e) => setNewProjUrl(e.target.value)}
            placeholder="https://your-other-project.base44.app (optional)"
            className="bg-white/5 border-white/10 text-xs flex-1"
          />
          <Button
            type="submit"
            disabled={addingProj}
            className="bg-white/10 hover:bg-white/15 text-white text-xs shrink-0"
          >
            {addingProj ? (
              <Loader2 className="w-3.5 h-3.5 mr-1.5 animate-spin" />
            ) : (
              <Plus className="w-3.5 h-3.5 mr-1.5" />
            )}
            Register Base44 Project
          </Button>
        </form>

        {projects.length > 0 && (
          <div className="grid grid-cols-1 md:grid-cols-2 gap-2.5 pt-1">
            {projects.map((proj) => (
              <div
                key={proj.id}
                className="flex items-center justify-between gap-3 rounded-xl border border-white/10 bg-white/[0.03] px-4 py-3"
              >
                <div className="min-w-0">
                  <div className="text-xs font-semibold text-white truncate">{proj.name}</div>
                  {proj.projectUrl ? (
                    <a
                      href={proj.projectUrl}
                      target="_blank"
                      rel="noreferrer"
                      className="inline-flex items-center gap-1 text-[11px] text-violet-300 hover:underline truncate"
                    >
                      {proj.projectUrl} <ExternalLink className="w-3 h-3 shrink-0" />
                    </a>
                  ) : (
                    <span className="text-[11px] text-neutral-500">
                      Sharing all vault secrets via Bridge Token
                    </span>
                  )}
                </div>
                <div className="flex items-center gap-1.5 shrink-0">
                  <Button
                    type="button"
                    size="sm"
                    variant="ghost"
                    onClick={() =>
                      handleCopy(
                        `proj_${proj.id}`,
                        base44AiPromptForOtherProjects,
                        `Setup prompt for ${proj.name}`
                      )
                    }
                    className="h-7 px-2 text-[11px] text-violet-300 hover:text-white"
                  >
                    {copiedField === `proj_${proj.id}` ? (
                      <Check className="w-3.5 h-3.5 mr-1" />
                    ) : (
                      <Copy className="w-3.5 h-3.5 mr-1" />
                    )}
                    Copy Setup Prompt
                  </Button>
                  <button
                    type="button"
                    onClick={() => handleRemoveProject(proj.id, proj.name)}
                    className="text-neutral-500 hover:text-rose-400 p-1"
                  >
                    <Trash2 className="w-3.5 h-3.5" />
                  </button>
                </div>
              </div>
            ))}
          </div>
        )}
      </div>
    </div>
  );
}