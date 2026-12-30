'use strict';
/* Page of a film: releases, download, playback and subtitles. */

function viewMovie(v, id) {
  id = +id;
  let extra = null;
  const draw = () => {
    const m = state.movies.find((x) => x.tmdbId === id);
    if (!m) { paint(v, `<div class="page"><div class="empty"><h2>${esc(t('Film not found'))}</h2><p><a href="#/library">${esc(t('Back to the library'))}</a></p></div></div>`); return; }
    const busy = state.status?.busy?.[id];
    const d = m.download;
    const p = d ? Math.floor((d.progress || 0) * 100) : 0;
    const director = extra ? (extra.credits?.crew || []).filter((c) => c.job === 'Director').map((c) => c.name).join(', ') : '';
    const cast = extra ? (extra.credits?.cast || []).slice(0, 10) : [];
    const trailer = extra ? (extra.videos?.results || []).find((x) => x.site === 'YouTube' && x.type === 'Trailer') : null;
    const sideDownload = d ? `<div class="card"><h2>${esc(t('Downloading'))}</h2>
        <div class="row" style="justify-content:space-between;margin-bottom:8px"><b>${p} %</b><span class="muted">${esc(DL_STATE()[d.state] || d.state || '')}</span></div>
        <div class="progress"><i style="width:${p}%"></i></div>
        <dl class="kv" style="margin-top:14px"><dt>${esc(t('Speed'))}</dt><dd>${speed(d.dlSpeed)}</dd><dt>${esc(t('Remaining'))}</dt><dd>${eta(d.eta)}</dd>
          <dt>${esc(t('Seeds'))}</dt><dd>${d.seeds ?? '—'}</dd><dt>${esc(t('Size'))}</dt><dd>${size(d.size)}</dd><dt>${esc(t('Quality'))}</dt><dd>${esc(d.qualityName)}</dd>
          <dt>${esc(t('Indexer'))}</dt><dd>${esc(d.indexer)}</dd><dt>${esc(t('Checked'))}</dt><dd>${d.checked ? `<span class="ok-text">${esc(cap(t('safe content')))}</span>` : `<span class="warn-text">${esc(cap(t('waiting for metadata')))}</span>`}</dd></dl>
        <div class="rel-title muted" style="margin-top:12px">${esc(d.releaseTitle)}</div>
        <div class="row" style="margin-top:14px;flex-wrap:wrap">
          ${p > 3 && d.checked && !d.archived && canPlay() ? `<button data-act="play-live">${ICON.play}${esc(t('Play while downloading'))}</button>` : ''}
          <button class="danger" data-act="cancel">${ICON.x}${esc(t('Cancel'))}</button></div></div>` : '';
    const shareable = csOn() && m.file?.torrentHash && !m.file.archived; // the files of the library are those of the torrent
    const sideFile = m.file ? `<div class="card"><h2>${esc(t('File'))}</h2>
        <dl class="kv"><dt>${esc(t('Quality'))}</dt><dd><span class="tag q">${esc(m.file.qualityName)}</span>${hdrTags(m.file.hdr)}</dd><dt>${esc(t('Size'))}</dt><dd>${size(m.file.size)}</dd>
        ${m.file.releaseGroup ? `<dt>${esc(t('Group'))}</dt><dd>${esc(m.file.releaseGroup)}</dd>` : ''}
        ${(m.file.languages || []).length ? `<dt>${esc(t('Languages'))}</dt><dd>${m.file.languages.map((l) => `<span class="tag l">${esc(l)}</span>`).join('')}</dd>` : ''}
        <dt>${esc(t('Imported'))}</dt><dd>${date(m.file.imported)}</dd><dt>${esc(t('Path'))}</dt><dd class="mono">${esc(m.file.path)}</dd></dl>
        ${shareable ? crossSeedBox('movie-' + id) : ''}
        <div class="row" style="margin-top:14px;flex-wrap:wrap"><button data-act="open-folder">${ICON.folder}${esc(t('Open the folder'))}</button>
          ${shareable ? `<button data-act="cs-search" data-movie="${id}">${ICON.refresh}${esc(t('Find where to share'))}</button>` : ''}</div></div>
      <div class="card"><h2>${esc(t('Subtitles'))}</h2>
        ${(m.subtitles || []).length || (m.file.embedded || []).length ? subtitleRows(m.subtitles, m.file.embedded) :
          `<p class="muted">${esc(t('No subtitles yet.'))}</p>`}
        <div style="margin-top:12px"><button data-act="subs">${ICON.sub}${esc(t('Search subtitles'))}</button></div></div>` : '';
    paint(v, `
      <div class="hero"><div class="backdrop" style="background-image:url('${esc(IMG(m.backdropPath, 'w1280'))}')"></div>
        <div class="inner"><div class="pimg">${posterImg(m.posterPath, m.title, 'w500')}</div>
          <div style="flex:1;min-width:0">
            ${statusBadge(m)}
            <h1 style="margin-top:10px">${esc(m.title)} <span class="muted" style="font-weight:400">(${m.year || '?'})</span></h1>
            <div class="meta">${m.watched ? `<span class="ok-text" title="${esc(date(m.watched))}">✓ ${esc(t('Watched'))}</span>` : ''}${m.runtime ? `<span>${m.runtime} min</span>` : ''}${(m.genres || []).length ? `<span>${esc(m.genres.join(', '))}</span>` : ''}
              ${m.rating ? `<span>★ <b>${m.rating.toFixed(1)}</b></span>` : ''}${m.imdbId ? `<span class="mono">${esc(m.imdbId)}</span>` : ''}
              ${m.originalTitle && m.originalTitle !== m.title ? `<span>${esc(t('Original title:'))} <b>${esc(m.originalTitle)}</b></span>` : ''}</div>
            <div class="overview">${esc(m.overview || '')}</div>
            ${m.statusMessage ? `<div class="callout warn" style="max-width:760px">${esc(cap(m.statusMessage))}</div>` : ''}
            <div class="actions">
              ${m.file && canPlay() ? `<button class="primary big" data-act="play">${ICON.play}${esc(t('Play'))}</button>${subtitlePick('play-sub', m.subtitles, m.file.embedded)}` : ''}
              ${m.file && !canPlay() ? fileLink(`/api/movies/${m.tmdbId}/file`, true) : ''}
              ${m.file ? castButton('cast') : ''}
              <button class="${m.file || d ? '' : 'primary'}" data-act="autosearch" ${busy ? 'disabled' : ''}>${busy ? `<span class="spinner"></span>${esc(t('Searching…'))}` : ICON.bolt + esc(m.file ? t('Search for a better release') : t('Automatic search'))}</button>
              <button data-act="manual">${ICON.list}${esc(t('Manual search'))}</button>
              <button data-act="watched">${ICON.check}${esc(m.watched ? t('Mark as not watched') : t('Mark as watched'))}</button>
              ${trailer ? `<a class="btn" href="https://www.youtube.com/watch?v=${esc(trailer.key)}" target="_blank" rel="noopener">${ICON.play}${esc(t('Trailer'))}</a>` : ''}
              <button class="ghost" data-act="refresh-movie" title="${esc(t('Refresh the information'))}">${ICON.refresh}</button>
              <button class="ghost danger" data-act="delete-movie" title="${esc(t('Delete'))}">${ICON.trash}</button>
            </div></div></div></div>
      <div class="movie-body">
        <div>
          ${extra && (cast.length || director) ? `<div class="card credits"><h2>${esc(t('Cast and crew'))}</h2>${creditsHTML(extra.credits, 20)}</div>` : ''}
          <div class="card"><h2>${esc(t('History'))}</h2><div id="movie-history" class="muted" data-keep="movie-history-${id}">${esc(t('Loading…'))}</div></div>
        </div>
        <div>${sideDownload}${sideFile}${!d && !m.file ? `<div class="card"><h2>${esc(t('Not downloaded yet'))}</h2><p class="muted">${te('Automatic search queries your indexers, discards suspicious releases and sends the best one to {client}. Manual search shows every result so you can choose.', { client: clientName() })}</p>
          <div class="row" style="flex-wrap:wrap"><button class="primary" data-act="autosearch" ${busy ? 'disabled' : ''}>${ICON.bolt}${esc(t('Automatic search'))}</button><button data-act="manual">${ICON.list}${esc(t('Manual search'))}</button></div></div>` : ''}</div>
      </div>`);
    loadHistory('movie-history', (e) => e.tmdbId === id);
    if (csOn() && m.file?.torrentHash) loadCrossSeeds('movie-' + id, 'movie=' + id);
  };
  state.refresh = draw;
  draw();
  api('GET', '/tmdb/' + id).then((x) => { extra = x; if (state.view === 'movie') draw(); }).catch(() => {});
  // subtitle files added or deleted by hand next to the video
  api('POST', `/movies/${id}/subtitles/sync`).then((r) => { if (r.changed) reloadMovie(id); }).catch(() => {});
}

