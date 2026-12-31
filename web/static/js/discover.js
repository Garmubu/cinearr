'use strict';
/* Discover: TMDB rows, search and preview of films and series. The page of a
   genre is in genre.js, and the People tab in people.js. */

let discoverMode = 'trending';
let discoverKind = 'movie'; // movie, tv or person
let lookupTimer = null;

function summaryCard(s, rank) {
  const kind = s.kind || 'movie';
  // a poster still to be asked (posterQueue): its place stays empty until then
  const wait = s.posterWait ? ` data-wait="${esc(s.poster_path || '')}" data-lang="${esc(s.original_language)}"` : '';
  return `<div class="poster" data-act="preview" data-id="${s.id}" data-kind="${kind}"${wait}>
    <div class="img">${wait ? '' : posterImg(s.poster_path, s.title)}${rank ? `<span class="rank" aria-hidden="true">${rank}</span>` : ''}
      ${s.inLibrary ? `<span class="badge lib">${esc((kind === 'movie' && STATUS()[s.status]) || t('In library'))}</span>` :
        `${s.upcoming ? `<span class="badge wanted">${esc(kind === 'tv' ? t('Not aired yet') : t('Not released yet'))}</span>` : ''}<button class="primary small add" data-act="add" data-id="${s.id}" data-kind="${kind}">${ICON.plus}${esc(t('Add'))}</button>`}
    </div>
    <div class="t" title="${esc(s.title)}">${esc(s.title)}</div>
    <div class="y">${s.year || ''}${s.vote_average ? ` <span>★ ${s.vote_average.toFixed(1)}</span>` : ''}</div>${s.role ? `
    <div class="role" title="${esc(s.role)}">${esc(s.role)}</div>` : ''}
  </div>`;
}

// discoverHead is the top of the page: tabs and search. more is what follows them.
function discoverHead(more) {
  const tab = (kind, icon, label) => `<button class="tab ${discoverKind === kind ? 'active' : ''}" role="tab" aria-selected="${discoverKind === kind}" data-act="disc-kind" data-kind="${kind}">${icon}${esc(label)}</button>`;
  const hint = { movie: t('Search for a film (title, title and year, IMDb link or ID)'), tv: t('Search for a series (title, title and year, IMDb link or ID)'),
    person: t('Search for an actor, a director, a composer…') }[discoverKind];
  return `<div class="page-head">
      <h1>${esc(t('Discover'))}</h1>
      <div class="tabs seg" id="disc-kind" role="tablist">
        ${tab('movie', ICON.film, t('Films'))}
        ${tab('tv', ICON.tv, t('Series'))}
        ${tab('person', ICON.person, t('People'))}</div>
      <div class="searchbar">${ICON.discover}<input id="lookup" placeholder="${esc(hint)}" autocomplete="off"></div>
      ${more}
    </div>`;
}

function viewDiscover(v) {
  v.innerHTML = `<div class="page">
    ${discoverHead(`<div class="chips" id="disc-mode">
        <span class="chip ${discoverMode === 'trending' ? 'active' : ''}" data-act="disc-mode" data-mode="trending">${esc(t('Trending'))}</span>
        <span class="chip ${discoverMode === 'popular' ? 'active' : ''}" data-act="disc-mode" data-mode="popular">${esc(t('Popular'))}</span>
      </div>`)}
    <div id="disc-title" class="muted" style="margin:-8px 0 16px"></div>
    <div id="disc"></div></div>`;
  const input = $('#lookup');
  input.focus();
  if (discoverKind === 'person') input.value = peopleQuery;
  input.addEventListener('input', () => {
    clearTimeout(lookupTimer);
    if (discoverKind === 'person') peopleQuery = input.value;
    lookupTimer = setTimeout(() => loadDiscover(input.value.trim()), 350);
  });
  loadDiscover(input.value.trim());
}

// The results of a search load page after page (20 titles or people each) while the end of the
// grid is visible, so a large window is filled and scrolling continues.
const disc = { q: '', page: 0, loading: false, done: false, seen: new Set(), token: 0, observer: null, abort: new AbortController(), ask: null };
const DISC_MAX_PAGES = 25;

// leaveList gives up what is asked for the list on the page, which another one
// replaces, and returns the token of the new one.
function leaveList() {
  disc.abort.abort();
  disc.abort = new AbortController();
  if (disc.observer) disc.observer.disconnect();
  return ++disc.token;
}

