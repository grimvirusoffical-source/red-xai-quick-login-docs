import { useState, useEffect, useCallback } from 'react';
import {
  Cloud,
  Folder,
  FileArchive,
  FileImage,
  File,
  Search,
  RefreshCw,
  FolderPlus,
  Upload,
  CheckSquare,
  Square,
  ExternalLink,
  Trash2,
  Layers,
  ChevronRight,
  Loader2,
  CheckCircle2,
  AlertCircle,
} from 'lucide-react';
import {
  Dialog,
  DialogContent,
  DialogHeader,
  DialogTitle,
} from '@/components/ui/dialog';
import { Button } from '@/components/ui/button';
import { Input } from '@/components/ui/input';
import { base44 } from '@/api/base44Client';

function formatBytes(bytes) {
  const n = Number(bytes);
  if (!n || isNaN(n)) return '—';
  if (n < 1024) return `${n} B`;
  if (n < 1024 * 1024) return `${(n / 1024).toFixed(1)} KB`;
  if (n < 1024 * 1024 * 1024) return `${(n / (1024 * 1024)).toFixed(1)} MB`;
  return `${(n / (1024 * 1024 * 1024)).toFixed(2)} GB`;
}

export default function GoogleDriveBrowserModal({
  open,
  onOpenChange,
  app,
  enabledStores = [],
  onBulkSyncBuilds,
  onSaveDriveLink,
}) {
  const [files, setFiles] = useState([]);
  const [loading, setLoading] = useState(false);
  const [breadcrumbs, setBreadcrumbs] = useState([{ id: 'root', name: 'My Drive' }]);
  const [search, setSearch] = useState('');
  const [filterType, setFilterType] = useState('all');
  const [selectedIds, setSelectedIds] = useState(new Set());
  const [newFolderName, setNewFolderName] = useState('');
  const [creatingFolder, setCreatingFolder] = useState(false);
  const [uploading, setUploading] = useState(false);
  const [bulkVersion, setBulkVersion] = useState('1.0.0');
  const [statusLog, setStatusLog] = useState(null);

  const currentFolder = breadcrumbs[breadcrumbs.length - 1];

  const loadFiles = useCallback(async () => {
    setLoading(true);
    try {
      const res = await base44.functions.invoke('googleDriveFiles', {
        action: 'list',
        folderId: currentFolder.id,
        search,
        filterType,
      });
      if (res.data?.error) {
        setStatusLog({ tone: 'error', text: res.data.error });
      } else {
        setFiles(res.data?.files || []);
        setSelectedIds(new Set());
      }
    } catch (e) {
      setStatusLog({
        tone: 'error',
        text: e.response?.data?.error || e.message || 'Failed to load Google Drive files',
      });
    } finally {
      setLoading(false);
    }
  }, [currentFolder.id, search, filterType]);

  useEffect(() => {
    if (open) {
      loadFiles();
    }
  }, [open, loadFiles]);

  const toggleSelect = (id) => {
    setSelectedIds((prev) => {
      const next = new Set(prev);
      if (next.has(id)) next.delete(id);
      else next.add(id);
      return next;
    });
  };

  const toggleSelectAll = () => {
    if (selectedIds.size === files.length && files.length > 0) {
      setSelectedIds(new Set());
    } else {
      setSelectedIds(new Set(files.map((f) => f.id)));
    }
  };

  const selectedFiles = files.filter((f) => selectedIds.has(f.id));

  const handleOpenFolder = (folder) => {
    setSearch('');
    setBreadcrumbs((prev) => [...prev, { id: folder.id, name: folder.name }]);
  };

  const handleBreadcrumbClick = (index) => {
    setBreadcrumbs((prev) => prev.slice(0, index + 1));
  };

  const handleCreateFolder = async () => {
    if (!newFolderName.trim()) return;
    setCreatingFolder(true);
    try {
      const res = await base44.functions.invoke('googleDriveFiles', {
        action: 'createFolder',
        name: newFolderName.trim(),
        parentId: currentFolder.id,
      });
      if (res.data?.folder) {
        setStatusLog({
          tone: 'success',
          text: `Created folder "${res.data.folder.name}" in Google Drive.`,
        });
        setNewFolderName('');
        await loadFiles();
      }
    } catch (e) {
      setStatusLog({
        tone: 'error',
        text: e.response?.data?.error || e.message || 'Could not create folder',
      });
    } finally {
      setCreatingFolder(false);
    }
  };

  const handleFileUpload = async (e) => {
    const file = e.target.files?.[0];
    if (!file) return;
    if (file.size > 8 * 1024 * 1024) {
      setStatusLog({
        tone: 'error',
        text: 'For direct browser upload, select a file under 8 MB or drop large builds directly into your Google Drive folder.',
      });
      return;
    }
    setUploading(true);
    setStatusLog({ tone: 'info', text: `Uploading ${file.name} to Google Drive...` });
    try {
      const buffer = await file.arrayBuffer();
      const bytes = new Uint8Array(buffer);
      let binary = '';
      for (let i = 0; i < bytes.byteLength; i++) {
        binary += String.fromCharCode(bytes[i]);
      }
      const contentBase64 = btoa(binary);

      const res = await base44.functions.invoke('googleDriveFiles', {
        action: 'uploadTextOrBase64',
        name: file.name,
        mimeType: file.type || 'application/octet-stream',
        contentBase64,
        parentId: currentFolder.id,
      });

      if (res.data?.file) {
        setStatusLog({
          tone: 'success',
          text: `Uploaded "${res.data.file.name}" to Google Drive.`,
        });
        await loadFiles();
      }
    } catch (err) {
      setStatusLog({
        tone: 'error',
        text: err.response?.data?.error || err.message || 'Upload failed',
      });
    } finally {
      setUploading(false);
      e.target.value = '';
    }
  };

  const handleBulkAttachToStores = async () => {
    const nonFolders = selectedFiles.filter(
      (f) => f.mimeType !== 'application/vnd.google-apps.folder'
    );
    if (!nonFolders.length) {
      setStatusLog({ tone: 'error', text: 'Select at least one build or asset file first.' });
      return;
    }
    if (!onBulkSyncBuilds) return;

    setStatusLog({
      tone: 'info',
      text: `Syncing ${nonFolders.length} file(s) from Google Drive across ${enabledStores.length || 'active'} store submissions...`,
    });

    try {
      await onBulkSyncBuilds(nonFolders, bulkVersion || '1.0.0');
      setStatusLog({
        tone: 'success',
        text: `Synced ${nonFolders.length} Drive file(s) (v${bulkVersion || '1.0.0'}) to your store submissions.`,
      });
    } catch (e) {
      setStatusLog({
        tone: 'error',
        text: e.message || 'Bulk sync failed',
      });
    }
  };

  const handleBulkLinkFolder = async () => {
    const folder =
      selectedFiles.find((f) => f.mimeType === 'application/vnd.google-apps.folder') ||
      (currentFolder.id !== 'root'
        ? {
            id: currentFolder.id,
            name: currentFolder.name,
            webViewLink: `https://drive.google.com/drive/folders/${currentFolder.id}`,
          }
        : null);

    if (!folder) {
      setStatusLog({
        tone: 'error',
        text: 'Select a folder or navigate inside a folder to link it as this app’s primary build folder.',
      });
      return;
    }

    const url = folder.webViewLink || `https://drive.google.com/drive/folders/${folder.id}`;
    await onSaveDriveLink?.(url);
    setStatusLog({
      tone: 'success',
      text: `Linked "${folder.name}" as the Google Drive build folder for ${app?.name || 'this app'}.`,
    });
  };

  const handleBulkOpenLinks = () => {
    selectedFiles.forEach((f) => {
      const link = f.webContentLink || f.webViewLink;
      if (link) window.open(link, '_blank', 'noopener,noreferrer');
    });
    setStatusLog({
      tone: 'success',
      text: `Opened ${selectedFiles.length} file link(s) in new tabs.`,
    });
  };

  const handleBulkTrash = async () => {
    if (!selectedIds.size) return;
    const ids = Array.from(selectedIds);
    setStatusLog({ tone: 'info', text: `Moving ${ids.length} item(s) to Google Drive trash...` });
    try {
      const res = await base44.functions.invoke('googleDriveFiles', {
        action: 'bulkTrash',
        fileIds: ids,
      });
      const { succeeded = [], failed = [] } = res.data || {};
      if (failed.length > 0 && succeeded.length === 0) {
        setStatusLog({
          tone: 'error',
          text: `Note: With read + app-file scope, only files uploaded by Quick Launch can be trashed directly (${failed.length} skipped).`,
        });
      } else {
        setStatusLog({
          tone: 'success',
          text: `Moved ${succeeded.length} item(s) to trash${failed.length ? ` (${failed.length} read-only skipped)` : ''}.`,
        });
      }
      await loadFiles();
    } catch (e) {
      setStatusLog({
        tone: 'error',
        text: e.response?.data?.error || e.message || 'Bulk trash failed',
      });
    }
  };

  const getFileIcon = (file) => {
    if (file.mimeType === 'application/vnd.google-apps.folder') {
      return <Folder className="w-4 h-4 text-sky-400 shrink-0" />;
    }
    if ((file.mimeType || '').startsWith('image/')) {
      return <FileImage className="w-4 h-4 text-fuchsia-400 shrink-0" />;
    }
    const lower = (file.name || '').toLowerCase();
    if (
      ['.ipa', '.aab', '.apk', '.zip', '.dmg', '.exe', '.pkg'].some((ext) =>
        lower.endsWith(ext)
      )
    ) {
      return <FileArchive className="w-4 h-4 text-amber-400 shrink-0" />;
    }
    return <File className="w-4 h-4 text-neutral-400 shrink-0" />;
  };

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="sm:max-w-4xl bg-[#111117] border-white/10 text-neutral-100 max-h-[90vh] flex flex-col">
        <DialogHeader>
          <DialogTitle className="flex items-center justify-between gap-2 text-base">
            <div className="flex items-center gap-2">
              <Cloud className="w-5 h-5 text-sky-400" />
              <span>Google Drive Cloud Build &amp; Asset Manager</span>
              <span className="text-[10px] font-normal bg-emerald-500/15 text-emerald-300 border border-emerald-500/30 px-2 py-0.5 rounded-full">
                Connected
              </span>
            </div>
          </DialogTitle>
        </DialogHeader>

        {/* Pinned Status Bar */}
        {statusLog && (
          <div
            className={`flex items-center justify-between gap-2 rounded-xl border px-3.5 py-2.5 text-xs ${
              statusLog.tone === 'error'
                ? 'border-rose-500/30 bg-rose-500/10 text-rose-200'
                : statusLog.tone === 'success'
                ? 'border-emerald-500/30 bg-emerald-500/10 text-emerald-200'
                : 'border-sky-500/30 bg-sky-500/10 text-sky-200'
            }`}
          >
            <div className="flex items-center gap-2 min-w-0">
              {statusLog.tone === 'error' ? (
                <AlertCircle className="w-4 h-4 shrink-0 text-rose-400" />
              ) : (
                <CheckCircle2 className="w-4 h-4 shrink-0 text-emerald-400" />
              )}
              <span className="truncate">{statusLog.text}</span>
            </div>
            <button
              type="button"
              onClick={() => setStatusLog(null)}
              className="text-[11px] opacity-75 hover:opacity-100 shrink-0"
            >
              Dismiss
            </button>
          </div>
        )}

        {/* Top Controls: Breadcrumbs + Search + Filter */}
        <div className="flex flex-col sm:flex-row sm:items-center justify-between gap-2 pt-1">
          <div className="flex items-center flex-wrap gap-1 text-xs text-neutral-300">
            {breadcrumbs.map((bc, idx) => (
              <div key={bc.id + idx} className="flex items-center gap-1">
                {idx > 0 && <ChevronRight className="w-3.5 h-3.5 text-neutral-600" />}
                <button
                  type="button"
                  onClick={() => handleBreadcrumbClick(idx)}
                  className={`px-2 py-1 rounded-md hover:bg-white/5 ${
                    idx === breadcrumbs.length - 1
                      ? 'font-semibold text-white bg-white/5'
                      : 'text-neutral-400'
                  }`}
                >
                  {bc.name}
                </button>
              </div>
            ))}
          </div>

          <div className="flex items-center gap-2">
            <div className="relative w-48 sm:w-56">
              <Search className="w-3.5 h-3.5 text-neutral-500 absolute left-2.5 top-1/2 -translate-y-1/2" />
              <Input
                value={search}
                onChange={(e) => setSearch(e.target.value)}
                placeholder="Search Drive files..."
                className="pl-8 h-8 bg-white/5 border-white/10 text-xs"
              />
            </div>
            <Button
              type="button"
              size="sm"
              variant="outline"
              onClick={loadFiles}
              disabled={loading}
              className="h-8 border-white/10 bg-white/5 hover:bg-white/10 text-xs"
            >
              <RefreshCw className={`w-3.5 h-3.5 ${loading ? 'animate-spin' : ''}`} />
            </Button>
          </div>
        </div>

        {/* Filter pills + Folder creation + Upload */}
        <div className="flex flex-wrap items-center justify-between gap-2 border-y border-white/5 py-2.5">
          <div className="flex items-center gap-1.5">
            {[
              { id: 'all', label: 'All Files' },
              { id: 'builds', label: 'Builds (.ipa/.aab/.zip)' },
              { id: 'images', label: 'Screenshots & Images' },
              { id: 'folders', label: 'Folders' },
            ].map((tab) => (
              <button
                key={tab.id}
                type="button"
                onClick={() => setFilterType(tab.id)}
                className={`text-[11px] px-2.5 py-1 rounded-lg transition-colors ${
                  filterType === tab.id
                    ? 'bg-sky-500/20 text-sky-300 border border-sky-500/30 font-medium'
                    : 'text-neutral-400 hover:text-white bg-white/[0.03]'
                }`}
              >
                {tab.label}
              </button>
            ))}
          </div>

          <div className="flex items-center gap-2">
            <div className="flex items-center gap-1">
              <Input
                value={newFolderName}
                onChange={(e) => setNewFolderName(e.target.value)}
                placeholder="New folder name..."
                className="h-7 w-36 bg-white/5 border-white/10 text-xs"
              />
              <Button
                type="button"
                size="sm"
                onClick={handleCreateFolder}
                disabled={creatingFolder || !newFolderName.trim()}
                className="h-7 px-2.5 bg-white/10 hover:bg-white/15 text-xs text-white"
              >
                <FolderPlus className="w-3.5 h-3.5 mr-1" />
                Folder
              </Button>
            </div>

            <label className="inline-flex items-center gap-1.5 h-7 px-2.5 rounded-md bg-sky-600 hover:bg-sky-500 text-white text-xs font-medium cursor-pointer transition-colors">
              <Upload className="w-3.5 h-3.5" />
              {uploading ? 'Uploading...' : 'Upload to Drive'}
              <input
                type="file"
                className="hidden"
                onChange={handleFileUpload}
                disabled={uploading}
              />
            </label>
          </div>
        </div>

        {/* Bulk Actions Toolbar */}
        <div className="flex flex-wrap items-center justify-between gap-2 rounded-xl bg-white/[0.03] border border-white/10 px-3 py-2">
          <div className="flex items-center gap-2.5">
            <button
              type="button"
              onClick={toggleSelectAll}
              className="inline-flex items-center gap-1.5 text-xs text-neutral-300 hover:text-white"
            >
              {selectedIds.size > 0 && selectedIds.size === files.length ? (
                <CheckSquare className="w-4 h-4 text-sky-400" />
              ) : (
                <Square className="w-4 h-4 text-neutral-500" />
              )}
              <span>
                {selectedIds.size > 0
                  ? `${selectedIds.size} selected`
                  : 'Select all'}
              </span>
            </button>
          </div>

          <div className="flex flex-wrap items-center gap-1.5">
            {onBulkSyncBuilds && (
              <div className="flex items-center gap-1">
                <Input
                  value={bulkVersion}
                  onChange={(e) => setBulkVersion(e.target.value)}
                  placeholder="v1.0.0"
                  className="h-7 w-20 bg-white/5 border-white/10 text-xs"
                  title="Build version tag to assign"
                />
                <Button
                  type="button"
                  size="sm"
                  disabled={selectedIds.size === 0}
                  onClick={handleBulkAttachToStores}
                  className="h-7 px-2.5 bg-violet-600 hover:bg-violet-500 text-white text-xs"
                >
                  <Layers className="w-3.5 h-3.5 mr-1" />
                  Bulk Sync to Stores
                </Button>
              </div>
            )}

            <Button
              type="button"
              size="sm"
              variant="outline"
              onClick={handleBulkLinkFolder}
              className="h-7 px-2.5 border-white/10 bg-white/5 hover:bg-white/10 text-xs text-sky-300"
            >
              Link Folder to App
            </Button>

            <Button
              type="button"
              size="sm"
              variant="outline"
              disabled={selectedIds.size === 0}
              onClick={handleBulkOpenLinks}
              className="h-7 px-2.5 border-white/10 bg-white/5 hover:bg-white/10 text-xs text-neutral-200"
            >
              <ExternalLink className="w-3.5 h-3.5 mr-1" />
              Open / Download ({selectedIds.size})
            </Button>

            <Button
              type="button"
              size="sm"
              variant="outline"
              disabled={selectedIds.size === 0}
              onClick={handleBulkTrash}
              className="h-7 px-2.5 border-rose-500/20 bg-rose-500/10 hover:bg-rose-500/20 text-xs text-rose-300"
            >
              <Trash2 className="w-3.5 h-3.5 mr-1" />
              Trash
            </Button>
          </div>
        </div>

        {/* File List */}
        <div className="flex-1 min-h-[260px] max-h-[380px] overflow-y-auto rounded-xl border border-white/5 bg-[#0b0b0f] divide-y divide-white/5">
          {loading ? (
            <div className="grid place-items-center h-56 text-neutral-400 text-xs gap-2">
              <Loader2 className="w-5 h-5 animate-spin text-sky-400" />
              Loading files from Google Drive...
            </div>
          ) : files.length === 0 ? (
            <div className="grid place-items-center h-56 text-neutral-500 text-xs p-6 text-center">
              No matching files found in this folder.
            </div>
          ) : (
            files.map((file) => {
              const isFolder = file.mimeType === 'application/vnd.google-apps.folder';
              const isSelected = selectedIds.has(file.id);
              return (
                <div
                  key={file.id}
                  className={`flex items-center justify-between gap-3 px-3.5 py-2.5 text-xs transition-colors ${
                    isSelected ? 'bg-sky-500/10' : 'hover:bg-white/[0.03]'
                  }`}
                >
                  <div className="flex items-center gap-3 min-w-0 flex-1">
                    <button
                      type="button"
                      onClick={() => toggleSelect(file.id)}
                      className="text-neutral-400 hover:text-white shrink-0"
                    >
                      {isSelected ? (
                        <CheckSquare className="w-4 h-4 text-sky-400" />
                      ) : (
                        <Square className="w-4 h-4 text-neutral-600" />
                      )}
                    </button>

                    {getFileIcon(file)}

                    {isFolder ? (
                      <button
                        type="button"
                        onClick={() => handleOpenFolder(file)}
                        className="font-medium text-neutral-100 hover:text-sky-300 truncate text-left"
                      >
                        {file.name}
                      </button>
                    ) : (
                      <span className="text-neutral-200 truncate">{file.name}</span>
                    )}
                  </div>

                  <div className="flex items-center gap-4 shrink-0 text-[11px] text-neutral-500">
                    <span className="w-16 text-right">
                      {isFolder ? 'Folder' : formatBytes(file.size)}
                    </span>
                    <span className="hidden sm:inline w-24 text-right">
                      {file.modifiedTime
                        ? new Date(file.modifiedTime).toLocaleDateString()
                        : '—'}
                    </span>
                    {file.webViewLink && (
                      <a
                        href={file.webViewLink}
                        target="_blank"
                        rel="noreferrer"
                        className="text-neutral-400 hover:text-sky-300"
                        title="Open in Google Drive"
                      >
                        <ExternalLink className="w-3.5 h-3.5" />
                      </a>
                    )}
                  </div>
                </div>
              );
            })
          )}
        </div>
      </DialogContent>
    </Dialog>
  );
}