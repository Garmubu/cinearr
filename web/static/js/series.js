'use strict';
/* Page of a series: seasons, episodes, searches and downloads. */

const pad2 = (n) => String(n).padStart(2, '0');
const epKey = (s, e) => `${s}:${e}`;
const epLabel = (s, e) => `S${pad2(s)}E${pad2(e)}`;
const today = () => new Date().toISOString().slice(0, 10);
const aired = (e) => !!e.airDate && e.airDate.slice(0, 10) <= today();
const TV_STATE = () => ({ 'Returning Series': t('Returning series'), Ended: t('Ended'), Canceled: t('Cancelled'), 'In Production': t('In production'), Planned: t('Planned'), Pilot: t('Pilot') });
const seasonName = (n) => (n === 0 ? t('Specials') : t('Season {n}', { n }));

const seriesCache = {}; // id -> full series
let seriesSel = new Set(); // selected episodes "season:episode"
let seriesSelId = 0;
const seriesSeason = {}; // id -> season shown
let seriesView = null; // { id, draw, load }

function seriesCard(s) {
  const dls = s.downloads || [];
  let badge;
  if (dls.length) badge = `<span class="badge downloading">${esc(t('Downloading'))}${dls.length > 1 ? ' · ' + dls.length : ''}</span>`;
  else if (s.episodes && s.available >= s.episodes) badge = `<span class="badge available">${esc(t('Complete'))}</span>`;
  else if (s.available) badge = `<span class="badge wanted">${esc(t('{n} / {total} episodes', { n: s.available, total: s.episodes }))}</span>`;
  else if (s.failed) badge = `<span class="badge failed">${esc(t('Failed'))}</span>`;
  else badge = ''; // nothing downloaded yet: the series page shows the episodes
  const seen = !s.available ? '' : s.unwatched ? `<span class="seen count" title="${esc(plural(s.unwatched, '{n} episode not watched', '{n} episodes not watched'))}">${s.unwatched}</span>` : watchedMark(t('All episodes watched'));
  const p = dls.length ? Math.floor((dls.reduce((a, d) => a + (d.progress || 0), 0) / dls.length) * 100) : 0;
  return `<a class="poster" href="#/series/${s.tmdbId}" style="color:inherit;text-decoration:none">
    <div class="img">${posterImg(s.posterPath, s.title)}${badge}${seen}${dls.length ? `<div class="bar"><i style="width:${p}%"></i></div>` : ''}</div>
    <div class="t" title="${esc(s.title)}">${esc(s.title)}</div>
    <div class="y">${s.year || ''}${s.seasons ? ` · ${esc(plural(s.seasons, '{n} season', '{n} seasons'))}` : ''}</div></a>`;
}

async function addSeries(id, el) {
  if (el) el.disabled = true;
  try {
    const s = await api('POST', '/series', { tmdbId: +id });
    toast(t('{title} added to the library', { title: s.title }), 'ok');
    markAdded('tv', s.tmdbId);
    await refreshStatus();
  } catch (e) { fail(e); if (el) el.disabled = false; }
}

async function previewSeries(id) {
  if (state.series.find((s) => s.tmdbId === +id)) { location.hash = '#/series/' + id; return; }
  const m = modal({ title: t('TV series'), body: `<div class="loading"><span class="spinner"></span>${esc(t('Loading…'))}</div>`, wide: true });
  try {
    const d = await api('GET', '/tmdb/tv/' + id);
    const creators = (d.created_by || []).map((c) => c.name).join(', ');
    const cast = (d.credits?.cast || []).slice(0, 8).map((c) => c.name).join(', ');
    const network = (d.networks || []).map((n) => n.name).join(', ');
    m.el.querySelector('h2').textContent = `${d.name} (${d.year || '?'})`;
    const facts = [d.year, d.number_of_seasons ? plural(d.number_of_seasons, '{n} season', '{n} seasons') : '',
      d.number_of_episodes ? plural(d.number_of_episodes, '{n} episode', '{n} episodes') : '', network, (d.genres || []).map((g) => g.name).join(', ')].filter(Boolean);
    m.body.innerHTML = `<div class="preview">
      <div class="preview-poster">${posterImg(d.poster_path, d.name, 'w500')}</div>
      <div class="grow">
        <div class="muted" style="margin-bottom:10px">${esc(facts.join(' · '))}${d.vote_average ? ` · ★ ${d.vote_average.toFixed(1)}` : ''}</div>
        ${d.original_name && d.original_name !== d.name ? `<p class="muted">${esc(t('Original title:'))} <b>${esc(d.original_name)}</b></p>` : ''}
        <p>${esc(d.overview || t('No overview.'))}</p>
        ${creators ? `<p class="muted">${esc(t('Created by:'))} <b style="color:var(--text)">${esc(creators)}</b></p>` : ''}
        ${cast ? `<p class="muted">${esc(t('Starring:'))} ${esc(cast)}</p>` : ''}
        <p class="muted">${esc(t('Adding the series does not download anything. You then choose the seasons or episodes to search for.'))}</p>
      </div></div>`;
    previewFooter(m, (btn) => addSeries(id, btn));
  } catch (e) { m.body.innerHTML = `<p class="bad-text">${esc(e.message)}</p>`; }
}