async function loadDiscover(q) {
  clearTimeout(lookupTimer); // a search still to start is for the list being replaced
  const box = $('#disc');
  if (!box) return;
  if (!q) { loadRows(); return; }
  disc.q = q;
  disc.page = 0;
  disc.done = false;
  disc.loading = false;
  disc.seen = new Set();
  leaveList();
  $('#disc-title').textContent = '';
  box.innerHTML = '<div class="posters" id="disc-grid"></div><div id="disc-more" class="disc-more"></div>';
  disc.observer = new IntersectionObserver((entries) => { if (entries.some((e) => e.isIntersecting)) loadMoreDiscover(); },
    { root: $('#view'), rootMargin: '0px 0px 900px 0px' });
  disc.observer.observe($('#disc-more'));
  await loadMoreDiscover();
}

async function loadMoreDiscover() {
  const grid = $('#disc-grid');
  const more = $('#disc-more');
  if (!grid || !more || disc.loading || disc.done) return;
  disc.loading = true;
  const token = disc.token;
  const q = disc.q;
  const pageNum = disc.page + 1;
  setLoading(more, pageNum === 1 ? t('Loading…') : t('Loading more…'));
  try {
    const people = discoverKind === 'person';
    const r = await api('GET', `${people ? '/people?' : `/lookup?kind=${discoverKind}&`}q=${encodeURIComponent(q)}&page=${pageNum}`);
    if (token !== disc.token || !$('#disc-grid')) return;
    const list = r.results || [];
    const fresh = list.filter((x) => !disc.seen.has(x.id));
    fresh.forEach((x) => disc.seen.add(x.id));
    disc.page = pageNum;
    grid.insertAdjacentHTML('beforeend', fresh.map((x) => (people ? personCard(x) : summaryCard(x))).join(''));
    if (!r.more || pageNum >= DISC_MAX_PAGES || (!fresh.length && !r.hidden)) disc.done = true;
    const n = disc.seen.size;
    $('#disc-title').textContent = n || disc.done ? t(n === 1 ? '{n} result for “{q}”' : '{n} results for “{q}”', { n: n + (disc.done ? '' : '+'), q }) : '';
    more.innerHTML = '';
    if (!n && disc.done) {
      $('#disc').innerHTML = people ? `<div class="empty">${ICON.person}<h2>${esc(t('No one found'))}</h2><p>${esc(t('Check the spelling of the name.'))}</p></div>`
        : `<div class="empty">${ICON.film}<h2>${esc(discoverKind === 'tv' ? t('No series found') : t('No film found'))}</h2><p>${esc(t('Try the original title, or add the year.'))}</p></div>`;
      return;
    }
  } catch (e) {
    if (token !== disc.token) return;
    if (pageNum === 1) {
      $('#disc').innerHTML = `<div class="empty">${ICON.film}<h2>${esc(t('Could not query TMDB'))}</h2><p>${esc(e.message)}</p><p><a href="#/settings/general">${esc(t('Check the TMDB key'))}</a></p></div>`;
    } else {
      more.innerHTML = `<div class="muted">${esc(e.message)} <button class="small" data-act="disc-more">${esc(t('Retry'))}</button></div>`;
    }
    disc.done = pageNum === 1;
    return;
  } finally {
    if (token === disc.token) disc.loading = false;
  }
  // the window is not full yet: keep loading
  requestAnimationFrame(() => {
    const m = $('#disc-more');
    const view = $('#view');
    if (m && view && !disc.done && m.getBoundingClientRect().top < view.getBoundingClientRect().bottom + 900) loadMoreDiscover();
  });
}

// emptyCard is a card of the tab without anything, as high as the others can be.
const emptyCard = () => `<div class="poster"><div class="img"></div><div class="t">0</div>${discoverKind === 'person' ? '<div class="role">0<br>0</div>' : '<div class="y">0</div>'}</div>`;

