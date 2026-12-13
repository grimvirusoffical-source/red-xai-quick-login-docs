import { useState } from 'react';
import { Copy, Check } from 'lucide-react';

const fields = [
  { key: 'title', label: 'Title' },
  { key: 'subtitle', label: 'Subtitle' },
  { key: 'short_description', label: 'Short description' },
  { key: 'promotional_text', label: 'Promotional text' },
  { key: 'keywords', label: 'Keywords' },
  { key: 'category', label: 'Store category' },
  { key: 'whats_new', label: "What's new" },
  { key: 'privacy_url', label: 'Privacy policy URL' },
  { key: 'full_description', label: 'Full description', long: true },
];

function CopyField({ label, value, long }) {
  const [copied, setCopied] = useState(false);
  const copy = async () => {
    await navigator.clipboard.writeText(value || '');
    setCopied(true);
    setTimeout(() => setCopied(false), 1500);
  };
  return (
    <div className="rounded-lg border border-white/5 bg-white/[0.02] p-3">
      <div className="flex items-center justify-between mb-1.5">
        <span className="text-[11px] font-medium uppercase tracking-wide text-neutral-500">{label}</span>
        <button onClick={copy} className="text-neutral-400 hover:text-white transition-colors">
          {copied ? <Check className="w-3.5 h-3.5 text-emerald-400" /> : <Copy className="w-3.5 h-3.5" />}
        </button>
      </div>
      {long ? (
        <p className="text-sm text-neutral-300 whitespace-pre-wrap leading-relaxed">{value || '—'}</p>
      ) : (
        <p className="text-sm text-neutral-200">{value || '—'}</p>
      )}
    </div>
  );
}

function CopyAllButton({ listing }) {
  const [copied, setCopied] = useState(false);
  const copyAll = async () => {
    const text = fields
      .map((f) => `${f.label}:\n${listing[f.key] || ''}`)
      .join('\n\n');
    await navigator.clipboard.writeText(text);
    setCopied(true);
    setTimeout(() => setCopied(false), 2000);
  };
  return (
    <button
      onClick={copyAll}
      className="inline-flex items-center gap-1.5 rounded-lg bg-white/5 text-neutral-300 text-[11px] font-medium px-2.5 py-1.5 hover:bg-white/10 transition-colors"
    >
      {copied ? <Check className="w-3 h-3 text-emerald-400" /> : <Copy className="w-3 h-3" />}
      {copied ? 'Copied!' : 'Copy all'}
    </button>
  );
}

export default function ListingView({ listing }) {
  if (!listing) return null;
  return (
    <div className="space-y-2.5 mt-3">
      <div className="flex justify-end">
        <CopyAllButton listing={listing} />
      </div>
      {fields.map((f) => (
        <CopyField key={f.key} label={f.label} value={listing[f.key]} long={f.long} />
      ))}
    </div>
  );
}