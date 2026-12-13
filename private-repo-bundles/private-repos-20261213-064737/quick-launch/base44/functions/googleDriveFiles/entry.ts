import { createClientFromRequest } from 'npm:@base44/sdk@0.8.52';

const DRIVE_API = 'https://www.googleapis.com/drive/v3';
const UPLOAD_API = 'https://www.googleapis.com/upload/drive/v3';

export default async function (req) {
  try {
    const base44 = createClientFromRequest(req);
    const user = await base44.auth.me();
    if (!user) {
      return Response.json({ error: 'Unauthorized' }, { status: 401 });
    }

    const body = await req.json().catch(() => ({}));
    const action = body.action || 'list';

    const { accessToken } = await base44.asServiceRole.connectors.getConnection('googledrive');
    const authHeaders = { Authorization: `Bearer ${accessToken}` };

    if (action === 'list') {
      const folderId = body.folderId || 'root';
      const search = (body.search || '').trim();
      const filterType = body.filterType || 'all'; // 'all' | 'folders' | 'builds' | 'images'
      const pageToken = body.pageToken || '';

      const qParts = ['trashed = false'];
      if (search) {
        const escaped = search.replace(/\\/g, '\\\\').replace(/'/g, "\\'");
        qParts.push(`name contains '${escaped}'`);
      } else if (folderId) {
        const escapedFolder = folderId.replace(/'/g, "\\'");
        qParts.push(`'${escapedFolder}' in parents`);
      }

      if (filterType === 'folders') {
        qParts.push(`mimeType = 'application/vnd.google-apps.folder'`);
      } else if (filterType === 'images') {
        qParts.push(`mimeType contains 'image/'`);
      }

      const params = new URLSearchParams({
        q: qParts.join(' and '),
        pageSize: '50',
        fields:
          'nextPageToken, files(id, name, mimeType, size, modifiedTime, iconLink, thumbnailLink, webViewLink, webContentLink, parents, ownedByMe)',
        orderBy: 'folder,modifiedTime desc',
      });
      if (pageToken) params.set('pageToken', pageToken);

      const res = await fetch(`${DRIVE_API}/files?${params.toString()}`, {
        headers: authHeaders,
        signal: AbortSignal.timeout(15000),
      });

      if (!res.ok) {
        const errText = await res.text();
        return Response.json(
          { error: `Google Drive API error (${res.status}): ${errText}` },
          { status: res.status }
        );
      }

      const data = await res.json();
      let files = data.files || [];

      if (filterType === 'builds') {
        const buildExts = ['.ipa', '.aab', '.apk', '.zip', '.dmg', '.pkg', '.exe', '.msi', '.appimage'];
        files = files.filter(
          (f) =>
            f.mimeType === 'application/vnd.google-apps.folder' ||
            buildExts.some((ext) => (f.name || '').toLowerCase().endsWith(ext))
        );
      }

      return Response.json({
        files,
        nextPageToken: data.nextPageToken || null,
      });
    }

    if (action === 'createFolder') {
      const name = (body.name || 'Quick Launch Builds').trim();
      const parentId = body.parentId || 'root';

      const metadata = {
        name,
        mimeType: 'application/vnd.google-apps.folder',
        ...(parentId && parentId !== 'root' ? { parents: [parentId] } : {}),
      };

      const res = await fetch(`${DRIVE_API}/files?fields=id,name,mimeType,webViewLink`, {
        method: 'POST',
        headers: {
          ...authHeaders,
          'Content-Type': 'application/json',
        },
        body: JSON.stringify(metadata),
        signal: AbortSignal.timeout(15000),
      });

      if (!res.ok) {
        const errText = await res.text();
        return Response.json({ error: `Failed to create folder: ${errText}` }, { status: res.status });
      }

      const folder = await res.json();
      return Response.json({ folder });
    }

    if (action === 'uploadTextOrBase64') {
      const { name, contentBase64, mimeType = 'application/octet-stream', parentId } = body;
      if (!name || !contentBase64) {
        return Response.json({ error: 'Missing name or contentBase64' }, { status: 400 });
      }

      const metadata = {
        name,
        ...(parentId && parentId !== 'root' ? { parents: [parentId] } : {}),
      };

      const boundary = '-------QuickLaunchDriveBoundary' + Date.now();
      const binaryStr = atob(contentBase64);
      const fileBytes = new Uint8Array(binaryStr.length);
      for (let i = 0; i < binaryStr.length; i++) {
        fileBytes[i] = binaryStr.charCodeAt(i);
      }

      const encoder = new TextEncoder();
      const preamble = encoder.encode(
        `--${boundary}\r\nContent-Type: application/json; charset=UTF-8\r\n\r\n${JSON.stringify(
          metadata
        )}\r\n--${boundary}\r\nContent-Type: ${mimeType}\r\n\r\n`
      );
      const epilogue = encoder.encode(`\r\n--${boundary}--`);

      const combined = new Uint8Array(preamble.length + fileBytes.length + epilogue.length);
      combined.set(preamble, 0);
      combined.set(fileBytes, preamble.length);
      combined.set(epilogue, preamble.length + fileBytes.length);

      const res = await fetch(
        `${UPLOAD_API}/files?uploadType=multipart&fields=id,name,mimeType,size,modifiedTime,webViewLink,webContentLink`,
        {
          method: 'POST',
          headers: {
            ...authHeaders,
            'Content-Type': `multipart/related; boundary=${boundary}`,
          },
          body: combined,
          signal: AbortSignal.timeout(30000),
        }
      );

      if (!res.ok) {
        const errText = await res.text();
        return Response.json({ error: `Drive upload failed: ${errText}` }, { status: res.status });
      }

      const uploaded = await res.json();
      return Response.json({ file: uploaded });
    }

    if (action === 'bulkTrash') {
      const fileIds = Array.isArray(body.fileIds) ? body.fileIds : [];
      if (!fileIds.length) {
        return Response.json({ error: 'No fileIds provided' }, { status: 400 });
      }

      const results = await Promise.allSettled(
        fileIds.slice(0, 30).map(async (id) => {
          const res = await fetch(`${DRIVE_API}/files/${encodeURIComponent(id)}`, {
            method: 'PATCH',
            headers: {
              ...authHeaders,
              'Content-Type': 'application/json',
            },
            body: JSON.stringify({ trashed: true }),
            signal: AbortSignal.timeout(10000),
          });
          if (!res.ok) {
            const txt = await res.text();
            throw new Error(`${id}: ${res.status} ${txt}`);
          }
          return id;
        })
      );

      const succeeded = results.filter((r) => r.status === 'fulfilled').map((r) => r.value);
      const failed = results
        .filter((r) => r.status === 'rejected')
        .map((r) => r.reason?.message || 'Failed');

      return Response.json({ succeeded, failed });
    }

    return Response.json({ error: `Unknown action: ${action}` }, { status: 400 });
  } catch (error) {
    return Response.json({ error: error.message || 'Internal server error' }, { status: 500 });
  }
}