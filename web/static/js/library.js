'use strict';
/* Library: films and series of the library, and the scan of the folders. */

let libFilter = 'all';
let libText = '';
let libKind = 'films'; // films or series
// sort of the library (films and series): no key keeps the order of the
// additions (newest first); dir is 'asc' or 'desc'
let libSort = { key: '', dir: 'desc' };
const LIB_SORTS = () => [['', t('No sort')], ['title', t('Alphabetical order')], ['added', t('By date added')], ['genre', t('By genre')],
  ['decade', t('By decade of release')], ['country', t('By country of origin')]];
// the first choice of a sort: newest first for the dates, A to Z for the
// names; choosing the same sort again reverses it
const SORT_FIRST = { title: 'asc', added: 'desc', genre: 'asc', decade: 'desc', country: 'asc' };
const SORT_DATES = ['added', 'decade'];

// sortWay tells the direction of the current sort.
function sortWay() {
  if (SORT_DATES.includes(libSort.key)) return libSort.dir === 'desc' ? t('newest first') : t('oldest first');
  return libSort.dir === 'asc' ? 'A → Z' : 'Z → A';
}

// sortButton is the sort button, left of the filter: an icon alone without
// a sort, the name of the sort otherwise, and the list of the sorts.
function sortButton() {
  const name = Object.fromEntries(LIB_SORTS())[libSort.key];
  return `<div class="sort-pick" id="lib-sort">
    <button id="lib-sort-btn" class="tool-btn ${libSort.key ? 'on' : ''}" data-act="lib-sort-menu" aria-haspopup="menu" aria-expanded="false"
      title="${esc(t('Sort'))}" aria-label="${esc(libSort.key ? `${t('Sort')}: ${name}, ${sortWay()}` : t('Sort'))}">${ICON.sort}${libSort.key ? `<span>${esc(name)}</span><span class="way">${esc(sortWay())}</span>` : ''}</button>
    <div class="menu" role="menu" hidden>${LIB_SORTS().map(([k, l]) => {
      const on = k === libSort.key;
      return `<button role="menuitemradio" aria-checked="${on}" data-act="lib-sort" data-k="${k}"><span>${esc(l)}</span>${on && k ? `<span class="way">${esc(sortWay())}</span>` : ''}</button>`;
    }).join('')}</div></div>`;
}

function closeSortMenu() {
  const m = $('#lib-sort .menu');
  if (m && !m.hidden) { m.hidden = true; $('#lib-sort-btn')?.setAttribute('aria-expanded', 'false'); }
}
document.addEventListener('click', (e) => { if (!e.target.closest('#lib-sort')) closeSortMenu(); });
document.addEventListener('keydown', (e) => { if (e.key === 'Escape') closeSortMenu(); });

let countryNames = null;
// countryName is the name of a country code in the interface language.
function countryName(code) {
  try {
    if (countryNames?.lang !== LANG) countryNames = { lang: LANG, names: new Intl.DisplayNames([LOCALES[LANG] || LANG], { type: 'region' }) };
    return countryNames.names.of(code) || code;
  } catch { return code; }
}

