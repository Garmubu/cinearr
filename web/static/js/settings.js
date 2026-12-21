'use strict';
/* Settings: tabs, torrent client, player and subtitle providers. */

// languages of the film pages (TMDB)
const LANGS = [['en-US', 'English (US)'], ['en-GB', 'English (UK)'], ['fr-FR', 'Français'], ['fr-CA', 'Français (Canada)'], ['es-ES', 'Español (España)'], ['es-MX', 'Español (México)'],
  ['it-IT', 'Italiano'], ['de-DE', 'Deutsch'], ['pt-BR', 'Português (Brasil)'], ['pt-PT', 'Português (Portugal)'], ['nl-NL', 'Nederlands'], ['pl-PL', 'Polski'], ['ru-RU', 'Русский'], ['ar-SA', 'العربية'], ['ja-JP', '日本語']];
const list = (s) => String(s || '').split(',').map((x) => x.trim()).filter(Boolean);
const fieldId = (path) => 'f-' + path.replace(/\./g, '-');

function getPath(obj, path) { return path.split('.').reduce((o, k) => (o == null ? undefined : o[k]), obj); }
function setPath(obj, path, v) {
  const keys = path.split('.');
  const last = keys.pop();
  const o = keys.reduce((x, k) => (x[k] = x[k] || {}), obj);
  o[last] = v;
}

// field renders an input bound to a settings path (read back by readBinds).
function field(obj, path, label, hint = '', type = 'text', extra = '') {
  let v = getPath(obj, path);
  if (type === 'list' || type === 'lower-list') v = (v || []).join(', ');
  const inputType = type === 'number' ? 'number' : type === 'password' ? 'password' : 'text';
  return `<div class="field"><label for="${fieldId(path)}">${esc(label)}</label><div class="row"><input id="${fieldId(path)}" type="${inputType}" data-bind="${esc(path)}" data-kind="${type}" value="${esc(v ?? '')}" autocomplete="off">${extra}</div>${hint ? `<div class="hint">${hint}</div>` : ''}</div>`;
}
function check(obj, path, label, hint = '') {
  return `<label class="check"><input type="checkbox" id="${fieldId(path)}" data-bind="${esc(path)}" data-kind="bool" ${getPath(obj, path) ? 'checked' : ''}>${esc(label)}</label>${hint ? `<div class="hint muted" style="margin:-4px 0 10px 30px;font-size:12.5px">${esc(hint)}</div>` : ''}`;
}
function select(obj, path, label, options, kind = 'text', hint = '') {
  const v = String(getPath(obj, path) ?? '');
  return `<div class="field"><label for="${fieldId(path)}">${esc(label)}</label><select id="${fieldId(path)}" data-bind="${esc(path)}" data-kind="${kind}">
    ${options.map(([k, l]) => `<option value="${esc(k)}" ${v === String(k) ? 'selected' : ''}>${esc(l)}</option>`).join('')}</select>${hint ? `<div class="hint">${esc(hint)}</div>` : ''}</div>`;
}
function readBinds(obj, root = document) {
  $$('[data-bind]', root).forEach((el) => {
    const k = el.dataset.kind;
    let v = el.value;
    if (k === 'bool') v = el.checked;
    else if (k === 'number') v = +el.value || 0;
    else if (k === 'list') v = list(el.value);
    else if (k === 'lower-list') v = list(el.value).map((x) => x.toLowerCase());
    else if (k !== 'password') v = el.value.trim();
    setPath(obj, el.dataset.bind, v);
  });
}

let edit = null; // settings being edited (all tabs)
let settingsTab = 'general';
const SETTINGS_TABS = () => [['general', t('General')], ['client', t('Torrent client')], ['library', t('Library')], ['recycle', t('Recycle bin')], ['lists', t('Lists')], ['quality', t('Quality')],
  ['subtitles', t('Subtitles')], ...(canPlay() ? [['player', t('Player')]] : []), ['data', t('Data and diagnostics')]];

async function viewSettings(v, tab) {
  setLoading(v);
  if (tab && SETTINGS_TABS().some(([k]) => k === tab)) settingsTab = tab;
  try {
    const [s, q] = await Promise.all([api('GET', '/settings'), state.qualities.length ? state.qualities : api('GET', '/qualities'), loadClients()]);
    state.settings = s;
    state.qualities = q;
  } catch (e) { v.innerHTML = `<div class="page"><p class="bad-text">${esc(e.message)}</p></div>`; return; }
  startEdit(state.settings);
  v.innerHTML = `<div class="page"><div class="page-head"><h1>${esc(t('Settings'))}</h1><div class="spacer"></div><button class="primary" data-act="save-settings">${esc(t('Save'))}</button></div>
    <div class="tabs" role="tablist">${SETTINGS_TABS().map(([k, l]) => `<button role="tab" class="tab ${k === settingsTab ? 'active' : ''}" aria-selected="${k === settingsTab}" data-act="set-tab" data-tab="${k}">${esc(l)}</button>`).join('')}</div>
    <div id="set-body" class="set-body"></div></div>`;
  drawSettingsTab();
}

