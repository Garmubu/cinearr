'use strict';
/* First launch wizard. */

// The motto of the author, shown on the welcome screen: kept in French in
// every language of the interface (also on the first page of the Windows
// installer, packaging/windows/cinearr.iss).
const MOTTO = '«\u00a0Pour que la culture soit accessible au plus grand nombre\u00a0»';
let setupStep = (() => { try { return +localStorage.getItem('cinearr.setupStep') || 0; } catch (e) { return 0; } })();
function rememberStep() { try { localStorage.setItem('cinearr.setupStep', String(setupStep)); } catch (e) { /* ignore */ } }
let draft = null;
// The TMDB step is only shown when Cinearr was built without its own TMDB
// key; otherwise a key of the user's own goes in Settings › General.
const SETUP_STEPS = () => ['welcome', ...(state.status?.tmdbBuiltin ? [] : ['tmdb']), 'client', 'library', ...(state.status?.canInstallPlayers === false ? [] : ['player']), 'indexers', 'subtitles'];

async function viewSetup(v) {
  if (!draft) draft = await api('GET', '/settings');
  await loadClients();
  const s = draft;
  editClients(s);
  plEdit = s.player;
  subEdit = s.subtitles;
  const steps = SETUP_STEPS();
  if (setupStep >= steps.length) setupStep = 0;
  const step = steps[setupStep];
  let body = '';
  switch (step) {
    case 'welcome':
      body = `<div class="choice lang-choice" role="radiogroup" aria-label="Language">${UI_LANGUAGES.map(([c, n]) => `<button type="button" role="radio" aria-checked="${c === LANG}" class="choice-item ${c === LANG ? 'active' : ''}" data-act="pick-lang" data-lang="${c}">${ICON.globe}${esc(n)}</button>`).join('')}</div>
        <h1>${esc(t('Welcome to Cinearr'))}</h1>
        <p class="motto" lang="fr">${esc(MOTTO)}</p>
        <p class="lead">${esc(t('Cinearr finds films and series on your sites, sends them to your torrent client, adds them to your library with subtitles and plays them in your video player.'))}</p>
        <div class="callout">${esc(t('A few minutes of setup:'))}<ol>${state.status?.tmdbBuiltin ? '' : `<li>${esc(t('a free TMDB key (film information)'))}</li>`}<li>${esc(t('your torrent client (qBittorrent, Transmission, Deluge, µTorrent or the integrated client)'))}</li><li>${esc(t('the folders of your films and series'))}</li><li>${esc(t('the video player'))}</li><li>${esc(t('your sites (indexers)'))}</li><li>${esc(t('the subtitle providers (optional)'))}</li></ol></div>`;
      break;
    case 'tmdb':
      body = `<h1>${esc(t('Film database'))}</h1><p class="lead">${esc(t('TMDB provides the details, posters and IMDb ID of each film, used to find the right releases.'))}</p>
        ${state.status?.tmdbBuiltin ? `<div class="callout">${esc(t('Cinearr includes its own TMDB key, so you can continue without entering one. If it stops working, Cinearr will notify you and you can enter your own free key:'))}` : '<div class="callout">'}<ol><li>${t('Create an account on <a href="https://www.themoviedb.org/signup" target="_blank" rel="noopener">themoviedb.org</a>')}</li>
        <li>${esc(t('Settings › API › request a “Developer” key (personal use)'))}</li><li>${esc(t('Copy the “API Key” or the “API Read Access Token”'))}</li></ol></div>
        ${field(s, 'tmdbKey', state.status?.tmdbBuiltin ? t('Your TMDB key (optional)') : t('TMDB key'), '', 'password')}
        ${select(s, 'language', t('Language of the film pages'), LANGS)}
        <div class="row"><button data-act="w-test-tmdb">${esc(t('Check'))}</button><span id="w-res"></span></div>`;
      break;
    case 'client':
      body = `<h1>${esc(t('Torrent client'))}</h1><p class="lead">${esc(t('Choose the software that downloads your torrents: Cinearr drives it through its web interface.'))}</p>
        <div id="dc-form">${clientForm(dcEdit, false)}</div>`;
      break;
    case 'library':
      body = `<h1>${esc(t('Your library'))}</h1><p class="lead">${esc(t('The folders where finished films and series are stored.'))}</p>
        ${field(s, 'libraryPath', t('Films folder'), esc(t('Ideally on the same disk as the downloads of the torrent client (instant import with a hard link).')), 'text', `<button data-act="pick" data-target="${fieldId('libraryPath')}">${ICON.folder}${esc(t('Browse'))}</button>`)}
        ${field(s, 'seriesPath', t('Series folder'), esc(t('Optional now: needed before downloading episodes.')), 'text', `<button data-act="pick" data-target="${fieldId('seriesPath')}">${ICON.folder}${esc(t('Browse'))}</button>`)}`;
      break;
    case 'player':
      body = `<h1>${esc(t('Video player'))}</h1><p class="lead">${esc(t('Choose the player used to open your films. If it is not installed, Cinearr can download a portable version into its data folder, without changing the rest of the system.'))}</p>
        <div id="player-box"><div class="loading"><span class="spinner"></span>${esc(t('Looking for installed players…'))}</div></div>`;
      break;
    case 'indexers':
      body = `<h1>${esc(t('Your sites'))}</h1><p class="lead">${esc(t('Indexers are the sites where films are searched for. Hundreds of definitions for public and private sites are available from the Prowlarr project.'))}</p>
        <div id="idx"></div><div class="row" style="margin-top:12px"><button class="primary" data-act="add-indexer">${ICON.plus}${esc(t('Add an indexer'))}</button></div>`;
      break;
    case 'subtitles':
      body = `<h1>${esc(t('Subtitles (optional)'))}</h1><p class="lead">${esc(t('Subtitles are searched automatically after each import, with Bazarr’s score. Choose the sites to use.'))}</p>
        ${field(s, 'subtitles.languages', t('Languages'), esc(t('ISO codes in order of preference: en, fr')), 'lower-list')}
        <div id="sub-providers"></div>`;
      break;
  }
  v.innerHTML = `<div class="setup"><div class="row"><img src="icon.svg" alt="" width="40"><b style="font-size:20px">Cinearr</b><span class="spacer"></span><span class="muted">${esc(t('Step {n} / {total}', { n: setupStep + 1, total: steps.length }))}</span></div>
    <div class="steps">${steps.map((_, i) => `<i class="${i <= setupStep ? 'done' : ''}"></i>`).join('')}</div>
    <div class="card" style="padding:28px" id="setup-body">${body}</div>
    <div class="row" style="margin-top:18px">${setupStep ? `<button data-act="w-prev">${esc(t('Back'))}</button>` : ''}<span class="spacer"></span>
      <button class="primary big" data-act="w-next">${esc(setupStep === steps.length - 1 ? t('Finish') : t('Continue'))}</button></div></div>`;
  if (step === 'player') drawPlayers();
  if (step === 'indexers') drawIndexers();
  if (step === 'subtitles') drawSubProviders();
}

