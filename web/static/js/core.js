'use strict';
/* Cinearr — interface (vanilla JS, no build step). Every value coming from
   trackers, TMDB or the user is escaped with esc() before reaching the DOM.
   Texts are written in English and translated with t() (catalogs in
   internal/i18n/locales, served by /api/i18n/<code>). */

const $ = (s, el = document) => el.querySelector(s);
const $$ = (s, el = document) => [...el.querySelectorAll(s)];
const esc = (s) => String(s ?? '').replace(/[&<>"']/g, (c) => ({ '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;' }[c]));
const IMG = (p, size = 'w342') => (p ? `https://image.tmdb.org/t/p/${size}${p}` : '');
// cap starts a message with a capital letter: the messages of the server
// (Go errors) are written in lower case. A name that starts with a small
// letter followed by a capital (qBittorrent, µTorrent) is left as it is.
const cap = (s) => {
  s = String(s ?? '');
  if (!/^\p{Ll}/u.test(s) || /^.\p{Lu}/u.test(s)) return s;
  return s.charAt(0).toLocaleUpperCase() + s.slice(1);
};

// paint replaces the content of an element that is redrawn every few
// seconds without moving the user: nothing is touched when the content is
// the same; otherwise the scroll positions (the page and the inner .scroll
// boxes), the choices of the lists and fields with an id, the opened
// details and the content of the boxes filled afterwards (data-keep) are
// carried over. route() clears the memory of the page when it changes.
function paint(el, html) {
  if (!el || el._html === html) return false;
  const view = document.getElementById('view');
  const top = view ? view.scrollTop : 0;
  const inner = [...el.querySelectorAll('.scroll')].map((x) => [x.scrollTop, x.scrollLeft]);
  const kept = {};
  el.querySelectorAll('[data-keep]').forEach((x) => { kept[x.dataset.keep] = x.innerHTML; });
  const values = {};
  el.querySelectorAll('select[id], input[id]:not([type=checkbox]):not([type=file])').forEach((x) => { values[x.id] = x.value; });
  const open = new Set([...el.querySelectorAll('details[data-k][open]')].map((x) => x.dataset.k));
  el.innerHTML = html;
  el._html = html;
  el.querySelectorAll('[data-keep]').forEach((x) => { if (kept[x.dataset.keep] !== undefined) x.innerHTML = kept[x.dataset.keep]; });
  el.querySelectorAll('select[id], input[id]:not([type=checkbox]):not([type=file])').forEach((x) => {
    if (values[x.id] !== undefined && (x.tagName !== 'SELECT' || [...x.options].some((o) => o.value === values[x.id]))) x.value = values[x.id];
  });
  el.querySelectorAll('details[data-k]').forEach((x) => { if (open.has(x.dataset.k)) x.open = true; });
  el.querySelectorAll('.scroll').forEach((x, i) => { if (inner[i]) [x.scrollTop, x.scrollLeft] = inner[i]; });
  if (view) view.scrollTop = top;
  return true;
}

/* ------------------------------------------------------------ translation */
let LANG = 'en';
let DICT = {};
const LOCALES = { en: 'en-US', fr: 'fr-FR', es: 'es-ES', it: 'it-IT', de: 'de-DE', pt: 'pt-PT', 'pt-br': 'pt-BR' };
const UI_LANGUAGES = [['en', 'English'], ['fr', 'Français'], ['es', 'Español'], ['it', 'Italiano'], ['de', 'Deutsch'], ['pt', 'Português (Portugal)'], ['pt-br', 'Português (Brasil)']];

// t translates an English text; {name} placeholders are replaced by params
// (escape them first when the result goes into HTML).
function t(s, params) {
  let r = (LANG !== 'en' && DICT[s]) || s;
  if (params) r = r.replace(/\{(\w+)\}/g, (m, k) => (k in params ? String(params[k]) : m));
  return r;
}
// te is t() for HTML: the parameters are escaped.
function te(s, params) {
  const p = {};
  Object.entries(params || {}).forEach(([k, v]) => { p[k] = esc(v); });
  return t(s, p);
}

async function setLanguage(code) {
  code = UI_LANGUAGES.some(([c]) => c === code) ? code : 'en';
  if (code !== 'en') {
    try { DICT = await api('GET', '/i18n/' + code); } catch (e) { DICT = {}; }
  } else DICT = {};
  LANG = code;
  document.documentElement.lang = code;
  try { localStorage.setItem('cinearr.lang', code); } catch (e) { /* ignore */ }
}

async function request(method, path, body, signal) {
  const r = await fetch('/api' + path, {
    method, signal,
    headers: { 'Content-Type': 'application/json', 'X-Cinearr': '1' },
    body: body === undefined ? undefined : JSON.stringify(body),
  });
  if (r.ok) return r;
  // server mode: the session has ended, or the password must be changed
  if ((r.status === 401 || (r.status === 403 && state.status?.serverMode)) && !path.startsWith('/auth/')) { location.href = '/login'; }
  const j = await r.json().catch(() => ({}));
  throw new Error(cap(j.error || r.statusText));
}

async function api(method, path, body, signal) {
  return (await request(method, path, body, signal)).json().catch(() => ({}));
}

// readLines calls onLine with each JSON line of an answer, as it comes.
async function readLines(method, path, signal, onLine) {
  const reader = (await request(method, path, undefined, signal)).body.getReader();
  const dec = new TextDecoder();
  let buf = '';
  for (;;) {
    const { value, done } = await reader.read();
    if (done) break;
    buf += dec.decode(value, { stream: true });
    let i;
    while ((i = buf.indexOf('\n')) >= 0) {
      const line = buf.slice(0, i).trim();
      buf = buf.slice(i + 1);
      if (line) onLine(JSON.parse(line));
    }
  }
  if (buf.trim()) onLine(JSON.parse(buf));
}

// serverMode: Cinearr runs as a server (Docker, network); nothing runs on
// the computer of the user (no player, no native dialog).
function serverMode() { return !!state.status?.serverMode; }
function canPlay() { return state.status?.canPlay !== false; }

// fileLink is the download of the video of a film or an episode, shown
// instead of the playback when Cinearr runs as a server.
function fileLink(url, big) {
  return `<a class="btn primary${big ? ' big' : ''}" href="${esc(url)}" download>${ICON.downloads}${esc(t('Download the file'))}</a>`;
}

/* JavaScript errors are sent to the server log (Activity › Log). */
let clientErrors = 0;
function reportClientError(kind, message, source, line, col, stack) {
  if (++clientErrors > 20) return;
  fetch('/api/client-log', {
    method: 'POST', headers: { 'Content-Type': 'application/json', 'X-Cinearr': '1' },
    body: JSON.stringify({ kind, message: String(message || ''), source: source || '', line: line || 0, col: col || 0, stack: stack || '', page: location.hash }),
  }).catch(() => {});
}
window.addEventListener('error', (e) => reportClientError('error', e.message, e.filename, e.lineno, e.colno, e.error && e.error.stack));
window.addEventListener('unhandledrejection', (e) => {
  const r = e.reason || {};
  reportClientError('promise', r.message || String(r), '', 0, 0, r.stack);
});

const ICON = {
  discover: '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round"><circle cx="11" cy="11" r="7"/><path d="m20 20-3.5-3.5"/></svg>',
  library: '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linejoin="round"><rect x="3" y="4" width="18" height="16" rx="2"/><path d="M7 4v16M17 4v16M3 9h4M3 15h4M17 9h4M17 15h4"/></svg>',
  downloads: '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round"><path d="M12 3v12m0 0-4-4m4 4 4-4M4 17v2a2 2 0 0 0 2 2h12a2 2 0 0 0 2-2v-2"/></svg>',
  indexers: '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round"><circle cx="12" cy="12" r="9"/><path d="M3 12h18M12 3a14 14 0 0 1 0 18M12 3a14 14 0 0 0 0 18"/></svg>',
  activity: '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><path d="M3 12h4l3-8 4 16 3-8h4"/></svg>',
  settings: '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round"><circle cx="12" cy="12" r="3"/><path d="M19.4 15a1.7 1.7 0 0 0 .3 1.8l.1.1a2 2 0 1 1-2.8 2.8l-.1-.1a1.7 1.7 0 0 0-1.8-.3 1.7 1.7 0 0 0-1 1.5V21a2 2 0 1 1-4 0v-.1a1.7 1.7 0 0 0-1.1-1.5 1.7 1.7 0 0 0-1.8.3l-.1.1a2 2 0 1 1-2.8-2.8l.1-.1a1.7 1.7 0 0 0 .3-1.8 1.7 1.7 0 0 0-1.5-1H3a2 2 0 1 1 0-4h.1a1.7 1.7 0 0 0 1.5-1.1 1.7 1.7 0 0 0-.3-1.8l-.1-.1a2 2 0 1 1 2.8-2.8l.1.1a1.7 1.7 0 0 0 1.8.3H9a1.7 1.7 0 0 0 1-1.5V3a2 2 0 1 1 4 0v.1a1.7 1.7 0 0 0 1 1.5 1.7 1.7 0 0 0 1.8-.3l.1-.1a2 2 0 1 1 2.8 2.8l-.1.1a1.7 1.7 0 0 0-.3 1.8V9a1.7 1.7 0 0 0 1.5 1H21a2 2 0 1 1 0 4h-.1a1.7 1.7 0 0 0-1.5 1z"/></svg>',
  pause: '<svg viewBox="0 0 24 24" fill="currentColor"><rect x="6" y="5" width="4" height="14" rx="1"/><rect x="14" y="5" width="4" height="14" rx="1"/></svg>',
  top: '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><path d="M5 4h14M12 20V9m0 0-5 5m5-5 5 5"/></svg>',
  stop: '<svg viewBox="0 0 24 24" fill="currentColor"><rect x="5.5" y="5.5" width="13" height="13" rx="1.5"/></svg>',
  volume: '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><path d="M4 9.5v5h3.5L12 19V5L7.5 9.5zM15.5 9a4 4 0 0 1 0 6M18 6.5a8 8 0 0 1 0 11"/></svg>',
  play: '<svg viewBox="0 0 24 24" fill="currentColor"><path d="M7 4.5v15a1 1 0 0 0 1.5.86l12.5-7.5a1 1 0 0 0 0-1.72L8.5 3.64A1 1 0 0 0 7 4.5z"/></svg>',
  person: '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round"><circle cx="12" cy="8" r="4"/><path d="M4 21a8 8 0 0 1 16 0"/></svg>',
  back: '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><path d="M19 12H5m0 0 6-6m-6 6 6 6"/></svg>',
  plus: '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.4" stroke-linecap="round"><path d="M12 5v14M5 12h14"/></svg>',
  bolt: '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linejoin="round"><path d="M13 2 4 14h7l-1 8 9-12h-7z"/></svg>',
  list: '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round"><path d="M8 6h13M8 12h13M8 18h13M3 6h.01M3 12h.01M3 18h.01"/></svg>',
  trash: '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round"><path d="M3 6h18M8 6V4h8v2M6 6l1 14h10l1-14"/></svg>',
  folder: '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linejoin="round"><path d="M3 7a2 2 0 0 1 2-2h4l2 2h8a2 2 0 0 1 2 2v8a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2z"/></svg>',
  sub: '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round"><rect x="3" y="5" width="18" height="14" rx="2"/><path d="M7 15h4M14 15h3M7 11h2M12 11h5"/></svg>',
  check: '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.4" stroke-linecap="round" stroke-linejoin="round"><path d="m5 12.5 4.5 4.5L19 7.5"/></svg>',
  x: '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.2" stroke-linecap="round"><path d="M6 6l12 12M18 6 6 18"/></svg>',
  sort: '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><path d="M7 4v16M3 16l4 4 4-4M17 20V4M13 8l4-4 4 4"/></svg>',
  refresh: '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round"><path d="M20 11a8 8 0 1 0-2.3 5.7M20 4v7h-7"/></svg>',
  undo: '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><path d="M9 14 4 9l5-5M4 9h10a6 6 0 0 1 0 12h-3"/></svg>',
  shield: '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linejoin="round"><path d="M12 3 4 6v6c0 5 3.5 8 8 9 4.5-1 8-4 8-9V6z"/><path d="m9 12 2 2 4-4"/></svg>',
  film: '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.6"><rect x="3" y="3" width="18" height="18" rx="2"/><path d="M7 3v18M17 3v18M3 8h4M3 12h4M3 16h4M17 8h4M17 12h4M17 16h4"/></svg>',
  tv: '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.6"><rect x="2.5" y="6" width="19" height="13" rx="2"/><path d="M8 2.5l4 3.5 4-3.5M8 22h8"/></svg>',
  chevron: '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><path d="M6 9l6 6 6-6"/></svg>',
  globe: '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round"><circle cx="12" cy="12" r="9"/><path d="M3 12h18M12 3c2.5 2.7 3.8 5.7 3.8 9S14.5 18.3 12 21c-2.5-2.7-3.8-5.7-3.8-9S9.5 5.7 12 3z"/></svg>',
};

const state = { status: null, settings: null, movies: [], series: [], qualities: [], refresh: null, view: '' };

/* ---------------------------------------------------------------- helpers */
function toast(msg, kind = '') {
  const el = document.createElement('div');
  el.className = 'toast ' + kind;
  el.textContent = cap(msg);
  $('#toasts').append(el);
  setTimeout(() => el.remove(), kind === 'bad' ? 7000 : 4000);
}
const fail = (e) => toast(e.message || String(e), 'bad');
const clientName = () => state.status?.client || t('the torrent client');

// size shows a number of bytes ("—" for none, "0 B" with zero set).
function size(n, zero = false) {
  const u = LANG === 'fr' ? ['o', 'Ko', 'Mo', 'Go', 'To'] : ['B', 'KB', 'MB', 'GB', 'TB'];
  if (!n) return zero ? '0 ' + u[0] : '—';
  let i = 0;
  while (n >= 1024 && i < u.length - 1) { n /= 1024; i++; }
  return (i >= 3 ? n.toLocaleString(LOCALES[LANG], { minimumFractionDigits: 2, maximumFractionDigits: 2 }) : Math.round(n)) + ' ' + u[i];
}
function speed(n) { return n ? size(n) + '/s' : '—'; }
function eta(s) {
  if (!s || s < 0 || s >= 8640000) return '—';
  const h = Math.floor(s / 3600), m = Math.floor((s % 3600) / 60);
  return h ? `${h} h ${m} min` : `${m} min`;
}
function ago(d) {
  const ts = new Date(d).getTime();
  if (!ts || ts < 0) return '—';
  const s = (Date.now() - ts) / 1000;
  if (s < 3600) return t('{n} min', { n: Math.max(1, Math.round(s / 60)) });
  if (s < 86400) return t('{n} h', { n: Math.round(s / 3600) });
  if (s < 86400 * 60) return t('{n} d', { n: Math.round(s / 86400) });
  if (s < 86400 * 730) return t('{n} mo', { n: Math.round(s / (86400 * 30)) });
  return t('{n} y', { n: Math.round(s / (86400 * 365)) });
}
// safeUrl keeps only web links (http, https) from sites and providers.
const safeUrl = (u) => (/^https?:\/\//i.test(String(u || '').trim()) ? String(u).trim() : '');

function date(d) { const x = new Date(d); return isNaN(x) ? '' : x.toLocaleString(LOCALES[LANG], { dateStyle: 'short', timeStyle: 'short' }); }
// dayDate shows a day ("2026-12-07"): read in local time, so that it is not
// the day before west of Greenwich.
function dayDate(d) { const x = new Date(/^\d{4}-\d{2}-\d{2}$/.test(d) ? d + 'T00:00:00' : d); return isNaN(x) ? '' : x.toLocaleDateString(LOCALES[LANG], { dateStyle: 'medium' }); }

// testInto runs the test of a dialog: a spinner in out while fn runs, then
// "✓" and the text fn returns, or the error; btn is disabled meanwhile.
async function testInto(out, btn, fn) {
  btn.disabled = true;
  out.innerHTML = `<span class="spinner"></span> ${esc(t('Testing…'))}`;
  try { out.innerHTML = `<span class="ok-text">✓ ${esc(await fn())}</span>`; }
  catch (err) { out.innerHTML = `<span class="bad-text">${esc(err.message)}</span>`; }
  btn.disabled = false;
}
const plural = (n, one, many) => t(n === 1 ? one : many, { n });

const STATUS = () => ({ available: t('Available'), downloading: t('Downloading'), importing: t('Importing'), wanted: t('Wanted'), failed: t('Failed') });
// download states reported by the torrent client
const DL_STATE = () => ({ paused: t('Paused'), stalled: t('Stalled'), queued: t('Queued'), metadata: t('Fetching metadata'), completed: t('Completed'), error: t('Error'), downloading: t('Downloading') });
function statusBadge(m) {
  let label = STATUS()[m.status] || m.status;
  let cls = m.status;
  if (m.status === 'downloading' && m.download) {
    const st = m.download.state;
    if (st && st !== 'downloading' && DL_STATE()[st]) { label = DL_STATE()[st]; cls = st === 'error' ? 'failed' : 'wanted'; }
    label += ' ' + Math.floor((m.download.progress || 0) * 100) + ' %';
  }
  if (m.status === 'importing' && m.download?.extracting) label = t('Extracting…');
  return `<span class="badge ${esc(cls)}">${esc(label)}</span>`;
}
const KIND = () => ({ added: t('added'), grabbed: t('grabbed'), imported: t('imported'), upgraded: t('upgraded'), failed: t('failed'), blocked: t('blocked'),
  warning: t('warning'), scan: t('scan'), moved: t('folder'), refresh: t('pages'), cancelled: t('cancelled'), removed: t('removed'), deleted: t('deleted'), subtitle: t('subtitle'), played: t('played'), cleanup: t('cleanup'), restored: t('restored'), 'cross-seed': t('cross-seed') });
const kindTag = (k) => `<span class="tag ${['imported', 'subtitle', 'restored'].includes(k) ? 'g' : k === 'failed' || k === 'blocked' ? 'r' : ''}">${esc(cap(KIND()[k] || k))}</span>`;
// hdrTags are the formats of HDR of a video, next to its quality.
const hdrTags = (list) => (list || []).map((x) => `<span class="tag h" title="${esc(x === 'Dolby Vision' && list.length === 1 ?
  t('The colours may be wrong on a screen or a player that does not support Dolby Vision') : t('HDR image: needs an HDR screen'))}">${esc(x)}</span>`).join('');
function posterImg(path, title, sz) {
  return path ? `<img loading="lazy" src="${esc(IMG(path, sz))}" alt="">` : `<div class="noimg">${esc(title)}</div>`;
}
function setLoading(el, text) { el.innerHTML = `<div class="loading"><span class="spinner"></span>${esc(text || t('Loading…'))}</div>`; }

function modal({ title, body = '', footer = '', wide = false, onClose }) {
  const root = $('#modal-root');
  const wrap = document.createElement('div');
  wrap.className = 'backdrop';
  wrap.innerHTML = `<div class="modal ${wide ? 'wide' : ''}" role="dialog" aria-modal="true">
    <header><h2>${esc(title)}</h2><button class="ghost small" data-close aria-label="${esc(t('Close'))}">${ICON.x}</button></header>
    <div class="body">${body}</div>${footer ? `<footer>${footer}</footer>` : ''}</div>`;
  const close = () => { wrap.remove(); document.removeEventListener('keydown', onKey); onClose && onClose(); };
  const onKey = (e) => { if (e.key === 'Escape') close(); };
  wrap.addEventListener('mousedown', (e) => { if (e.target === wrap) close(); });
  wrap.querySelector('[data-close]').addEventListener('click', close);
  document.addEventListener('keydown', onKey);
  root.append(wrap);
  return { el: wrap.querySelector('.modal'), body: wrap.querySelector('.body'), close };
}

// ask opens a dialog with two buttons: the first one closes it, the second
// one (yes) runs run(dialog, button), which closes it when it is done.
function ask({ title, body, yes, no = t('Cancel'), danger = false, onClose, run }) {
  const m = modal({ title, body, onClose, footer: `<button data-no>${esc(no)}</button><button class="${danger ? 'danger' : 'primary'}" data-yes>${esc(yes)}</button>` });
  m.el.querySelector('[data-no]').onclick = m.close;
  m.el.querySelector('[data-yes]').onclick = (e) => run(m, e.currentTarget);
  return m;
}

function confirmBox(title, html, okLabel) {
  return new Promise((resolve) => {
    ask({ title, body: `<p>${html}</p>`, yes: okLabel || t('Confirm'), onClose: () => resolve(false), run: (m) => { resolve(true); m.close(); } });
  });
}

async function pick(dir, title) {
  try {
    const r = await api('POST', `/fs/pick?type=${dir ? 'dir' : 'file'}&title=${encodeURIComponent(title)}`);
    return r.path || '';
  } catch (e) { fail(e); return ''; }
}

/* ------------------------------------------------------------- navigation */
const NAV = () => [
  ['discover', t('Discover'), ICON.discover],
  ['library', t('Library'), ICON.library],
  ['downloads', t('Downloads'), ICON.downloads],
  ['indexers', t('Indexers'), ICON.indexers],
  ['activity', t('Activity'), ICON.activity],
  ['settings', t('Settings'), ICON.settings],
];

function renderNav() {
  const active = ['person', 'genre'].includes(state.view) ? 'discover' : state.view;
  const dl = state.movies.filter((m) => m.download).length + state.series.reduce((a, x) => a + (x.downloads || []).length, 0);
  $('#nav').innerHTML = NAV().map(([id, label, icon]) =>
    `<a href="#/${id}" class="${active === id ? 'active' : ''}">${icon}<span>${esc(label)}</span>${id === 'downloads' && dl ? `<span class="count">${dl}</span>` : ''}</a>`).join('');
  const s = state.status;
  if (!s) return;
  const qOk = !s.syncError;
  document.body.classList.toggle('server-mode', !!s.serverMode);
  $('#side-status').innerHTML = `
    ${s.setupDone ? `<div title="${esc(cap(s.syncError))}"><span class="dot ${qOk ? 'ok' : 'bad'}"></span>${esc(qOk ? t('{name} connected', { name: clientName() }) : t('{name} unreachable', { name: clientName() }))}</div>` : ''}
    ${s.canPlay === false ? '' : `<div><span class="dot ${s.playerFound ? 'ok' : 'bad'}"></span>${esc(s.playerFound ? t('Player ready') : t('Player not found'))}</div>`}
    <div><span class="dot ${s.indexers ? 'ok' : 'bad'}"></span>${esc(plural(s.indexers, '{n} indexer', '{n} indexers'))}</div>
    ${(s.keyProblems || []).map((p) => `<a href="#/settings/${esc(p.tab)}" title="${esc(p.message)}"><span class="dot bad"></span>${esc(t('{name}: key to replace', { name: p.service }))}</a>`).join('')}
    ${s.serverMode ? `<a href="#" data-act="logout">${esc(t('Sign out'))}</a>` : ''}
    <div class="muted" style="margin-top:6px">v${esc(s.version)}${s.beta ? ` <span class="tag">${esc(t('beta'))}</span>` : ''}</div>`;
}

async function refreshStatus() {
  try {
    const [st, movies, series] = await Promise.all([api('GET', '/status'), api('GET', '/movies'), api('GET', '/series')]);
    state.status = st;
    state.movies = movies;
    state.series = series;
    if (st.scanning) scanWasRunning = true;
    else if (scanWasRunning) { scanWasRunning = false; scanFinished(); }
    renderNav();
    drawCast();
    checkCrash();
    checkKeyProblems();
    if (state.refresh) state.refresh();
  } catch (e) { /* server restarting */ }
}

// checkKeyProblems tells the user, once per session and service, that a
// key provided with Cinearr is refused, and leads to the settings where
// they can enter their own.
const keyProblemsShown = new Set();
function checkKeyProblems() {
  const s = state.status;
  if (!s || !s.setupDone || state.view === 'setup' || document.querySelector('#modal-root .modal')) return;
  const p = (s.keyProblems || []).find((x) => !keyProblemsShown.has(x.service));
  if (!p) return;
  keyProblemsShown.add(p.service);
  const m = modal({ title: t('{name} refuses the key provided with Cinearr', { name: p.service }),
    body: `<p>${esc(p.message)}</p><p class="muted">${esc(t('Your own key is free and only takes a few minutes to create. Cinearr uses it instead of the built-in one.'))}</p>`,
    footer: `<button data-later>${esc(t('Later'))}</button><a class="btn primary" href="#/settings/${esc(p.tab)}" data-go>${esc(t('Open the settings'))}</a>` });
  m.el.querySelector('[data-later]').onclick = () => m.close();
  m.el.querySelector('[data-go]').addEventListener('click', () => m.close());
}

// keyProblem returns the warning shown in a settings tab when the built-in
// key of one of its services is refused.
function keyProblem(tab) {
  return ((state.status && state.status.keyProblems) || []).filter((p) => p.tab === tab)
    .map((p) => `<div class="callout warn">${esc(p.message)}</div>`).join('');
}

let crashShown = false;
function checkCrash() {
  const s = state.status;
  if (!s || !s.crash || crashShown) return;
  crashShown = true;
  const m = modal({ title: t('Unexpected stop detected'), wide: true,
    body: `<p>${te('Cinearr ran into an error on {date}. The technical details were saved.', { date: date(s.crash) })}</p>
      <p class="muted">${esc(t('Export a diagnostic (log, version, settings without passwords or keys) to report it.'))}</p>
      <details><summary class="muted" style="cursor:pointer">${esc(t('Show details'))}</summary><pre class="logview" id="crash-report">${esc(t('Loading…'))}</pre></details>`,
    footer: `<button data-ack>${esc(t('Do not show again'))}</button><a class="btn primary" href="/api/diagnostic" download data-dl>${esc(t('Export a diagnostic'))}</a>` });
  api('GET', '/crash').then((r) => { const el = $('#crash-report'); if (el) el.textContent = r.report || t('(empty)'); }).catch(() => {});
  m.el.querySelector('[data-ack]').onclick = async () => { try { await api('POST', '/crash/ack'); } catch (e) { fail(e); } m.close(); };
  m.el.querySelector('[data-dl]').addEventListener('click', () => toast(t('Diagnostic saved in your Downloads folder')));
}

// ---- settings not saved
// settingsDirty compares the edited settings (with the fields of the visible
// tab) to the saved ones. Empty values ('', [], {}, null) count as absent
// and the allowed qualities as a set, so that merely showing a tab is not a
// change.
function canonical(v) {
  if (Array.isArray(v)) {
    const out = v.map(canonical);
    return out.every((x) => typeof x === 'number') ? out.sort((a, b) => a - b) : out;
  }
  if (v && typeof v === 'object') {
    const out = {};
    Object.keys(v).sort().forEach((k) => {
      const x = canonical(v[k]);
      const empty = x === '' || x == null || (Array.isArray(x) && !x.length) || (typeof x === 'object' && !Array.isArray(x) && !Object.keys(x).length);
      if (!empty) out[k] = x;
    });
    return out;
  }
  return v;
}
function settingsDirty() {
  if (state.view !== 'settings' || !edit || !state.settings || !$('#set-body')) return false;
  readTab();
  return JSON.stringify(canonical(edit)) !== JSON.stringify(canonical(state.settings));
}

let unsavedPending = ''; // where the user wanted to go
let leavingSettings = false; // the changes were saved or discarded: the next route lets go
function showUnsaved() {
  let box = $('#unsaved');
  if (!box) {
    box = document.createElement('div');
    box.id = 'unsaved';
    box.className = 'unsaved';
    box.setAttribute('role', 'alert');
    box.innerHTML = `<div class="unsaved-text">${esc(t('You have unsaved changes'))}</div>
      <div class="row"><button class="small" data-unsaved="discard">${esc(t('Discard the changes'))}</button>
      <button class="small primary" data-unsaved="save">${esc(t('Save'))}</button></div>`;
    $('#toasts').prepend(box);
    box.querySelector('[data-unsaved=save]').addEventListener('click', async (e) => {
      e.currentTarget.disabled = true;
      try { await saveSettings(true); toast(t('Settings saved'), 'ok'); leaveSettings(); } catch (err) { fail(err); e.currentTarget.disabled = false; }
    });
    box.querySelector('[data-unsaved=discard]').addEventListener('click', () => {
      startEdit(state.settings);
      drawSettingsTab(); // the fields show the saved values again
      leaveSettings();
    });
    return;
  }
  // a new attempt: the box shakes (not with reduced motion, see app.css)
  box.classList.remove('shake');
  void box.offsetWidth;
  box.classList.add('shake');
}
function hideUnsaved() { $('#unsaved')?.remove(); }
// leaveSettings goes where the user wanted once the changes are saved or
// discarded.
function leaveSettings() {
  hideUnsaved();
  const to = unsavedPending;
  unsavedPending = '';
  if (to && to !== location.hash) {
    leavingSettings = true;
    location.hash = to;
  } else drawSettingsTab();
}

let routeHash = location.hash; // hash of the page shown, restored when leaving is refused
function route() {
  const h = location.hash.replace(/^#\/?/, '') || 'discover';
  const [view, ...args] = h.split('/');
  if (state.status && !state.status.setupDone && view !== 'setup') { location.hash = '#/setup'; return; }
  // leaving the settings (or opening them again, which reloads them) with
  // changes not saved: the page stays; the tabs of the settings keep the
  // changes and do not go through here
  const leaving = leavingSettings;
  leavingSettings = false;
  if (!leaving && state.view === 'settings' && settingsDirty()) {
    unsavedPending = location.hash;
    history.replaceState(null, '', routeHash);
    showUnsaved();
    return;
  }
  hideUnsaved();
  routeHash = location.hash;
  state.view = view;
  state.refresh = null;
  historyCache.at = 0;
  renderNav();
  const v = $('#view');
  v.scrollTop = 0;
  v._html = null;
  const views = { discover: viewDiscover, genre: viewGenre, person: viewPerson, library: viewLibrary, movie: viewMovie, series: viewSeries, downloads: viewDownloads, indexers: viewIndexers, settings: viewSettings, activity: viewActivity, setup: viewSetup };
  (views[view] || viewDiscover)(v, ...args);
}

// movieId is the TMDB id of the film or the series of the page shown.
function movieId() { return +(location.hash.split('/')[2] || 0); }

/* ---------------------------------------------------------------- actions */
// Clicks are delegated (strict CSP, no inline handler): an element with
// data-act="name" runs actions[name](element, event). Each view adds its
// own actions to the table.
const actions = {};

Object.assign(actions, {
  'run-update': async () => {
    try { await api('POST', '/update'); toast(t('The updater is starting: follow its instructions.'), 'ok'); } catch (e) { fail(e); }
  },
  pick: async (el) => { const p = await pick(true, t('Choose a folder')); if (p) { $('#' + el.dataset.target).value = p; } },
});