// rowHtml shows a row of a tab. The name of a genre leads to all its titles, that
// of a trade to all its people. A row without cards (waiting for TMDB, in error,
// or empty) is as high as the others, so that none moves when it comes: ten empty
// cards, out of sight.
function rowHtml(row) {
  const name = row.key === 'top' ? esc(row.title) :
    `<a href="#/genre/${discoverKind}/${esc(row.key)}" data-act="genre-open">${esc(row.title)}${ICON.chevron}</a>`;
  const cards = row.items.map((x, i) => summaryCard(x, i + 1)).join('') + row.people.map((p) => personCard(p, false)).join('');
  return `<section class="drow${row.error ? ' failed' : ''}" data-key="${esc(row.key)}"><h2>${name}</h2>
    ${cards ? `<div class="drow-items">${cards}</div>` : `<div class="drow-held"><div class="drow-items">${emptyCard().repeat(10)}</div><div class="drow-note muted">${rowNote(row)}</div></div>`}</section>`;
}

const rowNote = ({ waiting, error }) => (waiting ? `<div class="loading"><span class="spinner"></span>${esc(t('Loading…'))}</div>` :
  error ? `${esc(cap(error))} <button class="small" data-act="row-retry">${esc(t('Retry'))}</button>` : esc(t('Nothing for now.')));

// putRows shows the rows that have just come: in their place when it was
// kept, else after the others, where a genre with nothing to show is left out.
function putRows(rows) {
  const box = $('#disc-rows');
  const place = (row) => $(`[data-key="${row.key}"]`, box);
  rows.forEach((row) => {
    if (place(row)) place(row).outerHTML = rowHtml(row);
    else if (row.waiting || row.error || row.items.length || row.people.length) box.insertAdjacentHTML('beforeend', rowHtml(row));
  });
}

// loadRows shows, when nothing is searched, the rows of the tab: the top 10
// of the week (Trending) and the top 10 of each genre, numbered, or ten people
// of each trade. Each row comes as soon as the server has it, all of them at
// once when it keeps them; the posters it does not know yet are asked apart.
// The series are prepared behind the films, and the people behind the series.
async function loadRows() {
  const box = $('#disc');
  if (!box) return;
  const token = leaveList(), { abort } = disc;
  const kind = discoverKind, mode = discoverMode;
  const still = () => token === disc.token && box.isConnected;
  disc.q = '';
  $('#disc-title').textContent = '';
  box.innerHTML = '<div id="disc-rows"></div><div id="disc-rest"></div>';
  const rows = $('#disc-rows'), rest = $('#disc-rest'); // rest is there until the last row
  // rows already known come at once: no spinner for them
  const spinner = setTimeout(() => setLoading(rest), 150);
  // the posters below the screen are asked after the rows, unless one of these is very slow
  let below = false;
  const askBelow = () => { below = true; disc.ask(); };
  const late = setTimeout(askBelow, 2000);
  disc.ask = posterQueue(rows, still, { below: () => below });
  let place = history.state?.rows; // on the way back from the page of a genre
  if (place) history.replaceState(null, '');
  try {
    await readLines('GET', `/discover/rows?kind=${kind}&type=${mode}`, abort.signal, (r) => {
      if (!still()) { abort.abort(); return; } // another page
      if (r.error) throw new Error(cap(r.error));
      putRows(r.rows);
      if (place && backToRows(rows, place)) place = null;
      disc.ask();
    });
    if (!still()) return;
    askBelow();
    rest.remove();
    if (!rows.firstChild) rows.innerHTML = `<p class="muted">${esc(t('Nothing for now.'))}</p>`;
    if (kind === 'movie') prepareSeries(mode);
    // the pages of the trades start with the Popular rows
    if (kind === 'person' && mode === 'trending') api('GET', '/discover/ahead?kind=person&type=popular').catch(() => { /* loaded when a page opens */ });
  } catch (e) {
    if (!still()) return;
    const retry = `<button data-act="disc-retry">${esc(t('Retry'))}</button>`;
    if (rows.firstChild) rest.innerHTML = `<div class="muted">${esc(e.message)} ${retry}</div>`;
    else {
      box.innerHTML = `<div class="empty">${ICON.film}<h2>${esc(t('Could not query TMDB'))}</h2><p>${esc(e.message)}</p><p><a href="#/settings/general">${esc(t('Check the TMDB key'))}</a></p>
        <p>${retry}</p></div>`;
    }
  } finally { clearTimeout(spinner); clearTimeout(late); }
}

