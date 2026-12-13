// Tiny HTML templating with automatic escaping. Every interpolated value is escaped unless it is
// the result of html`` itself (or raw()). Pages build strings, so the view code runs in node tests
// without a DOM.

const MAP = { '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;', '`': '&#96;' };

export function esc(v) {
  return String(v ?? '').replace(/[&<>"'`]/g, (c) => MAP[c]);
}

export class Raw {
  constructor(s) { this.s = s; }
  toString() { return this.s; }
}

export const raw = (s) => new Raw(String(s));

function part(v) {
  if (v instanceof Raw) return v.s;
  if (Array.isArray(v)) return v.map(part).join('');
  if (v === false || v === null || v === undefined) return '';
  return esc(v);
}

export function html(strings, ...vals) {
  let out = strings[0];
  for (let i = 0; i < vals.length; i++) out += part(vals[i]) + strings[i + 1];
  return new Raw(out);
}

// safeUrl allows only http(s) and same-site relative links. Anything else becomes "#".
export function safeUrl(u) {
  const s = String(u ?? '').trim();
  if (/^https?:\/\//i.test(s) || /^\/(?!\/)/.test(s) || /^#/.test(s)) return s;
  return '#';
}