// langName is the name of a language code in the interface language.
let langNames = null;
function langName(code) {
  if (!code || code === 'und') return t('Unknown language');
  try {
    if (langNames?.lang !== LANG) langNames = { lang: LANG, names: new Intl.DisplayNames([LOCALES[LANG] || LANG], { type: 'language' }) };
    const n = langNames.names.of(code);
    if (n && n.toLowerCase() !== code.toLowerCase()) return cap(n);
  } catch { /* a code the browser does not know */ }
  return code.toUpperCase();
}

// langTag is the short tag of a language ("FR", "?" when unknown), its
// name as tooltip.
function langTag(code) {
  return `<span class="tag l" title="${esc(langName(code))}">${esc(!code || code === 'und' ? '?' : code.toUpperCase())}</span>`;
}

// subSource tells where a subtitle file comes from.
function subSource(x) {
  if (x.provider === 'manual') return t('added from a file');
  if (x.provider === 'release') return t('from the release');
  return x.provider || '';
}

// delayTag shows the delay set on a subtitle in the Cinearr player.
function delayTag(seconds) {
  if (!seconds) return '';
  const n = Math.abs(seconds).toLocaleString(LOCALES[LANG], { minimumFractionDigits: 1, maximumFractionDigits: 2 });
  return `<span class="tag" title="${esc(t('Delay set in the Cinearr player'))}">${esc(`${seconds < 0 ? '−' : '+'}${n} ${t('s')}`)}</span>`;
}