// readTab copies the fields of the visible tab into the edited settings.
function readTab() {
  if (!edit || !$('#set-body')) return edit;
  readBinds(edit, $('#set-body'));
  if ($('#dc-form')) edit.downloadClient = readClientForm(dcEdit);
  readCrossSeed();
  if ($('#player-box')) readPlayerForm(plEdit);
  if ($('[data-q]')) {
    const allowed = $$('[data-q]').filter((e) => e.checked).map((e) => +e.dataset.q);
    const order = [...state.qualities].sort((a, b) => a.weight - b.weight).map((d) => d.quality.id);
    allowed.sort((a, b) => order.indexOf(a) - order.indexOf(b));
    edit.profile.allowed = allowed;
    if (!allowed.includes(edit.profile.cutoff) && allowed.length) edit.profile.cutoff = allowed[allowed.length - 1];
  }
  if ($('#l-maps')) {
    edit.pathMappings = $('#l-maps').value.split('\n').map((l) => l.split('=>').map((x) => x.trim())).filter((x) => x.length === 2 && x[0] && x[1]).map(([remote, local]) => ({ remote, local }));
  }
  if ($('#p-terms')) {
    edit.profile.preferred = $('#p-terms').value.split('\n').map((l) => l.split('=')).filter((x) => x[0].trim()).map(([term, sc]) => ({ term: term.trim(), score: parseInt(sc, 10) || 0 }));
  }
  return edit;
}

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

