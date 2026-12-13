import test from 'node:test';
import assert from 'node:assert/strict';
import { Player } from '../static/js/lib/player.js';
import { ClockSync, targetPosition, correction, RoomClient, roomWsUrl, DRIFT_OK_MS, DRIFT_SEEK_MS } from '../static/js/lib/roomclient.js';
import { ApiError } from '../static/js/lib/api.js';

function fakeAudio() { return { src: '', currentTime: 0, played: 0, paused: false, play() { this.played++; this.paused = false; return Promise.resolve(); }, pause() { this.paused = true; } }; }

test('player: plays, honours the ad break with the clock, then continues', async () => {
  let now = 1000;
  const calls = [];
  let breakNext = true;
  const api = { async post(p, b) {
    calls.push([p, b]);
    if (p === '/v1/music/play') {
      if (breakNext) throw new ApiError(409, 'ad_break_required', 'watch an ad', { adBreak: { ad: null, minWaitMs: 15000 } });
      return { streamUrl: '/v1/music/stream/tok', skipsLeft: 5, tier: 'free' };
    }
    return { ok: true };
  } };
  const audio = fakeAudio();
  const p = new Player({ api, audio, now: () => now });
  await p.setQueue([{ id: 1, title: 'a' }, { id: 2, title: 'b' }], 0);
  assert.equal(p.s.status, 'adbreak');
  assert.equal(audio.played, 0);
  assert.equal(p.adWaitLeftMs(), 15000);
  now += 5000;
  await p.ackAd(); // too early: no request
  assert.equal(calls.filter((c) => c[0] === '/v1/music/ad-ack').length, 0);
  assert.match(p.s.message, /whole ad/);
  now += 10000;
  breakNext = false;
  await p.ackAd();
  assert.equal(calls.filter((c) => c[0] === '/v1/music/ad-ack').length, 1);
  assert.equal(p.s.status, 'playing');
  assert.equal(audio.src, '/v1/music/stream/tok');
  assert.equal(p.s.skipsLeft, 5);
  p.pause(); assert.equal(p.s.status, 'paused'); p.resume(); assert.equal(p.s.status, 'playing');
  await p.next();
  assert.equal(p.s.track.id, 2);
  await p.next(); // end of queue
  assert.equal(p.s.status, 'idle');
});

test('player: skip limit and errors are reported, not thrown', async () => {
  const api = { async post(path) {
    if (path === '/v1/music/skip') throw new ApiError(429, 'skip_limit', 'the free plan allows 6 skips an hour');
    if (path === '/v1/music/play') throw new ApiError(404, 'not_found', 'that track is not available');
    return {};
  } };
  const p = new Player({ api, audio: fakeAudio() });
  await p.setQueue([{ id: 1 }, { id: 2 }]);
  assert.equal(p.s.status, 'error'); assert.match(p.s.message, /not available/);
  await p.skip();
  assert.match(p.s.message, /6 skips/);
  assert.equal(p.index, 0, 'a refused skip does not move on');
});

test('clock sync picks the lowest round trip and tracks the server clock', () => {
  const c = new ClockSync();
  // true offset +500: server = local + 500. Asymmetric slow sample first, then a good one.
  c.add(1000, 1400, 1000 + 350 + 500); // rtt 400, one-way skew
  c.add(2000, 2020, 2010 + 500);       // rtt 20, symmetric: exact
  assert.equal(c.rtt, 20);
  assert.equal(c.offset, 500);
  assert.equal(c.serverNow(3000), 3500);
  c.add(5, 1, 10); // negative rtt ignored
  assert.equal(c.samples.length, 2);
  for (let i = 0; i < 20; i++) c.add(i, i + 100, i + 50);
  assert.ok(c.samples.length <= 8);
});

