/* The update notice: when the interface starts, a small window at the
   bottom right, beside the messages, offers a newer version published on
   GitHub. It never blocks the interface. “Yes” opens Settings › Data and
   diagnostics with the updates already checked, so that only “Update now”
   is left to click; “No” hides it until the next start of Cinearr. */

let updateCheckPending = false; // the Version card checks for updates once drawn

async function updateNotice() {
  if (!state.settings?.setupDone || state.settings.updateNotice === false || $('#update-notice')) return;
  let r;
  try { r = await api('GET', '/update/notice'); } catch (e) { return; }
  if (!r.newer || !r.latest) return;
  try { if (sessionStorage.getItem('cinearr.updateSeen') === r.latest) return; } catch (e) { /* no storage: shown at each start of the interface */ }
  const el = document.createElement('div');
  el.className = 'toast update-notice';
  el.id = 'update-notice';
  el.dataset.version = r.latest;
  const v = { version: r.latest };
  el.innerHTML = state.status?.canSelfUpdate === false
    ? `<div>${r.beta ? te('A new beta version of Cinearr ({version}) is available. To update the container (CINEARR_TAG=beta):', v) : te('A new version of Cinearr ({version}) is available. To update the container:', v)} <code>docker compose pull &amp;&amp; docker compose up -d</code></div>
    <div class="row"><button class="small primary" data-act="update-notice-no">${esc(t('OK'))}</button></div>`
    : `<div>${r.beta ? te('A new beta version of Cinearr ({version}) is available. Do you want to update it?', v) : te('A new version of Cinearr ({version}) is available. Do you want to update it?', v)}</div>
    <div class="row"><button class="small" data-act="update-notice-no">${esc(t('No'))}</button><button class="small primary" data-act="update-notice-yes">${esc(t('Yes'))}</button></div>`;
  $('#toasts').append(el);
}

function closeUpdateNotice() {
  const el = $('#update-notice');
  if (!el) return;
  try { sessionStorage.setItem('cinearr.updateSeen', el.dataset.version); } catch (e) { /* ignore */ }
  el.remove();
}

Object.assign(actions, {
  'update-notice-no': () => closeUpdateNotice(),
  'update-notice-yes': () => {
    closeUpdateNotice();
    updateCheckPending = true;
    const tab = $('[data-act=set-tab][data-tab=data]');
    if (tab) actions['set-tab'](tab); // the settings are open: their edits are kept
    else location.hash = '#/settings/data';
  },
});