function drawSettingsTab() {
  const box = $('#set-body');
  if (!box) return;
  const s = edit;
  const p = s.profile || {};
  let html = '';
  switch (settingsTab) {
    case 'general':
      html = `${serverMode() ? '<div class="card" id="access-card"></div>' : ''}<div class="card"><h2>${esc(t('Interface'))}</h2>
        ${select(s, 'uiLanguage', t('Language of the interface'), UI_LANGUAGES)}
        </div>
        <div class="card"><h2>${esc(t('Film information'))}</h2>${keyProblem('general')}
        ${field(s, 'tmdbKey', t('TMDB key'), state.status?.tmdbBuiltin
    ? t('Optional: Cinearr provides its own key. If it ever stops working, enter yours here (API v3 key or v4 read access token, free on <a href="https://www.themoviedb.org/settings/api" target="_blank" rel="noopener">themoviedb.org</a>).')
    : t('API v3 key or v4 read access token, free on <a href="https://www.themoviedb.org/settings/api" target="_blank" rel="noopener">themoviedb.org</a>. TMDB also provides the IMDb IDs.'), 'password')}
        ${select(s, 'language', t('Language of the film pages'), LANGS)}
        </div>
        <div class="card"><h2>${esc(t('Proxy (VPN)'))}</h2><p class="card-sub">${esc(t('Routes searches through a proxy to reach sites blocked in your country. Most VPN services provide a SOCKS5 or HTTP proxy; the address, port and credentials are listed in your account area. Host names are resolved by the proxy. Leave empty if your VPN already covers the whole computer.'))}</p>
        ${select(s, 'proxy.type', t('Proxy'), [['', t('None (direct connection)')], ['socks5', 'SOCKS5'], ['http', 'HTTP / HTTPS']])}
        <div class="grid2">
          ${field(s, 'proxy.host', t('Address'), esc(t('E.g. nl.socks.example.com')))}
          ${field(s, 'proxy.port', t('Port'), esc(t('Often 1080 for SOCKS5')), 'number')}
          ${field(s, 'proxy.username', t('User name'), '')}
          ${field(s, 'proxy.password', t('Password'), '', 'password')}
        </div>
        ${check(s, 'proxy.indexers', t('Indexers: searches and .torrent files'), t('Individual sites can be excluded in their settings (Indexers page).'))}
        ${check(s, 'proxy.metadata', t('Also TMDB and the subtitle providers'))}
        ${check(s, 'proxy.torrents', t('Also the downloads of the integrated client'), t('Trackers and peers then go through the proxy (SOCKS5 recommended). If the proxy fails, transfers stop instead of bypassing it.'))}
        <div class="row"><button class="small" data-act="proxy-test">${esc(t('Test the proxy'))}</button><span id="proxy-test" class="muted"></span></div>
        <p class="hint muted" style="margin-top:10px">${esc(t('The proxy is only used by Cinearr itself. With an external torrent client, downloads are handled by that client: configure the VPN or proxy in the client to protect them as well.'))}</p>
        </div>
        <div class="card"><h2>${esc(t('Downloads'))}</h2>
        ${check(s, 'searchOnAdd', t('Search and download as soon as a film is added'), t('Off: the film is only added to the library; start the automatic or manual search from its page.'))}
        ${check(s, 'autoGrab', t('When a download fails, look for another release'))}
        </div>`;
      break;
    case 'client':
      html = `<div class="card"><h2>${esc(t('Torrent client'))}</h2><p class="card-sub">${esc(t('The software that downloads the torrents. Cinearr drives it through its web interface.'))}</p>
        <div id="dc-form">${clientForm(dcEdit, true)}</div></div>
        ${crossSeedCard()}`;
      break;
    case 'library':
      html = `<div class="card"><h2>${esc(t('Library'))}</h2>
        ${field(s, 'libraryPath', t('Films folder'), esc(t('Each film is stored in “Title (Year)”.')), 'text', `<button data-act="pick" data-target="${fieldId('libraryPath')}" aria-label="${esc(t('Browse'))}">${ICON.folder}</button>`)}
        ${field(s, 'seriesPath', t('Series folder'), esc(t('Each series is stored in “Title (Year)/Season 01”.')), 'text', `<button data-act="pick" data-target="${fieldId('seriesPath')}" aria-label="${esc(t('Browse'))}">${ICON.folder}</button>`)}
        <div class="callout">${esc(t('Cinearr scans these folders at each launch: films (in a “Title (Year)” folder or directly in the films folder) and series (one folder per series) added manually appear in the library. Changing a folder updates the library paths, but the files are not moved: move them yourself.'))}
          <div style="margin-top:10px"><button class="small" data-act="scan">${ICON.refresh}${esc(t('Update the library'))}</button></div></div>
        ${select(s, 'importMode', t('Import'), [['hardlink', t('Hard link (recommended: keeps seeding without using twice the space; copies across different disks)')], ['copy', t('Copy')], ['move', t('Move (stops seeding)')]])}
        ${check(s, 'removeAfterImport', t('Remove the torrent from the client once it has finished seeding'))}
        <div class="field"><label for="l-maps">${esc(t('Path mappings (torrent client on another machine)'))}</label>
          <textarea id="l-maps" placeholder="/downloads => D:\\Torrents">${esc((s.pathMappings || []).map((m) => `${m.remote} => ${m.local}`).join('\n'))}</textarea>
          <div class="hint">${esc(t('One mapping per line: path seen by the torrent client => local path.'))}</div></div></div>
        <div class="card"><h2>${esc(t('Import checks'))}</h2><p class="card-sub">${esc(t('For films and series. Executables, shortcuts and scripts (.exe, .bat, .lnk, .scr, .vbs…) are always refused.'))}</p>
        <div class="grid2">
          ${field(s, 'rejectedExtensions', t('Other refused file extensions'), esc(t('Comma separated, e.g. .url, .iso, .wmv: a download containing such a file is refused and its release blocklisted.')), 'lower-list')}
          ${field(s, 'minFreeSpaceMB', t('Free space to keep (MB)'), esc(t('A download or a copy into the films or series folder must leave this space free. 0 = only check that the file fits.')), 'number')}
        </div></div>`;
      break;
    case 'recycle':
      html = recycleTab(s);
      break;
    case 'lists':
      html = listsTab(s);
      break;
    case 'quality': {
      const quals = [...state.qualities].sort((a, b) => a.weight - b.weight);
      html = `<div class="card"><h2>${esc(t('Quality'))}</h2><p class="card-sub">${esc(t('Taken from Radarr’s quality profile: qualities are ordered from worst to best.'))}</p>
        <div class="row" style="flex-wrap:wrap;margin-bottom:14px"><span class="muted">${esc(t('Radarr profiles:'))}</span>
          ${Object.keys(RADARR_PROFILES).map((k) => `<span class="chip" data-act="preset" data-p="${esc(k)}">${esc(k)}</span>`).join('')}</div>
        <div class="qlist">${quals.map((d) => `<label class="check"><input type="checkbox" data-q="${d.quality.id}" ${(p.allowed || []).includes(d.quality.id) ? 'checked' : ''}>${esc(d.quality.name)}</label>`).join('')}</div>
        <div class="grid2" style="margin-top:14px">
          ${select(s, 'profile.cutoff', t('Target quality (no upgrade beyond)'), quals.map((d) => [d.quality.id, d.quality.name]), 'number')}
          ${field(s, 'profile.minSeeders', t('Minimum seeds'), '', 'number')}
          ${field(s, 'profile.maxSizeGB', t('Maximum size (GB, 0 = unlimited)'), '', 'number')}
          ${field(s, 'profile.preferredLanguages', t('Preferred languages'), esc(t('English names, in order: French, English…')), 'list')}
          ${field(s, 'profile.requiredLanguages', t('Required languages (empty = any)'), esc(t('E.g. French: refuses releases without a French track.')), 'list')}
          ${field(s, 'profile.multiCountsAs', t('A “MULTi” release contains'), esc(t('On French sites, MULTi = French + original.')), 'list')}
          ${field(s, 'profile.mustContain', t('Must contain (one of the terms)'), esc(t('Comma separated; /regex/ accepted.')), 'list')}
          ${field(s, 'profile.mustNotContain', t('Must not contain'), esc(t('E.g. HDCAM, TS, /\\bCAM\\b/')), 'list')}
        </div>
        <div class="field"><label for="p-terms">${esc(t('Preferred terms (one per line: term = points)'))}</label><textarea id="p-terms">${esc((p.preferred || []).map((x) => `${x.term} = ${x.score}`).join('\n'))}</textarea></div>
        ${check(s, 'profile.upgradesAllowed', t('Replace automatically with a better quality'))}
        ${check(s, 'profile.rejectHardcodedSubs', t('Refuse hardcoded subtitles'))}
        ${check(s, 'profile.antiFakeMinSize', t('Anti-fake: refuse releases abnormally small for their quality'))}</div>`;
      break;
    }
    case 'subtitles':
      html = `<div class="card"><h2>${esc(t('Subtitles'))}</h2><p class="card-sub">${esc(t('Search and score taken from Bazarr.'))}</p>
        ${check(s, 'subtitles.auto', t('Download automatically after the import'))}
        <div class="grid2">${field(s, 'subtitles.languages', t('Languages (ISO codes, in order)'), esc(t('E.g. en, fr')), 'lower-list')}
        ${field(s, 'subtitles.minPercent', t('Minimum score (%)'), esc(t('Below it, nothing is downloaded automatically.')), 'number')}</div>
        ${check(s, 'subtitles.hearingImpaired', t('Prefer subtitles for the deaf and hard of hearing'))}</div>
        <div class="card"><h2>${esc(t('Providers'))}</h2><p class="card-sub">${esc(t('The sites where subtitles are searched. Add the ones you want, with their account or key when they need one.'))}</p>${keyProblem('subtitles')}
        <div id="sub-providers"></div></div>`;
      break;
    case 'player':
      html = `<div class="card"><h2>${esc(t('Player'))}</h2><p class="card-sub">${esc(t('The software that opens your films. If it is not installed, Cinearr can download it for you.'))}</p>
        <div id="player-box"></div>
        <div class="grid2" style="margin-top:14px">${field(s, 'player.audioLang', t('Preferred audio languages'), esc(t('Comma-separated codes (eng,en,fre,fr). Applies to VLC and mpv; for MPC-HC, set this in its own options.')))}
        ${field(s, 'player.extraArgs', t('Extra player options'), esc(state.status?.playerFamily === 'cinearr' ? t('Added to the command line (advanced). Not used by the Cinearr player.') : t('Added to the command line (advanced).')))}</div>
        ${check(s, 'player.fullscreen', t('Open in full screen'))}${check(s, 'player.resume', t('Resume where I stopped'))}</div>`;
      break;
    case 'data':
      html = `<div class="card"><h2>${esc(t('Data and diagnostics'))}</h2><p class="muted">${te('Folder: {dir} (settings, library, definition cache, log).', { dir: state.status?.dataDir || '' })}</p>
        ${check(s, 'debug', t('Detailed log'), t('Records every request to the sites, TMDB, the torrent client and the subtitle providers (passwords and keys hidden). Enable it to analyse a problem.'))}
        <div class="row" style="flex-wrap:wrap;margin:6px 0 14px"><a class="btn" href="#/activity" data-act="show-log">${ICON.activity}${esc(t('Show the log'))}</a><button data-act="open-logs">${ICON.folder}${esc(t('Open the folder'))}</button>
          <a class="btn" href="/api/diagnostic" download>${ICON.downloads}${esc(t('Export a diagnostic'))}</a></div>
        <p class="muted" style="margin-bottom:0">${esc(t('This product uses the TMDB API but is not endorsed or certified by TMDB. Indexer definitions: Prowlarr project.'))}</p></div>
        <div class="card" id="version-card"><h2>${esc(t('Version'))}</h2>
        <div class="row" style="flex-wrap:wrap;margin-bottom:14px"><span>Cinearr ${esc(state.status?.version || '')}${state.status?.beta ? ' ' + esc(t('(beta)')) : ''}</span><button class="small" data-act="check-update">${ICON.refresh}${esc(t('Check for updates'))}</button><span id="update-result" class="muted"></span></div>
        ${channelBlock()}
        ${check(s, 'updateNotice', t('Tell me when a new version is available'), t('When Cinearr starts, it asks GitHub for the latest version and offers it in a small window at the bottom right.'))}</div>
        <div class="card danger-zone"><h2>${esc(t('Reset'))}</h2>
        <p class="muted">${esc(t('Erases all settings and clears the library lists, then restarts the setup wizard. No files are deleted: films and series in the folders you choose are added back.'))}</p>
        <button class="danger" data-act="reset-app">${ICON.refresh}${esc(t('Reset Cinearr'))}</button></div>`;
      break;
  }
  box.innerHTML = html;
  if (settingsTab === 'general' && serverMode()) drawAccess();
  if (settingsTab === 'player') drawPlayers();
  if (settingsTab === 'client') drawCrossSeed();
  if (settingsTab === 'subtitles') drawSubProviders();
  if (settingsTab === 'lists') drawImportLists();
  if (settingsTab === 'recycle') drawRecycle();
  if (settingsTab === 'data' && updateCheckPending) {
    // “Yes” in the update notice: the updates are checked for the user
    updateCheckPending = false;
    $('#version-card')?.scrollIntoView({ block: 'center' });
    actions['check-update']();
  }
}

