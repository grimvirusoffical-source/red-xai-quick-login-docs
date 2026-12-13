import { useState, useEffect, useCallback } from 'react';
import {
  Bot,
  Sparkles,
  KeyRound,
  Send,
  CheckCircle2,
  Loader2,
  Copy,
  Check,
  Layers,
} from 'lucide-react';
import { base44 } from '@/api/base44Client';
import { Button } from '@/components/ui/button';
import { Input } from '@/components/ui/input';
import { Textarea } from '@/components/ui/textarea';
import { useToast } from '@/components/ui/use-toast';

export default function ChatGptGrokConsole() {
  const { toast } = useToast();
  const [status, setStatus] = useState({
    chatgpt: { connected: false, masked: null },
    grok: { connected: false, masked: null },
  });
  const [openaiKeyInput, setOpenaiKeyInput] = useState('');
  const [grokKeyInput, setGrokKeyInput] = useState('');
  const [savingProvider, setSavingProvider] = useState('');

  const [providerMode, setProviderMode] = useState('both'); // 'chatgpt' | 'grok' | 'both'
  const [includeContext, setIncludeContext] = useState(true);
  const [prompt, setPrompt] = useState('');
  const [running, setRunning] = useState(false);
  const [responses, setResponses] = useState(null);
  const [copiedResp, setCopiedResp] = useState('');

  const loadStatus = useCallback(async () => {
    try {
      const res = await base44.functions.invoke('aiModelBridge', { action: 'status' });
      if (res.data) {
        setStatus(res.data);
      }
    } catch {
      // ignore initial status error
    }
  }, []);

  useEffect(() => {
    loadStatus();
  }, [loadStatus]);

  const handleSaveKey = async (provider) => {
    const apiKey = provider === 'grok' ? grokKeyInput.trim() : openaiKeyInput.trim();
    if (!apiKey) return;
    setSavingProvider(provider);
    try {
      await base44.functions.invoke('aiModelBridge', {
        action: 'saveProviderKey',
        provider,
        apiKey,
      });
      if (provider === 'grok') setGrokKeyInput('');
      else setOpenaiKeyInput('');
      await loadStatus();
      toast({
        title:
          provider === 'grok'
            ? 'Grok (XAI_API_KEY) connected & saved to Vault!'
            : 'ChatGPT (OPENAI_API_KEY) connected & saved to Vault!',
        description:
          'This key is now active here AND shared across all your connected Base44 projects.',
      });
    } catch (e) {
      toast({
        title: 'Failed to save API key',
        description: e.message,
        variant: 'destructive',
      });
    } finally {
      setSavingProvider('');
    }
  };

  const handleSendPrompt = async (e) => {
    e?.preventDefault();
    if (!prompt.trim()) return;
    setRunning(true);
    try {
      const res = await base44.functions.invoke('aiModelBridge', {
        action: 'chat',
        provider: providerMode,
        prompt: prompt.trim(),
        includeContext,
      });
      setResponses(res.data?.results || {});
    } catch (err) {
      toast({
        title: 'AI request failed',
        description: err.message,
        variant: 'destructive',
      });
    } finally {
      setRunning(false);
    }
  };

  const copyText = async (key, text) => {
    await navigator.clipboard.writeText(text);
    setCopiedResp(key);
    setTimeout(() => setCopiedResp(''), 2000);
  };

  return (
    <div className="space-y-6">
      {/* Provider Cards: ChatGPT & Grok */}
      <div className="grid grid-cols-1 md:grid-cols-2 gap-4">
        {/* ChatGPT Card */}
        <div className="rounded-2xl border border-emerald-500/30 bg-emerald-500/[0.04] p-5 space-y-3">
          <div className="flex items-center justify-between">
            <div className="flex items-center gap-2.5">
              <div className="w-9 h-9 rounded-xl bg-emerald-500/20 border border-emerald-500/30 grid place-items-center text-emerald-300">
                <Bot className="w-5 h-5" />
              </div>
              <div>
                <div className="text-sm font-semibold text-white">ChatGPT (OpenAI)</div>
                <div className="text-[11px] text-neutral-400">
                  Variable: <code className="text-emerald-300">OPENAI_API_KEY</code>
                </div>
              </div>
            </div>
            <span className="inline-flex items-center gap-1 text-[10px] font-medium px-2.5 py-1 rounded-full bg-emerald-500/15 text-emerald-300 border border-emerald-500/30">
              <CheckCircle2 className="w-3 h-3" />
              {status.chatgpt?.connected
                ? `Direct Key (${status.chatgpt.masked})`
                : 'Built-in Bridge Active'}
            </span>
          </div>

          <p className="text-xs text-neutral-400 leading-relaxed">
            {status.chatgpt?.connected
              ? 'Your OpenAI key is saved in the Quick API Keys vault and automatically shared with all your Base44 projects.'
              : 'Works immediately with the built-in AI bridge, or paste your OPENAI_API_KEY below to use your direct OpenAI account and share it across all Base44 projects.'}
          </p>

          <div className="flex items-center gap-2">
            <Input
              type="password"
              value={openaiKeyInput}
              onChange={(e) => setOpenaiKeyInput(e.target.value)}
              placeholder={
                status.chatgpt?.connected
                  ? 'Update OPENAI_API_KEY (sk-...)'
                  : 'Paste OPENAI_API_KEY (sk-...)'
              }
              className="bg-black/40 border-white/10 text-xs font-mono"
            />
            <Button
              type="button"
              size="sm"
              disabled={!openaiKeyInput.trim() || savingProvider === 'chatgpt'}
              onClick={() => handleSaveKey('chatgpt')}
              className="bg-emerald-600 hover:bg-emerald-500 text-white text-xs shrink-0"
            >
              {savingProvider === 'chatgpt' ? (
                <Loader2 className="w-3.5 h-3.5 animate-spin" />
              ) : (
                <>
                  <KeyRound className="w-3.5 h-3.5 mr-1" />
                  Save Key
                </>
              )}
            </Button>
          </div>
        </div>

        {/* Grok (xAI) Card */}
        <div className="rounded-2xl border border-sky-500/30 bg-sky-500/[0.04] p-5 space-y-3">
          <div className="flex items-center justify-between">
            <div className="flex items-center gap-2.5">
              <div className="w-9 h-9 rounded-xl bg-sky-500/20 border border-sky-500/30 grid place-items-center text-sky-300">
                <Sparkles className="w-5 h-5" />
              </div>
              <div>
                <div className="text-sm font-semibold text-white">Grok (xAI)</div>
                <div className="text-[11px] text-neutral-400">
                  Variable: <code className="text-sky-300">XAI_API_KEY</code>
                </div>
              </div>
            </div>
            <span className="inline-flex items-center gap-1 text-[10px] font-medium px-2.5 py-1 rounded-full bg-sky-500/15 text-sky-300 border border-sky-500/30">
              <CheckCircle2 className="w-3 h-3" />
              {status.grok?.connected
                ? `Direct Key (${status.grok.masked})`
                : 'Built-in Bridge Active'}
            </span>
          </div>

          <p className="text-xs text-neutral-400 leading-relaxed">
            {status.grok?.connected
              ? 'Your xAI Grok key is saved in the Quick API Keys vault and automatically shared with all your Base44 projects.'
              : 'Works immediately with the built-in AI bridge, or paste your xAI API key (xai-...) below to call Grok-3 directly and share XAI_API_KEY across all Base44 projects.'}
          </p>

          <div className="flex items-center gap-2">
            <Input
              type="password"
              value={grokKeyInput}
              onChange={(e) => setGrokKeyInput(e.target.value)}
              placeholder={
                status.grok?.connected
                  ? 'Update XAI_API_KEY (xai-...)'
                  : 'Paste XAI_API_KEY (xai-...)'
              }
              className="bg-black/40 border-white/10 text-xs font-mono"
            />
            <Button
              type="button"
              size="sm"
              disabled={!grokKeyInput.trim() || savingProvider === 'grok'}
              onClick={() => handleSaveKey('grok')}
              className="bg-sky-600 hover:bg-sky-500 text-white text-xs shrink-0"
            >
              {savingProvider === 'grok' ? (
                <Loader2 className="w-3.5 h-3.5 animate-spin" />
              ) : (
                <>
                  <KeyRound className="w-3.5 h-3.5 mr-1" />
                  Save Key
                </>
              )}
            </Button>
          </div>
        </div>
      </div>

      {/* Interactive ChatGPT + Grok Console */}
      <div className="rounded-2xl border border-white/10 bg-white/[0.03] p-5 space-y-4">
        <div className="flex flex-col sm:flex-row sm:items-center justify-between gap-3">
          <div>
            <h3 className="text-base font-semibold text-white">
              ChatGPT &amp; Grok Live Command Console
            </h3>
            <p className="text-xs text-neutral-400">
              Query ChatGPT, Grok, or both side-by-side with full awareness of your Quick Launch apps and shared secrets.
            </p>
          </div>

          <div className="flex items-center gap-1.5 bg-black/40 p-1 rounded-xl border border-white/10">
            {[
              { id: 'both', label: 'Both Side-by-Side' },
              { id: 'chatgpt', label: 'ChatGPT Only' },
              { id: 'grok', label: 'Grok Only' },
            ].map((tab) => (
              <button
                key={tab.id}
                type="button"
                onClick={() => setProviderMode(tab.id)}
                className={`px-3 py-1.5 rounded-lg text-xs font-medium transition-colors ${
                  providerMode === tab.id
                    ? 'bg-violet-600 text-white'
                    : 'text-neutral-400 hover:text-white'
                }`}
              >
                {tab.label}
              </button>
            ))}
          </div>
        </div>

        <form onSubmit={handleSendPrompt} className="space-y-3">
          <Textarea
            value={prompt}
            onChange={(e) => setPrompt(e.target.value)}
            placeholder="Ask ChatGPT & Grok anything about your apps, store submissions, code, or cross-project secrets..."
            className="bg-[#0b0b10] border-white/10 text-xs min-h-[90px]"
          />

          <div className="flex flex-wrap items-center justify-between gap-3">
            <label className="inline-flex items-center gap-2 text-xs text-neutral-300 cursor-pointer">
              <input
                type="checkbox"
                checked={includeContext}
                onChange={(e) => setIncludeContext(e.target.checked)}
                className="rounded border-white/20 bg-transparent"
              />
              <Layers className="w-3.5 h-3.5 text-violet-400" />
              Include my Quick Launch apps &amp; vault secret names as context
            </label>

            <Button
              type="submit"
              disabled={running || !prompt.trim()}
              className="bg-violet-600 hover:bg-violet-500 text-white text-xs px-5"
            >
              {running ? (
                <>
                  <Loader2 className="w-3.5 h-3.5 mr-1.5 animate-spin" />
                  Querying {providerMode === 'both' ? 'ChatGPT & Grok' : providerMode}...
                </>
              ) : (
                <>
                  <Send className="w-3.5 h-3.5 mr-1.5" />
                  Send to {providerMode === 'both' ? 'ChatGPT & Grok' : providerMode === 'chatgpt' ? 'ChatGPT' : 'Grok'}
                </>
              )}
            </Button>
          </div>
        </form>

        {responses && (
          <div
            className={`grid grid-cols-1 ${
              responses.chatgpt && responses.grok ? 'md:grid-cols-2' : ''
            } gap-4 pt-2`}
          >
            {responses.chatgpt && (
              <div className="rounded-xl border border-emerald-500/30 bg-[#0b0b10] p-4 space-y-2">
                <div className="flex items-center justify-between">
                  <span className="text-xs font-semibold text-emerald-300 flex items-center gap-1.5">
                    <Bot className="w-4 h-4" />
                    {responses.chatgpt.source || 'ChatGPT'}
                  </span>
                  {responses.chatgpt.text && (
                    <button
                      type="button"
                      onClick={() => copyText('chatgpt', responses.chatgpt.text)}
                      className="text-[11px] text-neutral-400 hover:text-white inline-flex items-center gap-1"
                    >
                      {copiedResp === 'chatgpt' ? (
                        <Check className="w-3 h-3 text-emerald-400" />
                      ) : (
                        <Copy className="w-3 h-3" />
                      )}
                      Copy
                    </button>
                  )}
                </div>
                {responses.chatgpt.error ? (
                  <div className="text-xs text-rose-300">{responses.chatgpt.error}</div>
                ) : (
                  <div className="text-xs text-neutral-200 whitespace-pre-wrap leading-relaxed max-h-80 overflow-y-auto">
                    {responses.chatgpt.text}
                  </div>
                )}
              </div>
            )}

            {responses.grok && (
              <div className="rounded-xl border border-sky-500/30 bg-[#0b0b10] p-4 space-y-2">
                <div className="flex items-center justify-between">
                  <span className="text-xs font-semibold text-sky-300 flex items-center gap-1.5">
                    <Sparkles className="w-4 h-4" />
                    {responses.grok.source || 'Grok (xAI)'}
                  </span>
                  {responses.grok.text && (
                    <button
                      type="button"
                      onClick={() => copyText('grok', responses.grok.text)}
                      className="text-[11px] text-neutral-400 hover:text-white inline-flex items-center gap-1"
                    >
                      {copiedResp === 'grok' ? (
                        <Check className="w-3 h-3 text-sky-400" />
                      ) : (
                        <Copy className="w-3 h-3" />
                      )}
                      Copy
                    </button>
                  )}
                </div>
                {responses.grok.error ? (
                  <div className="text-xs text-rose-300">{responses.grok.error}</div>
                ) : (
                  <div className="text-xs text-neutral-200 whitespace-pre-wrap leading-relaxed max-h-80 overflow-y-auto">
                    {responses.grok.text}
                  </div>
                )}
              </div>
            )}
          </div>
        )}
      </div>
    </div>
  );
}