// subtitleRows lists the subtitle files of a film or an episode, then the
// subtitle tracks inside its video.
function subtitleRows(subs, embedded) {
  const flags = (x) => `${x.hi ? `<span class="tag">${esc(t('HI'))}</span>` : ''}${x.forced ? `<span class="tag">${esc(cap(t('forced')))}</span>` : ''}${delayTag(x.delay?.seconds)}`;
  return `<div class="list">${(subs || []).map((x) => `<div class="row">${langTag(x.language)}${flags(x)}
      <span class="muted grow">${esc(cap(subSource(x)))}${x.score ? ` · ${x.score} %` : ''}</span></div>`).join('')}
    ${(embedded || []).map((x) => `<div class="row">${langTag(x.language)}${flags(x)}
      <span class="muted grow">${esc(cap(t('in the video')))}${x.name ? ` · ${esc(x.name)}` : ''}</span></div>`).join('')}</div>`;
}

// subtitlePick is the list of the subtitles of a film or an episode (files,
// then the tracks inside the video), to choose the one active at the launch
// (or none). It is only shown with the players that honour the choice (VLC,
// mpv, MPC-HC; MPC-HC cannot be given a track inside the video). It starts
// on the first file in the preferred languages, else on a full track inside
// the video in those languages.
const SUB_PLAYERS = ['cinearr', 'vlc', 'mpv', 'mpc-hc'];
function subtitlePick(id, subs, embedded) {
  const family = state.status?.playerFamily;
  subs = subs || [];
  const tracks = family === 'mpc-hc' ? [] : (embedded || []);
  if (!(subs.length || tracks.length) || !SUB_PLAYERS.includes(family)) return '';
  const prefs = (state.settings?.subtitles?.languages || []).map((l) => l.toLowerCase());
  let def = '';
  for (const l of prefs) {
    const i = subs.findIndex((x) => (x.language || '').toLowerCase() === l);
    if (i >= 0) { def = String(i); break; }
    const j = tracks.findIndex((x) => x.language === l && !x.forced);
    if (j >= 0) { def = 'e' + j; break; }
  }
  if (!def) def = subs.length ? '0' : 'none';
  const label = (x, where) => [langName(x.language), x.hi ? t('HI') : '', x.forced ? t('forced') : '', where].filter(Boolean).join(' · ');
  const opt = (value, text) => `<option value="${value}" ${value === def ? 'selected' : ''}>${esc(text)}</option>`;
  return `<select id="${esc(id)}" class="sub-pick" title="${esc(t('Subtitles at launch'))}" aria-label="${esc(t('Subtitles at launch'))}">
    ${subs.map((x, i) => opt(String(i), label(x, subSource(x)))).join('')}
    ${tracks.map((x, i) => opt('e' + i, label(x, [t('in the video'), x.name].filter(Boolean).join(' · ')))).join('')}
    ${opt('none', t('No subtitles'))}</select>`;
}

