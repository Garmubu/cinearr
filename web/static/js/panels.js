'use strict';
/* Shared by films and series: cast and crew, subtitles, cancel and delete windows. */

// peopleRow shows actors or crew members with their photo (initials when
// TMDB has none).
function peopleRow(list) {
  return `<div class="people">${list.map((p) => {
    const initials = (p.name || '?').split(/\s+/).map((w) => w[0]).slice(0, 2).join('').toUpperCase();
    return `<div class="person"><div class="ph">${p.profile_path ? `<img loading="lazy" src="${esc(IMG(p.profile_path, 'w185'))}" alt="">` : `<span>${esc(initials)}</span>`}</div>
      <b title="${esc(p.name)}">${esc(p.name)}</b><span class="muted" title="${esc(p.role || '')}">${esc(p.role || '')}</span></div>`;
  }).join('')}</div>`;
}

// CREW_JOBS are the crew members shown, in this order.
const CREW_JOBS = ['Director', 'Screenplay', 'Writer', 'Novel', 'Story', 'Teleplay', 'Creator', 'Director of Photography', 'Original Music Composer', 'Producer'];
const JOB = () => ({ Director: t('Director'), Screenplay: t('Screenplay'), Writer: t('Writer'), Novel: t('Novel'), Story: t('Story'), Teleplay: t('Teleplay'),
  Creator: t('Creator'), 'Director of Photography': t('Cinematography'), 'Original Music Composer': t('Music'), Producer: t('Producer') });

// creditsHTML returns the cast and crew rows of TMDB credits.
function creditsHTML(credits, maxCast) {
  if (!credits) return '';
  const seen = new Set();
  const cast = [...(credits.cast || []), ...(credits.guest_stars || [])].filter((p) => !seen.has(p.id) && seen.add(p.id))
    .slice(0, maxCast).map((p) => ({ ...p, role: p.character }));
  const crew = [];
  const byPerson = new Map();
  (credits.crew || []).filter((p) => CREW_JOBS.includes(p.job)).sort((a, b) => CREW_JOBS.indexOf(a.job) - CREW_JOBS.indexOf(b.job)).forEach((p) => {
    const job = JOB()[p.job] || p.job;
    if (byPerson.has(p.id)) { const x = byPerson.get(p.id); if (!x.role.includes(job)) x.role += ', ' + job; return; }
    const x = { ...p, role: job };
    byPerson.set(p.id, x);
    crew.push(x);
  });
  return `${cast.length ? `<h3>${esc(t('Cast'))}</h3>${peopleRow(cast)}` : ''}${crew.length ? `<h3>${esc(t('Crew'))}</h3>${peopleRow(crew.slice(0, 12))}` : ''}`;
}

const episodeOpen = new Set(); // unfolded episodes "season:episode"
const episodeInfo = {}; // "series:season:episode" -> { credits, links }

// episodePanel is the unfolded part of an episode: overview, playback,
// subtitles (search, sites, file) and cast.
function episodePanel(s, e) {
  const key = `${s.tmdbId}:${e.season}:${e.number}`;
  const info = episodeInfo[key];
  if (!info) {
    episodeInfo[key] = { loading: true };
    api('GET', `/series/${s.tmdbId}/episode?season=${e.season}&episode=${e.number}`)
      .then((x) => { episodeInfo[key] = x; seriesView?.draw(); })
      .catch((err) => { episodeInfo[key] = { creditsError: err.message }; seriesView?.draw(); });
  }
  const attrs = `data-season="${e.season}" data-episode="${e.number}"`;
  const subPath = `/series/${s.tmdbId}/subtitles?season=${e.season}&episode=${e.number}`;
  const subs = e.subtitles || [];
  return `<div class="ep-detail">
    <div class="ep-main">
      ${e.overview ? `<p class="ep-full">${esc(e.overview)}</p>` : ''}
      ${e.file ? `<div class="row wrap"><button class="primary big" data-act="ep-play" ${attrs}>${ICON.play}${esc(t('Play'))}</button>${subtitlePick(`ep-sub-${e.season}-${e.number}`, subs)}
        <span class="tag q">${esc(e.file.qualityName)}</span><span class="muted">${size(e.file.size)}</span></div>
        <div class="rel-title muted" style="margin-top:6px">${esc(e.file.releaseTitle || '')}</div>` : `<p class="muted">${esc(t('Not downloaded yet: tick it and start a search, or use the manual search.'))}</p>`}
      <h3>${esc(t('Subtitles'))}</h3>
      ${subs.length ? `<div class="list">${subs.map((x) => `<div class="row"><span class="tag l">${esc(x.language.toUpperCase())}</span>${x.hi ? `<span class="tag">${esc(t('HI'))}</span>` : ''}
        <span class="muted grow">${esc(x.provider === 'manual' ? cap(t('added from a file')) : x.provider)}${x.score ? ` · ${x.score} %` : ''}</span></div>`).join('')}</div>` :
        `<p class="muted">${esc(e.file ? t('No subtitles yet.') : t('Subtitles can be added once the episode is downloaded.'))}</p>`}
      ${e.file ? `<div class="row wrap" style="margin-top:10px"><button data-act="ep-subs" ${attrs}>${ICON.sub}${esc(t('Search subtitles'))}</button>
        <button data-act="sub-import" data-path="${esc(subPath)}">${ICON.plus}${esc(t('Add a subtitle file'))}</button>
        ${(info?.links || []).filter((l) => safeUrl(l.url)).map((l) => `<a class="btn" href="${esc(safeUrl(l.url))}" target="_blank" rel="noopener">${ICON.globe}${esc(t('Search on {site}', { site: l.name }))}</a>`).join('')}</div>` : ''}
    </div>
    <div class="ep-people">${!info || info.loading ? `<div class="loading"><span class="spinner"></span>${esc(t('Loading the cast…'))}</div>` :
      info.credits ? (creditsHTML(info.credits, 12) || `<p class="muted">${esc(t('No cast listed for this episode.'))}</p>`) : `<p class="muted">${esc(info.creditsError || '')}</p>`}</div>
  </div>`;
}

