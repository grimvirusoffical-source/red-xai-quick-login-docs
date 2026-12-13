import { useState, useEffect } from 'react';
import { Sparkles, Check, Save, ClipboardPaste } from 'lucide-react';
import { Textarea } from '@/components/ui/textarea';
import { Button } from '@/components/ui/button';

export default function AiDescriptionCard({ app, onSave }) {
  const [text, setText] = useState(app?.ai_description || '');
  const [saving, setSaving] = useState(false);
  const [saved, setSaved] = useState(false);

  useEffect(() => {
    setText(app?.ai_description || '');
  }, [app?.ai_description]);

  const handlePaste = async () => {
    try {
      const clip = await navigator.clipboard.readText();
      if (clip) {
        setText((prev) => (prev ? `${prev}\n${clip}` : clip));
        setSaved(false);
      }
    } catch {
      // Clipboard API blocked; user can Ctrl+V / Cmd+V directly
    }
  };

  const handleSave = async () => {
    setSaving(true);
    try {
      await onSave(text.trim());
      setSaved(true);
      setTimeout(() => setSaved(false), 2500);
    } finally {
      setSaving(false);
    }
  };

  const isDirty = text.trim() !== (app?.ai_description || '').trim();

  return (
    <div className="rounded-2xl border border-violet-500/20 bg-violet-500/[0.04] p-5 mb-8">
      <div className="flex flex-col sm:flex-row sm:items-center sm:justify-between gap-2 mb-3">
        <div className="flex items-center gap-2">
          <div className="grid place-items-center w-8 h-8 rounded-lg bg-violet-500/15 text-violet-300">
            <Sparkles className="w-4 h-4" />
          </div>
          <div>
            <h2 className="text-sm font-medium text-white">AI App Description &amp; What It Does</h2>
            <p className="text-xs text-neutral-400">
              Copy and paste an AI summary, README, or feature breakdown — every store listing and device screenshot will use it.
            </p>
          </div>
        </div>
        <div className="flex items-center gap-2 self-end sm:self-auto">
          <Button
            type="button"
            variant="ghost"
            size="sm"
            onClick={handlePaste}
            className="h-8 text-xs text-neutral-300 hover:text-white bg-white/5 hover:bg-white/10"
          >
            <ClipboardPaste className="w-3.5 h-3.5 mr-1.5" />
            Paste
          </Button>
          <Button
            type="button"
            size="sm"
            onClick={handleSave}
            disabled={saving || !isDirty}
            className="h-8 text-xs bg-violet-600 hover:bg-violet-500 text-white disabled:opacity-50"
          >
            {saved ? (
              <>
                <Check className="w-3.5 h-3.5 mr-1.5" /> Saved
              </>
            ) : (
              <>
                <Save className="w-3.5 h-3.5 mr-1.5" /> {saving ? 'Saving…' : 'Save context'}
              </>
            )}
          </Button>
        </div>
      </div>

      <Textarea
        value={text}
        onChange={(e) => {
          setText(e.target.value);
          setSaved(false);
        }}
        placeholder="Paste an AI-generated description of your app, what it does, target audience, core workflows, and key features here…"
        className="bg-[#0e0e13] border-white/10 text-sm text-neutral-200 placeholder:text-neutral-600 min-h-[110px]"
      />
    </div>
  );
}