import { html, raw } from '../lib/html.js';
import { appCard, empty, badge, field, input, select } from '../lib/ui.js';

// Core Players is a game profile shared across apps (SPEC §9.7). What is built: a profile with a handle and a
// preset avatar, separate from your email. What is not built is listed on this page, in the open.
export function profileCard(d) {
  if (!d.me) return html`<div class="card"><h3>Your player profile</h3><p class="muted">Sign in to make one.</p><a class="btn primary" href="#/signin">Sign in</a></div>`;
  if (d.profile && d.profile.available === false) return html`<div class="card" data-testid="cp-under13"><h3>Your player profile</h3><p>Player profiles are not available for accounts under 13.</p></div>`;
  const p = (d.profile && d.profile.profile) || {};
  const avatars = (d.profile && d.profile.avatars) || [];
  return html`<form class="card stack" data-action="cpSave" data-testid="cp-form"><h3>Your player profile</h3>
    <p class="muted small">Your handle is shown to other players instead of your email. Letters, digits, _ and -, 3 to 20 characters. Handles are not moderated beyond a list of reserved words, so report a bad one to support.</p>
    ${field('Handle', input('handle', { value: p.handle || '', required: true, attrs: 'maxlength="20" autocomplete="off"' }))}
    ${field('Avatar', select('avatar', avatars, p.avatar || avatars[0]))}
    <label class="inline-check"><input type="checkbox" name="hidden" ${p.hidden ? raw('checked') : ''}> Hide my profile (nobody can look me up)</label>
    <div class="row"><button class="primary" type="submit">Save profile</button>${p.handle ? html`<button type="button" class="danger" data-action="cpDelete">Delete my profile</button>` : ''}</div></form>`;
}

export function view(d) {
  return html`<h1>Core Players</h1>
  <div class="notice warn" data-testid="cp-status"><strong>Not built yet:</strong> friends, achievements, leaderboards, cloud saves, presence and avatar uploads. What exists: the player profile below, and the opt-in that developers set per app.</div>
  <p>Core Players is one game profile that follows you across apps: a handle and an avatar that are separate from your account. Games get it offered by default; any app can opt in.</p>
  ${profileCard(d)}
  <h2>Apps that use Core Players</h2>
  <div class="grid cols-3" data-testid="cp-apps">${d.apps.length ? d.apps.map((a) => appCard(a)) : empty('No app has opted in yet.')}</div>
  <section class="block"><h2>Privacy by design</h2><ul>
    <li>Your handle is never your email, and you can hide or delete your profile at any time.</li>
    <li>There are no profiles for accounts under 13.</li>
    <li>Deleting your account deletes your profile and frees the handle.</li></ul> ${badge('profile built; the rest planned', 'warn')}</section>`;
}

export default {
  name: 'coreplayers',
  title: 'Core Players',
  access: () => true,
  async load(ctx) {
    const apps = await ctx.api.get('/v1/catalog/apps?limit=100');
    let profile = null;
    if (ctx.me) { try { profile = await ctx.api.get('/v1/coreplayers/profile'); } catch { profile = null; } }
    return { apps: (apps || []).filter((a) => a.corePlayers), me: ctx.me, profile };
  },
  view,
  actions: {
    cpSave: async (ctx, ds, v) => {
      await ctx.api.put('/v1/coreplayers/profile', { handle: v.handle.trim(), avatar: v.avatar, hidden: !!v.hidden });
      ctx.toast('Profile saved', 'ok');
      ctx.reload();
    },
    cpDelete: async (ctx) => { await ctx.api.del('/v1/coreplayers/profile'); ctx.toast('Profile deleted', 'ok'); ctx.reload(); },
  },
};
