import { useState, useEffect } from 'react';
import {
  Upload,
  FolderArchive,
  FolderOpen,
  CheckCircle2,
  Loader2,
  FileCode2,
  AlertCircle,
  Copy,
  Check,
  Trash2,
} from 'lucide-react';
import { base44 } from '@/api/base44Client';

const STORAGE_KEY = 'quick_launch_dragoon_upload_state_v1';

const SKIP_DIRS = [
  'node_modules/',
  '.git/',
  '__MACOSX/',
  '.DS_Store',
  'dist/',
  'build/',
  '.next/',
  'target/',
  'Pods/',
  'DerivedData/',
  '.xcassets/',
  'Frameworks/',
  'Contents/MacOS/',
];

const TEXT_EXTS = [
  '.js',
  '.jsx',
  '.ts',
  '.tsx',
  '.mjs',
  '.cjs',
  '.json',
  '.swift',
  '.h',
  '.m',
  '.mm',
  '.plist',
  '.entitlements',
  '.pbxproj',
  '.xcworkspacedata',
  '.xcscheme',
  '.rs',
  '.toml',
  '.py',
  '.sh',
  '.command',
  '.html',
  '.css',
  '.md',
  '.txt',
  '.yaml',
  '.yml',
  '.env',
  '.env.example',
];

function isTextFilePath(filePath) {
  if (!filePath || filePath.endsWith('/')) return false;
  if (SKIP_DIRS.some((d) => filePath.includes(d))) return false;
  const lower = filePath.toLowerCase();
  const baseName = lower.split('/').pop() || '';
  if (
    baseName === 'dockerfile' ||
    baseName === 'makefile' ||
    baseName === 'podfile' ||
    baseName === 'package'
  ) {
    return true;
  }
  return TEXT_EXTS.some((ext) => lower.endsWith(ext));
}

async function inflateRawBytes(compressedBytes) {
  const ds = new DecompressionStream('deflate-raw');
  const writer = ds.writable.getWriter();
  writer.write(compressedBytes);
  writer.close();
  const res = new Response(ds.readable);
  const ab = await res.arrayBuffer();
  return new Uint8Array(ab);
}

