'use strict';
/* Settings › General in server mode: the account and the API key. */

// drawAccess fills the card of the account (server mode): user name and
// password, and the API key for scripts.
async function drawAccess() {
  const box = $('#access-card');
  if (!box) return;
  let a;
  try { a = await api('GET', '/auth/state'); } catch (e) { box.innerHTML = `<p class="bad-text">${esc(e.message)}</p>`; return; }
  box.innerHTML = `<h2>${esc(t('Access'))}</h2><p class="card-sub">${esc(t('Cinearr runs as a server: the interface asks for this user name and password.'))}</p>
    <div class="grid2">
      <div class="field"><label for="acc-user">${esc(t('User name'))}</label><input id="acc-user" value="${esc(a.username || '')}" autocomplete="username"></div>
      <div class="field"><label for="acc-current">${esc(t('Current password'))}</label><input id="acc-current" type="password" autocomplete="current-password"></div>
      <div class="field"><label for="acc-new">${esc(t('New password'))}</label><input id="acc-new" type="password" autocomplete="new-password"><div class="hint">${esc(t('At least 8 characters.'))}</div></div>
      <div class="field"><label for="acc-confirm">${esc(t('Confirm the new password'))}</label><input id="acc-confirm" type="password" autocomplete="new-password"></div>
    </div>
    <div class="row"><button class="small" data-act="change-password">${esc(t('Change the user name and password'))}</button><span id="acc-result" class="muted"></span></div>
    <h3 style="margin-top:18px">${esc(t('API key'))}</h3>
    <p class="hint">${esc(t('Lets scripts call the API of Cinearr with the X-Api-Key header, without signing in.'))}</p>
    <div class="row">${a.apiKey ? `<input class="mono" readonly value="${esc(a.apiKey)}" style="max-width:560px">` : `<span class="muted">${esc(t('No API key.'))}</span>`}
      <button class="small" data-act="api-key-new">${esc(a.apiKey ? t('Replace the key') : t('Create a key'))}</button>
      ${a.apiKey ? `<button class="small ghost danger" data-act="api-key-remove">${esc(t('Remove the key'))}</button>` : ''}</div>`;
}

Object.assign(actions, {
  'change-password': async () => {
    const out = $('#acc-result');
    const pw = $('#acc-new').value;
    if (pw !== $('#acc-confirm').value) { out.innerHTML = `<span class="bad-text">${esc(t('The two passwords differ.'))}</span>`; return; }
    try {
      await api('POST', '/auth/password', { current: $('#acc-current').value, username: $('#acc-user').value.trim(), password: pw });
      toast(t('User name and password changed'), 'ok');
      drawAccess();
    } catch (e) { out.innerHTML = `<span class="bad-text">${esc(e.message)}</span>`; }
  },
  'api-key-new': async () => {
    try { await api('POST', '/auth/apikey'); drawAccess(); } catch (e) { fail(e); }
  },
  'api-key-remove': async () => {
    if (!(await confirmBox(t('Remove the key'), esc(t('Scripts using this key will be refused.')), t('Remove')))) return;
    try { await api('DELETE', '/auth/apikey'); drawAccess(); } catch (e) { fail(e); }
  },
  logout: async () => {
    try { await api('POST', '/auth/logout'); } catch (e) { /* signed out anyway */ }
    location.href = '/login';
  },
});
