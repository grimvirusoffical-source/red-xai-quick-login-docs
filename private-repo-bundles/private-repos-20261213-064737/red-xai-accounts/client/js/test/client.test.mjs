import test from 'node:test';
import assert from 'node:assert/strict';
import { usernameChecks, passwordChecks, createPKCE, RedXAIAccounts, decodeJwt } from '../redxai-accounts.mjs';

test('username rule boundaries', () => {
  assert.equal(usernameChecks('abcdefg').length, false); // 7
  assert.equal(usernameChecks('abcdefgh').length, true); // 8
  assert.equal(usernameChecks('ab123456').letters, false);
  assert.equal(usernameChecks('abc12345').letters, true);
  assert.equal(usernameChecks('_abcdefgh').edges, false);
  assert.equal(usernameChecks('abc$defgh').chars, false);
});

test('password rule boundaries', () => {
  assert.equal(passwordChecks('Aa1!aaaaaaa').length, false); // 11
  assert.equal(passwordChecks('Aa1!aaaaaaaa').length, true); // 12
  assert.equal(passwordChecks('Aa1!' + 'a'.repeat(661)).length, true); // 665
  assert.equal(passwordChecks('Aa1!' + 'a'.repeat(662)).length, false); // 666
  assert.equal(passwordChecks('Aa1 aaaaaaaa').chars, false);
  assert.deepEqual(passwordChecks('Correct-Horse-9x'), { length: true, upper: true, lower: true, digit: true, special: true, chars: true });
});

test('PKCE S256', async () => {
  const { verifier, challenge } = await createPKCE();
  assert.equal(verifier.length, 43);
  assert.equal(challenge.length, 43);
  assert.match(challenge, /^[A-Za-z0-9_-]+$/);
});

const url = process.env.RXA_TEST_URL;
test('live server: sign-up, session grant, refresh, userinfo', { skip: !url && 'set RXA_TEST_URL (scripts/ci.sh does)' }, async () => {
  const c = new RedXAIAccounts({ issuer: url, clientId: 'gendragoon' });
  const rules = await c.rules();
  assert.equal(rules.minAge, 13);
  const terms = await c.terms();
  const grant = await c.tosRead(terms);
  await c.tosAgree(grant);
  const d = new Date(); d.setFullYear(d.getFullYear() - 25);
  const dob = String(d.getMonth() + 1).padStart(2, '0') + '/' + String(d.getDate()).padStart(2, '0') + '/' + d.getFullYear();
  const n = Date.now().toString(36);
  await assert.rejects(c.signup({ username: 'short', password: 'x', passwordConfirm: 'x', email: 'a@b.c', emailConfirm: 'a@b.c', dob, tosGrant: grant }),
    (e) => e.code === 'username_short');
  const res = await c.signup({ username: 'js_user_' + n, password: 'Correct-Horse-9x', passwordConfirm: 'Correct-Horse-9x',
    email: `js-${n}@gmail.com`, emailConfirm: `js-${n}@gmail.com`, dob, tosGrant: (await (async () => { const g = await c.tosRead(terms); await c.tosAgree(g); return g; })()),
    twoFactor: 'none', acceptNo2faRisk: true, acknowledgeFalseInfo: true });
  assert.match(res.session, /^rxa_s_/);
  const tok = await c.exchangeSession(res.session);
  const claims = decodeJwt(tok.access_token);
  assert.equal(claims.aud, 'gendragoon');
  assert.deepEqual(claims.amr, ['pwd']);
  const t2 = await c.refresh(tok.refresh_token);
  assert.notEqual(t2.refresh_token, tok.refresh_token);
  const ui = await c.userinfo(t2.access_token);
  assert.equal(ui.preferred_username, 'js_user_' + n);
});