// Memory-safe ZIP reader using file.slice() so even 500MB - 5GB ZIPs never crash the browser!
async function extractSourceFromLargeZip(file, addLog) {
  const fileSize = file.size;
  const tailSize = Math.min(fileSize, 131072); // Read last 128KB for EOCD
  const tailOffset = fileSize - tailSize;
  const tailBuffer = await file.slice(tailOffset, fileSize).arrayBuffer();
  const tailBytes = new Uint8Array(tailBuffer);
  const tailView = new DataView(tailBuffer);
  const decoder = new TextDecoder('utf-8', { fatal: false });

  let eocdRel = -1;
  for (let i = tailBytes.length - 22; i >= 0; i--) {
    if (tailView.getUint32(i, true) === 0x06054b50) {
      eocdRel = i;
      break;
    }
  }
  if (eocdRel === -1) {
    throw new Error(
      'Could not find ZIP directory header at the end of this file. Make sure you selected a valid .zip file (or use the "Select Unzipped Folder" button right next to it).'
    );
  }

  let totalEntries = tailView.getUint16(eocdRel + 10, true);
  let cdSize = tailView.getUint32(eocdRel + 12, true);
  let cdOffset = tailView.getUint32(eocdRel + 16, true);

  // Check for ZIP64 EOCD Locator (0x07064b50) 20 bytes before EOCD
  if (eocdRel >= 20 && tailView.getUint32(eocdRel - 20, true) === 0x07064b50) {
    const zip64EocdOffset = Number(tailView.getBigUint64(eocdRel - 12, true));
    const z64Buf = await file.slice(zip64EocdOffset, zip64EocdOffset + 56).arrayBuffer();
    const z64View = new DataView(z64Buf);
    if (z64View.getUint32(0, true) === 0x06064b50) {
      totalEntries = Number(z64View.getBigUint64(32, true));
      cdSize = Number(z64View.getBigUint64(40, true));
      cdOffset = Number(z64View.getBigUint64(48, true));
    }
  }

  addLog(`Found ZIP Central Directory: ${totalEntries} entries (${(cdSize / 1024).toFixed(1)} KB index).`);

  // Slice ONLY the Central Directory
  const cdBuffer = await file.slice(cdOffset, cdOffset + cdSize).arrayBuffer();
  const cdBytes = new Uint8Array(cdBuffer);
  const cdView = new DataView(cdBuffer);

  const allPaths = [];
  const candidateEntries = [];
  let ptr = 0;

  while (ptr + 46 <= cdBytes.length) {
    if (cdView.getUint32(ptr, true) !== 0x02014b50) break;

    const method = cdView.getUint16(ptr + 10, true);
    let compSize = cdView.getUint32(ptr + 20, true);
    let uncompSize = cdView.getUint32(ptr + 24, true);
    const nameLen = cdView.getUint16(ptr + 28, true);
    const extraLen = cdView.getUint16(ptr + 30, true);
    const commentLen = cdView.getUint16(ptr + 32, true);
    let localHeaderOffset = cdView.getUint32(ptr + 42, true);

    const filePath = decoder.decode(cdBytes.subarray(ptr + 46, ptr + 46 + nameLen));

    // Handle ZIP64 extra field if any 32-bit field is 0xFFFFFFFF
    if (
      compSize === 0xffffffff ||
      uncompSize === 0xffffffff ||
      localHeaderOffset === 0xffffffff
    ) {
      let ePtr = ptr + 46 + nameLen;
      const eEnd = ePtr + extraLen;
      while (ePtr + 4 <= eEnd) {
        const headerId = cdView.getUint16(ePtr, true);
        const dataSize = cdView.getUint16(ePtr + 2, true);
        if (headerId === 0x0001) {
          let zPtr = ePtr + 4;
          if (uncompSize === 0xffffffff && zPtr + 8 <= eEnd) {
            uncompSize = Number(cdView.getBigUint64(zPtr, true));
            zPtr += 8;
          }
          if (compSize === 0xffffffff && zPtr + 8 <= eEnd) {
            compSize = Number(cdView.getBigUint64(zPtr, true));
            zPtr += 8;
          }
          if (localHeaderOffset === 0xffffffff && zPtr + 8 <= eEnd) {
            localHeaderOffset = Number(cdView.getBigUint64(zPtr, true));
          }
          break;
        }
        ePtr += 4 + dataSize;
      }
    }

    ptr += 46 + nameLen + extraLen + commentLen;

    if (filePath.endsWith('/')) continue;
    allPaths.push({ path: filePath, size: uncompSize });

    if (isTextFilePath(filePath) && uncompSize <= 350000) {
      candidateEntries.push({
        filePath,
        method,
        compSize,
        uncompSize,
        localHeaderOffset,
      });
    }
  }

  addLog(
    `Scanned ${allPaths.length} files in archive. Extracting ${candidateEntries.length} source/config files (skipping binaries & node_modules)...`
  );

  const extractedTextFiles = {};
  let extractedBytesCount = 0;

  for (const entry of candidateEntries) {
    if (extractedBytesCount > 4000000) break;

    try {
      // Slice local header + compressed payload only for this source file
      const sliceLen = 30 + 512 + entry.compSize;
      const chunkBuf = await file
        .slice(entry.localHeaderOffset, entry.localHeaderOffset + sliceLen)
        .arrayBuffer();
      const chunkBytes = new Uint8Array(chunkBuf);
      const chunkView = new DataView(chunkBuf);

      if (chunkView.getUint32(0, true) !== 0x04034b50) continue;
      const localNameLen = chunkView.getUint16(26, true);
      const localExtraLen = chunkView.getUint16(28, true);
      const dataStart = 30 + localNameLen + localExtraLen;
      const compSlice = chunkBytes.subarray(dataStart, dataStart + entry.compSize);

      let rawBytes = null;
      if (entry.method === 0) {
        rawBytes = compSlice;
      } else if (entry.method === 8) {
        rawBytes = await inflateRawBytes(compSlice);
      }

      if (rawBytes) {
        extractedTextFiles[entry.filePath] = decoder.decode(rawBytes);
        extractedBytesCount += rawBytes.length;
      }
    } catch {
      // Skip unreadable entry
    }
  }

  return { allPaths, extractedTextFiles };
}

// Also supports selecting an unzipped project folder directly!
async function extractSourceFromFolderFiles(fileList, addLog) {
  const allPaths = [];
  const extractedTextFiles = {};
  let extractedBytesCount = 0;

  addLog(`Scanning ${fileList.length} files from selected folder...`);

  for (let i = 0; i < fileList.length; i++) {
    const f = fileList[i];
    const relPath = f.webkitRelativePath || f.name;
    allPaths.push({ path: relPath, size: f.size });

    if (!isTextFilePath(relPath) || f.size > 350000 || extractedBytesCount > 4000000) {
      continue;
    }

    try {
      const text = await f.text();
      extractedTextFiles[relPath] = text;
      extractedBytesCount += text.length;
    } catch {
      // Ignore binary/unreadable file
    }
  }

  return { allPaths, extractedTextFiles };
}

