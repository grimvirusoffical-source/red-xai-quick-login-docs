import { html, raw } from '../lib/html.js';
import { field, input, select, table, stateBadge, btn, empty, badge, has } from '../lib/ui.js';
import { mmss, plural } from '../lib/fmt.js';
import { Player } from '../lib/player.js';
import { RoomClient, roomWsUrl, correction } from '../lib/roomclient.js';

// What exists: artist verification, upload, search, playlists, likes, a free/premium split and
// listen-live rooms. What does NOT: a real catalogue or licensing. Every track here was uploaded by
// a verified artist on this server; there is no licensed music.
const TABS = [['listen', 'Listen'], ['playlists', 'Playlists'], ['rooms', 'Listen live'], ['artist', 'For artists']];

const trackCache = new Map();
const remember = (list) => (list || []).forEach((t) => trackCache.set(t.id, t));
const trackName = (id) => (trackCache.get(id) ? `${trackCache.get(id).title} — ${trackCache.get(id).artistName}` : `track #${id}`);

let player = null;
let room = null; // active RoomClient
export function getPlayer(ctx) {
  if (!player) player = new Player({ api: ctx.api, audio: new Audio() });
  player.api = ctx.api;
  return player;
}

export function playerBar(s, waitMs = 0) {
  if (s.status === 'idle' && !s.message) return html`<div class="player" data-testid="player"><span class="muted">Nothing playing.</span></div>`;
  if (s.status === 'adbreak') {
    const ad = s.adBreak.ad;
    return html`<div class="player stack" data-testid="player"><strong>Ad break</strong> <span class="muted small">Free listening has an ad every few tracks. A Music or Blight plan removes them.</span>
      ${ad ? html`<div class="row">${ad.mediaKind === 'video' ? html`<video class="ad-media" src="${ad.mediaUrl}" autoplay muted></video>` : html`<img class="ad-media" alt="" src="${ad.mediaUrl}">`}<div><strong>${ad.title}</strong><div class="small">${ad.about}</div></div></div>` : html`<div class="muted">(no ad is running; just a short pause)</div>`}
      <div class="row"><button class="primary" data-action="pAckAd" ${waitMs > 0 ? raw('disabled') : ''} data-testid="ad-continue">${waitMs > 0 ? `Continue in ${Math.ceil(waitMs / 1000)}s` : 'Continue'}</button></div>${s.message ? html`<div class="small">${s.message}</div>` : ''}</div>`;
  }
  const t = s.track;
  return html`<div class="player row" data-testid="player"><div class="grow"><strong>${t ? t.title : ''}</strong> <span class="muted">${t ? t.artistName : ''}</span>
    <div class="small muted">${s.status}${s.skipsLeft !== null && s.skipsLeft >= 0 ? ` · ${plural(s.skipsLeft, 'skip')} left this hour` : ''}${s.message ? ' · ' + s.message : ''}</div></div>
    ${s.status === 'error' ? '' : s.status === 'paused' ? btn('pResume', 'Play') : btn('pPause', 'Pause')}${s.status === 'error' ? '' : btn('pSkip', 'Skip')}${btn('pNext', 'Next')}</div>`;
}

function trackRow(t, d, idx, list) {
  return html`<div class="track-row" data-testid="track-${t.id}"><div class="grow"><strong>${t.title}</strong> <span class="muted">${t.artistName}</span> <span class="small muted">${mmss(t.durationMs)}</span></div>
    ${btn('playTrack', 'Play', { id: t.id, list })}
    ${d.likedIds.has(t.id) ? btn('unlike', '♥', { id: t.id }) : btn('like', '♡', { id: t.id })}
    ${d.playlists.length ? html`<form class="inline" data-action="plAdd" data-track="${t.id}">${select('pl', d.playlists.map((p) => [p.id, p.name]), d.playlists[0].id)}<button type="submit">Add</button></form>` : ''}
    ${d.room && d.room.isHost ? btn('roomPlay', 'Play in room', { id: t.id }) : ''}${d.room && d.room.isHost ? btn('roomQueue', 'Queue', { id: t.id }) : ''}</div>`;
}