// sortLibrary orders the films or series by libSort. The genre (the first
// one of each title), the decade of release and the country of origin (the
// first one) group the titles under a heading; titles without one come
// last. It returns [[heading, titles], …], one group without heading when
// nothing is grouped.
function sortLibrary(list) {
  const { key, dir } = libSort;
  if (!key) return [['', list]];
  const sign = dir === 'asc' ? 1 : -1;
  const coll = new Intl.Collator(LOCALES[LANG] || LANG, { sensitivity: 'base', numeric: true });
  const byTitle = (a, b) => coll.compare(a.title || '', b.title || '');
  if (key === 'title') return [['', [...list].sort((a, b) => byTitle(a, b) * sign)]];
  if (key === 'added') return [['', [...list].sort((a, b) => (Date.parse(a.added) - Date.parse(b.added)) * sign || byTitle(a, b))]];
  const groupOf = {
    genre: (x) => (x.genres || [])[0] || '',
    decade: (x) => (x.year ? String(Math.floor(x.year / 10) * 10) : ''),
    country: (x) => (x.countries || [])[0] || '',
  }[key];
  const heading = { genre: (g) => g, decade: (g) => t('{decade}s', { decade: g }), country: countryName }[key];
  const groups = new Map();
  for (const x of list) {
    const g = groupOf(x);
    if (!groups.has(g)) groups.set(g, []);
    groups.get(g).push(x);
  }
  const keys = [...groups.keys()].filter(Boolean);
  keys.sort(key === 'decade' ? (a, b) => (a - b) * sign : (a, b) => coll.compare(heading(a), heading(b)) * sign);
  const inside = key === 'decade' ? (a, b) => (a.year - b.year) * sign || byTitle(a, b) : byTitle;
  const out = keys.map((g) => [heading(g), groups.get(g).sort(inside)]);
  if (groups.has('')) out.push([{ genre: t('Genre unknown'), decade: t('Year unknown'), country: t('Country unknown') }[key], groups.get('').sort(byTitle)]);
  return out;
}

// libraryGrid shows the posters, under the headings of the sort.
function libraryGrid(list, card) {
  return sortLibrary(list).map(([h, items]) => `${h ? `<h2 class="lib-group">${esc(h)} <span class="muted">${items.length}</span></h2>` : ''}
    <div class="posters">${items.map(card).join('')}</div>`).join('');
}

// watchedMark is the mark of a film or a series watched, on its poster.
const watchedMark = (title) => `<span class="seen" title="${esc(title)}">${ICON.check}</span>`;

function movieCard(m) {
  const p = m.download ? Math.floor((m.download.progress || 0) * 100) : 0;
  return `<a class="poster" href="#/movie/${m.tmdbId}" style="color:inherit;text-decoration:none">
    <div class="img">${posterImg(m.posterPath, m.title)}${statusBadge(m)}
    ${m.watched ? watchedMark(t('Watched')) : ''}${m.download ? `<div class="bar"><i style="width:${p}%"></i></div>` : ''}</div>
    <div class="t" title="${esc(m.title)}">${esc(m.title)}</div>
    <div class="y">${m.year || ''}${m.file ? ` · ${esc(m.file.qualityName)}` : ''}</div></a>`;
}

