import { Link } from 'react-router-dom';
import { Network, KeyRound, ArrowRight } from 'lucide-react';
import Base44CrossProjectBridge from '@/components/Base44CrossProjectBridge';
import ChatGptGrokConsole from '@/components/ChatGptGrokConsole';

export default function ProjectAndAiHub() {
  return (
    <div className="px-6 md:px-10 py-8 max-w-6xl mx-auto space-y-8">
      <div className="flex flex-col sm:flex-row sm:items-end justify-between gap-4">
        <div>
          <div className="inline-flex items-center gap-1.5 text-xs font-medium text-violet-300 bg-violet-500/10 border border-violet-500/20 rounded-full px-2.5 py-1 mb-3">
            <Network className="w-3.5 h-3.5" /> Multi-Project Vault &amp; AI Connectors
          </div>
          <h1 className="text-3xl font-semibold tracking-tight">
            Base44 All-Projects Bridge + ChatGPT &amp; Grok
          </h1>
          <p className="text-sm text-neutral-400 mt-1.5 max-w-2xl">
            Share every secret in your Quick API Keys vault across all of your Base44 projects automatically, and connect directly to ChatGPT (OpenAI) and Grok (xAI).
          </p>
        </div>

        <Link
          to="/api-keys"
          className="inline-flex items-center gap-2 rounded-xl border border-white/10 bg-white/[0.04] hover:bg-white/[0.08] text-neutral-200 text-xs font-medium px-4 py-2.5 transition-colors shrink-0"
        >
          <KeyRound className="w-4 h-4 text-emerald-400" />
          Manage Vault Keys
          <ArrowRight className="w-3.5 h-3.5" />
        </Link>
      </div>

      <Base44CrossProjectBridge />

      <ChatGptGrokConsole />
    </div>
  );
}