function listenTab(d) {
  return html`<form class="row" data-action="musicSearch"><div class="field grow">${input('q', { value: d.q, placeholder: 'Search tracks and artists' })}</div><button type="submit">Search</button></form>
    ${d.q ? html`<h2>Results</h2>${d.results.length ? d.results.map((t, i) => trackRow(t, d, i, 'results')) : empty('Nothing found.')}` : ''}
    <h2>Your likes</h2>${d.likes.length ? d.likes.map((t, i) => trackRow(t, d, i, 'likes')) : empty('Like a track with the heart and it shows up here.')}`;
}

function playlistsTab(d) {
  const sel = d.playlist;
  return html`<div class="grid cols-2"><div class="card stack"><h2>Your playlists</h2>${d.playlists.length ? html`<ul>${d.playlists.map((p) => html`<li><a href="#/music?tab=playlists&pl=${p.id}">${p.name}</a> <span class="small muted">${plural(p.tracks.length, 'track')}</span></li>`)}</ul>` : empty('No playlists yet.')}
    <form class="stack" data-action="plCreate">${field('New playlist', input('name', { required: true }))}<label class="inline-check"><input type="checkbox" name="public"> Public</label><button class="primary" type="submit">Create</button></form></div>
    ${sel ? html`<div class="card stack" data-testid="playlist"><div class="row"><h2 class="grow">${sel.name}</h2>${btn('plPlay', 'Play all', { id: sel.id })}</div>
      ${sel.items.map((it, i) => html`<div class="track-row"><div class="grow">${it.available ? '' : badge('unavailable', 'bad')} ${it.title} <span class="muted">${it.artist}</span></div>${sel.canEdit ? html`${i > 0 ? btn('plMove', '↑', { index: i, to: i - 1, track: it.track }) : ''}${btn('plRemove', '✕', { index: i, track: it.track }, 'danger')}` : ''}</div>`)}
      ${sel.items.length ? '' : empty('Empty. Add tracks from search.')}
      ${sel.canEdit ? html`<form class="inline" data-action="plRename" data-id="${sel.id}">${input('name', { value: sel.name })}<button type="submit">Rename</button></form>` : ''}
      ${sel.owner === d.me.id ? html`<div class="row">${btn('plShare', sel.shareToken ? 'Stop sharing' : 'Share a link', { id: sel.id, revoke: sel.shareToken ? '1' : '' })}${btn('plDelete', 'Delete', { id: sel.id }, 'danger')}</div>
        ${sel.shareToken ? html`<div class="small">Anyone with this link can listen: <code data-testid="share-link">/v1/music/shared/${sel.shareToken}</code></div>` : ''}
        <form class="inline" data-action="plCollab" data-id="${sel.id}">${input('account', { type: 'number', placeholder: 'account id', attrs: 'min="1"' })}<button type="submit">Let them edit</button></form>` : ''}</div>` : ''}</div>`;
}

