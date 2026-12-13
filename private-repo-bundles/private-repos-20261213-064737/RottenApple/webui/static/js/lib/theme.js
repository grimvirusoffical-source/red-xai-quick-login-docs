// Theme: dark by default, with "system" and "light". The choice is stored in localStorage.
export const THEMES = ['dark', 'system', 'light'];

export function normalizeTheme(v) { return THEMES.includes(v) ? v : 'dark'; }

// resolveTheme turns a preference into the palette to draw: "dark" or "light".
export function resolveTheme(pref, systemPrefersDark) {
  const p = normalizeTheme(pref);
  if (p === 'system') return systemPrefersDark ? 'dark' : 'light';
  return p;
}

export function applyTheme(doc, pref, systemPrefersDark) {
  const r = resolveTheme(pref, systemPrefersDark);
  doc.documentElement.dataset.theme = r;
  doc.documentElement.dataset.themePref = normalizeTheme(pref);
  return r;
}

export function loadPref(storage) {
  try { return normalizeTheme(storage.getItem('ra_theme')); } catch { return 'dark'; }
}

export function savePref(storage, pref) {
  try { storage.setItem('ra_theme', normalizeTheme(pref)); } catch { /* private mode: keep the session default */ }
}