const SUB_LANGS = ['en', 'fr', 'es', 'it', 'de', 'pt', 'pt-br', 'nl', 'ar', 'ru', 'pl', 'tr', 'ja', 'ko', 'zh'];

// importSubtitleModal adds a subtitle file downloaded from any site to a
// film or an episode (path: its subtitle search path).
function importSubtitleModal(path) {
  const mine = (state.settings?.subtitles?.languages || []).map((x) => x.toLowerCase());
  const langs = [...new Set([...mine, ...SUB_LANGS])];
  const m = modal({ title: t('Add a subtitle file'),
    body: `<p class="muted" style="margin-top:0">${esc(t('A subtitle downloaded from any site (.srt, .ass, .ssa, .vtt, .sub, or a .zip containing one): it is saved next to the video and the player loads it.'))}</p>
      <div class="field"><label for="imp-lang">${esc(t('Language'))}</label><select id="imp-lang">${langs.map((l) => `<option value="${esc(l)}">${esc(l.toUpperCase())}</option>`).join('')}</select></div>
      <div class="field"><label for="imp-file">${esc(t('File'))}</label><input type="file" id="imp-file" accept=".srt,.ass,.ssa,.vtt,.sub,.zip"></div>
      <span id="imp-res"></span>`,
    footer: `<button data-no>${esc(t('Cancel'))}</button><button class="primary" data-yes>${esc(t('Add'))}</button>` });
  m.el.querySelector('[data-no]').onclick = m.close;
  m.el.querySelector('[data-yes]').onclick = async (ev) => {
    const file = $('#imp-file', m.el).files[0];
    const res = $('#imp-res', m.el);
    if (!file) { res.innerHTML = `<span class="bad-text">${esc(t('Choose a file'))}</span>`; return; }
    const btn = ev.currentTarget;
    btn.disabled = true;
    const [base, query] = path.split('?');
    const q = new URLSearchParams(query || '');
    q.set('lang', $('#imp-lang', m.el).value);
    q.set('name', file.name);
    try {
      const r = await fetch('/api' + base + '/import?' + q.toString(), { method: 'POST', headers: { 'Content-Type': 'application/octet-stream', 'X-Cinearr': '1' }, body: await file.arrayBuffer() });
      const j = await r.json().catch(() => ({}));
      if (!r.ok) throw new Error(j.error || r.statusText);
      m.close();
      $('#modal-root').innerHTML = '';
      toast(t('Subtitles added'), 'ok');
      subtitlesChanged();
    } catch (err) { res.innerHTML = `<span class="bad-text">${esc(err.message)}</span>`; btn.disabled = false; }
  };
}