export default function TempDragoonZipUploader() {
  const [status, setStatus] = useState('idle'); // idle | processing | done | error
  const [logs, setLogs] = useState([]);
  const [summary, setSummary] = useState(null);
  const [copiedLog, setCopiedLog] = useState(false);

  const addLog = (msg) => {
    const time = new Date().toLocaleTimeString();
    setLogs((prev) => [...prev, `[${time}] ${msg}`]);
  };

  // Load persisted upload summary so it NEVER disappears on refresh or re-render
  useEffect(() => {
    try {
      const saved = localStorage.getItem(STORAGE_KEY);
      if (saved) {
        const parsed = JSON.parse(saved);
        if (parsed?.summary) {
          setSummary(parsed.summary);
          setStatus(parsed.status || 'done');
          setLogs(parsed.logs || []);
        }
      }
    } catch {
      // ignore
    }

    // Also check if chunks already exist in DB
    base44.entities.ApiKeyVault.filter({ category: '__DRAGOON_SOURCE__' }, { limit: 5 })
      .then((res) => {
        if (res.items?.length > 0 && !localStorage.getItem(STORAGE_KEY)) {
          setStatus('done');
          setSummary({
            fileName: res.items[0].note || 'GenDragoon Archive',
            fileSizeMB: 'Saved in Database',
            totalFiles: 'Indexed',
            sourceFileCount: `${res.items.length} chunk(s) stored`,
            sampleFiles: [],
          });
        }
      })
      .catch(() => {});
  }, []);

  const persistState = (nextStatus, nextSummary, nextLogs) => {
    try {
      localStorage.setItem(
        STORAGE_KEY,
        JSON.stringify({
          status: nextStatus,
          summary: nextSummary,
          logs: nextLogs,
        })
      );
    } catch {
      // ignore
    }
  };

  const saveExtractedToDatabase = async (labelName, totalSize, allPaths, extractedTextFiles, currentLogs) => {
    const pushLog = (m) => {
      const entry = `[${new Date().toLocaleTimeString()}] ${m}`;
      currentLogs.push(entry);
      setLogs([...currentLogs]);
    };

    pushLog(
      `Extracted ${Object.keys(extractedTextFiles).length} source code files. Saving into Quick Launch database...`
    );

    const oldChunks = await base44.entities.ApiKeyVault.filter(
      { category: '__DRAGOON_SOURCE__' },
      { limit: 200 }
    );
    if (oldChunks.items?.length) {
      await base44.entities.ApiKeyVault.deleteMany({ category: '__DRAGOON_SOURCE__' });
    }

    const entries = Object.entries(extractedTextFiles);
    const chunkRecords = [];

    // Save a master manifest chunk first so the AI always sees the full directory tree even if some files are binary
    chunkRecords.push({
      var_name: 'DRAGOON_SRC_MANIFEST',
      value: JSON.stringify({
        archiveName: labelName,
        archiveSizeBytes: totalSize,
        totalFiles: allPaths.length,
        extractedSourceCount: entries.length,
        extractedPaths: Object.keys(extractedTextFiles),
        allPathsSample: allPaths.slice(0, 500),
        uploadedAt: new Date().toISOString(),
      }),
      env_type: 'variable',
      category: '__DRAGOON_SOURCE__',
      note: `Manifest for ${labelName}`,
    });

    let currentBatch = {};
    let currentSize = 0;
    let batchIndex = 1;

    for (const [path, content] of entries) {
      if (currentSize + content.length > 40000 && Object.keys(currentBatch).length > 0) {
        chunkRecords.push({
          var_name: `DRAGOON_SRC_CHUNK_${batchIndex}`,
          value: JSON.stringify(currentBatch),
          env_type: 'variable',
          category: '__DRAGOON_SOURCE__',
          note: `Source chunk #${batchIndex} from ${labelName}`,
        });
        batchIndex++;
        currentBatch = {};
        currentSize = 0;
      }
      currentBatch[path] = content;
      currentSize += content.length;
    }

    if (Object.keys(currentBatch).length > 0) {
      chunkRecords.push({
        var_name: `DRAGOON_SRC_CHUNK_${batchIndex}`,
        value: JSON.stringify(currentBatch),
        env_type: 'variable',
        category: '__DRAGOON_SOURCE__',
        note: `Source chunk #${batchIndex} from ${labelName}`,
      });
    }

    await base44.entities.ApiKeyVault.bulkCreate(chunkRecords);
    pushLog(`Saved ${chunkRecords.length} database chunks (${entries.length} source files).`);

    const nextSummary = {
      fileName: labelName,
      fileSizeMB: (totalSize / (1024 * 1024)).toFixed(2),
      totalFiles: allPaths.length,
      sourceFileCount: entries.length,
      sampleFiles: Object.keys(extractedTextFiles).slice(0, 20),
    };

    setSummary(nextSummary);
    setStatus('done');
    persistState('done', nextSummary, currentLogs);
  };

  const handleZipSelect = async (e) => {
    const file = e.target.files?.[0];
    if (!file) return;

    const currentLogs = [];
    const pushLog = (m) => {
      const entry = `[${new Date().toLocaleTimeString()}] ${m}`;
      currentLogs.push(entry);
      setLogs([...currentLogs]);
    };

    setStatus('processing');
    setSummary(null);
    pushLog(
      `Selected ZIP: ${file.name} (${(file.size / (1024 * 1024)).toFixed(2)} MB). Using slice-reader (no upload size limit)...`
    );

    try {
      const { allPaths, extractedTextFiles } = await extractSourceFromLargeZip(file, pushLog);
      await saveExtractedToDatabase(
        file.name,
        file.size,
        allPaths,
        extractedTextFiles,
        currentLogs
      );
    } catch (err) {
      pushLog(`ERROR: ${err.message || String(err)}`);
      setStatus('error');
      persistState('error', null, currentLogs);
    }
  };

  const handleFolderSelect = async (e) => {
    const files = e.target.files;
    if (!files || files.length === 0) return;

    const currentLogs = [];
    const pushLog = (m) => {
      const entry = `[${new Date().toLocaleTimeString()}] ${m}`;
      currentLogs.push(entry);
      setLogs([...currentLogs]);
    };

    const folderName = files[0]?.webkitRelativePath?.split('/')[0] || 'GenDragoon-Folder';
    let totalSize = 0;
    for (let i = 0; i < files.length; i++) totalSize += files[i].size;

    setStatus('processing');
    setSummary(null);
    pushLog(
      `Selected Folder "${folderName}" with ${files.length} files (${(totalSize / (1024 * 1024)).toFixed(2)} MB total)...`
    );

    try {
      const { allPaths, extractedTextFiles } = await extractSourceFromFolderFiles(files, pushLog);
      await saveExtractedToDatabase(
        folderName,
        totalSize,
        allPaths,
        extractedTextFiles,
        currentLogs
      );
    } catch (err) {
      pushLog(`ERROR: ${err.message || String(err)}`);
      setStatus('error');
      persistState('error', null, currentLogs);
    }
  };

  const handleCopyLogs = () => {
    navigator.clipboard.writeText(logs.join('\n'));
    setCopiedLog(true);
    setTimeout(() => setCopiedLog(false), 2000);
  };

  const handleClear = () => {
    localStorage.removeItem(STORAGE_KEY);
    setStatus('idle');
    setSummary(null);
    setLogs([]);
  };

  return (
    <div className="rounded-2xl border-2 border-amber-500/50 bg-amber-500/[0.07] p-5 mb-8 shadow-lg">
      <div className="flex flex-col lg:flex-row lg:items-center justify-between gap-4">
        <div className="flex items-start gap-3.5">
          <div className="w-11 h-11 rounded-2xl bg-amber-500/20 border border-amber-500/40 grid place-items-center text-amber-300 shrink-0">
            <FolderArchive className="w-5 h-5" />
          </div>
          <div>
            <div className="flex items-center gap-2 flex-wrap">
              <h2 className="text-base font-semibold text-white">
                Step 1: Upload Your GenDragoon Project Here (Not in Chat!)
              </h2>
              <span className="text-[10px] font-semibold uppercase tracking-wider px-2 py-0.5 rounded-full bg-amber-500/20 text-amber-300 border border-amber-500/30">
                Supports 100MB – 5GB+
              </span>
            </div>
            <p className="text-xs text-neutral-300 mt-1 max-w-2xl leading-relaxed">
              The Base44 chat window on the left rejects large ZIPs and flashes an error that disappears quickly.{' '}
              <strong className="text-amber-200">Instead, click one of the yellow/white buttons right here inside the app preview</strong>{' '}
              to pick your <code className="text-amber-200">GenDragoon-Source-For-Base44.zip</code>,{' '}
              <code className="text-amber-200">GenDragoon-Full-App-And-Source.zip</code>, or your unzipped{' '}
              <code className="text-amber-200">GenDragoon</code> project folder (stored privately).
            </p>
          </div>
        </div>

        <div className="flex flex-wrap items-center gap-2.5 shrink-0">
          <label className="inline-flex items-center justify-center gap-2 rounded-xl bg-amber-500 hover:bg-amber-400 text-black font-semibold text-xs px-4 py-3 cursor-pointer transition-colors shadow">
            {status === 'processing' ? (
              <>
                <Loader2 className="w-4 h-4 animate-spin" />
                Reading...
              </>
            ) : (
              <>
                <Upload className="w-4 h-4" />
                1. Select .zip File (Any Size)
              </>
            )}
            <input
              type="file"
              accept=".zip,application/zip,application/x-zip-compressed"
              onChange={handleZipSelect}
              className="hidden"
              disabled={status === 'processing'}
            />
          </label>

          <label className="inline-flex items-center justify-center gap-2 rounded-xl bg-white/10 hover:bg-white/20 text-white border border-white/15 font-semibold text-xs px-4 py-3 cursor-pointer transition-colors">
            <FolderOpen className="w-4 h-4 text-amber-300" />
            Or Select Unzipped Folder
            <input
              type="file"
              webkitdirectory=""
              directory=""
              multiple
              onChange={handleFolderSelect}
              className="hidden"
              disabled={status === 'processing'}
            />
          </label>
        </div>
      </div>

      {/* Permanent, pinned status log that NEVER disappears */}
      {logs.length > 0 && (
        <div className="mt-4 rounded-xl bg-black/60 border border-white/15 p-3.5">
          <div className="flex items-center justify-between mb-2">
            <span className="text-[11px] font-semibold uppercase tracking-wider text-amber-300 flex items-center gap-1.5">
              {status === 'processing' && <Loader2 className="w-3.5 h-3.5 animate-spin" />}
              {status === 'done' && <CheckCircle2 className="w-3.5 h-3.5 text-emerald-400" />}
              {status === 'error' && <AlertCircle className="w-3.5 h-3.5 text-rose-400" />}
              Pinned Upload Log (Stays on Screen)
            </span>
            <div className="flex items-center gap-2">
              <button
                type="button"
                onClick={handleCopyLogs}
                className="inline-flex items-center gap-1 text-[11px] text-neutral-300 hover:text-white bg-white/10 px-2 py-1 rounded"
              >
                {copiedLog ? <Check className="w-3 h-3 text-emerald-400" /> : <Copy className="w-3 h-3" />}
                {copiedLog ? 'Copied' : 'Copy Log'}
              </button>
              <button
                type="button"
                onClick={handleClear}
                className="inline-flex items-center gap-1 text-[11px] text-neutral-400 hover:text-rose-300 bg-white/5 px-2 py-1 rounded"
              >
                <Trash2 className="w-3 h-3" />
                Reset
              </button>
            </div>
          </div>
          <div className="font-mono text-[11px] text-neutral-200 space-y-1 max-h-40 overflow-y-auto">
            {logs.map((line, i) => (
              <div key={i} className={line.includes('ERROR:') ? 'text-rose-300 font-semibold' : ''}>
                {line}
              </div>
            ))}
          </div>
        </div>
      )}

      {status === 'done' && summary && (
        <div className="mt-4 rounded-xl bg-emerald-500/15 border border-emerald-500/40 p-4 space-y-2">
          <div className="flex items-center gap-2 text-sm font-semibold text-emerald-300">
            <CheckCircle2 className="w-4 h-4 shrink-0" />
            Success! Loaded {summary.fileName} ({summary.fileSizeMB} MB — {summary.sourceFileCount} source files saved to Quick Launch database)
          </div>
          <div className="text-xs text-white">
            Now just send me a message in chat saying: <strong>&ldquo;Done, I uploaded it&rdquo;</strong> — I can now read all of your extracted source files directly from the database and build your native Mac app with Stripe!
          </div>
          {summary.sampleFiles?.length > 0 && (
            <div className="flex flex-wrap gap-1.5 pt-1">
              {summary.sampleFiles.map((f) => (
                <span
                  key={f}
                  className="inline-flex items-center gap-1 text-[10px] font-mono bg-black/50 border border-white/10 text-neutral-300 px-2 py-0.5 rounded"
                >
                  <FileCode2 className="w-3 h-3 text-amber-300" />
                  {f}
                </span>
              ))}
            </div>
          )}
        </div>
      )}
    </div>
  );
}