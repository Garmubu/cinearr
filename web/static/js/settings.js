'use strict';
/* Settings: the page, its tabs General, Library, Quality and Data. The
   other tabs have a file of their own (settings-client.js, crossseed.js,
   settings-subtitles.js, settings-player.js, lists.js, recycle.js). */

// languages of the film pages (TMDB)
const LANGS = [['en-US', 'English (US)'], ['en-GB', 'English (UK)'], ['fr-FR', 'Français'], ['fr-CA', 'Français (Canada)'], ['es-ES', 'Español (España)'], ['es-MX', 'Español (México)'],
  ['it-IT', 'Italiano'], ['de-DE', 'Deutsch'], ['pt-BR', 'Português (Brasil)'], ['pt-PT', 'Português (Portugal)'], ['nl-NL', 'Nederlands'], ['pl-PL', 'Polski'], ['ru-RU', 'Русский'], ['ar-SA', 'العربية'], ['ja-JP', '日本語']];

let edit = null; // settings being edited (all tabs)
let settingsTab = 'general';
const SETTINGS_TABS = () => [['general', t('General')], ['client', t('Torrent client')], ['library', t('Library')], ['recycle', t('Recycle bin')], ['lists', t('Lists')], ['quality', t('Quality')],
  ['subtitles', t('Subtitles')], ['player', t('Player')], ['data', t('Data and diagnostics')]];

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
  if (!edit.includeAdult) delete edit.includeAdult; // absent when it is off: not a change
  if (!edit.player.cast) delete edit.player.cast;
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

// The tabs: their content, and what is read once it is shown. Those of the
// other files are named after them (clientTab in settings-client.js…).
function drawSettingsTab() {
  const box = $('#set-body');
  if (!box) return;
  const content = { general: generalTab, client: clientTab, library: libraryTab, recycle: recycleTab, lists: listsTab, quality: qualityTab, subtitles: subtitlesTab, player: playerTab, data: dataTab };
  const then = { general: drawAccess, client: drawCrossSeed, recycle: drawRecycle, lists: drawImportLists, quality: watchVersion, subtitles: drawSubProviders, player: drawPlayers, data: checkPendingUpdate };
  box.innerHTML = content[settingsTab](edit);
  then[settingsTab]?.();
}

// generalTab: language, film information, proxy, downloads.
function generalTab(s) {
  return `${serverMode() ? '<div class="card" id="access-card"></div>' : ''}<div class="card"><h2>${esc(t('Interface'))}</h2>
    ${select(s, 'uiLanguage', t('Language of the interface'), UI_LANGUAGES)}
    </div>
    <div class="card"><h2>${esc(t('Film information'))}</h2>${keyProblem('general')}
    ${field(s, 'tmdbKey', t('TMDB key'), state.status?.tmdbBuiltin
      ? t('Optional: Cinearr provides its own key. If it ever stops working, enter yours here (API v3 key or v4 read access token, free on <a href="https://www.themoviedb.org/settings/api" target="_blank" rel="noopener">themoviedb.org</a>).')
      : t('API v3 key or v4 read access token, free on <a href="https://www.themoviedb.org/settings/api" target="_blank" rel="noopener">themoviedb.org</a>. TMDB also provides the IMDb IDs.'), 'password')}
    ${select(s, 'language', t('Language of the film pages'), LANGS)}
    ${check(s, 'includeAdult', t('Show adult content'))}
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
}

// libraryTab: folders, import and its checks.
function libraryTab(s) {
  return `<div class="card"><h2>${esc(t('Library'))}</h2>
    ${field(s, 'libraryPath', t('Films folder'), esc(t('Each film is stored in “Title (Year)”.')), 'text', `<button data-act="pick" data-target="${fieldId('libraryPath')}" aria-label="${esc(t('Browse'))}">${ICON.folder}</button>`)}
    ${field(s, 'seriesPath', t('Series folder'), esc(t('Each series is stored in “Title (Year)/Season 01”.')), 'text', `<button data-act="pick" data-target="${fieldId('seriesPath')}" aria-label="${esc(t('Browse'))}">${ICON.folder}</button>`)}
    <div class="callout">${esc(t('Cinearr scans these folders at each launch and watches them while it runs: films (in a “Title (Year)” folder or directly in the films folder) and series (one folder per series) added manually appear in the library. Changing a folder updates the library paths, but the files are not moved: move them yourself afterwards.'))}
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
}