// startPlayer plays a film or an episode; when the Cinearr player does not
// start, another installed player is offered.
async function startPlayer(path, started) {
  try {
    const r = await api('POST', path);
    if (r?.failed) {
      if (!await confirmBox(t('Player'), esc(r.failed), t('Open with {name}', { name: r.otherName }))) return;
      await api('POST', path + '&player=' + encodeURIComponent(r.other));
    }
    toast(started);
  } catch (e) { fail(e); }
}

// subQuery is the choice of a subtitle list for the play request
// ("sub=…", or "" when the list is not shown).
function subQuery(id) {
  const el = document.getElementById(id);
  return el ? 'sub=' + encodeURIComponent(el.value) : '';
}

// loadHistory shows the last events of a film or a series. The pages are
// redrawn every few seconds: the history is fetched at most every 10 s.
let historyCache = { at: 0, list: [] };
async function loadHistory(boxId, keep) {
  try {
    if (Date.now() - historyCache.at > 10000) historyCache = { at: Date.now(), list: await api('GET', '/history') };
    const h = historyCache.list.filter(keep).slice(0, 15);
    const box = document.getElementById(boxId);
    if (!box) return;
    box.innerHTML = h.length ? h.map((e) => `<div style="padding:5px 0;border-bottom:1px solid #1f2430">${kindTag(e.kind)}
      <span style="color:var(--text)">${esc(e.message)}</span> <span class="muted">· ${date(e.date)}</span></div>`).join('') : esc(t('No event.'));
  } catch (e) { /* ignore */ }
}

// scoreDetail explains the score of a release (tooltip of the Score column).
function scoreDetail(d) {
  const p = d.scoreParts || {};
  const parts = [t('quality {n}', { n: p.quality || 0 }), t('revision {n}', { n: p.revision || 0 }), t('languages {n}', { n: p.languages || 0 }),
    t('preferred terms {n}', { n: p.terms || 0 }), t('seeds {n}', { n: p.seeds || 0 })];
  if (p.freeleech) parts.push(t('freeleech {n}', { n: p.freeleech }));
  return cap(parts.join(' + ') + ' = ' + (d.score || 0));
}


let lastSubs = [];
async function subtitleSearch(id) { return subtitleModal(`/movies/${id}/subtitles`, t('Subtitles')); }

// subtitleExtras offers the sites added by the user and the import of a
// file, under the results of a subtitle search.
function subtitleExtras(path, links) {
  return `<div class="sub-extra">
    ${links.length ? `<div class="row wrap"><span class="muted">${esc(t('Your sites:'))}</span>${links.filter((l) => safeUrl(l.url)).map((l) => `<a class="btn small" href="${esc(safeUrl(l.url))}" target="_blank" rel="noopener">${ICON.globe}${esc(t('Search on {site}', { site: l.name }))}</a>`).join('')}</div>` : ''}
    <div class="row wrap"><span class="muted">${esc(t('Found it elsewhere?'))}</span><button class="small" data-act="sub-import" data-path="${esc(path)}">${ICON.plus}${esc(t('Add a subtitle file'))}</button></div>
  </div>`;
}