// episodeLanguages are the tags of the subtitle languages of an episode:
// its files, then the full tracks inside its video.
function episodeLanguages(e) {
  const seen = new Set();
  return [...(e.subtitles || []), ...(e.file?.embedded || []).filter((x) => !x.forced)].map((x) => x.language || 'und')
    .filter((l) => !seen.has(l) && seen.add(l)).map(langTag).join('');
}

function epStatus(e, d, can) {
  if (d) {
    const p = Math.floor((d.progress || 0) * 100);
    if (d.importing || e.status === 'importing') return `<span class="badge importing">${esc(d.extracting ? t('Extracting…') : t('Importing'))}</span>`;
    const st = d.state && d.state !== 'downloading' && DL_STATE()[d.state] ? DL_STATE()[d.state] : t('Downloading');
    const cls = d.state === 'error' ? 'failed' : d.state && d.state !== 'downloading' ? 'wanted' : 'downloading';
    return `<span class="badge ${cls}">${esc(st)} ${p} %</span>`;
  }
  if (e.file) return `<span class="badge available">${esc(t('Available'))}</span> <span class="tag q">${esc(e.file.qualityName)}</span>${hdrTags(e.file.hdr)}${episodeLanguages(e)}`;
  if (e.status === 'failed') return `<span class="badge failed">${esc(t('Failed'))}</span>`;
  if (e.status === 'wanted') return `<span class="badge wanted">${esc(t('Wanted'))}</span>`;
  if (!can) return `<span class="muted">${esc(e.airDate ? t('Not aired yet') : t('Date unknown'))}</span>`;
  return `<span class="muted">${esc(t('Not downloaded'))}</span>`;
}