// qualityTab: the quality profile.
function qualityTab(s) {
  const p = s.profile || {};
  const quals = [...state.qualities].sort((a, b) => a.weight - b.weight);
  return `<div class="card"><h2>${esc(t('Quality'))}</h2><p class="card-sub">${esc(t('Taken from Radarr’s quality profile: qualities are ordered from worst to best.'))}</p>
    <div class="row" style="flex-wrap:wrap;margin-bottom:14px"><span class="muted">${esc(t('Radarr profiles:'))}</span>
      ${Object.keys(RADARR_PROFILES).map((k) => `<span class="chip" data-act="preset" data-p="${esc(k)}">${esc(k)}</span>`).join('')}</div>
    <div class="qlist">${quals.map((d) => `<label class="check"><input type="checkbox" data-q="${d.quality.id}" ${(p.allowed || []).includes(d.quality.id) ? 'checked' : ''}>${esc(d.quality.name)}</label>`).join('')}</div>
    <div class="grid2" style="margin-top:14px">
      ${select(s, 'profile.cutoff', t('Target quality (no upgrade beyond)'), quals.map((d) => [d.quality.id, d.quality.name]), 'number')}
      ${field(s, 'profile.minSeeders', t('Minimum seeds'), '', 'number')}
      ${field(s, 'profile.maxSizeGB', t('Maximum size (GB, 0 = unlimited)'), '', 'number')}
      <div class="field"><label for="version-pick">${esc(t('Preferred version'))}</label><select id="version-pick"></select>
        <div class="hint">${esc(t('Fills in the preferred languages, the content of a MULTi release and the preferred terms below.'))}</div></div>
      ${field(s, 'profile.preferredLanguages', t('Preferred languages'), esc(t('English names, in order: French, English…')), 'list')}
      ${field(s, 'profile.requiredLanguages', t('Required languages (empty = any)'), esc(t('E.g. French: refuses releases without a French track.')), 'list')}
      ${field(s, 'profile.multiCountsAs', t('A “MULTi” release contains'), esc(t('On French sites, MULTi = French + original.')), 'list')}
      ${field(s, 'profile.mustContain', t('Must contain (one of the terms)'), esc(t('Comma separated; /regex/ accepted.')), 'list')}
      ${field(s, 'profile.mustNotContain', t('Must not contain'), esc(t('E.g. HDCAM, TS, /\\bCAM\\b/')), 'list')}
    </div>
    <div class="field"><label for="p-terms">${esc(t('Preferred terms (one per line: term = points)'))}</label><textarea id="p-terms">${esc(termLines(p))}</textarea></div>
    ${check(s, 'profile.upgradesAllowed', t('Replace automatically with a better quality'))}
    ${check(s, 'profile.rejectHardcodedSubs', t('Refuse hardcoded subtitles'))}
    ${check(s, 'profile.antiFakeMinSize', t('Anti-fake: refuse releases abnormally small for their quality'))}</div>`;
}

// ---- preferred version
// The choice at the top of the languages is not a setting: it fills in the fields
// of the profile, and shows what they say.
const FRENCH_TERMS = { vff: ['VFF', 5], multi: ['MULTi', 10] }; // of the French profile (decision.DefaultProfile)
const RELEASE_LANGS = { English: 'en', French: 'fr', Spanish: 'es', Italian: 'it', German: 'de', Portuguese: 'pt', 'Portuguese (Brazil)': 'pt-BR',
  Dutch: 'nl', Polish: 'pl', Russian: 'ru', Arabic: 'ar', Japanese: 'ja', Korean: 'ko', Chinese: 'zh', Turkish: 'tr' };

