import { html } from '../lib/html.js';
import { ABOUT_TEXT } from '../lib/about.js';
import { supportLinks } from '../lib/legal.js';

export function view() {
  return html`<h1>About Rotten Apple</h1>
  <div class="card stack" data-testid="about"><p data-testid="about-text">${ABOUT_TEXT}</p>
  <p class="small muted">People sign in with a Red-XAI Account. ${supportLinks()}</p></div>`;
}

export default { name: 'about', title: 'About', access: () => true, async load() { return {}; }, view, actions: {} };
