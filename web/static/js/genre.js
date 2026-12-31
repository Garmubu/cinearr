'use strict';
/* Page of a genre (#/genre/movie/horror): all its titles, loaded as one
   scrolls. That of a trade (#/genre/person/directing) lists its people, in one
   order. Only the cards near the screen are in the page; the others keep their
   place, empty, so that thousands of titles weigh no more than a few. */

// orders of the titles, as the server names them
const GENRE_SORTS = () => [['popularity', t('Popularity')], ['rating', t('Rating')], ['date', t('Release date')]];

// The list of the page: its titles, and the lines they make on screen, each with
// its top and its height. It stays when one of its titles is opened, for the way back.
let genre = null;

function newGenre(kind, key, sort, title) {
  genre?.abort.abort();
  genre = { kind, key, sort, title, items: [], byId: new Map(), next: '', loading: false, done: false, error: '', lines: [], shown: new Map(), abort: new AbortController() };
}

function viewGenre(v, kind, key) {
  if (kind !== 'tv' && kind !== 'person') kind = 'movie';
  const back = genre?.kind === kind && genre.key === key;
  const top = back ? history.state?.genre : undefined;
  if (top === undefined) newGenre(kind, key, 'popularity', back ? genre.title : '');
  discoverKind = kind;
  leaveList();
  v.innerHTML = `<div class="page">
    <div class="page-head genre-head"><button data-act="go-back">${ICON.back}${esc(t('Back'))}</button>
      <h1 id="genre-title"></h1>${kind === 'person' ? '' : `<span class="tag">${esc(kind === 'tv' ? t('Series') : t('Films'))}</span>
      <div class="chips" id="genre-sort">${GENRE_SORTS().map(([k, label]) => `<button class="chip" data-act="genre-sort" data-sort="${k}">${esc(label)}</button>`).join('')}</div>`}</div>
    <div id="genre"><div class="genre-probe" aria-hidden="true"><h2 class="genre-month">0</h2>
      <div class="posters">${emptyCard()}</div></div></div>
    <div id="genre-more" class="disc-more"></div></div>`;
  const box = $('#genre');
  let frame = 0;
  const scrolled = () => { frame ||= requestAnimationFrame(() => { frame = 0; drawGenre(); }); };
  v.addEventListener('scroll', scrolled, { passive: true });
  let width = box.clientWidth;
  const sized = new ResizeObserver(() => {
    if (!box.isConnected) { sized.disconnect(); v.removeEventListener('scroll', scrolled); return; }
    if (width !== box.clientWidth) { width = box.clientWidth; resizeGenre(); }
  });
  sized.observe(box);
  box.addEventListener('click', (e) => { if (e.target.closest('.person-card')) keepGenrePlace(); });
  showGenre();
  if (top) { v.scrollTop = top; drawGenre(); }
}

// showGenre puts the list in the page, instead of the one there was.
function showGenre() {
  const g = genre, box = $('#genre');
  $$('.genre-line', box).forEach((el) => el.remove());
  g.shown.clear();
  g.ask = posterQueue(box, () => g === genre, { found: (id, path) => {
    const x = g.byId.get(+id);
    x.posterWait = false;
    x.poster_path = path || x.poster_path;
  } });
  $$('#genre-sort .chip').forEach((c) => {
    c.classList.toggle('active', c.dataset.sort === g.sort);
    c.setAttribute('aria-pressed', c.dataset.sort === g.sort);
  });
  growGenre();
}

// growGenre shows what has just been received, or why there is nothing.
function growGenre() {
  const g = genre, more = $('#genre-more');
  if (!more) return; // the page was left meanwhile
  $('#genre-title').textContent = g.title;
  if (g.error && !g.items.length) {
    more.innerHTML = `<div class="empty">${g.kind === 'person' ? ICON.person : ICON.film}<h2>${esc(t('Could not query TMDB'))}</h2><p>${esc(g.error)}</p><p><a href="#/settings/general">${esc(t('Check the TMDB key'))}</a></p>
      <p><button data-act="genre-retry">${esc(t('Retry'))}</button></p></div>`;
  } else if (g.error) more.innerHTML = `<div class="muted">${esc(g.error)} <button class="small" data-act="genre-retry">${esc(t('Retry'))}</button></div>`;
  else more.innerHTML = g.done && !g.items.length ? `<p class="muted">${esc(t('Nothing for now.'))}</p>` : '';
  layGenre();
  drawGenre();
}