// profileLanguage is the language of the profile, as the releases name it: the
// first one it prefers, else the one a MULTi release is said to contain.
function profileLanguage(p) {
  return [...(p.preferredLanguages || []), ...(p.multiCountsAs || [])].find((l) => l.toLowerCase() !== 'original')
    || Object.keys(RELEASE_LANGS).find((l) => RELEASE_LANGS[l].toLowerCase() === LANG) || 'English';
}

// versionOf tells which version the profile prefers: 'original', a language, or
// '' when it is set otherwise.
function versionOf(p) {
  const wanted = p.preferredLanguages || [];
  const multi = (p.multiCountsAs || []).map((l) => l.toLowerCase());
  const points = (k) => (p.preferred || []).filter((x) => x.term.toLowerCase() === k).reduce((n, x) => n + x.score, 0);
  if (wanted.length !== 1 || !multi.includes('original') || !multi.includes(profileLanguage(p).toLowerCase())) return '';
  const original = wanted[0].toLowerCase() === 'original';
  const french = wanted[0] === 'French';
  if (!Object.entries(FRENCH_TERMS).every(([k, [, n]]) => points(k) === (french ? n : 0))) return '';
  return original ? 'original' : wanted[0];
}

// setVersion fills in the profile; the other terms of the user stay.
function setVersion(p, version) {
  const language = profileLanguage(p);
  p.multiCountsAs = [language, 'Original', ...(p.multiCountsAs || []).filter((l) => ![language.toLowerCase(), 'original'].includes(l.toLowerCase()))];
  p.preferredLanguages = [version === 'original' ? 'Original' : version];
  p.preferred = (p.preferred || []).filter((x) => !FRENCH_TERMS[x.term.toLowerCase()]);
  if (version === 'French') p.preferred.unshift(...Object.values(FRENCH_TERMS).map(([term, score]) => ({ term, score })));
}

function drawVersion() {
  const el = $('#version-pick');
  if (!el) return;
  const p = readTab().profile;
  const language = profileLanguage(p);
  const name = RELEASE_LANGS[language] ? new Intl.DisplayNames([LOCALES[LANG] || LANG], { type: 'language' }).of(RELEASE_LANGS[language]) : language;
  const now = versionOf(p);
  el.innerHTML = [['original', t('Original version')], [language, t('Version in {language}', { language: name })], ...(now ? [] : [['', t('Custom')]])]
    .map(([k, l]) => `<option value="${esc(k)}" ${k === now ? 'selected' : ''}>${esc(l)}</option>`).join('');
}

function watchVersion() {
  drawVersion();
  $('#version-pick').addEventListener('change', (e) => {
    const p = readTab().profile;
    setVersion(p, e.target.value);
    $('#' + fieldId('profile.preferredLanguages')).value = p.preferredLanguages.join(', ');
    $('#' + fieldId('profile.multiCountsAs')).value = p.multiCountsAs.join(', ');
    $('#p-terms').value = termLines(p);
    drawVersion();
  });
  // the fields changed by hand
  ['#' + fieldId('profile.preferredLanguages'), '#' + fieldId('profile.multiCountsAs'), '#p-terms'].forEach((f) => $(f).addEventListener('input', drawVersion));
}

const termLines = (p) => (p.preferred || []).map((x) => `${x.term} = ${x.score}`).join('\n');

// dataTab: log, version and reset.
function dataTab(s) {
  return `<div class="card"><h2>${esc(t('Data and diagnostics'))}</h2><p class="muted">${te('Folder: {dir} (settings, library, definition cache, log).', { dir: state.status?.dataDir || '' })}</p>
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

// startEdit edits a copy of the settings s, every tab included.
function startEdit(s) {
  edit = JSON.parse(JSON.stringify(s));
  editClients(edit);
  plEdit = edit.player;
  subEdit = edit.subtitles;
}

Object.assign(actions, {
  'reset-app': () => resetModal(),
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
});