// needSeriesFolder asks for the series folder the first time episodes are
// downloaded, when it was not chosen in the setup.
function needSeriesFolder() {
  if (!state.status || state.status.seriesPath) return Promise.resolve(true);
  return new Promise((resolve) => {
    const m = modal({ title: t('Where to store the series?'),
      body: `<p class="muted" style="margin-top:0">${esc(t('Choose the folder where the episodes will be stored (each series in “Title (Year)/Season 01”). You can change it later in Settings › Library.'))}</p>
        <div class="field"><label for="sf-path">${esc(t('Series folder'))}</label><div class="row"><input id="sf-path" class="grow" autocomplete="off">
        <button data-act="pick" data-target="sf-path" aria-label="${esc(t('Browse'))}">${ICON.folder}</button></div></div><span id="sf-res"></span>`,
      footer: `<button data-no>${esc(t('Cancel'))}</button><button class="primary" data-yes>${esc(t('Save and continue'))}</button>`,
      onClose: () => resolve(false) });
    m.el.querySelector('[data-no]').onclick = m.close;
    m.el.querySelector('[data-yes]').onclick = async () => {
      const path = $('#sf-path', m.el).value.trim();
      if (!path) { $('#sf-res', m.el).innerHTML = `<span class="bad-text">${esc(t('Choose a folder'))}</span>`; return; }
      try {
        const cur = await api('GET', '/settings');
        cur.seriesPath = path;
        state.settings = await api('PUT', '/settings', cur);
        await refreshStatus();
        resolve(true);
        m.close();
      } catch (err) { $('#sf-res', m.el).innerHTML = `<span class="bad-text">${esc(err.message)}</span>`; }
    };
  });
}

// deleteModal removes a film or a series from the library, with its files
// when the box is ticked.
function deleteModal(title, name, filesLabel, path, done, back, after) {
  const days = state.settings?.recycleDays || 0;
  const binNote = filesLabel ? `<div class="hint muted" style="margin:-4px 0 0 30px;font-size:12.5px">${esc(days > 0
    ? plural(days, 'The files go to the recycle bin of the library folder for {n} day.', 'The files go to the recycle bin of the library folder for {n} days.')
    : t('The files are deleted for good (recycle bin disabled in Settings › Library).'))}</div>` : '';
  const md = modal({ title, body: `<p>${te('Remove {title} from the library?', { title: name || '' })}</p>${filesLabel ? `<label class="check"><input type="checkbox" id="del-files">${esc(filesLabel)}</label>${binNote}` : ''}`,
    footer: `<button data-no>${esc(t('Cancel'))}</button><button class="primary" data-yes>${esc(t('Delete'))}</button>` });
  md.el.querySelector('[data-no]').onclick = md.close;
  md.el.querySelector('[data-yes]').onclick = async () => {
    const files = $('#del-files')?.checked ? 1 : 0;
    try { await api('DELETE', `${path}?files=${files}`); md.close(); toast(done); if (after) after(); await refreshStatus(); location.hash = back; } catch (e) { fail(e); }
  };
}

function resetModal() {
  const md = modal({ title: t('Reset Cinearr'),
    body: `<p>${esc(t('Cinearr returns to its first launch and the setup wizard starts again.'))}</p>
      <p class="muted">${esc(t('Erased: the settings (TMDB key, torrent client, folders, indexers, subtitle providers, player, language), the lists of films and series of the library, the history and the blocklist.'))}</p>
      <p class="ok-text">${esc(t('Kept: every file on disk. The films and series of the folders you choose in the wizard are added to the library again.'))}</p>
      <label class="check"><input type="checkbox" id="reset-players">${esc(t('Also delete the players downloaded by Cinearr'))}</label>`,
    footer: `<button data-no>${esc(t('Cancel'))}</button><button class="danger" data-yes>${esc(t('Reset'))}</button>` });
  md.el.querySelector('[data-no]').onclick = md.close;
  md.el.querySelector('[data-yes]').onclick = async (e) => {
    e.currentTarget.disabled = true;
    try {
      await api('POST', '/reset', { players: !!$('#reset-players')?.checked });
      try { localStorage.removeItem('cinearr.setupStep'); localStorage.removeItem('cinearr.lang'); } catch (x) { /* ignore */ }
      location.hash = '#/setup';
      location.reload();
    } catch (x) { fail(x); e.currentTarget.disabled = false; }
  };
}

Object.assign(actions, {
  'sub-import': (el) => importSubtitleModal(el.dataset.path),
  'sub-dl': async (el) => {
    el.disabled = true;
    try { await api('POST', el.dataset.path, lastSubs[+el.dataset.i]); toast(t('Subtitles saved'), 'ok'); el.innerHTML = '✓'; subtitlesChanged(); }
    catch (e) { fail(e); el.disabled = false; }
  },
});