function saveStep() {
  const body = $('#setup-body');
  if (!body || !draft) return;
  readBinds(draft, body);
  if ($('#dc-form')) readClientForm(draft.downloadClient);
  if ($('#player-box')) readPlayerForm(draft.player);
}

// pickLanguage switches the interface language at the first launch and
// adapts the defaults (film pages, preferred releases, subtitles, audio).
async function pickLanguage(code) {
  await setLanguage(code);
  draft.uiLanguage = code;
  try {
    const d = await api('GET', '/defaults?lang=' + code);
    draft.language = d.language;
    draft.profile = d.profile;
    draft.subtitles.languages = d.subtitleLanguages;
    draft.player.audioLang = d.audioLang;
  } catch (e) { /* keep the current values */ }
  SUBCAT = null;
  renderNav();
  viewSetup($('#view'));
}

async function setupNext() {
  saveStep();
  const steps = SETUP_STEPS();
  const step = steps[setupStep];
  if (step === 'tmdb' && !draft.tmdbKey && !state.status?.tmdbBuiltin) return toast(t('The TMDB key is needed to search films'), 'bad');
  if (step === 'library' && !draft.libraryPath) return toast(t('Choose a folder for your films'), 'bad');
  if (step === 'player' && playersInfo && playersInfo.error) toast(t('No player ready: you can install one later in Settings › Player'));
  if (!draft.uiLanguage) draft.uiLanguage = LANG;
  try {
    const cur = await api('GET', '/settings');
    draft.indexers = cur.indexers;
    if (setupStep === steps.length - 1) {
      draft.setupDone = true;
      await api('PUT', '/settings', draft);
      draft = null;
      setupStep = 0;
      rememberStep();
      await refreshStatus();
      toast(t('Setup complete. Enjoy your film!'), 'ok');
      location.hash = '#/discover';
      return;
    }
    await api('PUT', '/settings', draft);
    setupStep++;
    rememberStep();
    viewSetup($('#view'));
  } catch (e) { fail(e); }
}

Object.assign(actions, {
  'pick-lang': (el) => pickLanguage(el.dataset.lang),
  'w-next': () => setupNext(),
  'w-prev': () => { saveStep(); setupStep = Math.max(0, setupStep - 1); rememberStep(); viewSetup($('#view')); },
  'w-test-tmdb': async () => {
    const res = $('#w-res');
    res.innerHTML = '<span class="spinner"></span>';
    try {
      const r = await api('POST', '/settings/test-tmdb', { key: $('#' + fieldId('tmdbKey')).value.trim(), language: $('#' + fieldId('language')).value });
      res.innerHTML = `<span class="ok-text">✓ ${esc(r.builtin ? t('The key provided with Cinearr works') : t('Valid key'))}</span>`;
    }
    catch (e) { res.innerHTML = `<span class="bad-text">${esc(e.message)}</span>`; }
  },
});