function viewSeries(v, id) {
  id = +id;
  if (seriesSelId !== id) { seriesSel = new Set(); seriesSelId = id; }
  let data = seriesCache[id] || null;
  const load = async () => {
    try {
      const x = await api('GET', '/series/' + id);
      data = x;
      seriesCache[id] = x;
      if (state.view === 'series' && movieId() === id) draw();
    } catch (e) {
      if (!data) v.innerHTML = `<div class="page"><div class="empty"><h2>${esc(t('Series not found'))}</h2><p><a href="#/library/series">${esc(t('Back to the library'))}</a></p></div></div>`;
    }
  };
  const draw = () => {
    if (!data) return;
    const s = data;
    const busy = state.status?.busySeries?.[id];
    const seasons = [...(s.seasons || [])].sort((a, b) => ((a.number === 0) - (b.number === 0)) || a.number - b.number);
    let cur = seriesSeason[id];
    if (cur === undefined || !seasons.some((x) => x.number === cur)) {
      const firstMissing = seasons.find((x) => x.number > 0 && x.episodes.some((e) => !e.file && aired(e)));
      cur = (firstMissing || seasons.find((x) => x.number > 0) || seasons[0] || { number: 0 }).number;
      seriesSeason[id] = cur;
    }
    const se = seasons.find((x) => x.number === cur);
    const dlBy = {};
    (s.downloads || []).forEach((d) => { dlBy[d.hash.toLowerCase()] = d; });
    const eps = se ? se.episodes : [];
    const selectable = eps.filter((e) => aired(e) || e.file);
    const allOn = selectable.length > 0 && selectable.every((e) => seriesSel.has(epKey(e.season, e.number)));
    const seasonWatched = selectable.length > 0 && selectable.every((e) => e.watched);
    const nSel = seriesSel.size;
    const anyFile = seasons.some((x) => x.episodes.some((e) => e.file));
    const rows = eps.map((e) => {
      const k = epKey(e.season, e.number);
      const can = aired(e) || !!e.file;
      const d = e.downloadHash ? dlBy[e.downloadHash.toLowerCase()] : null;
      const attrs = `data-season="${e.season}" data-episode="${e.number}"`;
      const acts = [];
      if (e.file) {
        acts.push(canPlay() ? `<button class="primary play-btn" data-act="ep-play" ${attrs}>${ICON.play}${esc(t('Play'))}</button>`
          : `<a class="btn primary play-btn" href="/api/series/${s.tmdbId}/file?season=${e.season}&amp;episode=${e.number}" download title="${esc(t('Download the file'))}">${ICON.downloads}${esc(t('File'))}</a>`);
        acts.push(castButton('ep-cast', attrs, true));
        acts.push(`<button data-act="ep-subs" ${attrs} title="${esc(t('Search subtitles'))}">${ICON.sub}${esc(t('Subtitles'))}</button>`);
      } else if (d && d.checked && !d.archived && (d.progress || 0) > 0.03 && canPlay()) {
        acts.push(`<button class="play-btn" data-act="ep-play-live" ${attrs} title="${esc(t('Play while downloading'))}">${ICON.play}${esc(t('Play'))}</button>`);
      }
      if (can) acts.push(`<button class="ghost" data-act="ep-manual" ${attrs} title="${esc(t('Manual search'))}" aria-label="${esc(t('Manual search'))}">${ICON.list}</button>`);
      if (can) {
        const label = e.watched ? t('Mark as not watched') : t('Mark as watched');
        acts.push(`<button class="ghost seen-btn ${e.watched ? 'on' : ''}" data-act="ep-watched" ${attrs} aria-pressed="${!!e.watched}" title="${esc(label)}" aria-label="${esc(label)}">${ICON.check}</button>`);
      }
      const open = episodeOpen.has(k);
      acts.push(`<button class="ghost unfold ${open ? 'open' : ''}" data-act="ep-open" data-k="${k}" aria-expanded="${open}" title="${esc(open ? t('Hide the details') : t('Details, cast and subtitles'))}" aria-label="${esc(t('Details, cast and subtitles'))}">${ICON.chevron}</button>`);
      const msg = !e.file && !d && e.statusMessage ? `<div class="why">${esc(cap(e.statusMessage))}</div>` : '';
      const panel = open ? `<tr class="ep-panel"><td colspan="6">${episodePanel(s, e)}</td></tr>` : '';
      return `<tr class="${seriesSel.has(k) ? 'sel' : ''}${can ? '' : ' future'}${open ? ' open' : ''}">
        <td class="ep-check"><input type="checkbox" data-act="ep-check" data-k="${k}" ${seriesSel.has(k) ? 'checked' : ''} ${can ? '' : 'disabled'} aria-label="${esc(epLabel(e.season, e.number))}"></td>
        <td class="mono ep-num">${pad2(e.number)}</td>
        <td><div class="ep-title">${esc(e.title || t('Episode {n}', { n: e.number }))}</div>${e.overview ? `<div class="muted ep-ov" title="${esc(e.overview)}">${esc(e.overview)}</div>` : ''}${msg}</td>
        <td class="muted nowrap">${e.airDate ? esc(dayDate(e.airDate)) : '—'}</td>
        <td class="ep-st">${epStatus(e, d, can)}</td>
        <td class="nowrap right ep-acts">${acts.join(' ')}</td></tr>${panel}`;
    }).join('');
    const dls = (s.downloads || []).map((d) => {
      const p = Math.floor((d.progress || 0) * 100);
      const st = d.extracting ? t('Extracting…') : d.importing ? t('Importing…') : `${p} % · ${speed(d.dlSpeed)} · ${eta(d.eta)}`;
      return `<div class="item"><div class="grow"><div class="row"><b>${esc(d.label)}</b><span class="tag q">${esc(d.qualityName || '')}</span>
        ${d.state && d.state !== 'downloading' && DL_STATE()[d.state] ? `<span class="tag ${d.state === 'error' ? 'r' : ''}">${esc(DL_STATE()[d.state])}</span>` : ''}<span class="spacer"></span><span class="muted">${esc(st)}</span></div>
        <div class="progress" style="margin:8px 0 6px"><i style="width:${p}%"></i></div><div class="det rel-title">${esc(d.releaseTitle)}</div></div>
        <button class="ghost danger" data-act="sdl-cancel" data-series="${id}" data-hash="${esc(d.hash)}" title="${esc(t('Cancel'))}" aria-label="${esc(t('Cancel'))}">${ICON.x}</button></div>`;
    }).join('');
    const facts = [s.year, s.network, (s.genres || []).join(', '), s.runtime ? t('{n} min per episode', { n: s.runtime }) : '', s.state ? (TV_STATE()[s.state] || s.state) : ''].filter(Boolean);
    paint(v, `
      <div class="hero"><div class="backdrop" style="background-image:url('${esc(IMG(s.backdropPath, 'w1280'))}')"></div>
        <div class="inner"><div class="pimg">${posterImg(s.posterPath, s.title, 'w500')}</div>
          <div style="flex:1;min-width:0">
            <span class="badge lib">${esc(t('TV series'))}</span>
            <h1 style="margin-top:10px">${esc(s.title)} <span class="muted" style="font-weight:400">(${s.year || '?'})</span></h1>
            <div class="meta">${facts.map((f) => `<span>${esc(f)}</span>`).join('')}${s.rating ? `<span>★ <b>${s.rating.toFixed(1)}</b></span>` : ''}${s.imdbId ? `<span class="mono">${esc(s.imdbId)}</span>` : ''}
              ${s.originalTitle && s.originalTitle !== s.title ? `<span>${esc(t('Original title:'))} <b>${esc(s.originalTitle)}</b></span>` : ''}</div>
            <div class="overview">${esc(s.overview || '')}</div>
            <div class="actions">
              ${anyFile ? `<button data-act="series-folder">${ICON.folder}${esc(t('Open the folder'))}</button>` : ''}
              <button class="ghost" data-act="series-refresh" title="${esc(t('Refresh the information'))}" aria-label="${esc(t('Refresh the information'))}">${ICON.refresh}</button>
              <button class="ghost danger" data-act="series-delete" title="${esc(t('Delete'))}" aria-label="${esc(t('Delete'))}">${ICON.trash}</button>
            </div></div></div></div>
      <div class="page" style="padding-top:8px">
        <div class="tabs" role="tablist">${seasons.map((x) => {
          const have = x.episodes.filter((e) => e.file).length;
          return `<button class="tab ${x.number === cur ? 'active' : ''}" role="tab" aria-selected="${x.number === cur}" data-act="season" data-n="${x.number}">${esc(seasonName(x.number))} <span class="muted">${have}/${x.episodes.length}</span></button>`;
        }).join('')}</div>
        <div class="ep-toolbar">
          <label class="check"><input type="checkbox" data-act="ep-all" ${allOn ? 'checked' : ''} ${selectable.length ? '' : 'disabled'}>${esc(t('Whole season'))}</label>
          <span class="muted">${esc(nSel ? plural(nSel, '{n} episode selected', '{n} episodes selected') : t('Tick the episodes to download'))}</span>
          ${nSel ? `<button class="ghost small" data-act="ep-none">${esc(t('Clear'))}</button>` : ''}
          <span class="spacer"></span>
          ${busy ? `<span class="muted"><span class="spinner"></span> ${esc(t('Searching…'))}</span>` : ''}
          <button class="primary" data-act="ep-auto" ${nSel && !busy ? '' : 'disabled'}>${ICON.bolt}${esc(t('Automatic search'))}</button>
          <button data-act="ep-manual-sel" ${nSel === 1 ? '' : 'disabled'} title="${esc(t('Select a single episode'))}">${ICON.list}${esc(t('Manual search'))}</button>
          ${cur > 0 ? `<button class="ghost" data-act="season-manual" title="${esc(t('Manual search of the whole season, season packs included'))}">${ICON.list}${esc(t('Season packs'))}</button>` : ''}
          ${selectable.length ? `<button class="ghost" data-act="season-watched" data-n="${cur}" data-on="${seasonWatched ? '' : '1'}">${ICON.check}${esc(seasonWatched ? t('Mark the season as not watched') : t('Mark the season as watched'))}</button>` : ''}
          ${csOn() && eps.some((e) => e.file?.torrentHash && !e.file.archived) ? `<button class="ghost" data-act="cs-search" data-series="${id}" data-season="${cur}">${ICON.refresh}${esc(t('Find where to share'))}</button>` : ''}
        </div>
        ${eps.length ? `<div class="card" style="padding:4px 0"><div class="scroll"><table class="eps"><thead><tr><th></th><th>#</th><th>${esc(t('Title'))}</th><th>${esc(t('Aired'))}</th><th>${esc(t('Status'))}</th><th></th></tr></thead><tbody>${rows}</tbody></table></div></div>` :
          `<div class="empty"><h2>${esc(t('No episode listed for this season yet'))}</h2></div>`}
        <div class="movie-body" style="padding:20px 0 0">
          <div class="card"><h2>${esc(t('History'))}</h2><div id="series-history" class="muted" data-keep="series-history-${id}">${esc(t('Loading…'))}</div></div>
          <div>${dls ? `<div class="card"><h2>${esc(t('Downloads'))}</h2><div class="list">${dls}</div></div>` : ''}
            ${csOn() && anyFile ? crossSeedBox('series-' + id) : ''}</div>
        </div>
      </div>`);
    loadHistory('series-history', (e) => e.seriesId === id);
    if (csOn() && anyFile) loadCrossSeeds('series-' + id, 'series=' + id);
  };
  seriesView = { id, draw, load };
  state.refresh = load;
  if (data) draw(); else setLoading(v);
  // subtitle files added or deleted by hand next to the episodes
  api('POST', `/series/${id}/subtitles/sync`).catch(() => {}).finally(load);
}

// reloadMovie fetches a film again and redraws the page shown, so that a
// subtitle just added appears at once in the list next to Play.
async function reloadMovie(id) {
  try {
    const m = await api('GET', '/movies/' + id);
    const i = state.movies.findIndex((x) => x.tmdbId === m.tmdbId);
    if (i >= 0) state.movies[i] = m; else state.movies.push(m);
    if (state.refresh) state.refresh();
  } catch (e) { /* the next refresh brings it */ }
}

// setWatched marks a film, an episode or a season.
async function setWatched(path, watched) {
  try {
    await api('POST', path, { watched });
    if (state.view === 'movie') await reloadMovie(movieId()); else await seriesView?.load();
    refreshStatus();
  } catch (e) { fail(e); }
}

// subtitlesChanged updates the page after a subtitle was saved or imported.
function subtitlesChanged() {
  if (state.view === 'movie') reloadMovie(movieId());
  seriesView?.load();
  refreshStatus();
}

function selectedEpisodes() {
  return [...seriesSel].map((k) => { const [s, e] = k.split(':').map(Number); return { season: s, episode: e }; });
}

let lastSeriesKeys = [];
async function seriesManualSearch(id, season, episode) {
  const title = episode ? t('Manual search · {label}', { label: epLabel(season, episode) }) : t('Manual search · {season}', { season: seasonName(season) });
  const s = seriesCache[id];
  if (episode) lastSeriesKeys = [{ season, episode }];
  else lastSeriesKeys = ((s?.seasons || []).find((x) => x.number === season)?.episodes || []).filter((e) => aired(e) || e.file).map((e) => ({ season, episode: e.number }));
  manualSearch(title, `/series/${id}/search/stream?season=${season}&episode=${episode || 0}`, `data-act="ep-grab" data-series="${id}"`, true);
}

// cancelModal asks whether to blocklist the release too (off by default).
function cancelModal(releaseTitle, path) {
  ask({ title: t('Cancel the download'), no: t('Back'), yes: t('Cancel the download'),
    body: `<p>${te('The torrent and its files will be removed from {client}.', { client: clientName() })}</p>
      ${releaseTitle ? `<p class="rel-title muted">${esc(releaseTitle)}</p>` : ''}
      <label class="check"><input type="checkbox" id="cancel-block">${esc(t('Also blocklist this release (it will never be downloaded again)'))}</label>`,
    run: async (m) => {
      const block = $('#cancel-block')?.checked ? 1 : 0;
      try { await api('POST', `${path}${path.includes('?') ? '&' : '?'}blocklist=${block}`); m.close(); toast(t('Download cancelled')); await refreshStatus(); }
      catch (e) { fail(e); }
    } });
}

Object.assign(actions, {
  season: (el) => { seriesSeason[movieId()] = +el.dataset.n; seriesView?.draw(); },
  'ep-check': (el) => {
    const k = el.dataset.k;
    if (el.checked) seriesSel.add(k); else seriesSel.delete(k);
    seriesView?.draw();
    const again = document.querySelector(`[data-act="ep-check"][data-k="${k}"]`);
    if (again) again.focus();
  },
  'ep-all': (el) => {
    const s = seriesCache[movieId()];
    const se = (s?.seasons || []).find((x) => x.number === seriesSeason[movieId()]);
    (se?.episodes || []).filter((e) => aired(e) || e.file).forEach((e) => { const k = epKey(e.season, e.number); if (el.checked) seriesSel.add(k); else seriesSel.delete(k); });
    seriesView?.draw();
    $('[data-act="ep-all"]')?.focus();
  },
  'ep-none': () => { seriesSel.clear(); seriesView?.draw(); },
  'ep-open': (el) => {
    const k = el.dataset.k;
    if (episodeOpen.has(k)) episodeOpen.delete(k); else episodeOpen.add(k);
    seriesView?.draw();
  },
  'ep-auto': async (el) => {
    const eps = selectedEpisodes();
    if (!eps.length || !(await needSeriesFolder())) return;
    el.disabled = true;
    try {
      await api('POST', `/series/${movieId()}/autosearch`, { episodes: eps });
      toast(plural(eps.length, 'Search started for {n} episode', 'Search started for {n} episodes'));
      seriesSel.clear();
      setTimeout(refreshStatus, 800);
    } catch (e) { fail(e); el.disabled = false; }
  },
  'ep-manual-sel': () => { const [k] = selectedEpisodes(); if (k) seriesManualSearch(movieId(), k.season, k.episode); },
  'ep-manual': (el) => seriesManualSearch(movieId(), +el.dataset.season, +el.dataset.episode),
  'ep-watched': (el) => setWatched(`/series/${movieId()}/watched?season=${el.dataset.season}&episode=${el.dataset.episode}`, el.getAttribute('aria-pressed') !== 'true'),
  'season-watched': (el) => setWatched(`/series/${movieId()}/seasons/${el.dataset.n}/watched`, el.dataset.on === '1'),
  'season-manual': () => seriesManualSearch(movieId(), seriesSeason[movieId()], 0),
  'ep-grab': async (el) => {
    const d = lastDecisions[+el.dataset.i];
    if (!(await needSeriesFolder())) return;
    el.disabled = true;
    el.innerHTML = '<span class="spinner"></span>';
    try { await api('POST', `/series/${el.dataset.series}/grab`, { release: d.release, episodes: lastSeriesKeys }); toast(t('Sent to {client}', { client: clientName() }), 'ok'); closeManualSearch(); refreshStatus(); }
    catch (e) { fail(e); el.disabled = false; el.textContent = t('Retry'); }
  },
  'ep-play': async (el) => {
    // the list of the episode panel when it is open (the quick button of the row uses it too)
    const q = subQuery(`ep-sub-${el.dataset.season}-${el.dataset.episode}`);
    startPlayer(`/series/${movieId()}/play?season=${el.dataset.season}&episode=${el.dataset.episode}${q ? '&' + q : ''}`, t('Playback started in the player'));
  },
  'ep-cast': (el) => {
    const e = seriesCache[movieId()]?.seasons?.find((x) => x.number === +el.dataset.season)?.episodes.find((x) => x.number === +el.dataset.episode);
    if (!e) return;
    castModal({ path: `/series/${movieId()}`, query: `season=${e.season}&episode=${e.number}`, title: `${seriesCache[movieId()].title} · ${epLabel(e.season, e.number)}`,
      subs: e.subtitles, embedded: e.file?.embedded, pick: `ep-sub-${e.season}-${e.number}` });
  },
  'ep-play-live': (el) => startPlayer(`/series/${movieId()}/play?live=1&season=${el.dataset.season}&episode=${el.dataset.episode}`, t('Playing the file being downloaded')),
  'ep-subs': (el) => subtitleModal(`/series/${movieId()}/subtitles?season=${el.dataset.season}&episode=${el.dataset.episode}`, t('Subtitles · {label}', { label: epLabel(+el.dataset.season, +el.dataset.episode) })),
  'series-refresh': async () => { try { await api('POST', `/series/${movieId()}/refresh`); toast(t('Information updated')); seriesView?.load(); } catch (e) { fail(e); } },
  'series-folder': async () => { try { await api('POST', `/series/${movieId()}/open-folder`); } catch (e) { fail(e); } },
  'series-delete': () => {
    const id = movieId();
    const s = state.series.find((x) => x.tmdbId === id);
    deleteModal(t('Delete the series'), s?.title, s?.available ? t('Also delete the video files and the subtitles') : '', `/series/${id}`, t('Series deleted'), '#/library/series', () => { delete seriesCache[id]; });
  },
});