async function saveSettings(quiet) {
  readTab();
  const before = state.settings?.uiLanguage || 'en';
  const beforePages = state.settings?.language;
  const crossSeedBefore = csOn();
  const saved = await api('PUT', '/settings', edit);
  state.settings = saved;
  startEdit(saved);
  if ((saved.uiLanguage || 'en') !== before) {
    await setLanguage(saved.uiLanguage);
    await refreshStatus();
    viewSettings($('#view'), settingsTab);
  } else if (!quiet) {
    drawSettingsTab();
  }
  if (crossSeedBefore && !csOn()) crossSeedTurnedOff();
  if (beforePages && saved.language !== beforePages && ((state.movies || []).length || (state.series || []).length)) {
    toast(t('The film and series pages of your library are being reloaded in the new language.'), 'ok');
  }
  refreshStatus();
}

// Radarr's default quality profiles (QualityProfileService.AddDefaultProfile).
const RADARR_PROFILES = {
  'Any': { cutoff: 20, ids: [24, 25, 26, 27, 28, 29, 1, 2, 23, 4, 9, 16, 8, 12, 5, 14, 3, 15, 18, 17, 20, 21, 6, 7, 19, 30, 31, 22] },
  'SD': { cutoff: 20, ids: [24, 25, 26, 27, 28, 29, 1, 2, 8, 12, 20, 21] },
  'HD-720p': { cutoff: 6, ids: [4, 5, 14, 6] },
  'HD-1080p': { cutoff: 7, ids: [9, 3, 15, 7, 30] },
  'Ultra-HD': { cutoff: 31, ids: [16, 18, 17, 19, 31] },
  'HD - 720p/1080p': { cutoff: 6, ids: [4, 9, 5, 14, 3, 15, 6, 7, 30] },
};