function roomsTab(d) {
  const r = d.room;
  if (!r || !r.open) {
    return html`<div class="grid cols-2"><div class="card stack"><h2>Start a room</h2><p class="muted">You choose the music; everyone in the room hears the same thing at the same moment.</p><button class="primary" data-action="roomCreate">Start a room</button></div>
      <form class="card stack" data-action="roomJoin"><h2>Join a room</h2>${field('Room code', input('code', { required: true, placeholder: 'ABCD-EFGH' }))}<button class="primary" type="submit">Join</button></form></div>${d.roomMsg ? html`<div class="notice warn">${d.roomMsg}</div>` : ''}`;
  }
  const st = r.state;
  return html`<div class="card stack" data-testid="room"><div class="row"><h2 class="grow">Room <code data-testid="room-code">${r.code}</code></h2>${badge(plural(r.members, 'listener'))}${badge(r.isHost ? 'you are the host' : 'listening', r.isHost ? 'ok' : '')}${btn('roomLeave', 'Leave', {}, 'danger')}</div>
    <div>${st && st.track ? html`Now: <strong>${trackName(st.track)}</strong> ${st.playing ? badge('playing', 'ok') : badge('paused')}` : 'Nothing playing yet.'}</div>
    ${r.isHost ? html`<div class="row">${btn('roomPause', 'Pause')}${btn('roomNext', 'Next')}<form class="inline" data-action="roomSeek">${input('sec', { type: 'number', placeholder: 'seconds', attrs: 'min="0"' })}<button type="submit">Seek</button></form></div><p class="small muted">Find a track on the Listen tab and press “Play in room”.</p>` : html`<p class="small muted">The host controls playback. Your player keeps itself in step with the host's.</p>`}
    ${st && st.queue.length ? html`<div><strong>Up next</strong><ol>${st.queue.map((id) => html`<li>${trackName(id)}</li>`)}</ol></div>` : ''}${d.roomMsg ? html`<div class="notice warn">${d.roomMsg}</div>` : ''}</div>`;
}

function artistTab(d) {
  const a = d.artist;
  if (!a) {
    return html`<form class="card stack" data-action="artistApply"><h2>Become a verified artist</h2><p>To upload music you prove who you are (ID and a selfie, checked by a vendor) and show a distributor account in the same name. Staff see the vendor's answer, never your ID.</p>
      ${field('Artist name', input('name', { required: true }))}${field('Bio', input('bio'))}<label class="inline-check"><input type="checkbox" name="rights" required> I own the rights to everything I upload.</label><button class="primary" type="submit">Apply</button></form>`;
  }
  return html`<div class="card stack"><div class="row"><h2 class="grow">${a.name}</h2>${stateBadge(a.state)}</div>
    <dl class="kv"><dt>ID check</dt><dd>${a.idStatus}</dd><dt>Selfie</dt><dd>${a.selfieStatus}</dd><dt>Distributor proof</dt><dd>${a.proofState}</dd></dl>
    ${a.idStatus === 'verified' && a.selfieStatus !== 'verified' ? btn('artistSelfie', 'Start the selfie check', {}, 'primary') : ''}
    ${a.state !== 'verified' && a.proofState !== 'submitted' ? html`<form class="stack" data-action="artistProof">${field('Distributor account name', input('distributorName', { required: true }))}<div class="field"><label>Screenshot or PDF of your distributor account</label><input type="file" name="proof" required></div><button type="submit">Send proof</button></form>` : ''}
    ${a.note ? html`<p class="small">Note from staff: ${a.note}</p>` : ''}</div>
    ${a.state === 'verified' ? html`<div class="grid cols-2"><form class="card stack" data-action="trackUpload"><h3>Upload a track</h3>${field('Title', input('title', { required: true }))}${field('Length (seconds)', input('seconds', { type: 'number', required: true, attrs: 'min="1"' }))}<div class="field"><label>Audio (MP3, FLAC, WAV…)</label><input type="file" name="audio" accept="audio/*" required></div><label class="inline-check"><input type="checkbox" name="explicit"> This track is explicit (only verified adults can hear it).</label><button class="primary" type="submit">Upload</button></form>
      <form class="card stack" data-action="albumCreate"><h3>New album</h3>${field('Title', input('title', { required: true }))}<button type="submit">Create</button></form></div>` : ''}`;
}

export function view(d0, ctx) {
  const d = { ...d0, room, roomMsg: (ctx && ctx.state.roomMsg) || d0.roomMsg || '' };
  const ent = d.premium ? badge('Premium: no ads, unlimited skips', 'ok') : badge('Free: an ad every few tracks, limited skips', 'warn');
  return html`<h1>Music</h1><div class="row">${ent}</div>
    <div class="notice">Rotten Apple Music has no licensed catalogue. You hear what verified artists upload here.</div>
    <div id="player-bar">${playerBar(player ? player.s : { status: 'idle' }, player ? player.adWaitLeftMs() : 0)}</div>
    <div class="tabs" role="tablist">${TABS.map(([k, l]) => html`<a href="#/music?tab=${k}" aria-current="${d.tab === k ? 'true' : 'false'}" data-testid="tab-${k}">${l}</a>`)}</div>
    ${d.tab === 'playlists' ? playlistsTab(d) : d.tab === 'rooms' ? roomsTab(d) : d.tab === 'artist' ? artistTab(d) : listenTab(d)}`;
}

export default {
  name: 'music',
  title: 'Music',
  access: (me) => (me ? true : 'signin'),
  async load(ctx) {
    const { api } = ctx;
    const tab = TABS.some(([k]) => k === ctx.route.query.tab) ? ctx.route.query.tab : 'listen';
    const q = ctx.route.query.q || '';
    const [ents, likes, pls] = await Promise.all([api.get('/v1/me/entitlements'), api.get('/v1/music/likes'), api.get('/v1/music/playlists')]);
    const d = { me: ctx.me, tab, q, premium: ents.entitlements.some((e) => e.key === 'music:premium'), likes: likes.tracks, playlists: pls.playlists, results: [], room, roomMsg: ctx.state.roomMsg || '' };
    d.likedIds = new Set(d.likes.map((t) => t.id));
    remember(d.likes);
    if (q) { d.results = (await api.get(`/v1/music/search?q=${encodeURIComponent(q)}`)).tracks; remember(d.results); }
    if (tab === 'playlists' && ctx.route.query.pl) { d.playlist = await api.get(`/v1/music/playlists/${Number(ctx.route.query.pl)}`); }
    if (tab === 'artist') d.artist = await api.get('/v1/music/artist').catch((e) => { if (e.status === 404) return null; throw e; });
    ctx.state.lists = { results: d.results, likes: d.likes };
    return d;
  },
  view,
  mount(root, ctx) {
    const p = getPlayer(ctx);
    const bar = () => { const el = root.querySelector('#player-bar'); if (el) el.innerHTML = String(playerBar(p.s, p.adWaitLeftMs())); };
    p.onChange = bar;
    const timer = setInterval(() => {
      if (p.s.status === 'adbreak') bar();
      if (room && room.open && room.state && room.state.track && p.track && p.track.id === room.state.track && p.s.status === 'playing') {
        const c = correction(p.audio.currentTime * 1000, room.target());
        if (c.action === 'seek') p.audio.currentTime = c.seekToMs / 1000;
        p.audio.playbackRate = c.rate;
      }
    }, 1000);
    const ping = setInterval(() => room && room.open && room.ping(), 5000);
    return () => { clearInterval(timer); clearInterval(ping); p.onChange = () => {}; };
  },
  actions: {
    musicSearch: async (ctx, ds, v) => ctx.go(`#/music?tab=listen&q=${encodeURIComponent(v.q.trim())}`),
    playTrack: async (ctx, ds) => {
      const list = (ctx.state.lists && ctx.state.lists[ds.list]) || [];
      const i = list.findIndex((t) => t.id === Number(ds.id));
      await getPlayer(ctx).setQueue(list, Math.max(0, i));
    },
    pPause: async (ctx) => getPlayer(ctx).pause(),
    pResume: async (ctx) => getPlayer(ctx).resume(),
    pSkip: async (ctx) => getPlayer(ctx).skip(),
    pNext: async (ctx) => getPlayer(ctx).next(),
    pAckAd: async (ctx) => getPlayer(ctx).ackAd(),
    like: async (ctx, ds) => { await ctx.api.put(`/v1/music/tracks/${ds.id}/like`); ctx.reload(); },
    unlike: async (ctx, ds) => { await ctx.api.del(`/v1/music/tracks/${ds.id}/like`); ctx.reload(); },
    plCreate: async (ctx, ds, v) => { const p = await ctx.api.post('/v1/music/playlists', { name: v.name.trim(), description: '', public: !!v.public }); ctx.go(`#/music?tab=playlists&pl=${p.id}`); },
    plAdd: async (ctx, ds, v) => { await ctx.api.post(`/v1/music/playlists/${v.pl}/edit`, { op: 'add', track: Number(ds.track) }); ctx.toast('Added', 'ok'); },
    plRemove: async (ctx, ds) => { await ctx.api.post(`/v1/music/playlists/${ctx.route.query.pl}/edit`, { op: 'remove', index: Number(ds.index), track: Number(ds.track) }); ctx.reload(); },
    plMove: async (ctx, ds) => { await ctx.api.post(`/v1/music/playlists/${ctx.route.query.pl}/edit`, { op: 'move', index: Number(ds.index), to: Number(ds.to), track: Number(ds.track) }); ctx.reload(); },
    plRename: async (ctx, ds, v) => { await ctx.api.post(`/v1/music/playlists/${ds.id}/edit`, { op: 'rename', name: v.name.trim() }); ctx.reload(); },
    plShare: async (ctx, ds) => { await ctx.api.post(`/v1/music/playlists/${ds.id}/share`, { revoke: !!ds.revoke }); ctx.reload(); },
    plCollab: async (ctx, ds, v) => { await ctx.api.post(`/v1/music/playlists/${ds.id}/collaborators`, { account: Number(v.account), add: true }); ctx.toast('They can edit now', 'ok'); },
    plDelete: async (ctx, ds) => { await ctx.api.del(`/v1/music/playlists/${ds.id}`); ctx.go('#/music?tab=playlists'); },
    plPlay: async (ctx, ds) => {
      const pl = await ctx.api.get(`/v1/music/playlists/${ds.id}`);
      const list = pl.items.filter((i) => i.available).map((i) => { const t = trackCache.get(i.track) || { id: i.track, title: i.title, artistName: i.artist, durationMs: 0 }; return t; });
      if (!list.length) throw new Error('Nothing in this playlist can be played.');
      await getPlayer(ctx).setQueue(list, 0);
    },
    roomCreate: async (ctx) => { const r = await ctx.api.post('/v1/music/rooms'); connectRoom(ctx, r.id); },
    roomJoin: async (ctx, ds, v) => { const r = await ctx.api.post('/v1/music/rooms/join', { code: v.code.trim() }); connectRoom(ctx, r.id); },
    roomLeave: async (ctx) => { if (room) room.close(); room = null; ctx.reload(); },
    roomPlay: async (ctx, ds) => { if (room) room.play(Number(ds.id), 0); },
    roomQueue: async (ctx, ds) => { if (room) room.queue(Number(ds.id)); },
    roomPause: async () => { if (room) room.pause(); },
    roomNext: async () => { if (room) room.next(); },
    roomSeek: async (ctx, ds, v) => { if (room) room.seek(Math.max(0, Number(v.sec) || 0) * 1000); },
    artistApply: async (ctx, ds, v) => { await ctx.api.post('/v1/music/artist', { name: v.name.trim(), bio: v.bio.trim(), rights: !!v.rights }); ctx.reload(); },
    artistSelfie: async (ctx) => { await ctx.api.post('/v1/music/artist/selfie'); ctx.reload(); },
    artistProof: async (ctx, ds, v, el) => {
      const f = el.querySelector('input[type=file]').files[0];
      if (!f) throw new Error('Choose a file.');
      await ctx.api.upload('/v1/music/artist/proof', { distributorName: v.distributorName.trim() }, 'proof', f, f.name);
      ctx.toast('Sent. An admin will review it.', 'ok');
      ctx.reload();
    },
    albumCreate: async (ctx, ds, v) => { await ctx.api.post('/v1/music/albums', { title: v.title.trim() }); ctx.toast('Album created', 'ok'); },
    trackUpload: async (ctx, ds, v, el) => {
      const f = el.querySelector('input[type=file]').files[0];
      if (!f) throw new Error('Choose an audio file.');
      await ctx.api.upload('/v1/music/tracks', { title: v.title.trim(), durationMs: String(Math.round(Number(v.seconds) * 1000)), explicit: v.explicit ? 'true' : 'false' }, 'audio', f, f.name);
      ctx.toast('Uploaded', 'ok');
      ctx.reload();
    },
  },
};

function connectRoom(ctx, id) {
  if (room) room.close();
  ctx.state.roomMsg = '';
  room = new RoomClient({
    url: roomWsUrl(ctx.origin, id), token: ctx.getToken(),
    onState: (rc) => {
      const p = getPlayer(ctx);
      const st = rc.state;
      if (st && st.track && (!p.track || p.track.id !== st.track)) {
        const t = trackCache.get(st.track) || { id: st.track, title: `track #${st.track}`, artistName: '', durationMs: 0 };
        p.play(t, { startMs: rc.target() });
      } else if (st && !st.playing && p.s.status === 'playing') p.pause();
      else if (st && st.playing && p.s.status === 'paused') p.resume();
      ctx.rerender();
    },
    onError: (code) => { ctx.state.roomMsg = code === 'not_host' ? 'Only the host can do that.' : `Room: ${code}`; ctx.rerender(); },
    onClose: (code, msg) => { ctx.state.roomMsg = msg; ctx.rerender(); },
  }).connect();
}
