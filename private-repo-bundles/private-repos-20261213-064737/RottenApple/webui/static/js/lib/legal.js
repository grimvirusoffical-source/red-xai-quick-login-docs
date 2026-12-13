import { html } from './html.js';

// The support routes shown in the footer, on app pages, on the appeal page and in the launcher. They are the
// ones the owner gave; they are also inside each legal text.
export const SUPPORT_EMAIL = 'support@infected-nation.com';
export const DISCORD_URL = 'https://discord.gg/8ESRPHcu2';

// termsDocFor returns the listing's own legal text (RedX, Gendragoon), or null.
export function termsDocFor(appId, docs) {
  return (docs || []).find((d) => d.appId && d.appId === appId) || null;
}

export function supportLinks({ appeal = false } = {}) {
  return html`<a href="#/terms" data-testid="link-terms">Terms and Privacy</a> · <a href="mailto:${SUPPORT_EMAIL}" data-testid="link-support">${SUPPORT_EMAIL}</a> · <a href="${DISCORD_URL}" rel="noopener noreferrer" target="_blank" data-testid="link-discord">Discord</a>${appeal ? html` · <a href="#/appeal">Appeal a decision</a>` : ''}`;
}

export function helpBox(extraDoc) {
  return html`<p class="small muted" data-testid="help-box">Help: <a href="mailto:${SUPPORT_EMAIL}">${SUPPORT_EMAIL}</a> · <a href="${DISCORD_URL}" rel="noopener noreferrer" target="_blank">Discord</a> · <a href="#/terms">Rotten Apple Terms</a>${extraDoc ? html` · <a href="#/terms?doc=${extraDoc.id}" data-testid="app-terms">${extraDoc.title.replace(' and Privacy Notice', '')}</a>` : ''}</p>`;
}