// retryRows asks again for the rows that TMDB could not give; the others stay
// as they are.
async function retryRows() {
  const box = $('#disc'), token = disc.token, still = () => token === disc.token && box.isConnected;
  const failed = $$('.drow.failed', box);
  const note = (row, x) => { row.classList.toggle('failed', !!x.error); $('.drow-note', row).innerHTML = rowNote(x); };
  failed.forEach((row) => note(row, { waiting: true }));
  try {
    await readLines('GET', `/discover/rows?kind=${discoverKind}&type=${discoverMode}&again=${failed.map((row) => row.dataset.key).join(',')}`, disc.abort.signal, (r) => {
      if (!still()) return;
      putRows(r.rows);
      disc.ask();
    });
  } catch (e) {
    if (still()) failed.filter((row) => row.isConnected).forEach((row) => note(row, { error: e.message }));
  }
}

// backToRows puts the rows where they were when the page of a genre was
// opened. It returns true once there are enough of them.
function backToRows(box, place) {
  $$('.drow', box).forEach((row) => { if (place.left[row.dataset.key]) $('.drow-items', row).scrollLeft = place.left[row.dataset.key]; });
  const view = $('#view');
  view.scrollTop = place.top;
  return Math.abs(view.scrollTop - place.top) < 1;
}

// posterQueue asks for the posters of the cards of box that wait for one, ten
// at a time and those on screen first, while the list stays (still). The
// function it returns is to be called when there are cards to look at. below
// tells whether the posters that are not on screen may be asked yet; found is
// told each poster.
function posterQueue(box, still, { below = () => true, found } = {}) {
  const asked = new Map(); // the poster of each title, undefined until the answer
  const key = (c) => c.dataset.kind + c.dataset.id;
  let busy = 0;
  const work = async () => {
    busy++;
    while (still() && box.isConnected) {
      const waiting = $$('.poster[data-wait]', box).filter((c) => !asked.has(key(c)));
      if (!waiting.length) break;
      const v = $('#view').getBoundingClientRect();
      const onScreen = (c) => { const r = c.getBoundingClientRect(); return r.bottom > v.top && r.top < v.bottom && r.height; };
      const from = below() ? waiting.slice(Math.max(waiting.findIndex(onScreen), 0)) : waiting.filter(onScreen);
      if (!from.length) break;
      const { kind } = from[0].dataset;
      const cards = from.filter((c) => c.dataset.kind === kind).slice(0, 10);
      cards.forEach((c) => asked.set(key(c)));
      let posters = {};
      try {
        posters = (await api('GET', `/discover/posters?kind=${kind}&titles=${cards.map((c) => `${c.dataset.id}:${c.dataset.lang}`).join(',')}`)).posters;
      } catch (e) { /* the translated posters are shown */ }
      cards.forEach(({ dataset: { id } }) => {
        asked.set(kind + id, posters[id] || '');
        showPoster(box, kind, id, posters[id]);
        found?.(id, posters[id]);
      });
    }
    busy--;
  };
  return () => {
    $$('.poster[data-wait]', box).forEach((c) => { if (asked.get(key(c)) !== undefined) showPoster(box, c.dataset.kind, c.dataset.id, asked.get(key(c))); });
    for (let i = busy; i < 2; i++) work();
  };
}

// showPoster fills the cards of a title that wait for its poster: path, else
// the one given with the list.
function showPoster(box, kind, id, path) {
  $$(`.poster[data-wait][data-kind=${kind}][data-id="${id}"]`, box).forEach((c) => {
    $('.img', c).insertAdjacentHTML('afterbegin', posterImg(path || c.dataset.wait, $('.t', c).textContent));
    c.removeAttribute('data-wait');
  });
}

// prepareSeries has the server load the same tab of the series, behind the
// films, then puts the images of its first rows in the cache of the browser:
// the switch to the series is immediate. The people come last.
async function prepareSeries(mode) {
  try {
    const r = await api('GET', `/discover/ahead?kind=tv&type=${mode}`);
    r.rows.forEach((row) => row.items.forEach((x) => {
      if (x.poster_path && !x.posterWait) { const img = new Image(); img.fetchPriority = 'low'; img.src = IMG(x.poster_path); }
    }));
    await api('GET', `/discover/ahead?kind=person&type=${mode}`);
  } catch (e) { /* loaded when the tab opens */ }
}

// addMovie adds the film to the library; the search starts only when the
// user asks for it (or when "search on add" is enabled in the settings).
async function addMovie(id, el) {
  if (el) el.disabled = true;
  try {
    const m = await api('POST', '/movies', { tmdbId: +id, search: true });
    toast(state.settings?.searchOnAdd ? t('{title} added, looking for the best release…', { title: m.title }) : t('{title} added to the library', { title: m.title }), 'ok');
    markAdded('movie', m.tmdbId);
    await refreshStatus();
  } catch (e) { fail(e); if (el) el.disabled = false; }
}