/* ----------------------------------------------------------- torrent client */
let CLIENTS = [];
let dcEdit = null; // client being edited (settings page or wizard draft)
let dcOthers = {}; // settings of the clients not selected, by kind (kept when switching)

// startEdit edits a copy of the settings s, every tab included.
function startEdit(s) {
  edit = JSON.parse(JSON.stringify(s));
  editClients(edit);
  plEdit = edit.player;
  subEdit = edit.subtitles;
}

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
    ${inputRow('dc-port', t('Listening port'), c.port || 51420, esc(t('Forward this port (TCP) on your router so more peers can connect to Cinearr. Not used when going through the proxy.')), 'number')}
    ${full ? inputRow('dc-down', t('Download limit (KiB/s)'), c.downLimit || 0, esc(t('0 = no limit.')), 'number') + inputRow('dc-up', t('Upload limit (KiB/s)'), c.upLimit || 0, esc(t('0 = no limit.')), 'number') : ''}
    ${full ? `<div class="field"><label>${esc(t('Seeding after the download'))}</label><div class="row"><input id="dc-ratio" type="number" step="0.1" value="${c.ratioLimit}" title="${esc(t('Ratio (-1 = unlimited)'))}"><input id="dc-time" type="number" value="${c.seedingTimeLimit}" title="${esc(t('Minutes (-1 = unlimited)'))}"></div>
      <div class="hint">${esc(t('Ratio and duration in minutes (-1 = unlimited). The finished torrents seed while the next one downloads.'))}</div></div>` : ''}</div>
    ${px ? checkRow('dc-proxy', t('Downloads through the proxy (VPN) of Settings › General'), !!px.torrents, px.type ? t('Other peers can then no longer connect to Cinearr, and UDP trackers are skipped.') : t('No proxy is set yet in Settings › General.')) : ''}
    ${checkRow('dc-seq', t('Sequential download (lets you start watching before the end)'), c.sequential)}
    <div class="row" style="margin-top:6px"><button data-act="test-client">${esc(t('Test'))}</button><span id="dc-res" class="muted"></span></div>`;
}

function inputRow(id, label, value, hint = '', type = 'text', extra = '') {
  return `<div class="field"><label for="${id}">${esc(label)}</label><div class="row"><input id="${id}" type="${type}" value="${esc(value ?? '')}" autocomplete="off">${extra}</div>${hint ? `<div class="hint">${hint}</div>` : ''}</div>`;
}
function checkRow(id, label, on, hint = '') {
  return `<label class="check"><input type="checkbox" id="${id}" ${on ? 'checked' : ''}>${esc(label)}</label>${hint ? `<div class="hint muted" style="margin:-4px 0 10px 30px;font-size:12.5px">${esc(hint)}</div>` : ''}`;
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

/* ------------------------------------------------------------------- player */
let plEdit = null; // player settings being edited
let playersInfo = null;
let playersTimer = null;

function readPlayerForm(p) {
  const el = $('#m-path');
  if (el) p.path = el.value.trim();
  return p;
}

async function drawPlayers() {
  const box = $('#player-box');
  if (!box) { clearTimeout(playersTimer); return; }
  readPlayerForm(plEdit);
  try {
    playersInfo = await api('GET', '/players?kind=' + encodeURIComponent(plEdit.kind || '') + '&path=' + encodeURIComponent(plEdit.path || ''));
  } catch (e) { box.innerHTML = `<p class="bad-text">${esc(e.message)}</p>`; return; }
  if (!$('#player-box')) return;
  const r = playersInfo;
  const kind = plEdit.kind || (plEdit.path ? 'custom' : '');
  const auto = !kind && r.active ? r.players.find((p) => p.path === r.active.path) : null;
  const card = (p) => {
    const sel = kind === p.id || (auto && auto.id === p.id);
    const ins = p.install || {};
    let status = p.path ? `<span class="tag g">${esc(t('Installed'))}</span>` : `<span class="tag">${esc(t('Not installed'))}</span>`;
    if (sel && !kind && p.id !== 'cinearr') status += ` <span class="tag q">${esc(cap(t('chosen automatically')))}</span>`;
    let action = '';
    if (ins.running) {
      const pc = ins.total > 0 ? Math.floor(ins.done * 100 / ins.total) : 0;
      action = `<div class="muted" style="font-size:12.5px">${esc(t(ins.step || ''))}${ins.total > 0 ? ' · ' + esc(t('{p} % of {size}', { p: pc, size: size(ins.total) })) : ''}</div><div class="progress" style="margin-top:6px"><i style="width:${pc}%"></i></div>`;
    } else if (!p.path && p.canInstall) {
      action = `<button class="${sel ? 'primary' : ''} small" data-act="player-install" data-id="${esc(p.id)}">${ICON.downloads}${esc(t('Install {name}', { name: p.name }))}</button>`;
    } else if (!p.path && p.hint) {
      action = `<div class="muted mono" style="font-size:12px">${esc(p.hint)}</div>`;
    }
    if (ins.error && !ins.running) action += `<div class="bad-text" style="font-size:12.5px;margin-top:6px">${esc(ins.error)}</div>`;
    return `<div class="pcard ${sel ? 'active' : ''}" data-act="player-pick" data-id="${esc(p.id)}" role="radio" aria-checked="${!!sel}" tabindex="0">
      <div class="row"><b>${esc(p.name)}</b><span class="spacer"></span>${status}</div>
      <div class="muted pdesc">${esc(t(p.desc))}</div>
      ${p.path ? `<div class="mono ppath" title="${esc(p.path)}">${esc(p.path)}</div>` : ''}${action}</div>`;
  };
  const custom = kind === 'custom';
  const installing = r.players.find((p) => p.install && p.install.running);
  box.innerHTML = `<div class="pcards" role="radiogroup" aria-label="${esc(t('Player'))}">${r.players.map(card).join('')}
    <div class="pcard ${custom ? 'active' : ''}" data-act="player-pick" data-id="custom" role="radio" aria-checked="${custom}" tabindex="0">
      <div class="row"><b>${esc(t('Other player'))}</b><span class="spacer"></span>${custom && r.customFound ? `<span class="tag g">${esc(t('Found'))}</span>` : ''}</div>
      <div class="muted pdesc">${esc(t('Choose any program; it receives the path of the film.'))}</div>
      ${custom ? `<div class="row" style="margin-top:8px"><input id="m-path" value="${esc(plEdit.path || '')}" placeholder="${esc(t('Path of the program'))}"><button data-act="pick-file" data-target="m-path" aria-label="${esc(t('Browse'))}">${ICON.folder}</button></div>` : ''}</div></div>
    <div id="player-res" style="margin-top:10px">${installing ? `<span class="muted"><span class="spinner"></span> ${esc(t('Installing {name}…', { name: installing.name }))}</span>` :
      r.error ? `<span class="${kind ? 'bad-text' : 'warn-text'}">${esc(r.error)}</span>` : `<span class="ok-text">✓ ${esc(t('Films will open with {path}', { path: r.active.path }))}</span>`}</div>`;
  clearTimeout(playersTimer);
  if (installing) playersTimer = setTimeout(drawPlayers, 700);
}

async function installPlayer(id) {
  try {
    await api('POST', `/players/${encodeURIComponent(id)}/install`);
    plEdit.kind = id;
    if (state.settings?.player) state.settings.player.kind = id; // the server chooses it once installed
    drawPlayers();
    const wait = async () => {
      const r = await api('GET', '/players').catch(() => null);
      const p = r && r.players.find((x) => x.id === id);
      if (!p) return;
      if (p.install.running) { setTimeout(wait, 1000); return; }
      if (p.install.error) toast(p.install.error, 'bad');
      else { toast(t('{name} is installed', { name: p.name }), 'ok'); refreshStatus(); }
    };
    setTimeout(wait, 1000);
  } catch (e) { fail(e); }
}

/* ------------------------------------------------------- subtitle providers */
let SUBCAT = null; // catalog of providers
let subEdit = null; // subtitle settings being edited (settings or wizard draft)

async function loadSubCatalog() {
  if (!SUBCAT || SUBCAT.lang !== LANG) {
    SUBCAT = { lang: LANG, list: await api('GET', '/subtitles/providers') };
  }
  return SUBCAT.list;
}
const subInfo = (id) => (SUBCAT?.list || []).find((p) => p.id === id);
// providerScope tells whether a provider has films, series or both.
function providerScope(p) {
  const label = p.films && p.series ? t('Films and series') : p.series ? t('Series only') : t('Films only');
  return `<span class="tag ${p.series ? 'g' : ''}">${esc(label)}</span>`;
}
function subNeeds(p) {
  const req = (p.fields || []).filter((f) => f.required);
  if (!req.length) return (p.fields || []).length ? t('Account optional') : t('No account needed');
  return req.some((f) => f.type === 'password' && /key/i.test(f.key)) ? t('API key required') : t('Account required');
}

async function drawSubProviders() {
  const box = $('#sub-providers');
  if (!box) return;
  try { await loadSubCatalog(); } catch (e) { box.innerHTML = `<p class="bad-text">${esc(e.message)}</p>`; return; }
  const list = subEdit.providers || [];
  const paused = state.view === 'setup' ? {} : (await sourceStatus()).subtitles || {};
  box.innerHTML = `${list.length ? `<div class="list">${list.map((c, i) => {
    const p = subInfo(c.id) || { name: c.id, description: '' };
    const own = p.multiple && c.settings?.name;
    // OpenSubtitles.com without a key of the user's own uses the one of Cinearr
    const builtin = c.id === 'opensubtitles' && state.status?.openSubtitlesBuiltin && !(c.settings?.apiKey || '').trim();
    return `<div class="item">
      <input type="checkbox" data-act="sub-toggle" data-i="${i}" ${c.enabled ? 'checked' : ''} title="${esc(t('Enabled'))}">
      <div class="grow"><div class="name">${esc(own ? c.settings.name : p.name)} ${providerScope(p)}${builtin ? ` <span class="tag g">${esc(cap(t('key provided by Cinearr')))}</span>` : ''}</div>
        <div class="det" title="${esc(p.description || '')}">${esc(builtin ? t('Edit it to enter your own key or your account.') : own ? (p.link ? c.settings.url : p.name) : p.description || '')}</div></div>
      ${pauseBadge(paused[own ? c.settings.name : p.name], 'subtitles', own ? c.settings.name : p.name)}
      <span id="sub-test-${i}" class="muted"></span>
      ${p.link ? '' : `<button class="small" data-act="sub-test" data-i="${i}">${esc(t('Test'))}</button>`}
      ${(p.fields || []).length ? `<button class="small" data-act="sub-edit" data-i="${i}">${esc(t('Edit'))}</button>` : ''}
      <button class="small ghost danger" data-act="sub-del" data-i="${i}" aria-label="${esc(t('Delete'))}">${ICON.trash}</button></div>`;
  }).join('')}</div>` : `<div class="callout warn">${esc(t('No provider yet: subtitles cannot be searched until you add one.'))}</div>`}
    <div class="row" style="margin-top:12px"><button class="primary" data-act="sub-add">${ICON.plus}${esc(t('Add a provider'))}</button></div>`;
}

async function persistSubtitles(msg) {
  if (state.view === 'setup') { drawSubProviders(); return; }
  try { await saveSettings(true); drawSubProviders(); if (msg) toast(msg, 'ok'); } catch (e) { fail(e); }
}

async function subAddModal() {
  await loadSubCatalog();
  const used = new Set((subEdit.providers || []).map((c) => c.id));
  const avail = SUBCAT.list.filter((p) => p.multiple || !used.has(p.id));
  const m = modal({ title: t('Add a subtitle provider'), wide: true,
    body: avail.length ? `<div class="pcards">${avail.map((p) => `<div class="pcard" data-pick-sub="${esc(p.id)}" tabindex="0" role="button">
      <div class="row"><b>${esc(p.name)}</b><span class="spacer"></span>${p.multiple ? '' : `<span class="tag ${(p.fields || []).some((f) => f.required) ? '' : 'g'}">${esc(subNeeds(p))}</span>`}</div>
      <div class="muted pdesc">${esc(p.description)}</div>
      <div class="muted" style="font-size:12px">${providerScope(p)}${p.multiple ? '' : ` ${esc(p.languages && p.languages.length ? t('Languages: {list}', { list: p.languages.join(', ').toUpperCase() }) : t('Many languages'))} · <span class="mono">${esc((p.url || '').replace(/^https?:\/\//, ''))}</span>`}</div></div>`).join('')}</div>` :
      `<p class="muted">${esc(t('Every available provider is already added.'))}</p>` });
  m.body.addEventListener('click', (e) => {
    const el = e.target.closest('[data-pick-sub]');
    if (!el) return;
    m.close();
    const p = subInfo(el.dataset.pickSub);
    const cfg = { id: p.id, enabled: true, settings: {} };
    if (!(p.fields || []).length) {
      subEdit.providers = [...(subEdit.providers || []), cfg];
      persistSubtitles(t('{name} added', { name: p.name }));
    } else subConfigModal(cfg, -1);
  });
  m.body.addEventListener('keydown', (e) => { if ((e.key === 'Enter' || e.key === ' ') && e.target.matches('[data-pick-sub]')) { e.preventDefault(); e.target.click(); } });
}

function subConfigModal(cfg, index) {
  const p = subInfo(cfg.id);
  const st = cfg.settings || {};
  const fields = (p.fields || []).map((f) => f.type === 'checkbox' ?
    `<label class="check"><input type="checkbox" data-sf="${esc(f.key)}" ${st[f.key] === 'true' ? 'checked' : ''}>${esc(f.label)}</label>${f.hint ? `<div class="hint muted" style="margin:-4px 0 10px 30px">${esc(f.hint)}</div>` : ''}` :
    `<div class="field"><label>${esc(f.label)}${f.required ? ' *' : ''}</label><input data-sf="${esc(f.key)}" type="${f.type === 'password' ? 'password' : 'text'}" value="${esc(st[f.key] || '')}" autocomplete="off">${f.hint ? `<div class="hint">${esc(f.hint)}</div>` : ''}</div>`).join('');
  const m = modal({ title: p.name,
    body: `<p class="muted" style="margin-top:0">${esc(p.description)}</p>
      ${p.signUp ? `<p><a href="${esc(p.signUp)}" target="_blank" rel="noopener">${esc(t('Create the account or the key on {site}', { site: p.signUp.replace(/^https?:\/\//, '').split('/')[0] }))}</a></p>` : ''}
      ${fields}`,
    footer: `<span id="sub-cfg-res" class="muted spacer"></span>${p.link ? '' : `<button data-test>${esc(t('Test'))}</button>`}<button class="primary" data-save>${esc(index < 0 ? t('Add') : t('Save'))}</button>` });
  const read = () => {
    const out = { ...cfg, settings: {} };
    $$('[data-sf]', m.body).forEach((el) => { out.settings[el.dataset.sf] = el.type === 'checkbox' ? String(el.checked) : el.value.trim(); });
    return out;
  };
  const res = $('#sub-cfg-res', m.el);
  if (!p.link) m.el.querySelector('[data-test]').onclick = (e) => testInto(res, e.currentTarget, async () => cap((await api('POST', '/subtitles/test', read())).message));
  m.el.querySelector('[data-save]').onclick = () => {
    const c = read();
    const missing = (p.fields || []).filter((f) => f.required && !c.settings[f.key]);
    if (missing.length) { res.innerHTML = `<span class="bad-text">${esc(t('Required: {list}', { list: missing.map((f) => f.label).join(', ') }))}</span>`; return; }
    const listp = [...(subEdit.providers || [])];
    if (index < 0) listp.push(c); else listp[index] = c;
    subEdit.providers = listp;
    m.close();
    const label = (p.multiple && c.settings.name) || p.name;
    persistSubtitles(index < 0 ? t('{name} added', { name: label }) : t('{name} saved', { name: label }));
  };
}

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
  'reset-app': () => resetModal(),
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
  'proxy-test': async () => {
    const out = $('#proxy-test');
    readTab();
    out.innerHTML = '<span class="spinner"></span>';
    try {
      const r = await api('POST', '/proxy/test', edit.proxy || {});
      const where = (x) => `${x.ip}${x.country ? ' (' + x.country + ')' : ''}`;
      out.innerHTML = r.same
        ? `<span class="warn-text">${esc(t('The proxy answers but the sites still see your own address {ip}', { ip: where(r.through) }))}</span>`
        : `<span class="ok-text">✓ ${esc(t('The sites see {ip}', { ip: where(r.through) }))}${r.direct?.ip ? ' · ' + esc(t('without the proxy: {ip}', { ip: where(r.direct) })) : ''}</span>`;
    } catch (e) { out.innerHTML = `<span class="bad-text">${esc(e.message)}</span>`; }
  },
  'show-log': () => { activityTab = 'log'; if (location.hash === '#/activity') viewActivity($('#view')); else location.hash = '#/activity'; },
  'set-tab': (el) => {
    readTab();
    settingsTab = el.dataset.tab;
    $$('.tabs .tab').forEach((b) => { const on = b === el; b.classList.toggle('active', on); b.setAttribute('aria-selected', on); });
    history.replaceState(null, '', '#/settings/' + settingsTab);
    routeHash = location.hash;
    drawSettingsTab();
  },
  preset: (el) => {
    const p = RADARR_PROFILES[el.dataset.p];
    $$('[data-q]').forEach((c) => { c.checked = p.ids.includes(+c.dataset.q); });
    $('#' + fieldId('profile.cutoff')).value = String(p.cutoff);
    toast(t('Profile “{name}” applied: remember to save', { name: el.dataset.p }));
  },
  'save-settings': async (el) => {
    el.disabled = true;
    try { await saveSettings(false); hideUnsaved(); toast(t('Settings saved'), 'ok'); } catch (e) { fail(e); }
    el.disabled = false;
  },
  'test-client': async () => {
    const res = $('#dc-res');
    res.innerHTML = '<span class="spinner"></span>';
    let body;
    if (state.view === 'setup') { saveStep(); body = draft; } else body = readTab();
    try { const r = await api('POST', '/settings/test-client', body); res.innerHTML = `<span class="ok-text">✓ ${esc(r.name)} ${esc(r.version)}</span>${r.warning ? ` <span class="warn-text">${esc(r.warning)}</span>` : ''}`; }
    catch (e) { res.innerHTML = `<span class="bad-text">${esc(e.message)}</span>`; }
  },
  'dc-kind': (el) => switchClient(el.dataset.kind),
  'player-pick': (el, e) => {
    if (e.target.closest('button, input')) return;
    readPlayerForm(plEdit);
    plEdit.kind = el.dataset.id;
    // the Cinearr player is the automatic choice where it is installed: kept
    // as such, an older version falls back on a player it knows
    if (plEdit.kind === 'cinearr') { plEdit.kind = ''; plEdit.path = ''; }
    drawPlayers();
  },
  'player-install': (el) => installPlayer(el.dataset.id),
  'sub-add': () => subAddModal(),
  'sub-edit': (el) => { const i = +el.dataset.i; subConfigModal(JSON.parse(JSON.stringify(subEdit.providers[i])), i); },
  'sub-del': async (el) => {
    const i = +el.dataset.i;
    const p = subInfo(subEdit.providers[i].id);
    if (!(await confirmBox(t('Remove the provider'), te('{name} will no longer be queried.', { name: p?.name || '' }), t('Remove')))) return;
    subEdit.providers = subEdit.providers.filter((_, j) => j !== i);
    persistSubtitles(t('{name} removed', { name: p?.name || '' }));
  },
  'sub-toggle': (el) => { subEdit.providers[+el.dataset.i].enabled = el.checked; persistSubtitles(); },
  'sub-test': async (el) => {
    const i = +el.dataset.i;
    const out = $('#sub-test-' + i);
    out.innerHTML = '<span class="spinner"></span>';
    try { const r = await api('POST', '/subtitles/test', subEdit.providers[i]); out.innerHTML = `<span class="ok-text">✓ ${esc(cap(r.message))}</span>`; }
    catch (e) { out.innerHTML = `<span class="bad-text">${esc(e.message)}</span>`; }
  },
  'pick-file': async (el) => { const p = await pick(false, t('Choose the player')); if (p) { $('#' + el.dataset.target).value = p; drawPlayers(); } },
});