// layGenre places the titles: rows of cards, under the name of their month in
// the order of the dates. The sizes are those of a card and of a name that are
// always in the page, out of sight.
function layGenre() {
  const g = genre, box = $('#genre');
  const grid = $('.posters', box), look = getComputedStyle(grid);
  const cols = look.gridTemplateColumns.split(' ').length;
  const row = grid.getBoundingClientRect().height + parseFloat(look.rowGap), name = $('.genre-month', box).getBoundingClientRect().height;
  const monthOf = (x) => (g.sort === 'date' ? x.release_date.slice(0, 7) : '');
  let top = 0;
  g.lines = [];
  for (let from = 0, month = ''; from < g.items.length;) {
    if (monthOf(g.items[from]) !== month) {
      month = monthOf(g.items[from]);
      g.lines.push({ key: month, month, top, height: name });
      top += name;
    }
    let to = from + 1;
    while (to < from + cols && to < g.items.length && monthOf(g.items[to]) === month) to++;
    g.lines.push({ key: from + '-' + to, from, to, top, height: row });
    top += row;
    from = to;
  }
  box.style.height = top + 'px';
}

// aboveGenre is the height of the list that is above the screen.
function aboveGenre() { return $('#view').getBoundingClientRect().top - $('#genre').getBoundingClientRect().top; }

// drawGenre puts in the page the lines on screen, and those of a screen before
// and after; the others leave it. The next titles are asked two screens ahead.
function drawGenre() {
  const g = genre, box = $('#genre');
  if (!box) return;
  const above = aboveGenre(), screen = $('#view').clientHeight;
  const near = g.lines.filter((l) => l.top + l.height > above - screen && l.top < above + 2 * screen);
  const keys = new Set(near.map((l) => l.key));
  g.shown.forEach((el, key) => {
    if (keys.has(key) || el.contains(document.activeElement)) return;
    el.remove();
    g.shown.delete(key);
  });
  let last = $('.genre-probe', box);
  near.forEach((l) => {
    let el = g.shown.get(l.key);
    if (!el) {
      el = genreLine(l);
      g.shown.set(l.key, el);
      last.after(el);
    }
    el.style.top = l.top + 'px';
    last = el;
  });
  g.ask();
  if (box.clientHeight < above + 3 * screen) moreGenre();
}

function genreLine({ month, from, to }) {
  const el = document.createElement('div');
  if (month) {
    const [y, m] = month.split('-');
    el.className = 'genre-line';
    el.innerHTML = `<h2 class="genre-month">${esc(cap(new Date(y, m - 1).toLocaleDateString(LOCALES[LANG], { month: 'long', year: 'numeric' })))}</h2>`;
    return el;
  }
  el.className = 'genre-line posters';
  if (genre.kind === 'person') {
    el.innerHTML = genre.items.slice(from, to).map((p) => personCard(p, false)).join('');
    return el;
  }
  const library = genre.kind === 'tv' ? state.series : state.movies;
  el.innerHTML = genre.items.slice(from, to).map((x) => {
    const own = library.find((m) => m.tmdbId === x.id); // it may have been added since
    return summaryCard({ ...x, inLibrary: !!own, status: own?.status });
  }).join('');
  return el;
}

// resizeGenre places the titles again, the first one on screen staying there.
function resizeGenre() {
  const g = genre, above = aboveGenre();
  const first = above > 0 && g.lines.find((l) => l.to && l.top + l.height > above);
  layGenre();
  if (first) $('#view').scrollTop += g.lines.find((l) => l.to > first.from).top - first.top;
  drawGenre();
}

async function moreGenre() {
  const g = genre;
  if (g.loading || g.done || g.error) return;
  g.loading = true;
  setLoading($('#genre-more'), g.items.length ? t('Loading more…') : t('Loading…'));
  try {
    const r = await api('GET', `/discover/genre?kind=${g.kind}&genre=${encodeURIComponent(g.key)}&sort=${g.sort}&next=${encodeURIComponent(g.next)}`, undefined, g.abort.signal);
    // a title may come twice, as the order of TMDB changes while one scrolls
    r.results.filter((x) => !g.byId.has(x.id)).forEach((x) => { g.byId.set(x.id, x); g.items.push(x); });
    g.title = r.title;
    g.next = r.next;
    g.done = !r.next;
  } catch (e) { g.error = e.message; }
  g.loading = false;
  if (g === genre) growGenre();
}

// keepGenrePlace notes where the list is, for the way back from the page of a
// title.
function keepGenrePlace() {
  if (state.view === 'genre') history.replaceState({ genre: $('#view').scrollTop }, '');
}

Object.assign(actions, {
  // from its row in Discover, whose place is kept for the way back
  'genre-open': (el) => {
    const left = {};
    $$('#disc .drow').forEach((row) => { left[row.dataset.key] = $('.drow-items', row)?.scrollLeft; });
    history.replaceState({ rows: { top: $('#view').scrollTop, left } }, '');
    location.hash = el.getAttribute('href');
  },
  'genre-sort': (el) => {
    if (el.dataset.sort === genre.sort) return;
    newGenre(genre.kind, genre.key, el.dataset.sort, genre.title);
    $('#view').scrollTop = 0;
    showGenre();
  },
  'genre-retry': () => { genre.error = ''; moreGenre(); },
});
