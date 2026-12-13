import { html } from '../lib/html.js';
import { field, input, badge } from '../lib/ui.js';
import { dateTime } from '../lib/fmt.js';
import { helpBox } from '../lib/legal.js';

// A public page: a person who is banned cannot sign in, so they prove who they are with email and password.
const MAX_BYTES = 1 << 20;

async function readFile(el) {
  const f = el && el.querySelector('input[type=file]') && el.querySelector('input[type=file]').files[0];
  if (!f) return {};
  if (f.size > MAX_BYTES) throw new Error('The file is larger than 1 MB.');
  const buf = new Uint8Array(await f.arrayBuffer());
  let s = '';
  for (let i = 0; i < buf.length; i += 0x8000) s += String.fromCharCode.apply(null, buf.subarray(i, i + 0x8000));
  return { attachment: btoa(s), attachName: f.name.slice(0, 80) };
}

export function view(d) {
  return html`<h1>Appeal a decision</h1>
  <p class="muted">If your account, device or network was limited and you think that was a mistake, tell us here. Use the reference from the message you were shown (it looks like <strong>S-12</strong>). You sign in with your email and password; you do not need to be signed in to the store. A person reads every appeal.</p>
  ${d.sent ? html`<div class="notice ok" role="status" data-testid="appeal-sent">${d.sent}</div>` : ''}
  <div class="grid cols-2">
    <form class="card stack" data-action="appealSend" data-testid="appeal-form"><h3>Send an appeal</h3>
      ${field('Email', input('email', { type: 'email', required: true, attrs: 'autocomplete="username"' }))}
      ${field('Password', input('password', { type: 'password', required: true, attrs: 'autocomplete="current-password"' }))}
      ${field('Reference', input('reference', { required: true, placeholder: 'S-12' }))}
      <div class="field"><label>What happened?</label><textarea name="text" required minlength="10" maxlength="4000" rows="6"></textarea></div>
      ${field('Evidence (optional)', html`<input type="file" name="file" accept="image/png,image/jpeg,application/pdf,text/plain">`, 'PNG, JPEG, PDF or text, up to 1 MB. It is shown to the owner only as a download.')}
      <button class="primary" type="submit">Send appeal</button></form>
    <form class="card stack" data-action="appealStatus" data-testid="appeal-status-form"><h3>Check an answer</h3>
      ${field('Email', input('email', { type: 'email', required: true }))}
      ${field('Password', input('password', { type: 'password', required: true }))}
      <button type="submit">Show my appeals</button>
      ${d.status ? (d.status.length ? html`<ul class="plain" data-testid="appeal-list">${d.status.map((a) => html`<li><div class="row">${badge(a.status, a.status === 'accepted' ? 'ok' : a.status === 'declined' ? 'bad' : 'warn')}<strong>S-${a.sanction}</strong><span class="small muted">${dateTime(a.createdMs)}</span></div>${a.decision ? html`<div class="small">Answer: ${a.decision}</div>` : ''}${a.allowAgainMs ? html`<div class="small muted">You can appeal again after ${dateTime(a.allowAgainMs)}.</div>` : ''}</li>`)}</ul>` : html`<p class="muted">No appeals found.</p>`) : ''}
    </form></div>
  <section class="block" data-testid="appeal-help"><h2>Need help?</h2><p>Write to support or ask in the community. Your appeal rights are in section 8 of the Terms.</p>${helpBox()}</section>`;
}

export default {
  name: 'appeal',
  title: 'Appeal',
  access: () => true,
  async load(ctx) { return { sent: ctx.state.appealSent || '', status: ctx.state.appealStatus || null }; },
  view,
  actions: {
    appealSend: async (ctx, ds, v, el) => {
      const file = await readFile(el);
      const r = await ctx.api.post('/v1/appeals', { email: v.email, password: v.password, reference: v.reference, text: v.text, ...file }, { noAuthRedirect: true });
      ctx.state.appealSent = r.message || 'Your appeal was received.';
      ctx.reload();
    },
    appealStatus: async (ctx, ds, v) => {
      const r = await ctx.api.post('/v1/appeals/status', { email: v.email, password: v.password }, { noAuthRedirect: true });
      ctx.state.appealStatus = r.appeals || [];
      ctx.reload();
    },
  },
};
