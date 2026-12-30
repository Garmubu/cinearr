'use strict';
/* Settings › Torrent client (also a step of the setup). */

let CLIENTS = [];
let dcEdit = null; // client being edited (settings page or wizard draft)
let dcOthers = {}; // settings of the clients not selected, by kind (kept when switching)

// editClients starts editing the torrent client of a settings object.
function editClients(s) {
  dcEdit = s.downloadClient;
  if (!s.otherClients) s.otherClients = {};
  dcOthers = s.otherClients;
}
async function loadClients() {
  if (!CLIENTS.length) {
    try { CLIENTS = await api('GET', '/download-clients'); } catch (e) { CLIENTS = [{ id: 'qbittorrent', name: 'qBittorrent', defaultUrl: 'http://127.0.0.1:8080', username: true, savePath: true, sequential: true, timeLimit: true, help: '' }]; }
  }
  return CLIENTS;
}
const clientInfo = (kind) => CLIENTS.find((c) => c.id === kind) || CLIENTS[0] || {};

function clientForm(c, full) {
  const info = clientInfo(c.kind);
  const choice = `<div class="choice" role="radiogroup" aria-label="${esc(t('Torrent client'))}">${CLIENTS.map((x) => `<button type="button" role="radio" aria-checked="${x.id === info.id}" class="choice-item ${x.id === info.id ? 'active' : ''}" data-act="dc-kind" data-kind="${esc(x.id)}">${esc(x.builtin ? t(x.name) : x.name)}</button>`).join('')}</div>`;
  if (info.builtin) return choice + builtinForm(c, info, full);
  const catLabel = info.id === 'qbittorrent' ? t('Category') : t('Label');
  const catHint = info.id === 'transmission' ? t('A label with Transmission 4; a sub-folder with older versions.') :
    info.id === 'deluge' ? t('Needs Deluge’s “Label” plugin (lower case only).') : t('Makes Cinearr’s torrents easier to find in the client.');
  return `${choice}
    <div class="callout">${esc(t(info.help || ''))}</div>
    <div class="grid2">${inputRow('dc-url', t('Web interface address'), c.url, te('Default: {url}', { url: info.defaultUrl || '' }))}
    ${full ? inputRow('dc-cat', catLabel, c.category, esc(catHint)) : ''}
    ${info.username ? inputRow('dc-user', t('Username'), c.username) : ''}${inputRow('dc-pass', t('Password'), c.password, info.id === 'deluge' ? esc(t('Default: deluge')) : '', 'password')}
    ${full && info.savePath ? inputRow('dc-save', t('Download folder (optional)'), c.savePath, te('Empty = default folder of {name}.', { name: info.name }), 'text', `<button data-act="pick" data-target="dc-save" aria-label="${esc(t('Browse'))}">${ICON.folder}</button>`) : ''}
    ${full ? `<div class="field"><label>${esc(t('Seeding after the download'))}</label><div class="row"><input id="dc-ratio" type="number" step="0.1" value="${c.ratioLimit}" title="${esc(t('Ratio (-2 = client setting, -1 = unlimited)'))}">
      ${info.timeLimit ? `<input id="dc-time" type="number" value="${c.seedingTimeLimit}" title="${esc(t('Minutes (-2 = client setting, -1 = unlimited)'))}">` : ''}</div>
      <div class="hint">${te(info.timeLimit ? 'Ratio and duration in minutes (-2 = setting of {name}, -1 = unlimited).' : 'Ratio (-2 = setting of {name}, -1 = unlimited).', { name: info.name })}</div></div>` : ''}</div>
    ${info.sequential ? checkRow('dc-seq', t('Sequential download (lets you start watching before the end)'), c.sequential) : ''}
    <div class="row" style="margin-top:6px"><button data-act="test-client">${esc(t('Test the connection'))}</button><span id="dc-res" class="muted"></span></div>`;
}

// builtinForm is the form of the integrated client: its folder, its port,
// its limits and the proxy, no address.
function builtinForm(c, info, full) {
  const px = full && edit ? edit.proxy : null;
  return `<div class="callout"><span class="tag warn">${esc(t('beta'))}</span> ${esc(t(info.help || ''))}</div>
    <div class="grid2">${inputRow('dc-save', t('Download folder'), c.savePath || info.defaultPath || '', esc(t('The torrents are downloaded there, then imported into the library.')), 'text', `<button data-act="pick" data-target="dc-save" aria-label="${esc(t('Browse'))}">${ICON.folder}</button>`)}
    ${inputRow('dc-port', t('Listening port'), c.port || 51420, esc(t('Forward this port (TCP and UDP) on your router so more peers can connect to Cinearr. Not used when going through the proxy.')), 'number')}
    ${full ? inputRow('dc-down', t('Download limit (KiB/s)'), c.downLimit || 0, esc(t('0 = no limit.')), 'number') + inputRow('dc-up', t('Upload limit (KiB/s)'), c.upLimit || 0, esc(t('0 = no limit.')), 'number') : ''}
    ${full ? `<div class="field"><label>${esc(t('Seeding after the download'))}</label><div class="row"><input id="dc-ratio" type="number" step="0.1" value="${c.ratioLimit}" title="${esc(t('Ratio (-1 = unlimited)'))}"><input id="dc-time" type="number" value="${c.seedingTimeLimit}" title="${esc(t('Minutes (-1 = unlimited)'))}"></div>
      <div class="hint">${esc(t('Ratio and duration in minutes (-1 = unlimited). The finished torrents seed while the next one downloads.'))}</div></div>
      <div class="field"><label for="dc-enc">${esc(t('Encryption'))}</label><select id="dc-enc">${[['', t('Preferred')], ['required', t('Required')], ['off', t('Turned off')]].map(([k, l]) => `<option value="${k}" ${(c.encryption || '') === k ? 'selected' : ''}>${esc(l)}</option>`).join('')}</select>
      <div class="hint">${esc(t('Applies to the connections with the peers. It gets around some filtering by internet providers, but does not hide your IP address.'))}</div></div>` : ''}</div>
    ${px ? checkRow('dc-proxy', t('Downloads through the proxy (VPN) of Settings › General'), !!px.torrents, px.type ? t('Other peers can then no longer connect to Cinearr, and UDP trackers are skipped.') : t('No proxy is set yet in Settings › General.')) : ''}
    ${full ? checkRow('dc-portmap', t('Open the port automatically'), !c.noPortMap) + checkRow('dc-dht', t('Find peers without a tracker (DHT)'), !c.noDht, t('Uses the UDP port of the same number. Never used for private torrents, and stopped when going through the proxy.')) + checkRow('dc-utp', t('Also connect to the peers over µTP'), !c.noUtp, t('Reaches the peers whose TCP port is closed and gives way to the other uses of your connection. Uses the same UDP port, and is stopped when going through the proxy.')) : ''}
    ${checkRow('dc-seq', t('Sequential download (lets you start watching before the end)'), c.sequential)}
    ${full && state.status?.canNotify ? checkRow('dc-notify', t('Notify me when a download is finished'), c.notify, t('A Windows notification, once the film, the episode or the season is in the library.')) : ''}
    <div class="row" style="margin-top:6px"><button data-act="test-client">${esc(t('Test'))}</button><span id="dc-res" class="muted"></span></div>`;
}

