import { createClientFromRequest } from 'npm:@base44/sdk@0.8.52';
import { secrets } from 'base44:runtime';

function b64url(input) {
  const bytes = typeof input === 'string' ? new TextEncoder().encode(input) : input;
  let bin = '';
  for (const b of bytes) bin += String.fromCharCode(b);
  return btoa(bin).replace(/\+/g, '-').replace(/\//g, '_').replace(/=+$/, '');
}

async function getGoogleAccessToken(sa) {
  const header = { alg: 'RS256', typ: 'JWT' };
  const now = Math.floor(Date.now() / 1000);
  const payload = {
    iss: sa.client_email,
    scope: 'https://www.googleapis.com/auth/androidpublisher',
    aud: 'https://oauth2.googleapis.com/token',
    exp: now + 3600,
    iat: now,
  };
  const data = b64url(JSON.stringify(header)) + '.' + b64url(JSON.stringify(payload));

  const pemContents = sa.private_key
    .replace(/-----BEGIN PRIVATE KEY-----/, '')
    .replace(/-----END PRIVATE KEY-----/, '')
    .replace(/\n/g, '')
    .trim();
  const keyBytes = Uint8Array.from(atob(pemContents), (c) => c.charCodeAt(0));
  const key = await crypto.subtle.importKey(
    'pkcs8',
    keyBytes,
    { name: 'RSASSA-PKCS1-v1_5', hash: 'SHA-256' },
    false,
    ['sign']
  );
  const signature = await crypto.subtle.sign('RSASSA-PKCS1-v1_5', key, new TextEncoder().encode(data));
  const jwt = data + '.' + b64url(new Uint8Array(signature));

  const res = await fetch('https://oauth2.googleapis.com/token', {
    method: 'POST',
    headers: { 'Content-Type': 'application/x-www-form-urlencoded' },
    body: new URLSearchParams({
      grant_type: 'urn:ietf:params:oauth:grant-type:jwt-bearer',
      assertion: jwt,
    }),
    signal: AbortSignal.timeout(15000),
  });
  if (!res.ok) throw new Error(`Google auth failed: ${await res.text()}`);
  const token = await res.json();
  return token.access_token;
}

export default async function(req) {
  try {
    const base44 = createClientFromRequest(req);
    const user = await base44.auth.me();
    if (!user) return Response.json({ error: 'Unauthorized' }, { status: 401 });
    if (user.role !== 'admin') {
      return Response.json({ error: 'Forbidden: only admins can publish builds' }, { status: 403 });
    }

    const body = await req.json();
    const { appId, fileUri, track, releaseNotes } = body;
    if (!appId || !fileUri) return Response.json({ error: 'appId and fileUri required' }, { status: 400 });

    const ALLOWED_TRACKS = new Set(['production', 'internal', 'alpha', 'beta']);
    const trackName = track || 'production';
    if (typeof trackName !== 'string' || !ALLOWED_TRACKS.has(trackName)) {
      return Response.json({ error: 'Invalid release track' }, { status: 400 });
    }

    const app = await base44.entities.App.get(appId);
    if (!app || app.created_by_id !== user.id) {
      return Response.json({ error: 'Forbidden: you do not own this app' }, { status: 403 });
    }
    if (!app.google_play_package) return Response.json({ error: 'Set the Google Play package name first' }, { status: 400 });

    const PACKAGE_NAME_REGEX = /^[a-zA-Z][a-zA-Z0-9_]*(\.[a-zA-Z][a-zA-Z0-9_]*)+$/;
    const pkg = String(app.google_play_package).trim();
    if (!PACKAGE_NAME_REGEX.test(pkg)) {
      return Response.json({ error: 'Invalid Google Play package name format' }, { status: 400 });
    }

    const saRaw = secrets.get('GOOGLE_PLAY_SERVICE_ACCOUNT_JSON');
    if (!saRaw) return Response.json({ error: 'Google Play service account not configured' }, { status: 500 });
    const sa = JSON.parse(saRaw);

    const token = await getGoogleAccessToken(sa);
    const encodedPkg = encodeURIComponent(pkg);
    const encodedTrack = encodeURIComponent(trackName);
    const apiBase = 'https://androidpublisher.googleapis.com/androidpublisher/v3/applications';
    const authHeaders = { Authorization: `Bearer ${token}` };

    // 1. Create edit
    let res = await fetch(`${apiBase}/${encodedPkg}/edits`, {
      method: 'POST',
      headers: authHeaders,
      signal: AbortSignal.timeout(15000),
    });
    if (!res.ok) throw new Error(`Failed to create edit: ${await res.text()}`);
    const edit = await res.json();
    const editId = edit.id;
    const encodedEditId = encodeURIComponent(String(editId));

    // 2. Fetch the uploaded build file via signed URL
    const { signed_url } = await base44.asServiceRole.integrations.Core.CreateFileSignedUrl({ file_uri: fileUri });
    const fileRes = await fetch(signed_url, { signal: AbortSignal.timeout(120000) });
    if (!fileRes.ok) throw new Error('Failed to fetch build file from storage');
    const fileBuffer = await fileRes.arrayBuffer();

    // 3. Upload bundle (AAB) via multipart/related
    const boundary = 'base44boundary' + Math.random().toString(16).slice(2);
    const metadata = '{}';
    const preBody = `--${boundary}\r\nContent-Type: application/json; charset=UTF-8\r\n\r\n${metadata}\r\n--${boundary}\r\nContent-Type: application/octet-stream\r\n\r\n`;
    const postBody = `\r\n--${boundary}--`;
    const preBytes = new TextEncoder().encode(preBody);
    const postBytes = new TextEncoder().encode(postBody);
    const fileBytes = new Uint8Array(fileBuffer);
    const fullBody = new Uint8Array(preBytes.length + fileBytes.length + postBytes.length);
    fullBody.set(preBytes, 0);
    fullBody.set(fileBytes, preBytes.length);
    fullBody.set(postBytes, preBytes.length + fileBytes.length);

    res = await fetch(
      `https://androidpublisher.googleapis.com/upload/androidpublisher/v3/applications/${encodedPkg}/edits/${encodedEditId}/bundles`,
      {
        method: 'POST',
        headers: { ...authHeaders, 'Content-Type': `multipart/related; boundary=${boundary}` },
        body: fullBody,
        signal: AbortSignal.timeout(120000),
      }
    );
    if (!res.ok) throw new Error(`Bundle upload failed: ${await res.text()}`);
    const upload = await res.json();
    const versionCode = upload.versionCode;

    // 4. Set track with release
    const release = { versionCodes: [versionCode], status: 'completed' };
    if (releaseNotes) {
      release.releaseNotes = [{ language: 'en-US', text: releaseNotes }];
    }
    res = await fetch(`${apiBase}/${encodedPkg}/edits/${encodedEditId}/tracks/${encodedTrack}`, {
      method: 'PUT',
      headers: { ...authHeaders, 'Content-Type': 'application/json' },
      body: JSON.stringify({ releases: [release] }),
      signal: AbortSignal.timeout(15000),
    });
    if (!res.ok) throw new Error(`Track update failed: ${await res.text()}`);

    // 5. Commit the edit
    res = await fetch(`${apiBase}/${encodedPkg}/edits/${encodedEditId}:commit`, {
      method: 'POST',
      headers: authHeaders,
      signal: AbortSignal.timeout(15000),
    });
    if (!res.ok) throw new Error(`Commit failed: ${await res.text()}`);

    // 6. Update submission status to in_review
    const { items: existingSubs } = await base44.entities.Submission.filter(
      { app: appId, platform: 'google_play' },
      { limit: 1 }
    );
    if (existingSubs.length > 0) {
      await base44.entities.Submission.update(existingSubs[0].id, { status: 'in_review' });
    } else {
      await base44.entities.Submission.create({ app: appId, platform: 'google_play', status: 'in_review' });
    }

    return Response.json({ success: true, versionCode, editId });
  } catch (error) {
    return Response.json({ error: error.message }, { status: 500 });
  }
}