test('target position and drift correction', () => {
  const clock = { serverNow: (l) => l + 500 };
  const st = { track: 7, playing: true, positionMs: 10000, serverTimeMs: 100000 };
  assert.equal(targetPosition(st, clock, 99500 + 2000), 10000 + 2000); // server now = 102000
  assert.equal(targetPosition({ ...st, playing: false }, clock, 1e9), 10000);
  assert.equal(targetPosition({ ...st, track: 0 }, clock, 1), 0);
  assert.equal(targetPosition({ ...st, positionMs: 0, serverTimeMs: 100000 }, { serverNow: () => 99000 }, 0), 0, 'never negative');
  assert.equal(correction(5000, 5000 + DRIFT_OK_MS).action, 'none');
  const slow = correction(5000, 5500); // we are 500ms behind: speed up
  assert.equal(slow.action, 'rate'); assert.ok(slow.rate > 1);
  const fast = correction(6000, 5500); assert.ok(fast.rate < 1);
  const jump = correction(5000, 5000 + DRIFT_SEEK_MS + 1); assert.equal(jump.action, 'seek'); assert.equal(jump.seekToMs, 6001);
  assert.equal(roomWsUrl('https://s.example', 9), 'wss://s.example/v1/music/rooms/9/ws');
  assert.equal(roomWsUrl('http://127.0.0.1:1', 9), 'ws://127.0.0.1:1/v1/music/rooms/9/ws');
});

test('room client: auth first, pings, state, host commands and close reasons', () => {
  const sent = []; let ws;
  let now = 0;
  const events = { state: 0, errors: [], closed: null };
  const rc = new RoomClient({ url: 'ws://x', token: 'ra_sess_t', now: () => now, wsFactory: () => (ws = { send: (m) => sent.push(JSON.parse(m)), close() {} }),
    onState: () => events.state++, onError: (c) => events.errors.push(c), onClose: (code, msg) => { events.closed = [code, msg]; } }).connect();
  ws.onopen();
  assert.deepEqual(sent[0], { type: 'auth', token: 'ra_sess_t' });
  assert.equal(sent[1].type, 'ping');
  now = 40;
  ws.onmessage({ data: JSON.stringify({ type: 'pong', t: sent[1].t, serverTimeMs: 1020 }) });
  assert.equal(rc.clock.offset, 1000); // sent 0, got 40, server 1020: 1020 + 20 - 40
  ws.onmessage({ data: JSON.stringify({ type: 'state', state: { track: 3, playing: true, positionMs: 500, serverTimeMs: 1000, hostId: 9, queue: [], rev: 1 }, serverTimeMs: 1000, members: 2, you: 9, code: 'ABCD-EFGH' }) });
  assert.equal(rc.isHost, true); assert.equal(rc.members, 2); assert.equal(rc.code, 'ABCD-EFGH');
  now = 540; // server now = 1540 => 540ms after state => position 1040
  assert.equal(rc.target(), 1040);
  rc.play(5, 0); rc.pause(); rc.seek(2000); rc.queue(6); rc.next();
  assert.deepEqual(sent.slice(2).map((m) => m.type), ['play', 'pause', 'seek', 'queue', 'next']);
  ws.onmessage({ data: 'not json' });
  ws.onmessage({ data: JSON.stringify({ type: 'error', code: 'not_host' }) });
  assert.deepEqual(events.errors, ['not_host']);
  ws.onclose({ code: 4403, reason: '' });
  assert.match(events.closed[1], /Join the room/);
  rc.send({ type: 'x' }); // closed: no throw, nothing sent
  assert.equal(sent.length, 7);
});

test('simulated jitter (arithmetic, not real audio): estimated target stays within 60ms of the host', () => {
  // Deterministic pseudo-random jitter: each ping has a one-way delay of 15..65 ms each way.
  let seed = 7; const rnd = () => (seed = (seed * 1103515245 + 12345) & 0x7fffffff) / 0x7fffffff;
  const trueOffset = -2500; // this device's clock is 2.5 s behind the server
  const c = new ClockSync();
  let local = 10000;
  for (let i = 0; i < 12; i++) {
    const out = 15 + rnd() * 50, back = 15 + rnd() * 50;
    const sent = local; const serverAt = sent + out + trueOffset * -1; // server clock = local - trueOffset
    local = sent + out + back;
    c.add(sent, local, serverAt);
    local += 5000;
  }
  const st = { track: 1, playing: true, positionMs: 0, serverTimeMs: 50000 };
  const host = (serverNow) => serverNow - 50000;
  const probe = local + 1234;
  const trueServerNow = probe - trueOffset;
  assert.ok(Math.abs(targetPosition(st, c, probe) - host(trueServerNow)) < 60);
});