function readClientForm(c) {
  const el = (id) => $('#' + id);
  if (el('dc-url')) c.url = el('dc-url').value.trim();
  if (el('dc-cat')) c.category = el('dc-cat').value.trim() || 'cinearr';
  if (el('dc-user')) c.username = el('dc-user').value;
  if (el('dc-pass')) c.password = el('dc-pass').value;
  if (el('dc-save')) c.savePath = el('dc-save').value.trim();
  if (el('dc-ratio')) c.ratioLimit = +el('dc-ratio').value;
  if (el('dc-time')) c.seedingTimeLimit = +el('dc-time').value;
  if (el('dc-seq')) c.sequential = el('dc-seq').checked;
  if (el('dc-port')) c.port = +el('dc-port').value || 0;
  if (el('dc-down')) c.downLimit = Math.max(0, +el('dc-down').value || 0);
  if (el('dc-up')) c.upLimit = Math.max(0, +el('dc-up').value || 0);
  if (el('dc-portmap')) { if (el('dc-portmap').checked) delete c.noPortMap; else c.noPortMap = true; }
  if (el('dc-dht')) { if (el('dc-dht').checked) delete c.noDht; else c.noDht = true; } // absent by default, as the server gives it
  if (el('dc-utp')) { if (el('dc-utp').checked) delete c.noUtp; else c.noUtp = true; }
  if (el('dc-notify')) { if (el('dc-notify').checked) c.notify = true; else delete c.notify; }
  if (el('dc-enc')) { if (el('dc-enc').value) c.encryption = el('dc-enc').value; else delete c.encryption; }
  if (el('dc-proxy') && edit?.proxy) edit.proxy.torrents = el('dc-proxy').checked;
  return c;
}

// switchClient selects another torrent client. The settings of the one
// left are kept (and saved with the others), so that coming back to it
// brings back its address and account; a client never configured starts
// from its default address, with the category and seeding limits.
function switchClient(kind) {
  const c = readClientForm(dcEdit);
  if (c.kind === kind) return;
  dcOthers[c.kind] = { ...c };
  const info = clientInfo(kind);
  const next = dcOthers[kind] ? { ...dcOthers[kind] } :
    { ...c, url: info.defaultUrl || '', username: '', password: '', savePath: info.builtin ? info.defaultPath || '' : '' };
  if (info.builtin && !dcOthers[kind]) {
    // no "setting of the client" here: a ratio of 1, no time limit
    if (next.ratioLimit === -2) next.ratioLimit = 1;
    if (next.seedingTimeLimit === -2) next.seedingTimeLimit = -1;
    next.port = next.port || 51420;
  }
  delete dcOthers[kind];
  for (const k of Object.keys(c)) delete c[k];
  Object.assign(c, next, { kind });
  const box = $('#dc-form');
  if (box) box.innerHTML = clientForm(c, state.view !== 'setup');
  // the reason why the cross-seed cannot run follows the client chosen
  const card = $('#cs-card');
  if (card) {
    readCrossSeed();
    card.outerHTML = crossSeedCard();
    drawCrossSeed();
  }
}

// clientTab: the torrent client and the cross-seed.
function clientTab() {
  return `<div class="card"><h2>${esc(t('Torrent client'))}</h2><p class="card-sub">${esc(t('The software that downloads the torrents. Cinearr drives it through its web interface.'))}</p>
    <div id="dc-form">${clientForm(dcEdit, true)}</div></div>
    ${crossSeedCard()}`;
}

Object.assign(actions, {
  'test-client': async () => {
    const res = $('#dc-res');
    res.innerHTML = '<span class="spinner"></span>';
    let body;
    if (state.view === 'setup') { saveStep(); body = draft; } else body = readTab();
    try { const r = await api('POST', '/settings/test-client', body); res.innerHTML = `<span class="ok-text">✓ ${esc(r.name)} ${esc(r.version)}</span>${r.warning ? ` <span class="warn-text">${esc(r.warning)}</span>` : ''}`; }
    catch (e) { res.innerHTML = `<span class="bad-text">${esc(e.message)}</span>`; }
  },
  'dc-kind': (el) => switchClient(el.dataset.kind),
});
