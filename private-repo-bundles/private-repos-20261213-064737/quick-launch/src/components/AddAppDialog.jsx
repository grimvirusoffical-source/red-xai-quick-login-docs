import { useState } from 'react';
import { Dialog, DialogContent, DialogHeader, DialogTitle, DialogTrigger, DialogFooter } from '@/components/ui/dialog';
import { Button } from '@/components/ui/button';
import { Input } from '@/components/ui/input';
import { Textarea } from '@/components/ui/textarea';
import { Label } from '@/components/ui/label';
import { Plus } from 'lucide-react';
import { base44 } from '@/api/base44Client';
import { useToast } from '@/components/ui/use-toast';

const accents = [
  { key: 'violet', class: 'from-violet-500 to-indigo-500' },
  { key: 'emerald', class: 'from-emerald-500 to-teal-500' },
  { key: 'amber', class: 'from-amber-500 to-orange-500' },
  { key: 'rose', class: 'from-rose-500 to-pink-500' },
  { key: 'sky', class: 'from-sky-500 to-blue-500' },
  { key: 'fuchsia', class: 'from-fuchsia-500 to-purple-500' },
];

export default function AddAppDialog({ onCreated }) {
  const [open, setOpen] = useState(false);
  const [saving, setSaving] = useState(false);
  const [form, setForm] = useState({ name: '', tagline: '', description: '', ai_description: '', category: 'Productivity', accent: 'violet' });
  const { toast } = useToast();

  const update = (k, v) => setForm((f) => ({ ...f, [k]: v }));

  const submit = async () => {
    if (!form.name.trim()) {
      toast({ title: 'Name is required', variant: 'destructive' });
      return;
    }
    setSaving(true);
    try {
      const accentClass = accents.find((a) => a.key === form.accent)?.class || accents[0].class;
      const created = await base44.entities.App.create({ ...form, accent: accentClass });
      toast({ title: 'App created' });
      setOpen(false);
      setForm({ name: '', tagline: '', description: '', ai_description: '', category: 'Productivity', accent: 'violet' });
      onCreated?.(created);
    } catch (e) {
      toast({ title: 'Failed to create app', description: e.message, variant: 'destructive' });
    } finally {
      setSaving(false);
    }
  };

  return (
    <Dialog open={open} onOpenChange={setOpen}>
      <DialogTrigger asChild>
        <Button className="bg-white text-neutral-900 hover:bg-neutral-200">
          <Plus className="w-4 h-4 mr-1.5" /> New App
        </Button>
      </DialogTrigger>
      <DialogContent className="sm:max-w-md bg-[#131319] border-white/10 text-neutral-100">
        <DialogHeader>
          <DialogTitle>Add a new app</DialogTitle>
        </DialogHeader>
        <div className="space-y-4 py-2">
          <div className="space-y-1.5">
            <Label>App name</Label>
            <Input value={form.name} onChange={(e) => update('name', e.target.value)} placeholder="FocusFlow" className="bg-white/5 border-white/10" />
          </div>
          <div className="space-y-1.5">
            <Label>Tagline</Label>
            <Input value={form.tagline} onChange={(e) => update('tagline', e.target.value)} placeholder="Deep-work timer that learns your rhythm" className="bg-white/5 border-white/10" />
          </div>
          <div className="space-y-1.5">
            <Label>Short Summary</Label>
            <Textarea value={form.description} onChange={(e) => update('description', e.target.value)} placeholder="Brief overview of your app…" className="bg-white/5 border-white/10 min-h-[65px]" />
          </div>
          <div className="space-y-1.5">
            <Label>AI Description &amp; What It Does (Paste here)</Label>
            <Textarea value={form.ai_description} onChange={(e) => update('ai_description', e.target.value)} placeholder="Copy and paste an AI description of your app, what it does, and its features — used to generate listings…" className="bg-white/5 border-white/10 min-h-[90px]" />
          </div>
          <div className="grid grid-cols-2 gap-3">
            <div className="space-y-1.5">
              <Label>Category</Label>
              <Input value={form.category} onChange={(e) => update('category', e.target.value)} placeholder="Productivity" className="bg-white/5 border-white/10" />
            </div>
            <div className="space-y-1.5">
              <Label>Accent</Label>
              <div className="flex gap-2 pt-1.5">
                {accents.map((a) => (
                  <button
                    key={a.key}
                    type="button"
                    onClick={() => update('accent', a.key)}
                    className={`w-7 h-7 rounded-lg bg-gradient-to-br ${a.class} ${form.accent === a.key ? 'ring-2 ring-white ring-offset-2 ring-offset-[#131319]' : ''}`}
                  />
                ))}
              </div>
            </div>
          </div>
        </div>
        <DialogFooter>
          <Button variant="ghost" onClick={() => setOpen(false)} className="text-neutral-300 hover:text-white">Cancel</Button>
          <Button onClick={submit} disabled={saving} className="bg-white text-neutral-900 hover:bg-neutral-200">
            {saving ? 'Creating…' : 'Create app'}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}