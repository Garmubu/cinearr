'use strict';
/* Library: films and series of the library, and the scan of the folders. */

let libFilter = 'all';
let libText = '';
let libKind = 'films'; // films or series

function movieCard(m) {
  const p = m.download ? Math.floor((m.download.progress || 0) * 100) : 0;
  return `<a class="poster" href="#/movie/${m.tmdbId}" style="color:inherit;text-decoration:none">
    <div class="img">${posterImg(m.posterPath, m.title)}${statusBadge(m)}
    ${m.download ? `<div class="bar"><i style="width:${p}%"></i></div>` : ''}</div>
    <div class="t" title="${esc(m.title)}">${esc(m.title)}</div>
    <div class="y">${m.year || ''}${m.file ? ` · ${esc(m.file.qualityName)}` : ''}</div></a>`;
}

function viewLibrary(v, arg) {
  if (arg === 'series' || arg === 'films') libKind = arg;
  const filters = libKind === 'series' ? [['all', t('All')], ['active', t('In progress')], ['missing', t('Missing episodes')], ['complete', t('Complete')]] :
    [['all', t('All')], ['available', t('Available')], ['active', t('In progress')], ['wanted', t('Wanted')], ['failed', t('Failed')]];
  if (!filters.some(([k]) => k === libFilter)) libFilter = 'all';
  v.innerHTML = `<div class="page">
    <div class="page-head"><h1>${esc(t('Library'))}</h1><span class="sub" id="lib-count"></span><div class="spacer"></div>
      <button data-act="scan" id="scan-btn" title="${esc(t('Reads the films and series folders again: files added, moved or deleted by hand are taken into account'))}">${ICON.refresh}${esc(t('Update the library'))}</button>
      <div class="searchbar" style="max-width:300px">${ICON.discover}<input id="lib-text" placeholder="${esc(t('Filter'))}" value="${esc(libText)}"></div></div>
    <div id="meta-progress"></div><div id="scan-report"></div>
    <div class="tabs" role="tablist">
      <button class="tab ${libKind === 'films' ? 'active' : ''}" role="tab" aria-selected="${libKind === 'films'}" data-act="lib-kind" data-k="films">${ICON.film}${esc(t('Films'))} <span class="muted" id="lib-n-films">${state.movies.length}</span></button>
      <button class="tab ${libKind === 'series' ? 'active' : ''}" role="tab" aria-selected="${libKind === 'series'}" data-act="lib-kind" data-k="series">${ICON.tv}${esc(t('Series'))} <span class="muted" id="lib-n-series">${state.series.length}</span></button></div>
    <div class="chips" style="margin-bottom:20px">
      ${filters.map(([k, l]) => `<span class="chip ${libFilter === k ? 'active' : ''}" data-act="lib-filter" data-f="${k}">${esc(l)}</span>`).join('')}
    </div><div id="lib"></div></div>`;
  $('#lib-text').addEventListener('input', (e) => { libText = e.target.value; drawLibrary(); });
  if (!lastScan) api('GET', '/library/scan').then((r) => { lastScan = r; drawScan(); }).catch(() => {});
  state.refresh = drawLibrary;
  drawLibrary();
}

function drawLibrary() {
  const box = $('#lib');
  if (!box) return;
  drawScan();
  // the counts of the tabs follow the lists (films added by a scan…)
  $('#lib-n-films').textContent = state.movies.length;
  $('#lib-n-series').textContent = state.series.length;
  if (libKind === 'series') { drawSeriesLibrary(box); return; }
  let list = state.movies;
  if (libFilter === 'available') list = list.filter((m) => m.status === 'available');
  if (libFilter === 'active') list = list.filter((m) => m.status === 'downloading' || m.status === 'importing');
  if (libFilter === 'wanted') list = list.filter((m) => m.status === 'wanted');
  if (libFilter === 'failed') list = list.filter((m) => m.status === 'failed');
  if (libText) { const x = libText.toLowerCase(); list = list.filter((m) => (m.title + ' ' + (m.originalTitle || '')).toLowerCase().includes(x)); }
  $('#lib-count').textContent = plural(state.movies.length, '{n} film', '{n} films');
  paint(box, list.length ? `<div class="posters">${list.map(movieCard).join('')}</div>` :
    `<div class="empty">${ICON.library}<h2>${esc(state.movies.length ? t('No film in this filter') : t('Your library is empty'))}</h2>
     <p>${state.movies.length ? '' : t('Search a film in <a href="#/discover">Discover</a> and add it, then start a search from its page.')}</p></div>`);
}

