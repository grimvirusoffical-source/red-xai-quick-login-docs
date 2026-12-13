// The music player's logic: ask the server for permission to play, honour the ad break, then hand
// the signed stream URL to an <audio>-like object. Persisted across page re-renders by the page.
export class Player {
  constructor({ api, audio, now = () => Date.now(), onChange = () => {} }) {
    this.api = api; this.audio = audio; this.now = now; this.onChange = onChange;
    this.queue = []; this.index = -1;
    this.s = { status: 'idle', track: null, adBreak: null, adStartedMs: 0, skipsLeft: null, tier: '', message: '' };
    audio.onended = () => this.next();
    audio.onerror = () => this.set({ status: 'error', message: 'This track could not be played.' });
  }
  set(p) { this.s = { ...this.s, ...p }; this.onChange(this.s); }
  get track() { return this.s.track; }

  setQueue(tracks, startAt = 0) { this.queue = tracks.slice(); this.index = startAt; return this.playIndex(startAt); }
  playIndex(i) {
    if (i < 0 || i >= this.queue.length) { this.set({ status: 'idle', track: null, message: 'End of the queue.' }); return Promise.resolve(); }
    this.index = i;
    return this.play(this.queue[i]);
  }
  async play(track, { startMs = 0 } = {}) {
    this.pending = track; this.startMs = startMs;
    this.set({ status: 'loading', track, adBreak: null, message: '' });
    try {
      const g = await this.api.post('/v1/music/play', { track: track.id });
      this.audio.src = g.streamUrl;
      if (startMs > 0) this.audio.currentTime = startMs / 1000;
      await this.audio.play();
      this.set({ status: 'playing', skipsLeft: g.skipsLeft, tier: g.tier });
    } catch (e) {
      if (e && e.code === 'ad_break_required' && e.body && e.body.adBreak) {
        this.set({ status: 'adbreak', adBreak: e.body.adBreak, adStartedMs: this.now() });
      } else {
        this.set({ status: 'error', message: (e && e.message) || 'Could not play.' });
      }
    }
  }
  // adWaitLeftMs is how long until the ad may be acknowledged (the server also checks, on its clock).
  adWaitLeftMs() {
    const b = this.s.adBreak;
    return b ? Math.max(0, b.minWaitMs - (this.now() - this.s.adStartedMs)) : 0;
  }
  async ackAd() {
    if (this.s.status !== 'adbreak') return;
    if (this.adWaitLeftMs() > 0) { this.set({ message: 'Please watch the whole ad.' }); return; }
    try {
      await this.api.post('/v1/music/ad-ack');
    } catch (e) { this.set({ message: (e && e.message) || 'Could not continue.' }); return; }
    return this.play(this.pending, { startMs: this.startMs });
  }
  pause() { this.audio.pause(); if (this.s.status === 'playing') this.set({ status: 'paused' }); }
  resume() { if (this.s.status === 'paused') { this.audio.play(); this.set({ status: 'playing' }); } }
  async skip() {
    try {
      const r = await this.api.post('/v1/music/skip');
      this.set({ skipsLeft: r.skipsLeft });
    } catch (e) { this.set({ message: (e && e.message) || 'You cannot skip right now.' }); return; }
    return this.playIndex(this.index + 1);
  }
  next() { return this.playIndex(this.index + 1); }
  stop() { this.audio.pause(); this.set({ status: 'idle', track: null, adBreak: null }); }
}
