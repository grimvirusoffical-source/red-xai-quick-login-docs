import { html } from '../lib/html.js';
import { renderMarkdown } from '../lib/markdown.js';
import { SUPPORT_EMAIL, DISCORD_URL } from '../lib/legal.js';
import { dateTime } from '../lib/fmt.js';

// The Terms of Service and Privacy Notice, served as written. When the signed-in account has not accepted the
// current store Terms (new text, or never accepted), the page shows an accept button and the rest of the signed-in
// store stays closed until it is pressed.
export function view(d) {
  const doc = d.doc;
  const owes = d.me && d.me.termsRequired && doc && doc.required;
  return html`<h1>${doc ? doc.title : 'Terms and Privacy'}</h1>
  <div class="tabs" role="tablist" data-testid="terms-tabs">${(d.docs || []).map((x) => html`<a href="#/terms?doc=${x.id}" ${doc && x.id === doc.id ? html`aria-current="true"` : ''}>${x.title.replace(' Terms of Service and Privacy Notice', '')}</a>`)}</div>
  ${owes ? html`<div class="notice warn" role="alert" data-testid="terms-owed"><strong>Please read and accept these Terms to keep using Rotten Apple.</strong>
    <p>${d.me.termsAccepted ? 'The text changed since you last accepted it.' : 'You have not accepted them yet.'} You can still read this page, sign out, and use <a href="#/appeal">the appeal page</a>.</p>
    <button class="primary" data-action="termsAccept" data-version="${doc.version}" data-testid="terms-accept">I have read and accept the Terms and Privacy Notice</button></div>` : ''}
  ${doc ? html`<p class="small muted" data-testid="terms-version">Version <code>${doc.version}</code>${d.me && d.me.termsAccepted === doc.version && doc.required ? html` · you accepted this version${d.acceptedMs ? ` on ${dateTime(d.acceptedMs)}` : ''}` : ''} · Questions: <a href="mailto:${SUPPORT_EMAIL}">${SUPPORT_EMAIL}</a> · <a href="${DISCORD_URL}" rel="noopener noreferrer" target="_blank">Discord</a></p>
  <article class="legal" data-testid="terms-text">${renderMarkdown(doc.markdown)}</article>` : html`<div class="notice bad">That document does not exist.</div>`}`;
}

export default {
  name: 'terms',
  title: 'Terms and Privacy',
  access: () => true,
  async load(ctx) {
    const list = await ctx.api.get('/v1/legal');
    const id = (ctx.route && ctx.route.query && ctx.route.query.doc) || 'rotten-apple';
    let doc = null;
    try { doc = (await ctx.api.get(`/v1/legal/${encodeURIComponent(id)}`)).doc; } catch { doc = null; }
    return { docs: list.docs, doc, me: ctx.me };
  },
  view,
  actions: {
    termsAccept: async (ctx, ds) => {
      await ctx.api.post('/v1/legal/accept', { version: ds.version });
      await ctx.refreshMe();
      ctx.toast('Thank you. The Terms are accepted.', 'ok');
      ctx.go(ctx.state.returnTo || '#/store');
      ctx.state.returnTo = null;
    },
  },
};
