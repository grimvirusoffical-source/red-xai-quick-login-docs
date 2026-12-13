import { $, api, app, params, paint, status, showError, debounce, copyArrow, tosGate, usernameChecks, passwordChecks, safeReturn, showAppName } from './common.js';

let grant = '';
let session = { pending: [] };

const fieldValue = (n) => (document.querySelector('input[name="twoFactor"]:checked') || {}).value === n;

function refresh() {
  const uOK = paint('username-reqs', usernameChecks($('username').value));
  const pOK = paint('password-reqs', passwordChecks($('password').value));
  const pm = $('passwordConfirm').value;
  if (pm) status('password-match', pm === $('password').value ? 'Passwords match.' : 'Passwords do not match.', pm === $('password').value);
  else status('password-match', '');
  const em = $('emailConfirm').value;
  if (em) {
    const same = em.trim().toLowerCase() === $('email').value.trim().toLowerCase();
    status('email-match', same ? 'Email addresses match.' : 'Email addresses do not match.', same);
  } else status('email-match', '');
  $('phone-wrap').hidden = !fieldValue('phone');
  $('no2fa-wrap').hidden = !fieldValue('none');
  const ready = uOK && pOK && grant && $('acknowledgeFalseInfo').checked && (!fieldValue('none') || $('acceptNo2faRisk').checked);
  $('create').disabled = !ready;
}

const checkUsername = debounce(async () => {
  const u = $('username').value;
  if (!u) return status('username-status', '');
  try {
    const r = await api('/v1/validate/username', { username: u });
    status('username-status', r.ok ? 'Username available.' : r.message, r.ok);
  } catch (e) { status('username-status', e.message, false); }
}, 350);

const checkEmail = debounce(async () => {
  const v = $('email').value;
  if (!v) return status('email-status', '');
  try {
    const r = await api('/v1/validate/email', { email: v });
    status('email-status', r.ok ? 'Email looks good.' : r.message, r.ok);
    $('email').setAttribute('aria-invalid', String(!r.ok));
  } catch (e) { status('email-status', e.message, false); }
}, 450);

const checkDOB = debounce(async () => {
  const v = $('dob').value;
  if (!v) return status('dob-status', '');
  if (!/^\d{2}\/\d{2}\/\d{4}$/.test(v)) return status('dob-status', 'Use MM/DD/YYYY.', false);
  try {
    const r = await api('/v1/validate/dob', { dob: v, app });
    status('dob-status', r.ok ? 'Date of birth OK.' : r.message, r.ok);
  } catch (e) { status('dob-status', e.message, false); }
}, 300);

function autoSlash(e) {
  const d = e.target.value.replace(/\D/g, '').slice(0, 8);
  let out = d.slice(0, 2);
  if (d.length > 2) out += '/' + d.slice(2, 4);
  if (d.length > 4) out += '/' + d.slice(4);
  if (e.inputType && e.inputType.startsWith('delete')) return;
  e.target.value = out;
}

async function init() {
  showAppName();
  const ret = safeReturn();
  if (ret) $('signin-link').href = '/signin?app=' + encodeURIComponent(app) + '&return=' + encodeURIComponent(ret);
  for (const id of ['username', 'password', 'passwordConfirm', 'email', 'emailConfirm', 'acknowledgeFalseInfo', 'acceptNo2faRisk']) {
    $(id).addEventListener('input', refresh);
    $(id).addEventListener('change', refresh);
  }
  document.querySelectorAll('input[name="twoFactor"]').forEach((r) => r.addEventListener('change', refresh));
  $('username').addEventListener('input', checkUsername);
  $('email').addEventListener('input', checkEmail);
  $('dob').addEventListener('input', (e) => { autoSlash(e); checkDOB(); });
  $('dob-picker').addEventListener('change', () => {
    const v = $('dob-picker').value; // YYYY-MM-DD
    if (/^\d{4}-\d{2}-\d{2}$/.test(v)) { $('dob').value = v.slice(5, 7) + '/' + v.slice(8, 10) + '/' + v.slice(0, 4); checkDOB(); }
  });
  copyArrow('copy-email', 'email', 'emailConfirm');
  copyArrow('copy-password', 'password', 'passwordConfirm');
  try {
    const rules = await api('/v1/rules?app=' + encodeURIComponent(app));
    $('false-info-warning').textContent = rules.falseInfoWarning;
    $('no2fa-warning').textContent = rules.no2faWarning;
    await tosGate(app, (g) => { grant = g; refresh(); });
  } catch (e) { showError(e); }
  $('signup').addEventListener('submit', submit);
  $('confirm-code').addEventListener('click', confirmCode);
  $('resend-sms').addEventListener('click', async () => {
    try { await api('/v1/signup/resend-sms', {}); status('code-status', 'A new code is on its way.', true); } catch (e) { status('code-status', e.message, false); }
  });
  refresh();
}

async function submit(ev) {
  ev.preventDefault();
  showError(null);
  const tf = (document.querySelector('input[name="twoFactor"]:checked') || {}).value;
  try {
    const r = await api('/v1/signup', {
      app, username: $('username').value, password: $('password').value, passwordConfirm: $('passwordConfirm').value,
      email: $('email').value, emailConfirm: $('emailConfirm').value, dob: $('dob').value, tosGrant: grant,
      twoFactor: tf, phone: $('phone').value, acceptNo2faRisk: $('acceptNo2faRisk').checked,
      acknowledgeFalseInfo: $('acknowledgeFalseInfo').checked,
    });
    session = r;
    $('signup').hidden = true;
    if (r.pending && r.pending.includes('2fa_setup')) {
      $('after').hidden = false;
      if (r.totp) {
        $('totp-setup').hidden = false;
        $('totp-secret').textContent = r.totp.secret;
        $('totp-uri').href = r.totp.otpauthUri;
      } else {
        $('sms-setup').hidden = false;
        $('phone-masked').textContent = r.account.phoneMasked || 'your phone';
      }
      $('code').focus();
    } else done();
  } catch (e) {
    showError(e);
    if (e.code && e.code.startsWith('tos')) { grant = ''; refresh(); }
  }
}

async function confirmCode() {
  try {
    await api('/v1/me/2fa/confirm', { code: $('code').value.trim() });
    done();
  } catch (e) { status('code-status', e.message, false); }
}

function done() {
  location.assign(safeReturn() || '/account?welcome=1');
}

init();
