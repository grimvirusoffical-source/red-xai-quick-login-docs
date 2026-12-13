// Listen-live client logic. The server owns the room state; this works out where the music should
// be *now* on this device, from a clock offset measured with ping/pong, and how to correct drift.
// It never touches the DOM, so it is tested in node with a fake WebSocket.

export const DRIFT_OK_MS = 80;     // closer than this: leave it
export const DRIFT_SEEK_MS = 1000; // further than this: jump
export const RATE_NUDGE = 0.05;    // in between: play 5% slower or faster

// ClockSync keeps the best (lowest round-trip) recent samples and derives serverNow.
export class ClockSync {
  constructor(max = 8) { this.max = max; this.samples = []; }
  // sent: local ms when the ping left; got: local ms when the pong arrived; serverMs: server time in the pong.
  add(sent, got, serverMs) {
    const rtt = got - sent;
    if (rtt < 0 || !Number.isFinite(serverMs)) return;
    this.samples.push({ rtt, offset: serverMs + rtt / 2 - got });
    if (this.samples.length > this.max) this.samples.shift();
  }
  get best() { return this.samples.length ? this.samples.reduce((a, b) => (b.rtt < a.rtt ? b : a)) : null; }
  get offset() { const b = this.best; return b ? b.offset : 0; }
  get rtt() { const b = this.best; return b ? b.rtt : null; }
  serverNow(localNow) { return localNow + this.offset; }
}

// targetPosition is where the track should be at localNow, given the last room state.
export function targetPosition(state, clock, localNow) {
  if (!state || !state.track) return 0;
  if (!state.playing) return Math.max(0, state.positionMs);
  return Math.max(0, state.positionMs + (clock.serverNow(localNow) - state.serverTimeMs));
}

// correction says what to do with the audio element: nothing, nudge the rate, or seek.
export function correction(currentMs, targetMs) {
  const drift = currentMs - targetMs; // positive = we are ahead
  const a = Math.abs(drift);
  if (a <= DRIFT_OK_MS) return { action: 'none', rate: 1, drift };
  if (a <= DRIFT_SEEK_MS) return { action: 'rate', rate: drift > 0 ? 1 - RATE_NUDGE : 1 + RATE_NUDGE, drift };
  return { action: 'seek', rate: 1, seekToMs: targetMs, drift };
}

export function roomWsUrl(origin, id) {
  return origin.replace(/^http/, 'ws') + `/v1/music/rooms/${id}/ws`;
}

export const CLOSE_REASONS = { 4401: 'Your session is not valid. Sign in again.', 4403: 'Join the room with its code first.', 4409: 'The room is full.' };

// RoomClient speaks the room protocol over any WebSocket-like object.
export class RoomClient {
  constructor({ url, token, wsFactory = (u) => new WebSocket(u), now = () => Date.now(), onState = () => {}, onError = () => {}, onClose = () => {} }) {
    this.url = url; this.token = token; this.wsFactory = wsFactory; this.now = now;
    this.onState = onState; this.onError = onError; this.onClose = onClose;
    this.clock = new ClockSync();
    this.state = null; this.members = 0; this.you = 0; this.code = ''; this.open = false;
  }
  connect() {
    const ws = this.ws = this.wsFactory(this.url);
    ws.onopen = () => { this.open = true; ws.send(JSON.stringify({ type: 'auth', token: this.token })); this.ping(); };
    ws.onmessage = (ev) => this.handle(typeof ev.data === 'string' ? ev.data : '');
    ws.onclose = (ev) => { this.open = false; this.onClose(ev.code, CLOSE_REASONS[ev.code] || ev.reason || 'Disconnected.'); };
    ws.onerror = () => {};
    return this;
  }
  handle(text) {
    let m;
    try { m = JSON.parse(text); } catch { return; }
    if (m.type === 'pong') this.clock.add(m.t, this.now(), m.serverTimeMs);
    else if (m.type === 'state' || m.type === 'members') {
      if (m.state) { this.state = m.state; }
      if (m.members) this.members = m.members;
      if (m.you) this.you = m.you;
      if (m.code) this.code = m.code;
      this.onState(this);
    } else if (m.type === 'error') this.onError(m.code);
  }
  get isHost() { return !!this.state && this.state.hostId === this.you; }
  target(localNow = this.now()) { return targetPosition(this.state, this.clock, localNow); }
  send(msg) { if (this.open) this.ws.send(JSON.stringify(msg)); }
  ping() { this.send({ type: 'ping', t: this.now() }); }
  play(track, positionMs) { this.send({ type: 'play', track, positionMs: positionMs || 0 }); }
  pause() { this.send({ type: 'pause' }); }
  seek(positionMs) { this.send({ type: 'seek', positionMs }); }
  queue(track) { this.send({ type: 'queue', track }); }
  next() { this.send({ type: 'next' }); }
  close() { if (this.ws) this.ws.close(); }
}
