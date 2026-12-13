import { useState, useEffect, useCallback, useMemo } from 'react';
import { Link } from 'react-router-dom';
import {
  KeyRound,
  Network,
  Lock,
  Variable,
  Plus,
  Download,
  Copy,
  Check,
  Trash2,
  FolderKanban,
  CheckSquare,
  Square,
  Pencil,
  Upload,
  Loader2,
  ShieldCheck,
  Search,
} from 'lucide-react';
import { base44 } from '@/api/base44Client';
import { Button } from '@/components/ui/button';
import { Input } from '@/components/ui/input';
import { Textarea } from '@/components/ui/textarea';
import {
  Dialog,
  DialogContent,
  DialogHeader,
  DialogTitle,
} from '@/components/ui/dialog';
import { useToast } from '@/components/ui/use-toast';

const DEFAULT_CATEGORIES = [
  'AI & LLMs',
  'Payments & Stripe',
  'Cloud & SSD',
  'App Stores',
  'Auth & OAuth',
  'Database & Infra',
  'General',
];

export default function QuickApiKeys() {
  const { toast } = useToast();
  const [items, setItems] = useState([]);
  const [loading, setLoading] = useState(true);

  // GitHub-style environment tabs: 'secret' | 'variable'
  const [activeEnvTab, setActiveEnvTab] = useState('secret');
  const [selectedCategory, setSelectedCategory] = useState('ALL');
  const [searchQuery, setSearchQuery] = useState('');
  const [selectedIds, setSelectedIds] = useState(new Set());
  const [includeBothOnExport, setIncludeBothOnExport] = useState(false);

  // Add / Edit single item modal
  const [modalOpen, setModalOpen] = useState(false);
  const [editingItem, setEditingItem] = useState(null);
  const [formName, setFormName] = useState('');
  const [formValue, setFormValue] = useState('');
  const [formEnvType, setFormEnvType] = useState('secret');
  const [formCategory, setFormCategory] = useState('AI & LLMs');
  const [customCategory, setCustomCategory] = useState('');
  const [formNote, setFormNote] = useState('');
  const [saving, setSaving] = useState(false);

  // Bulk .env import modal
  const [bulkModalOpen, setBulkModalOpen] = useState(false);
  const [bulkText, setBulkText] = useState('');
  const [bulkCategory, setBulkCategory] = useState('General');
  const [bulkEnvType, setBulkEnvType] = useState('secret');
  const [bulkSaving, setBulkSaving] = useState(false);

  const [copiedMode, setCopiedMode] = useState('');

  const loadKeys = useCallback(async () => {
    setLoading(true);
    try {
      const { items: records } = await base44.entities.ApiKeyVault.filter(
        { category: { $ne: '__DRAGOON_SOURCE__' } },
        { sort: '-created_date', limit: 200 }
      );
      setItems(records || []);
    } catch (e) {
      toast({
        title: 'Failed to load API keys',
        description: e.message,
        variant: 'destructive',
      });
    } finally {
      setLoading(false);
    }
  }, []);

  useEffect(() => {
    loadKeys();
  }, [loadKeys]);

  // All categories dynamically derived from saved items + defaults
  const allCategories = useMemo(() => {
    const set = new Set(DEFAULT_CATEGORIES);
    items.forEach((item) => {
      if (item.category) set.add(item.category);
    });
    return Array.from(set);
  }, [items]);

  // Filtered items in current tab + category + search
  const visibleItems = useMemo(() => {
    return items.filter((item) => {
      const envType = item.env_type || 'secret';
      if (envType !== activeEnvTab) return false;
      if (selectedCategory !== 'ALL' && (item.category || 'General') !== selectedCategory) {
        return false;
      }
      if (searchQuery.trim()) {
        const q = searchQuery.toLowerCase();
        const matchName = (item.var_name || '').toLowerCase().includes(q);
        const matchCat = (item.category || '').toLowerCase().includes(q);
        const matchNote = (item.note || '').toLowerCase().includes(q);
        return matchName || matchCat || matchNote;
      }
      return true;
    });
  }, [items, activeEnvTab, selectedCategory, searchQuery]);

  // Category counts for current tab
  const categoryCounts = useMemo(() => {
    const counts = { ALL: 0 };
    items.forEach((item) => {
      if ((item.env_type || 'secret') !== activeEnvTab) return;
      counts.ALL += 1;
      const cat = item.category || 'General';
      counts[cat] = (counts[cat] || 0) + 1;
    });
    return counts;
  }, [items, activeEnvTab]);

  const secretCount = useMemo(
    () => items.filter((i) => (i.env_type || 'secret') === 'secret').length,
    [items]
  );
  const variableCount = useMemo(
    () => items.filter((i) => i.env_type === 'variable').length,
    [items]
  );

  const openCreateModal = (defaultType = activeEnvTab) => {
    setEditingItem(null);
    setFormName('');
    setFormValue('');
    setFormEnvType(defaultType);
    setFormCategory(selectedCategory !== 'ALL' ? selectedCategory : 'AI & LLMs');
    setCustomCategory('');
    setFormNote('');
    setModalOpen(true);
  };

  const openEditModal = (item) => {
    setEditingItem(item);
    setFormName(item.var_name || '');
    // Secret values are never pre-filled back into plaintext; user enters a new secret value when updating
    setFormValue(item.env_type === 'variable' ? item.value || '' : '');
    setFormEnvType(item.env_type || 'secret');
    setFormCategory(item.category || 'General');
    setCustomCategory('');
    setFormNote(item.note || '');
    setModalOpen(true);
  };

  const normalizeVarName = (raw) =>
    raw
      .trim()
      .toUpperCase()
      .replace(/[^A-Z0-9_]/g, '_');

  const handleSaveItem = async (e) => {
    e.preventDefault();
    const cleanName = normalizeVarName(formName);
    if (!cleanName) {
      toast({
        title: 'Variable name required',
        description: 'Enter a variable name like OPENAI_API_KEY.',
        variant: 'destructive',
      });
      return;
    }
    if (!editingItem && !formValue.trim()) {
      toast({
        title: 'Value required',
        description: 'Enter the secret key or variable value to store.',
        variant: 'destructive',
      });
      return;
    }

    const finalCategory =
      formCategory === '__CUSTOM__'
        ? customCategory.trim() || 'General'
        : formCategory || 'General';

    setSaving(true);
    try {
      const payload = {
        var_name: cleanName,
        env_type: formEnvType,
        category: finalCategory,
        note: formNote.trim(),
      };
      if (formValue.trim() || !editingItem) {
        payload.value = formValue.trim();
      }

      if (editingItem) {
        const updated = await base44.entities.ApiKeyVault.update(editingItem.id, payload);
        setItems((prev) => prev.map((it) => (it.id === editingItem.id ? updated : it)));
        toast({
          title: `${cleanName} updated`,
          description:
            formEnvType === 'secret'
              ? 'Stored as a masked Secret.'
              : 'Stored in Variables environment.',
        });
      } else {
        const created = await base44.entities.ApiKeyVault.create(payload);
        setItems((prev) => [created, ...prev]);
        toast({
          title: `${cleanName} saved`,
          description:
            formEnvType === 'secret'
              ? 'Only the variable name is visible. Check its box anytime to export.'
              : 'Saved to your Variables environment.',
        });
      }
      setModalOpen(false);
    } catch (err) {
      toast({
        title: 'Failed to save',
        description: err.message,
        variant: 'destructive',
      });
    } finally {
      setSaving(false);
    }
  };

  const handleBulkImport = async () => {
    const lines = bulkText
      .split(/\r?\n/)
      .map((l) => l.trim())
      .filter((l) => l && !l.startsWith('#') && l.includes('='));

    if (lines.length === 0) {
      toast({
        title: 'No valid KEY=VALUE lines found',
        description: 'Paste lines in KEY=VALUE format.',
        variant: 'destructive',
      });
      return;
    }

    setBulkSaving(true);
    try {
      const recordsToCreate = lines.map((line) => {
        const idx = line.indexOf('=');
        const rawKey = line.slice(0, idx).replace(/^export\s+/i, '');
        const rawVal = line
          .slice(idx + 1)
          .trim()
          .replace(/^["']|["']$/g, '');
        return {
          var_name: normalizeVarName(rawKey),
          value: rawVal,
          env_type: bulkEnvType,
          category: bulkCategory || 'General',
          note: 'Imported via bulk .env',
        };
      });

      await base44.entities.ApiKeyVault.bulkCreate(recordsToCreate);
      await loadKeys();
      setBulkModalOpen(false);
      setBulkText('');
      toast({
        title: `Imported ${recordsToCreate.length} ${
          bulkEnvType === 'secret' ? 'Secrets' : 'Variables'
        }`,
        description: `Filed under "${bulkCategory}".`,
      });
    } catch (err) {
      toast({
        title: 'Bulk import failed',
        description: err.message,
        variant: 'destructive',
      });
    } finally {
      setBulkSaving(false);
    }
  };

  const handleDelete = async (item) => {
    try {
      await base44.entities.ApiKeyVault.delete(item.id);
      setItems((prev) => prev.filter((i) => i.id !== item.id));
      setSelectedIds((prev) => {
        const next = new Set(prev);
        next.delete(item.id);
        return next;
      });
      toast({ title: `Removed ${item.var_name}` });
    } catch (err) {
      toast({ title: 'Delete failed', description: err.message, variant: 'destructive' });
    }
  };

  const toggleSelectOne = (id) => {
    setSelectedIds((prev) => {
      const next = new Set(prev);
      if (next.has(id)) next.delete(id);
      else next.add(id);
      return next;
    });
  };

  const allVisibleSelected =
    visibleItems.length > 0 && visibleItems.every((i) => selectedIds.has(i.id));

  const toggleSelectAllVisible = () => {
    setSelectedIds((prev) => {
      const next = new Set(prev);
      if (allVisibleSelected) {
        visibleItems.forEach((i) => next.delete(i.id));
      } else {
        visibleItems.forEach((i) => next.add(i.id));
      }
      return next;
    });
  };

  const selectAllAcrossVault = () => {
    setSelectedIds(new Set(items.map((i) => i.id)));
    setIncludeBothOnExport(true);
    toast({ title: `Checked all ${items.length} keys across your vault` });
  };

  const clearSelection = () => {
    setSelectedIds(new Set());
  };

  // Items that will be exported based on selection
  const exportTargetItems = useMemo(() => {
    const pool = includeBothOnExport
      ? items
      : items.filter((i) => (i.env_type || 'secret') === activeEnvTab);

    const chosen = pool.filter((i) => selectedIds.has(i.id));
    return chosen;
  }, [items, selectedIds, includeBothOnExport, activeEnvTab]);

  const formatEnvContent = (list) => {
    const grouped = {};
    list.forEach((item) => {
      const cat = item.category || 'General';
      if (!grouped[cat]) grouped[cat] = [];
      grouped[cat].push(item);
    });

    const sections = [];
    for (const [cat, entries] of Object.entries(grouped)) {
      const lines = [`# === ${cat.toUpperCase()} ===`];
      entries.forEach((entry) => {
        lines.push(`${entry.var_name}=${entry.value}`);
      });
      sections.push(lines.join('\n'));
    }
    return sections.join('\n\n') + '\n';
  };

  const handleDownloadEnv = (mode = 'env') => {
    const target = exportTargetItems.length > 0 ? exportTargetItems : visibleItems;
    if (target.length === 0) {
      toast({
        title: 'Nothing to export',
        description: 'Check at least one variable or add a key first.',
        variant: 'destructive',
      });
      return;
    }

    let content = '';
    let filename = '';
    let mime = 'text/plain;charset=utf-8';

    if (mode === 'env') {
      content = formatEnvContent(target);
      filename =
        selectedCategory !== 'ALL'
          ? `${selectedCategory.toLowerCase().replace(/[^a-z0-9]+/g, '-')}-${activeEnvTab}s.env`
          : `quick-launch-${activeEnvTab}s.env`;
    } else if (mode === 'json') {
      const obj = {};
      target.forEach((item) => {
        obj[item.var_name] = item.value;
      });
      content = JSON.stringify(obj, null, 2);
      filename = `quick-launch-${activeEnvTab}s.json`;
      mime = 'application/json';
    } else if (mode === 'gh') {
      content =
        '#!/bin/bash\n# GitHub CLI Secrets & Variables Export\n' +
        target
          .map((item) =>
            (item.env_type || 'secret') === 'secret'
              ? `gh secret set ${item.var_name} --body "${String(item.value).replace(/"/g, '\\"')}"`
              : `gh variable set ${item.var_name} --body "${String(item.value).replace(/"/g, '\\"')}"`
          )
          .join('\n') +
        '\n';
      filename = 'github-secrets-sync.sh';
    }

    const blob = new Blob([content], { type: mime });
    const url = URL.createObjectURL(blob);
    const a = document.createElement('a');
    a.href = url;
    a.download = filename;
    document.body.appendChild(a);
    a.click();
    a.remove();
    URL.revokeObjectURL(url);

    toast({
      title: `Exported ${target.length} ${target.length === 1 ? 'entry' : 'entries'}`,
      description: `Downloaded ${filename}`,
    });
  };

  const handleCopyExport = async (mode = 'env') => {
    const target = exportTargetItems.length > 0 ? exportTargetItems : visibleItems;
    if (target.length === 0) {
      toast({
        title: 'Nothing to copy',
        description: 'Check the boxes you want to export first.',
        variant: 'destructive',
      });
      return;
    }

    let text = '';
    if (mode === 'env') {
      text = formatEnvContent(target);
    } else if (mode === 'gh') {
      text = target
        .map((item) =>
          (item.env_type || 'secret') === 'secret'
            ? `gh secret set ${item.var_name} --body "${String(item.value).replace(/"/g, '\\"')}"`
            : `gh variable set ${item.var_name} --body "${String(item.value).replace(/"/g, '\\"')}"`
        )
        .join('\n');
    }

    await navigator.clipboard.writeText(text);
    setCopiedMode(mode);
    toast({
      title: `Copied ${target.length} ${target.length === 1 ? 'item' : 'items'} to clipboard`,
      description:
        mode === 'env'
          ? 'Ready to paste into your .env file or secret manager.'
          : 'GitHub CLI commands copied.',
    });
    setTimeout(() => setCopiedMode(''), 2000);
  };

  return (
    <div className="px-6 md:px-10 py-8 max-w-6xl mx-auto">
      {/* Header */}
      <div className="flex flex-col md:flex-row md:items-end md:justify-between gap-4 mb-6">
        <div>
          <div className="inline-flex items-center gap-1.5 text-xs font-medium text-emerald-300 bg-emerald-500/10 border border-emerald-500/20 rounded-full px-2.5 py-1 mb-3">
            <ShieldCheck className="w-3.5 h-3.5" /> GitHub-Style Secret &amp; Variable Environment Vault
          </div>
          <h1 className="text-3xl font-semibold tracking-tight">Quick API Keys</h1>
          <p className="text-sm text-neutral-400 mt-1">
            Store your API keys once, organize them by category, and export checked keys as{' '}
            <code className="text-neutral-200">.env</code> or GitHub Secrets whenever you start a new build.
          </p>
        </div>

        <div className="flex flex-wrap items-center gap-2">
          <Link
            to="/connections"
            className="inline-flex items-center gap-1.5 rounded-md border border-violet-500/30 bg-violet-500/15 hover:bg-violet-500/25 text-violet-200 text-xs font-medium h-9 px-3 transition-colors"
          >
            <Network className="w-3.5 h-3.5 text-violet-300" />
            Sync Across Base44 Projects + ChatGPT &amp; Grok
          </Link>
          <Button
            type="button"
            variant="outline"
            onClick={() => setBulkModalOpen(true)}
            className="border-white/10 bg-white/[0.03] hover:bg-white/[0.08] text-neutral-200 text-xs"
          >
            <Upload className="w-3.5 h-3.5 mr-1.5" />
            Bulk Paste .env
          </Button>
          <Button
            type="button"
            onClick={() => openCreateModal(activeEnvTab)}
            className="bg-violet-600 hover:bg-violet-500 text-white text-xs"
          >
            <Plus className="w-3.5 h-3.5 mr-1.5" />
            New {activeEnvTab === 'secret' ? 'Secret Key' : 'Environment Variable'}
          </Button>
        </div>
      </div>

      {/* GitHub-style Environment Tabs: Secrets vs Variables */}
      <div className="flex flex-col sm:flex-row sm:items-center justify-between gap-3 border-b border-white/10 pb-4 mb-5">
        <div className="inline-flex rounded-xl bg-white/[0.04] p-1 border border-white/10">
          <button
            type="button"
            onClick={() => setActiveEnvTab('secret')}
            className={`inline-flex items-center gap-2 rounded-lg px-4 py-2 text-xs font-medium transition-colors ${
              activeEnvTab === 'secret'
                ? 'bg-emerald-500/20 text-emerald-200 border border-emerald-500/30'
                : 'text-neutral-400 hover:text-white'
            }`}
          >
            <Lock className="w-3.5 h-3.5" />
            Secrets Environment
            <span className="rounded-full bg-black/40 px-2 py-0.5 text-[10px]">
              {secretCount}
            </span>
          </button>

          <button
            type="button"
            onClick={() => setActiveEnvTab('variable')}
            className={`inline-flex items-center gap-2 rounded-lg px-4 py-2 text-xs font-medium transition-colors ${
              activeEnvTab === 'variable'
                ? 'bg-sky-500/20 text-sky-200 border border-sky-500/30'
                : 'text-neutral-400 hover:text-white'
            }`}
          >
            <Variable className="w-3.5 h-3.5" />
            Variables Environment
            <span className="rounded-full bg-black/40 px-2 py-0.5 text-[10px]">
              {variableCount}
            </span>
          </button>
        </div>

        <div className="text-xs text-neutral-400">
          {activeEnvTab === 'secret' ? (
            <span className="inline-flex items-center gap-1.5 text-emerald-300/90">
              <Lock className="w-3.5 h-3.5" />
              <strong>Secret mode:</strong> Only the variable name is visible on screen. Values stay hidden until exported.
            </span>
          ) : (
            <span className="inline-flex items-center gap-1.5 text-sky-300/90">
              <Variable className="w-3.5 h-3.5" />
              <strong>Variable mode:</strong> Non-sensitive config values (URLs, regions, public IDs) shown in plain text.
            </span>
          )}
        </div>
      </div>

      {/* Category Filter Pills & Search */}
      <div className="flex flex-col lg:flex-row lg:items-center justify-between gap-3 mb-5">
        <div className="flex items-center gap-1.5 flex-wrap">
          <button
            type="button"
            onClick={() => setSelectedCategory('ALL')}
            className={`inline-flex items-center gap-1.5 rounded-lg px-3 py-1.5 text-xs font-medium transition-colors ${
              selectedCategory === 'ALL'
                ? 'bg-white text-black'
                : 'bg-white/[0.04] text-neutral-400 hover:text-white hover:bg-white/[0.08]'
            }`}
          >
            <FolderKanban className="w-3.5 h-3.5" />
            All Categories
            <span className="text-[10px] opacity-75">({categoryCounts.ALL || 0})</span>
          </button>

          {allCategories.map((cat) => {
            const count = categoryCounts[cat] || 0;
            if (count === 0 && !DEFAULT_CATEGORIES.slice(0, 5).includes(cat)) return null;
            return (
              <button
                key={cat}
                type="button"
                onClick={() => setSelectedCategory(cat)}
                className={`inline-flex items-center gap-1.5 rounded-lg px-3 py-1.5 text-xs font-medium transition-colors ${
                  selectedCategory === cat
                    ? 'bg-violet-600 text-white'
                    : 'bg-white/[0.04] text-neutral-400 hover:text-white hover:bg-white/[0.08]'
                }`}
              >
                <span>{cat}</span>
                <span className="text-[10px] opacity-70">({count})</span>
              </button>
            );
          })}
        </div>

        <div className="relative w-full lg:w-64">
          <Search className="w-3.5 h-3.5 text-neutral-500 absolute left-3 top-1/2 -translate-y-1/2" />
          <Input
            value={searchQuery}
            onChange={(e) => setSearchQuery(e.target.value)}
            placeholder="Filter by variable name..."
            className="pl-8 bg-white/[0.03] border-white/10 text-xs h-9"
          />
        </div>
      </div>

      {/* Selection & Export Toolbar */}
      <div className="rounded-2xl border border-white/10 bg-[#111118] p-4 mb-5 flex flex-col lg:flex-row lg:items-center justify-between gap-3">
        <div className="flex flex-wrap items-center gap-3">
          <button
            type="button"
            onClick={toggleSelectAllVisible}
            className="inline-flex items-center gap-2 text-xs font-medium text-neutral-200 hover:text-white"
          >
            {allVisibleSelected ? (
              <CheckSquare className="w-4 h-4 text-violet-400" />
            ) : (
              <Square className="w-4 h-4 text-neutral-500" />
            )}
            <span>
              {allVisibleSelected ? 'Uncheck visible' : 'Check all in view'} ({visibleItems.length})
            </span>
          </button>

          <button
            type="button"
            onClick={selectAllAcrossVault}
            className="text-xs text-violet-300 hover:text-violet-200 underline underline-offset-4"
          >
            Check all in vault ({items.length})
          </button>

          {selectedIds.size > 0 && (
            <button
              type="button"
              onClick={clearSelection}
              className="text-xs text-neutral-400 hover:text-white"
            >
              Clear ({selectedIds.size} selected)
            </button>
          )}

          <label className="inline-flex items-center gap-1.5 text-xs text-neutral-400 cursor-pointer ml-1">
            <input
              type="checkbox"
              checked={includeBothOnExport}
              onChange={(e) => setIncludeBothOnExport(e.target.checked)}
              className="rounded border-white/20 bg-transparent"
            />
            Combine Secrets + Variables when exporting
          </label>
        </div>

        <div className="flex flex-wrap items-center gap-2">
          <Button
            type="button"
            size="sm"
            onClick={() => handleCopyExport('env')}
            className="bg-white/10 hover:bg-white/15 text-white text-xs"
          >
            {copiedMode === 'env' ? (
              <>
                <Check className="w-3.5 h-3.5 mr-1 text-emerald-400" /> Copied .env
              </>
            ) : (
              <>
                <Copy className="w-3.5 h-3.5 mr-1" />
                Copy {exportTargetItems.length > 0 ? `(${exportTargetItems.length})` : 'View'} as .env
              </>
            )}
          </Button>

          <Button
            type="button"
            size="sm"
            onClick={() => handleDownloadEnv('env')}
            className="bg-emerald-600 hover:bg-emerald-500 text-white text-xs"
          >
            <Download className="w-3.5 h-3.5 mr-1" />
            Export .env File {exportTargetItems.length > 0 ? `(${exportTargetItems.length})` : ''}
          </Button>

          <Button
            type="button"
            size="sm"
            variant="outline"
            onClick={() => handleDownloadEnv('json')}
            className="border-white/10 bg-white/[0.03] hover:bg-white/[0.08] text-neutral-200 text-xs"
          >
            <Download className="w-3.5 h-3.5 mr-1" />
            JSON
          </Button>

          <Button
            type="button"
            size="sm"
            variant="outline"
            onClick={() => handleCopyExport('gh')}
            className="border-white/10 bg-white/[0.03] hover:bg-white/[0.08] text-neutral-200 text-xs"
          >
            {copiedMode === 'gh' ? (
              <>
                <Check className="w-3.5 h-3.5 mr-1 text-emerald-400" /> Copied gh CLI
              </>
            ) : (
              <>
                <Copy className="w-3.5 h-3.5 mr-1" /> gh secret CLI
              </>
            )}
          </Button>
        </div>
      </div>

      {/* Table / List of Keys */}
      {loading ? (
        <div className="grid place-items-center h-48">
          <Loader2 className="w-6 h-6 animate-spin text-neutral-500" />
        </div>
      ) : visibleItems.length === 0 ? (
        <div className="rounded-2xl border border-white/10 bg-white/[0.02] p-12 text-center space-y-3">
          <div className="mx-auto w-11 h-11 rounded-2xl bg-white/5 grid place-items-center text-neutral-400">
            <KeyRound className="w-5 h-5" />
          </div>
          <div className="text-sm font-medium text-neutral-200">
            No {activeEnvTab === 'secret' ? 'Secrets' : 'Variables'} in this view yet
          </div>
          <p className="text-xs text-neutral-500 max-w-md mx-auto">
            {activeEnvTab === 'secret'
              ? 'Add your API keys once — only the variable name will be shown on screen, and you can check any box to export them as secrets whenever you need.'
              : 'Add regular environment variables (like API URLs, project IDs, or public flags) to export alongside your secrets.'}
          </p>
          <div className="pt-1">
            <Button
              type="button"
              onClick={() => openCreateModal(activeEnvTab)}
              className="bg-violet-600 hover:bg-violet-500 text-white text-xs"
            >
              <Plus className="w-3.5 h-3.5 mr-1.5" />
              Add First {activeEnvTab === 'secret' ? 'Secret Key' : 'Variable'}
            </Button>
          </div>
        </div>
      ) : (
        <div className="rounded-2xl border border-white/10 bg-white/[0.02] overflow-hidden divide-y divide-white/5">
          {visibleItems.map((item) => {
            const isChecked = selectedIds.has(item.id);
            const isSecret = (item.env_type || 'secret') === 'secret';

            return (
              <div
                key={item.id}
                onClick={() => toggleSelectOne(item.id)}
                className={`flex flex-col sm:flex-row sm:items-center justify-between gap-3 px-4 py-3.5 cursor-pointer transition-colors ${
                  isChecked ? 'bg-violet-500/[0.09]' : 'hover:bg-white/[0.04]'
                }`}
              >
                <div className="flex items-start sm:items-center gap-3 min-w-0">
                  <button
                    type="button"
                    onClick={(e) => {
                      e.stopPropagation();
                      toggleSelectOne(item.id);
                    }}
                    className="mt-0.5 sm:mt-0 text-neutral-400 hover:text-white"
                  >
                    {isChecked ? (
                      <CheckSquare className="w-4 h-4 text-violet-400" />
                    ) : (
                      <Square className="w-4 h-4" />
                    )}
                  </button>

                  <div className="min-w-0">
                    <div className="flex items-center gap-2 flex-wrap">
                      {isSecret ? (
                        <Lock className="w-3.5 h-3.5 text-emerald-400 shrink-0" />
                      ) : (
                        <Variable className="w-3.5 h-3.5 text-sky-400 shrink-0" />
                      )}
                      <span className="font-mono text-sm font-semibold text-white tracking-tight">
                        {item.var_name}
                      </span>
                      <span className="text-[10px] font-medium px-2 py-0.5 rounded-md bg-white/5 text-neutral-300 border border-white/10">
                        {item.category || 'General'}
                      </span>
                      {item.note && (
                        <span className="text-xs text-neutral-500 truncate">
                          — {item.note}
                        </span>
                      )}
                    </div>

                    {/* GitHub behavior: Secret shows ONLY variable name (masked value), Variable shows value */}
                    <div className="mt-1 flex items-center gap-3 text-xs">
                      {isSecret ? (
                        <span className="font-mono text-[11px] text-neutral-500 select-none">
                          Secret value hidden • Exports via checkbox
                        </span>
                      ) : (
                        <span className="font-mono text-xs text-sky-300 break-all">
                          {item.value}
                        </span>
                      )}
                    </div>
                  </div>
                </div>

                <div
                  className="flex items-center gap-1.5 self-end sm:self-center shrink-0"
                  onClick={(e) => e.stopPropagation()}
                >
                  <Button
                    type="button"
                    size="sm"
                    variant="ghost"
                    onClick={() => openEditModal(item)}
                    className="h-8 px-2.5 text-xs text-neutral-400 hover:text-white"
                  >
                    <Pencil className="w-3.5 h-3.5 mr-1" />
                    {isSecret ? 'Update Value' : 'Edit'}
                  </Button>
                  <Button
                    type="button"
                    size="sm"
                    variant="ghost"
                    onClick={() => handleDelete(item)}
                    className="h-8 px-2 text-xs text-neutral-500 hover:text-rose-400"
                  >
                    <Trash2 className="w-3.5 h-3.5" />
                  </Button>
                </div>
              </div>
            );
          })}
        </div>
      )}

      {/* Create / Update Modal */}
      <Dialog open={modalOpen} onOpenChange={setModalOpen}>
        <DialogContent className="sm:max-w-md bg-[#13131a] border-white/10 text-neutral-100">
          <DialogHeader>
            <DialogTitle className="text-base">
              {editingItem
                ? `Update ${editingItem.var_name}`
                : formEnvType === 'secret'
                ? 'New Secret API Key'
                : 'New Environment Variable'}
            </DialogTitle>
          </DialogHeader>

          <form onSubmit={handleSaveItem} className="space-y-3.5 pt-1">
            <div>
              <label className="text-xs text-neutral-400 block mb-1">Environment Type</label>
              <div className="grid grid-cols-2 gap-2">
                <button
                  type="button"
                  onClick={() => setFormEnvType('secret')}
                  className={`flex items-center justify-center gap-1.5 rounded-lg border py-2 text-xs font-medium transition-colors ${
                    formEnvType === 'secret'
                      ? 'border-emerald-500/40 bg-emerald-500/15 text-emerald-200'
                      : 'border-white/10 bg-white/[0.03] text-neutral-400'
                  }`}
                >
                  <Lock className="w-3.5 h-3.5" />
                  Secret (Masked)
                </button>
                <button
                  type="button"
                  onClick={() => setFormEnvType('variable')}
                  className={`flex items-center justify-center gap-1.5 rounded-lg border py-2 text-xs font-medium transition-colors ${
                    formEnvType === 'variable'
                      ? 'border-sky-500/40 bg-sky-500/15 text-sky-200'
                      : 'border-white/10 bg-white/[0.03] text-neutral-400'
                  }`}
                >
                  <Variable className="w-3.5 h-3.5" />
                  Variable (Plaintext)
                </button>
              </div>
            </div>

            <div>
              <label className="text-xs text-neutral-400 block mb-1">
                Variable Name (this is what you&apos;ll see in the list)
              </label>
              <Input
                value={formName}
                onChange={(e) => setFormName(e.target.value)}
                placeholder="e.g. OPENAI_API_KEY or STRIPE_SECRET_KEY"
                className="font-mono text-xs bg-white/5 border-white/10 uppercase"
                required
              />
            </div>

            <div>
              <label className="text-xs text-neutral-400 block mb-1">Category</label>
              <select
                value={formCategory}
                onChange={(e) => setFormCategory(e.target.value)}
                className="w-full h-9 rounded-md border border-white/10 bg-[#1a1a24] px-3 text-xs text-white"
              >
                {allCategories.map((c) => (
                  <option key={c} value={c}>
                    {c}
                  </option>
                ))}
                <option value="__CUSTOM__">+ Custom Category...</option>
              </select>
              {formCategory === '__CUSTOM__' && (
                <Input
                  value={customCategory}
                  onChange={(e) => setCustomCategory(e.target.value)}
                  placeholder="Enter custom category name (e.g. Client Apps)"
                  className="mt-2 bg-white/5 border-white/10 text-xs"
                />
              )}
            </div>

            <div>
              <label className="text-xs text-neutral-400 block mb-1">
                {formEnvType === 'secret'
                  ? editingItem
                    ? 'New Secret Value (leave blank to keep existing secret)'
                    : 'Secret Key Value (hidden after saving)'
                  : 'Variable Value'}
              </label>
              <Textarea
                value={formValue}
                onChange={(e) => setFormValue(e.target.value)}
                placeholder={
                  formEnvType === 'secret'
                    ? 'sk-proj-...'
                    : 'https://api.example.com'
                }
                className="font-mono text-xs bg-white/5 border-white/10 min-h-[80px]"
              />
            </div>

            <div>
              <label className="text-xs text-neutral-400 block mb-1">
                Short Note (optional)
              </label>
              <Input
                value={formNote}
                onChange={(e) => setFormNote(e.target.value)}
                placeholder="e.g. Main production OpenAI billing account"
                className="bg-white/5 border-white/10 text-xs"
              />
            </div>

            <div className="flex justify-end gap-2 pt-2">
              <Button
                type="button"
                variant="ghost"
                onClick={() => setModalOpen(false)}
                className="text-xs text-neutral-400"
              >
                Cancel
              </Button>
              <Button
                type="submit"
                disabled={saving}
                className="bg-violet-600 hover:bg-violet-500 text-white text-xs"
              >
                {saving && <Loader2 className="w-3.5 h-3.5 mr-1.5 animate-spin" />}
                {editingItem ? 'Save Changes' : 'Save to Vault'}
              </Button>
            </div>
          </form>
        </DialogContent>
      </Dialog>

      {/* Bulk Paste .env Modal */}
      <Dialog open={bulkModalOpen} onOpenChange={setBulkModalOpen}>
        <DialogContent className="sm:max-w-lg bg-[#13131a] border-white/10 text-neutral-100">
          <DialogHeader>
            <DialogTitle className="text-base">Bulk Import from .env</DialogTitle>
          </DialogHeader>

          <div className="space-y-3 pt-1">
            <div className="grid grid-cols-2 gap-2">
              <div>
                <label className="text-xs text-neutral-400 block mb-1">Store As</label>
                <select
                  value={bulkEnvType}
                  onChange={(e) => setBulkEnvType(e.target.value)}
                  className="w-full h-9 rounded-md border border-white/10 bg-[#1a1a24] px-3 text-xs text-white"
                >
                  <option value="secret">Secrets (Masked)</option>
                  <option value="variable">Variables (Visible)</option>
                </select>
              </div>
              <div>
                <label className="text-xs text-neutral-400 block mb-1">Category</label>
                <select
                  value={bulkCategory}
                  onChange={(e) => setBulkCategory(e.target.value)}
                  className="w-full h-9 rounded-md border border-white/10 bg-[#1a1a24] px-3 text-xs text-white"
                >
                  {allCategories.map((c) => (
                    <option key={c} value={c}>
                      {c}
                    </option>
                  ))}
                </select>
              </div>
            </div>

            <div>
              <label className="text-xs text-neutral-400 block mb-1">
                Paste KEY=VALUE lines
              </label>
              <Textarea
                value={bulkText}
                onChange={(e) => setBulkText(e.target.value)}
                placeholder={`OPENAI_API_KEY=sk-...\nSTRIPE_SECRET_KEY=sk_live_...\nSUPABASE_URL=https://...`}
                className="font-mono text-xs bg-white/5 border-white/10 min-h-[160px]"
              />
            </div>

            <div className="flex justify-end gap-2 pt-2">
              <Button
                type="button"
                variant="ghost"
                onClick={() => setBulkModalOpen(false)}
                className="text-xs text-neutral-400"
              >
                Cancel
              </Button>
              <Button
                type="button"
                disabled={bulkSaving}
                onClick={handleBulkImport}
                className="bg-violet-600 hover:bg-violet-500 text-white text-xs"
              >
                {bulkSaving && <Loader2 className="w-3.5 h-3.5 mr-1.5 animate-spin" />}
                Import All
              </Button>
            </div>
          </div>
        </DialogContent>
      </Dialog>
    </div>
  );
}