// markAdded shows on the spot that a film or a series is in the library:
// the user stays on the page to add other titles (a click on the poster
// then opens its page).
function markAdded(kind, id) {
  document.querySelectorAll(`.poster[data-kind="${kind}"][data-id="${id}"] .add`).forEach((b) => {
    b.outerHTML = `<span class="badge lib">${esc(t('In library'))}</span>`;
  });
}

async function previewMovie(id) {
  const inLib = state.movies.find((m) => m.tmdbId === +id);
  if (inLib) { location.hash = '#/movie/' + id; return; }
  const m = modal({ title: t('Film'), body: `<div class="loading"><span class="spinner"></span>${esc(t('Loading…'))}</div>`, wide: true });
  try {
    const d = await api('GET', '/tmdb/' + id);
    const director = (d.credits?.crew || []).filter((c) => c.job === 'Director').map((c) => c.name).join(', ');
    const cast = (d.credits?.cast || []).slice(0, 8).map((c) => c.name).join(', ');
    const upcoming = !d.release_date || new Date(d.release_date) > new Date();
    m.el.querySelector('h2').textContent = `${d.title} (${d.year || '?'})`;
    m.body.innerHTML = `<div class="preview">
      <div class="preview-poster">${posterImg(d.poster_path, d.title, 'w500')}</div>
      <div class="grow">
        <div class="muted" style="margin-bottom:10px">${esc([d.year, d.runtime ? d.runtime + ' min' : '', (d.genres || []).map((g) => g.name).join(', ')].filter(Boolean).join(' · '))}${d.vote_average ? ` · ★ ${d.vote_average.toFixed(1)}` : ''}</div>
        ${upcoming ? `<div class="callout warn">${esc(t('This film is not released yet: no release can be found for now.'))}</div>` : ''}
        ${d.original_title && d.original_title !== d.title ? `<p class="muted">${esc(t('Original title:'))} <b>${esc(d.original_title)}</b></p>` : ''}
        <p>${esc(d.overview || t('No overview.'))}</p>
        ${director ? `<p class="muted">${esc(t('Directed by:'))} <b style="color:var(--text)">${esc(director)}</b></p>` : ''}
        ${cast ? `<p class="muted">${esc(t('Starring:'))} ${esc(cast)}</p>` : ''}
        ${d.imdb_id ? `<p class="muted">IMDb : <span class="mono">${esc(d.imdb_id)}</span></p>` : ''}
      </div></div>`;
    previewFooter(m, (btn) => addMovie(id, btn));
  } catch (e) { m.body.innerHTML = `<p class="bad-text">${esc(e.message)}</p>`; }
}

// previewFooter adds Close and "Add to the library" to the preview m of a
// film or a series.
function previewFooter(m, add) {
  const foot = document.createElement('footer');
  foot.innerHTML = `<button data-close2>${esc(t('Close'))}</button><button class="primary" data-addnow>${ICON.plus}${esc(t('Add to the library'))}</button>`;
  m.el.append(foot);
  foot.querySelector('[data-close2]').onclick = m.close;
  foot.querySelector('[data-addnow]').onclick = async (e) => { await add(e.currentTarget); m.close(); };
}

Object.assign(actions, {
  'disc-more': () => loadMoreDiscover(),
  'disc-retry': loadRows,
  'row-retry': retryRows,
  'disc-mode': (el) => { discoverMode = el.dataset.mode; $$('#disc-mode .chip').forEach((c) => c.classList.toggle('active', c === el)); if ($('#lookup')) $('#lookup').value = ''; peopleQuery = ''; loadDiscover(''); },
  'disc-kind': (el) => {
    const here = state.view !== 'person';
    if (here && discoverKind === el.dataset.kind) return;
    discoverKind = el.dataset.kind;
    peopleQuery = '';
    if (here) viewDiscover($('#view')); else location.hash = '#/discover';
  },
  add: (el, e) => { e.stopPropagation(); if (el.dataset.kind === 'tv') addSeries(el.dataset.id, el); else addMovie(el.dataset.id, el); },
  preview: (el) => { keepGenrePlace(); return el.dataset.kind === 'tv' ? previewSeries(el.dataset.id) : previewMovie(el.dataset.id); },
});
