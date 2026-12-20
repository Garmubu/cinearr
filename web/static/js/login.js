'use strict';
/* Login page of the server mode (Docker, network): sign in, then change
   the default password at the first login. Standalone: it loads before the
   session and shares no code with the interface. */

const LANGS = ['en', 'fr', 'es', 'it', 'de', 'pt', 'pt-br'];
let DICT = {};

function t(s, params) {
  let out = DICT[s] || s;
  for (const [k, v] of Object.entries(params || {})) out = out.split('{' + k + '}').join(String(v));
  return out;
}
function esc(s) {
  return String(s ?? '').replace(/[&<>"']/g, (c) => ({ '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;' }[c]));
}

async function call(method, path, body) {
  const r = await fetch('/api' + path, { method, headers: { 'Content-Type': 'application/json', 'X-Cinearr': '1' },
    body: body === undefined ? undefined : JSON.stringify(body) });
  const j = await r.json().catch(() => ({}));
  if (!r.ok) throw new Error(j.error || r.statusText);
  return j;
}

function language(saved) {
  if (LANGS.includes(saved)) return saved;
  for (const l of navigator.languages || [navigator.language || 'en']) {
    const code = l.toLowerCase();
    if (code === 'pt-br') return 'pt-br';
    if (LANGS.includes(code.split('-')[0])) return code.split('-')[0];
  }
  return 'en';
}

// message shows an error; one sent in English (the server not configured
// yet) is translated with the language of the browser.
function message(text) {
  const el = document.getElementById('login-error');
  if (!el) return;
  text = t(text || '');
  el.textContent = text ? text.charAt(0).toUpperCase() + text.slice(1) : '';
  el.hidden = !text;
}

function drawLogin(state) {
  const box = document.getElementById('login');
  box.innerHTML = `<h2>${esc(t('Sign in'))}</h2>
    ${state.defaultLogin ? `<div class="callout">${esc(t('First login: user name {user}, password {password}. A new password is asked right after.', { user: 'admin', password: 'admin' }))}</div>` : ''}
    <form id="login-form">
      <div class="field"><label for="l-user">${esc(t('User name'))}</label><input id="l-user" autocomplete="username" required autofocus></div>
      <div class="field"><label for="l-pass">${esc(t('Password'))}</label><input id="l-pass" type="password" autocomplete="current-password" required></div>
      <label class="check"><input type="checkbox" id="l-remember">${esc(t('Stay signed in'))}</label>
      <p id="login-error" class="bad-text" hidden></p>
      <button class="primary" type="submit">${esc(t('Sign in'))}</button>
    </form>`;
  document.getElementById('login-form').addEventListener('submit', async (e) => {
    e.preventDefault();
    message('');
    try {
      const r = await call('POST', '/auth/login', { username: document.getElementById('l-user').value,
        password: document.getElementById('l-pass').value, remember: document.getElementById('l-remember').checked });
      if (r.mustChange) drawChange();
      else location.href = '/';
    } catch (err) { message(err.message); }
  });
}

function drawChange() {
  const box = document.getElementById('login');
  box.innerHTML = `<h2>${esc(t('Choose a password'))}</h2>
    <p class="card-sub">${esc(t('The default password must be replaced before using Cinearr.'))}</p>
    <form id="change-form">
      <div class="field"><label for="c-user">${esc(t('User name'))}</label><input id="c-user" value="admin" autocomplete="username" required></div>
      <div class="field"><label for="c-pass">${esc(t('New password'))}</label><input id="c-pass" type="password" autocomplete="new-password" minlength="8" required><div class="hint">${esc(t('At least 8 characters.'))}</div></div>
      <div class="field"><label for="c-confirm">${esc(t('Confirm the new password'))}</label><input id="c-confirm" type="password" autocomplete="new-password" required></div>
      <p id="login-error" class="bad-text" hidden></p>
      <button class="primary" type="submit">${esc(t('Save'))}</button>
    </form>`;
  document.getElementById('change-form').addEventListener('submit', async (e) => {
    e.preventDefault();
    message('');
    const password = document.getElementById('c-pass').value;
    if (password !== document.getElementById('c-confirm').value) { message(t('The two passwords differ.')); return; }
    try {
      await call('POST', '/auth/password', { username: document.getElementById('c-user').value.trim(), password });
      location.href = '/';
    } catch (err) { message(err.message); }
  });
}

(async function init() {
  let state = {};
  try { state = await call('GET', '/auth/state'); } catch (e) { /* drawn in English */ }
  const lang = language(state.uiLanguage);
  document.documentElement.lang = lang;
  if (lang !== 'en') { try { DICT = await call('GET', '/i18n/' + lang); } catch (e) { DICT = {}; } }
  if (state.signedIn && state.mustChange) drawChange();
  else if (state.signedIn) location.href = '/';
  else drawLogin(state);
})();