function drawSeriesLibrary(box) {
  let list = state.series;
  if (libFilter === 'active') list = list.filter((s) => (s.downloads || []).length || s.downloading);
  if (libFilter === 'missing') list = list.filter((s) => s.available < s.episodes);
  if (libFilter === 'complete') list = list.filter((s) => s.episodes && s.available >= s.episodes);
  if (libText) { const x = libText.toLowerCase(); list = list.filter((s) => (s.title + ' ' + (s.originalTitle || '')).toLowerCase().includes(x)); }
  $('#lib-count').textContent = plural(state.series.length, '{n} show', '{n} shows');
  paint(box, list.length ? `<div class="posters">${list.map(seriesCard).join('')}</div>` :
    `<div class="empty">${ICON.tv}<h2>${esc(state.series.length ? t('No series in this filter') : t('No series yet'))}</h2>
     <p>${state.series.length ? '' : t('Search a series in <a href="#/discover">Discover</a> and add it, then choose the seasons or episodes to download from its page.')}</p></div>`);
}


/* -------------------------------------------------------------- folder scan */
// The films and series folders are read at each launch and with the
// "Update the library" button (files added, moved or deleted by hand).
let lastScan = null;
let scanWasRunning = false;

async function startScan() {
  try {
    await api('POST', '/library/scan');
    scanWasRunning = true;
    toast(t('Reading the films and series folders…'));
    refreshStatus();
  } catch (e) { fail(e); }
}

// scanFinished is called by refreshStatus when a scan ends.
async function scanFinished() {
  try { lastScan = await api('GET', '/library/scan'); } catch (e) { return; }
  const added = (lastScan.added || []).length;
  toast(t('Library updated: {added} added, {found} files found, {missing} missing', { added, found: lastScan.linked, missing: (lastScan.missing || []).length }), 'ok');
  if (state.view === 'library') drawScan();
}

function drawScan() {
  const btn = $('#scan-btn');
  const running = !!state.status?.scanning;
  const meta = state.status?.metadata;
  const mbox = $('#meta-progress');
  if (mbox) mbox.innerHTML = meta?.running ? `<div class="callout"><span class="spinner"></span> ${esc(t('Reloading the film and series pages in the new language: {done} of {total}', { done: meta.done, total: meta.total }))}</div>` : '';
  if (btn) {
    btn.disabled = running;
    btn.innerHTML = running ? `<span class="spinner"></span>${esc(t('Reading the folders…'))}` : `${ICON.refresh}${esc(t('Update the library'))}`;
  }
  const box = $('#scan-report');
  if (!box) return;
  const r = lastScan;
  if (!r || running || !r.finished || (!(r.unknown || []).length && !(r.missing || []).length && !(r.errors || []).length && !(r.notes || []).length)) { box.innerHTML = ''; box.dataset.at = ''; return; }
  // the page is redrawn every few seconds: the same report is left as it
  // is, so a detail the user opened stays open
  if (box.dataset.at === r.finished && box.innerHTML) return;
  box.dataset.at = r.finished;
  const list = (items) => `<ul class="mono scan-list">${items.slice(0, 50).map((x) => `<li>${esc(x)}</li>`).join('')}${items.length > 50 ? `<li>…</li>` : ''}</ul>`;
  box.innerHTML = `${(r.notes || []).map((n) => `<div class="callout warn">${esc(n)}</div>`).join('')}<div class="callout">${esc(t('Last update of the library: {date}', { date: date(r.finished) }))}
    ${(r.unknown || []).length ? `<details><summary>${esc(plural(r.unknown.length, '{n} video not recognised (name it “Title (Year)” to help)', '{n} videos not recognised (name them “Title (Year)” to help)'))}</summary>${list(r.unknown)}</details>` : ''}
    ${(r.missing || []).length ? `<details><summary>${esc(plural(r.missing.length, '{n} file no longer found', '{n} files no longer found'))}</summary>${list(r.missing)}</details>` : ''}
    ${(r.errors || []).length ? `<details><summary>${esc(t('Errors'))}</summary>${list(r.errors)}</details>` : ''}</div>`;
}

Object.assign(actions, {
  'lib-filter': (el) => { libFilter = el.dataset.f; viewLibrary($('#view')); },
  'lib-kind': (el) => { libKind = el.dataset.k; libFilter = 'all'; history.replaceState(null, '', '#/library/' + libKind); viewLibrary($('#view')); },
  scan: () => startScan(),
});
