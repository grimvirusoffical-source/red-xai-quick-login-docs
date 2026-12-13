import { useEffect, useState, useCallback } from 'react';
import { Link } from 'react-router-dom';
import { Loader2, ArrowRight } from 'lucide-react';
import { base44 } from '@/api/base44Client';
import AddAppDialog from '@/components/AddAppDialog';
import { useToast } from '@/components/ui/use-toast';

const platformIcons = {
  app_store: '🍎',
  google_play: '▶',
  microsoft_store: '⊞',
  steam: '⚙',
};

export default function Apps() {
  const [apps, setApps] = useState([]);
  const [loading, setLoading] = useState(true);
  const { toast } = useToast();

  const load = useCallback(async () => {
    setLoading(true);
    try {
      const { items } = await base44.entities.App.filter({}, { sort: '-created_date', limit: 50 });
      setApps(items);
    } catch (e) {
      toast({ title: 'Failed to load apps', description: e.message, variant: 'destructive' });
    } finally {
      setLoading(false);
    }
  }, []);

  useEffect(() => { load(); }, [load]);

  return (
    <div className="px-6 md:px-10 py-8 max-w-6xl mx-auto">
      <div className="flex items-center justify-between mb-8">
        <div>
          <h1 className="text-3xl font-semibold tracking-tight">My Apps</h1>
          <p className="text-sm text-neutral-400 mt-1.5">All the apps you're launching.</p>
        </div>
        <AddAppDialog onCreated={load} />
      </div>

      {loading ? (
        <div className="grid place-items-center h-48">
          <Loader2 className="w-6 h-6 animate-spin text-neutral-500" />
        </div>
      ) : apps.length === 0 ? (
        <div className="rounded-2xl border border-white/5 bg-white/[0.03] p-12 text-center">
          <p className="text-neutral-400 text-sm">No apps yet. Create your first app to start generating store listings.</p>
        </div>
      ) : (
        <div className="grid grid-cols-1 md:grid-cols-2 lg:grid-cols-3 gap-4">
          {apps.map((app) => (
            <Link
              key={app.id}
              to={`/apps/${app.id}`}
              className="group rounded-2xl border border-white/5 bg-white/[0.03] p-5 hover:border-white/10 hover:bg-white/[0.05] transition-colors"
            >
              <div className="flex items-start gap-3 mb-3">
                <div className={`grid place-items-center w-11 h-11 rounded-xl bg-gradient-to-br ${app.accent || 'from-violet-500 to-indigo-500'} text-white font-semibold text-lg shrink-0`}>
                  {app.name?.[0]}
                </div>
                <div className="min-w-0 flex-1">
                  <div className="font-medium truncate">{app.name}</div>
                  <div className="text-xs text-neutral-400 truncate">{app.tagline || 'No tagline'}</div>
                </div>
                <ArrowRight className="w-4 h-4 text-neutral-600 group-hover:text-neutral-300 transition-colors" />
              </div>
              {app.category && <div className="text-[11px] text-neutral-500">{app.category}</div>}
            </Link>
          ))}
        </div>
      )}
    </div>
  );
}