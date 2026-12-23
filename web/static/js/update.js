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

/* The update channel (Data and diagnostics › Version): stable or beta. A
   change installs the latest version of the chosen channel, after a
   confirmation that names it; the server backs the data up first. */
function channelBlock() {
  const beta = state.status?.updateChannel === 'beta';
  return `<div class="row" style="flex-wrap:wrap">
    <span>${esc(t('Update channel:'))} <strong>${esc(beta ? t('Beta') : t('Stable'))}</strong></span>
    <button class="small" data-act="update-channel" data-channel="${beta ? 'stable' : 'beta'}">${esc(beta ? t('Back to the stable version') : t('Switch to the beta version'))}</button>
    <span id="channel-result" class="muted"></span></div>
    <div class="hint muted" style="margin:6px 0 14px;font-size:12.5px">${esc(beta ? t('Only newer beta versions are offered, never the stable version.') : t('Beta versions contain the new features before their release, for testing. They may contain errors.'))}</div>`;
}

// dockerUpdate is the command that updates the container, with the tag of
// the channel.
function dockerUpdate(channel) {
  return channel === 'beta'
    ? `<span>${esc(t('Update the container with the beta tag (CINEARR_TAG=beta in the .env file):'))} <code>docker compose pull &amp;&amp; docker compose up -d</code></span>`
    : `<span>${esc(t('Update the container:'))} <code>docker compose pull &amp;&amp; docker compose up -d</code></span>`;
}

async function changeChannel(channel) {
  const beta = channel === 'beta';
  const title = beta ? t('Switch to the beta version') : t('Back to the stable version');
  const none = beta ? t('No beta in progress. You will be told about the next one.') : t('The latest stable version is already installed.');
  let out = $('#channel-result');
  out.innerHTML = '<span class="spinner"></span>';
  let tg;
  try { tg = await api('GET', '/update/target?channel=' + channel); } catch (e) { out.innerHTML = `<span class="bad-text">${esc(e.message)}</span>`; return; }
  out.innerHTML = '';
  let body;
  if (!tg.install) body = esc(none);
  else if (tg.downgrade) body = te('You will go back to version {version}. A backup of your data is made first.', { version: tg.latest });
  else if (beta) body = te('Cinearr {version} (beta) will be installed. A backup of your data is made first.', { version: tg.latest });
  else body = te('Cinearr {version} will be installed.', { version: tg.latest });
  if (!await confirmBox(title, body, title)) return;
  let r;
  try { r = await api('POST', '/update/channel?channel=' + channel); } catch (e) { fail(e); return; }
  if (state.status) state.status.updateChannel = channel;
  if (settingsTab === 'data') drawSettingsTab();
  out = $('#channel-result');
  if (!out) return;
  if (!r.install) out.innerHTML = esc(none);
  else if (r.docker) out.innerHTML = dockerUpdate(channel);
  else if (r.installer) out.innerHTML = esc(t('The update program is open.'));
  else out.innerHTML = `${esc(t('Install version {version} yourself.', { version: r.latest }))} ${safeUrl(r.url) ? `<a class="btn small" href="${esc(safeUrl(r.url))}" target="_blank" rel="noopener">${esc(t('Download'))}</a>` : ''}`;
}

// checkPendingUpdate checks the updates for the user who answered “Yes” to
// the update notice.
function checkPendingUpdate() {
  if (!updateCheckPending) return;
  updateCheckPending = false;
  $('#version-card')?.scrollIntoView({ block: 'center' });
  actions['check-update']();
}

Object.assign(actions, {
  'update-channel': (el) => changeChannel(el.dataset.channel),
  'check-update': async () => {
    const out = $('#update-result');
    out.innerHTML = '<span class="spinner"></span>';
    try {
      const r = await api('GET', '/update');
      if (!r.newer) { out.innerHTML = `<span class="ok-text">✓ ${esc(t('Cinearr is up to date ({version}).', { version: r.current }))}</span>`; return; }
      out.innerHTML = `<span class="warn-text">${esc(t('Version {version} is available.', { version: r.latest }))}</span>
        ${state.status?.canSelfUpdate === false ? dockerUpdate(r.channel)
    : r.installer ? `<button class="small primary" data-act="run-update">${esc(t('Update now'))}</button>` : (safeUrl(r.url) ? `<a class="btn small" href="${esc(safeUrl(r.url))}" target="_blank" rel="noopener">${esc(t('Download'))}</a>` : '')}`;
    } catch (e) { out.innerHTML = `<span class="bad-text">${esc(e.message)}</span>`; }
  },
});
