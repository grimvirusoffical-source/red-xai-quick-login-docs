// Helpers for the "until when" part of a ban. The server resolves the date and time into one instant and
// the owner confirms that instant; this file only builds the request and writes the confirmation text.

export const CLOCKS = [['24h', '24-hour (17:30)'], ['ampm', 'AM / PM (5:30 PM)']];

// untilFromForm turns the form values into what the server expects. "forever" wins over any date.
export function untilFromForm(v) {
  if (v.duration === 'forever') return { forever: true };
  const clock = v.clock === 'ampm' ? 'ampm' : '24h';
  const out = { forever: false, date: String(v.date || '').trim(), time: String(v.time || '').trim(), clock, tz: String(v.tz || 'UTC').trim() };
  if (clock === 'ampm') out.meridiem = String(v.meridiem || '').toUpperCase();
  return out;
}

// calendarToTyped turns the browser's date box value (2026-12-31) into the typed form (12/31/2026).
export function calendarToTyped(iso) {
  const m = /^(\d{4})-(\d{2})-(\d{2})$/.exec(String(iso || ''));
  return m ? `${m[2]}/${m[3]}/${m[1]}` : '';
}

// typedToCalendar goes the other way, so a typed date moves the calendar box. Returns '' if it is not a date.
export function typedToCalendar(text) {
  const t = String(text || '').trim();
  let m = /^(\d{4})-(\d{1,2})-(\d{1,2})$/.exec(t);
  let y, mo, d;
  if (m) { [, y, mo, d] = m; } else {
    m = /^(\d{1,2})[/-](\d{1,2})[/-](\d{4})$/.exec(t);
    if (!m) return '';
    [, mo, d, y] = m;
  }
  const dt = new Date(Date.UTC(+y, +mo - 1, +d));
  if (dt.getUTCFullYear() !== +y || dt.getUTCMonth() !== +mo - 1 || dt.getUTCDate() !== +d) return '';
  return `${y}-${String(mo).padStart(2, '0')}-${String(d).padStart(2, '0')}`;
}

// canApply is true only when the owner has confirmed the exact preview the server returned.
export function canApply(preview, confirmedMs) {
  if (!preview) return false;
  if (preview.forever) return confirmedMs === 0;
  return Number.isFinite(confirmedMs) && confirmedMs === preview.endsMs;
}