async function subtitleModal(path, title) {
  const m = modal({ title, body: `<div class="loading"><span class="spinner"></span>${esc(t('Searching subtitles…'))}</div>`, wide: true });
  try {
    const r = await api('GET', path);
    lastSubs = r.candidates || [];
    const links = r.links || [];
    m.body.innerHTML = `${(r.errors || []).map((e) => `<div class="callout warn">${esc(cap(e))}</div>`).join('')}
      ${lastSubs.length ? `<div class="scroll"><table><thead><tr><th>${esc(t('Language'))}</th><th>Release</th><th>Score</th><th>${esc(t('Matches'))}</th><th>${esc(t('Source'))}</th><th></th></tr></thead><tbody>
      ${lastSubs.map((c, i) => `<tr><td><span class="tag l">${esc((c.language || '?').toUpperCase())}</span>${c.hi ? `<span class="tag">${esc(t('HI'))}</span>` : ''}${c.forced ? `<span class="tag">${esc(cap(t('forced')))}</span>` : ''}</td>
        <td class="rel-title">${esc(c.release)}</td><td><b class="${c.percent >= 80 ? 'ok-text' : c.percent >= 50 ? 'warn-text' : 'bad-text'}">${c.percent} %</b></td>
        <td>${c.hashMatch ? '<span class="tag g">hash</span>' : ''}${(c.matches || []).filter((x) => x !== 'hash').map((x) => `<span class="tag">${esc(x)}</span>`).join('')}</td>
        <td>${esc(c.provider)}<div class="muted" style="font-size:12px">${c.downloads ? esc(plural(c.downloads, '{n} download', '{n} downloads')) : ''}</div></td>
        <td><button class="small primary" data-act="sub-dl" data-i="${i}" data-path="${esc(path)}" aria-label="${esc(t('Download'))}">${ICON.downloads}</button></td></tr>`).join('')}</tbody></table></div>` :
        `<div class="empty"><h2>${esc(t('No subtitles found'))}</h2><p>${t('Check the providers in <a href="#/settings/subtitles">Settings › Subtitles</a>.')}</p></div>`}
      ${subtitleExtras(path, links)}`;
  } catch (e) { m.body.innerHTML = `<p class="bad-text">${esc(e.message)}</p><p><a href="#/settings/subtitles">${esc(t('Settings › Subtitles'))}</a></p>${subtitleExtras(path, [])}`; }
}

Object.assign(actions, {
  play: async () => {
    const q = subQuery('play-sub');
    startPlayer(`/movies/${movieId()}/play?${q}`, t('Playback started in the player'));
  },
  cast: () => {
    const m = state.movies.find((x) => x.tmdbId === movieId());
    if (m?.file) castModal({ path: `/movies/${m.tmdbId}`, title: `${m.title} (${m.year || '?'})`, subs: m.subtitles, embedded: m.file.embedded, pick: 'play-sub' });
  },
  'play-live': () => startPlayer(`/movies/${movieId()}/play?live=1`, t('Playing the file being downloaded')),
  autosearch: async (el) => { el.disabled = true; try { await api('POST', `/movies/${movieId()}/autosearch`); toast(t('Search started')); setTimeout(refreshStatus, 800); } catch (e) { fail(e); el.disabled = false; } },
  manual: () => { const id = movieId(); manualSearch(t('Manual search'), `/movies/${id}/search/stream`, `data-act="grab" data-movie="${id}"`, false); },
  grab: async (el) => {
    const d = lastDecisions[+el.dataset.i];
    el.disabled = true;
    el.innerHTML = '<span class="spinner"></span>';
    try { await api('POST', `/movies/${el.dataset.movie}/grab`, d.release); toast(t('Sent to {client}', { client: clientName() }), 'ok'); closeManualSearch(); refreshStatus(); }
    catch (e) { fail(e); el.disabled = false; el.textContent = t('Retry'); }
  },
  watched: () => setWatched(`/movies/${movieId()}/watched`, !state.movies.find((x) => x.tmdbId === movieId())?.watched),
  cancel: (el) => cancelDownload(el.dataset.movie || movieId()),
  'delete-movie': () => {
    const id = movieId();
    const m = state.movies.find((x) => x.tmdbId === id);
    deleteModal(t('Delete the film'), m?.title, m?.file ? t('Also delete the video file and the subtitles') : '', `/movies/${id}`, t('Film deleted'), '#/library/films');
  },
  'refresh-movie': async () => { try { await api('POST', `/movies/${movieId()}/refresh`); toast(t('Information updated')); refreshStatus(); } catch (e) { fail(e); } },
  'open-folder': async () => { try { await api('POST', `/movies/${movieId()}/open-folder`); } catch (e) { fail(e); } },
  subs: () => subtitleSearch(movieId()),
});
