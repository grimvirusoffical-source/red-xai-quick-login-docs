import { useState } from 'react';
import { Sparkles, ImagePlus, Loader2, ChevronDown, ChevronRight, Copy, Share2 } from 'lucide-react';
import ListingView from './ListingView';
import GooglePlayPublish from './GooglePlayPublish';
import BuildWorkflowSection from './BuildWorkflowSection';
import { getStoreMeta } from '@/lib/storesCatalog';
import { Image } from '@/components/ui/image';
import {
  Select,
  SelectTrigger,
  SelectValue,
  SelectContent,
  SelectItem,
} from '@/components/ui/select';

const statusOptions = [
  { value: 'not_started', label: 'Not started' },
  { value: 'in_review', label: 'In review' },
  { value: 'approved', label: 'Approved' },
  { value: 'rejected', label: 'Rejected' },
];

const statusDot = {
  not_started: 'bg-neutral-500',
  in_review: 'bg-amber-400',
  approved: 'bg-emerald-400',
  rejected: 'bg-rose-400',
};

export default function PlatformCard({
  platform,
  storeMeta,
  submission,
  app,
  onGenerateListing,
  onGenerateScreenshot,
  onStatusChange,
  onUpdateSubmission,
  onOpenCopyListingModal,
}) {
  const meta = storeMeta || getStoreMeta(platform, app?.custom_stores);
  const Icon = meta.icon;
  const [expanded, setExpanded] = useState(false);
  const [genListing, setGenListing] = useState(false);
  const [genShot, setGenShot] = useState(false);
  const [device, setDevice] = useState('phone');
  const [showPublish, setShowPublish] = useState(false);

  const status = submission?.status || 'not_started';
  const listing = submission?.listing;
  const screenshots = submission?.screenshots || [];
  const buildUploaded = Boolean(submission?.build_ready || submission?.build_file_name || status === 'in_review');

  const handleListing = async () => {
    setGenListing(true);
    try {
      await onGenerateListing(platform);
    } finally {
      setGenListing(false);
    }
  };

  const handleShot = async () => {
    setGenShot(true);
    try {
      await onGenerateScreenshot(platform, device);
    } finally {
      setGenShot(false);
    }
  };

  return (
    <div className="rounded-2xl border border-white/5 bg-white/[0.03] p-5">
      <div className="flex items-center justify-between mb-4">
        <div className="flex items-center gap-2.5">
          <div className="grid place-items-center w-9 h-9 rounded-lg bg-white/5">
            <Icon className="w-4.5 h-4.5 text-neutral-200" />
          </div>
          <div>
            <div className="font-medium text-sm">{meta.label}</div>
            <div className="flex items-center gap-1.5 mt-0.5">
              <span className={`w-1.5 h-1.5 rounded-full ${statusDot[status]}`} />
              <span className="text-[11px] text-neutral-500">{statusOptions.find((s) => s.value === status)?.label}</span>
            </div>
          </div>
        </div>
        <Select value={status} onValueChange={(v) => onStatusChange(platform, v)}>
          <SelectTrigger className="w-[130px] h-8 text-xs bg-white/5 border-white/10 text-neutral-200">
            <SelectValue />
          </SelectTrigger>
          <SelectContent className="bg-[#131319] border-white/10 text-neutral-200">
            {statusOptions.map((s) => (
              <SelectItem key={s.value} value={s.value} className="text-xs focus:bg-white/10">{s.label}</SelectItem>
            ))}
          </SelectContent>
        </Select>
      </div>

      <div className="flex flex-wrap gap-2">
        <button
          onClick={handleListing}
          disabled={genListing}
          className="flex-1 inline-flex items-center justify-center gap-1.5 rounded-lg bg-violet-500/15 text-violet-200 text-xs font-medium px-3 py-2 hover:bg-violet-500/25 transition-colors disabled:opacity-50"
        >
          {genListing ? <Loader2 className="w-3.5 h-3.5 animate-spin" /> : <Sparkles className="w-3.5 h-3.5" />}
          {genListing ? 'Generating…' : listing ? 'Regenerate listing' : 'Generate listing'}
        </button>
        {listing && onOpenCopyListingModal && (
          <button
            type="button"
            onClick={() => onOpenCopyListingModal(platform, meta.label, listing)}
            className="inline-flex items-center justify-center gap-1.5 rounded-lg bg-white/5 hover:bg-white/10 border border-white/10 text-neutral-200 text-xs font-medium px-3 py-2 transition-colors"
            title="Add this listing to as many other stores as you want"
          >
            <Share2 className="w-3.5 h-3.5 text-violet-300" />
            Add to other stores…
          </button>
        )}
      </div>

      {listing && (
        <div className="mt-3">
          <button
            onClick={() => setExpanded((e) => !e)}
            className="flex items-center gap-1 text-xs text-neutral-400 hover:text-white transition-colors"
          >
            {expanded ? <ChevronDown className="w-3.5 h-3.5" /> : <ChevronRight className="w-3.5 h-3.5" />}
            {expanded ? 'Hide listing' : 'View listing'}
          </button>
          {expanded && <ListingView listing={listing} />}
        </div>
      )}

      <BuildWorkflowSection
        platform={platform}
        submission={submission}
        app={app}
        onUpdateSubmission={onUpdateSubmission}
        onOpenGooglePlayApiModal={platform === 'google_play' ? () => setShowPublish(true) : undefined}
      />

      {showPublish && (
        <GooglePlayPublish
          app={app}
          onPublished={() => setShowPublish(false)}
          onClose={() => setShowPublish(false)}
        />
      )}

      <div className="mt-4 pt-4 border-t border-white/5">
        <div className="flex items-center justify-between mb-2">
          <div>
            <span className="text-[11px] font-medium uppercase tracking-wide text-neutral-400">
              3. Device Screenshots
            </span>
            <p className="text-[10px] text-neutral-500">
              {buildUploaded
                ? 'Build is uploaded — you can still generate device screenshots anytime after build upload.'
                : 'Can be generated before or after uploading your build.'}
            </p>
          </div>
          <div className="flex items-center gap-1.5">
            <Select value={device} onValueChange={setDevice}>
              <SelectTrigger className="w-[90px] h-7 text-[11px] bg-white/5 border-white/10 text-neutral-300">
                <SelectValue />
              </SelectTrigger>
              <SelectContent className="bg-[#131319] border-white/10 text-neutral-200">
                <SelectItem value="phone" className="text-xs">Phone</SelectItem>
                <SelectItem value="tablet" className="text-xs">Tablet</SelectItem>
                <SelectItem value="desktop" className="text-xs">Desktop</SelectItem>
              </SelectContent>
            </Select>
            <button
              onClick={handleShot}
              disabled={genShot}
              className="inline-flex items-center gap-1 rounded-lg bg-white/5 text-neutral-300 text-[11px] font-medium px-2.5 py-1.5 hover:bg-white/10 transition-colors disabled:opacity-50"
            >
              {genShot ? <Loader2 className="w-3 h-3 animate-spin" /> : <ImagePlus className="w-3 h-3" />}
              {genShot ? '…' : 'Add'}
            </button>
          </div>
        </div>
        {screenshots.length > 0 ? (
          <div className="grid grid-cols-2 gap-2">
            {screenshots.map((url, i) => (
              <div key={i} className="rounded-lg overflow-hidden border border-white/5 aspect-[9/16] bg-white/5">
                <Image src={url} alt={`Screenshot ${i + 1}`} className="w-full h-full object-cover" />
              </div>
            ))}
          </div>
        ) : (
          <div className="text-[11px] text-neutral-600 text-center py-3">No screenshots yet</div>
        )}
      </div>
    </div>
  );
}