function viewLibrary(v, arg) {
  if (arg === 'series' || arg === 'films') libKind = arg;
  const filters = libKind === 'series' ? [['all', t('All')], ['unwatched', t('Episodes not watched')], ['active', t('In progress')], ['missing', t('Missing episodes')], ['complete', t('Complete')]] :
    [['all', t('All')], ['available', t('Available')], ['unwatched', t('Not watched')], ['active', t('In progress')], ['wanted', t('Wanted')], ['failed', t('Failed')]];
  if (!filters.some(([k]) => k === libFilter)) libFilter = 'all';
  v.innerHTML = `<div class="page">
    <div class="page-head"><h1>${esc(t('Library'))}</h1><div class="spacer"></div>
      <button data-act="scan" id="scan-btn" class="tool-btn" aria-label="${esc(t('Update the library'))}"
        title="${esc(t('Update the library') + '\n' + t('Rescans the film and series folders to pick up files added, moved or deleted manually'))}">${ICON.refresh}</button>
      ${sortButton()}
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
  if (libFilter === 'unwatched') list = list.filter((m) => m.file && !m.watched);
  if (libFilter === 'active') list = list.filter((m) => m.status === 'downloading' || m.status === 'importing');
  if (libFilter === 'wanted') list = list.filter((m) => m.status === 'wanted');
  if (libFilter === 'failed') list = list.filter((m) => m.status === 'failed');
  if (libText) { const x = libText.toLowerCase(); list = list.filter((m) => (m.title + ' ' + (m.originalTitle || '')).toLowerCase().includes(x)); }
  paint(box, list.length ? libraryGrid(list, movieCard) :
    `<div class="empty">${ICON.library}<h2>${esc(state.movies.length ? t('No film in this filter') : t('Your library is empty'))}</h2>
     <p>${state.movies.length ? '' : t('Search for a film in <a href="#/discover">Discover</a> and add it, then start a search from its page.')}</p></div>`);
}

function drawSeriesLibrary(box) {
  let list = state.series;
  if (libFilter === 'active') list = list.filter((s) => (s.downloads || []).length || s.downloading);
  if (libFilter === 'unwatched') list = list.filter((s) => s.unwatched);
  if (libFilter === 'missing') list = list.filter((s) => s.available < s.episodes);
  if (libFilter === 'complete') list = list.filter((s) => s.episodes && s.available >= s.episodes);
  if (libText) { const x = libText.toLowerCase(); list = list.filter((s) => (s.title + ' ' + (s.originalTitle || '')).toLowerCase().includes(x)); }
  paint(box, list.length ? libraryGrid(list, seriesCard) :
    `<div class="empty">${ICON.tv}<h2>${esc(state.series.length ? t('No series in this filter') : t('No series yet'))}</h2>
     <p>${state.series.length ? '' : t('Search for a series in <a href="#/discover">Discover</a> and add it, then choose the seasons or episodes to download on its page.')}</p></div>`);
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
    btn.innerHTML = running ? '<span class="spinner"></span>' : ICON.refresh;
    btn.setAttribute('aria-label', running ? t('Reading the folders…') : t('Update the library'));
  }
  const box = $('#scan-report');
  if (!box) return;
  const r = lastScan;
  if (!r || running || !r.finished || (!(r.unknown || []).length && !(r.missing || []).length && !(r.errors || []).length && !(r.notes || []).length)) { box.innerHTML = ''; box.dataset.at = ''; return; }
  // the page is redrawn every few seconds: the same report is left as it
  // is, so a detail the user opened stays open
  if (box.dataset.at === r.finished && box.innerHTML) return;
  box.dataset.at = r.finished;
  const list = (items, f = (x) => x) => `<ul class="mono scan-list">${items.slice(0, 50).map((x) => `<li>${esc(f(x))}</li>`).join('')}${items.length > 50 ? `<li>…</li>` : ''}</ul>`;
  box.innerHTML = `${(r.notes || []).map((n) => `<div class="callout warn">${esc(cap(n))}</div>`).join('')}<div class="callout">${esc(t('Last update of the library: {date}', { date: date(r.finished) }))}
    ${(r.unknown || []).length ? `<details><summary>${esc(plural(r.unknown.length, '{n} video not recognised (rename it “Title (Year)”)', '{n} videos not recognised (rename them “Title (Year)”)'))}</summary>${list(r.unknown)}</details>` : ''}
    ${(r.missing || []).length ? `<details><summary>${esc(plural(r.missing.length, '{n} file no longer found', '{n} files no longer found'))}</summary>${list(r.missing)}</details>` : ''}
    ${(r.errors || []).length ? `<details><summary>${esc(t('Errors'))}</summary>${list(r.errors, cap)}</details>` : ''}</div>`;
}

Object.assign(actions, {
  'lib-filter': (el) => { libFilter = el.dataset.f; viewLibrary($('#view')); },
  'lib-sort-menu': (el) => {
    const m = $('#lib-sort .menu');
    m.hidden = !m.hidden;
    el.setAttribute('aria-expanded', String(!m.hidden));
    if (!m.hidden) m.querySelector('[aria-checked=true]')?.focus();
  },
  'lib-sort': (el) => {
    const k = el.dataset.k;
    if (!k) libSort = { key: '', dir: 'desc' };
    else if (k === libSort.key) libSort = { key: k, dir: libSort.dir === 'asc' ? 'desc' : 'asc' };
    else libSort = { key: k, dir: SORT_FIRST[k] };
    viewLibrary($('#view'));
  },
  'lib-kind': (el) => { libKind = el.dataset.k; libFilter = 'all'; history.replaceState(null, '', '#/library/' + libKind); viewLibrary($('#view')); },
  scan: () => startScan(),
});
