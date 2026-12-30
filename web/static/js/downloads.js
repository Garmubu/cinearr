'use strict';
/* Downloads: every torrent in one table, as in a torrent client. A row is
   a download followed by Cinearr, whatever the client, or a torrent of the
   integrated client. The table is redrawn every few seconds, row by row:
   the sort, the filter, the scroll and the opened details stay. */

let dl = null; // last answer of the server (DownloadsView)
let dlFilter = 'all';
const dlOpen = new Map(); // hash → tab of the details shown
const dlDetail = {}; // "hash/tab" → { at, list, error }: files and trackers
let dlSort = null; // { key, desc }, null: the default order
try { dlSort = JSON.parse(localStorage.getItem('cinearr.downloads.sort')); } catch (e) { /* the default order */ }

const DL_STATES = () => ({ ...DL_STATE(), importing: t('Importing'), extracting: t('Extracting…'), checking: t('Checking the files'), seeding: t('Seeding') });
const DL_TAG = { downloading: 'q', metadata: 'q', checking: 'q', importing: 'q', extracting: 'q', stalled: 'warn', paused: 'warn', seeding: 'g', error: 'r' };
const MIB = 1 << 20;

// dlGroup is the filter a torrent belongs to: exactly one, besides "all".
function dlGroup(x) {
  if (x.state === 'error') return 'error';
  if (x.state === 'paused') return 'paused';
  if (x.state === 'seeding' || (x.state === 'checking' && x.done)) return 'seeding';
  return x.state === 'completed' ? 'completed' : 'downloading';
}
const DL_FILTERS = () => [['all', t('All the torrents')], ['downloading', t('Being downloaded')], ['seeding', t('Being seeded')],
  ['paused', t('Paused')], ['completed', t('Finished')], ['error', t('Errors')]];

// The peers and the rates of a torrent only mean something while it runs.
const dlRuns = (x) => !x.integrated || ['downloading', 'stalled', 'metadata', 'seeding'].includes(x.state);

/* The columns: key, title, value the rows are sorted by, content of the
   cell. "wide" columns go first when the window is narrow. */
const NONE = '–'; // not told by the client
const rate = (n) => (n == null ? NONE : size(n, true) + '/s');
function swarm(x, n, total) {
  if (!dlRuns(x) || n == null) return NONE;
  return `${n} (${total == null ? NONE : Math.max(total, n)})`;
}
const DL_COLUMNS = () => [
  { key: 'name', title: t('Name'), value: (x) => (x.title || x.name).toLocaleLowerCase(), cell: dlName },
  { key: 'size', title: t('Size'), value: (x) => x.size, cell: (x) => esc(x.size ? size(x.size) : NONE) },
  { key: 'progress', title: t('Progress'), value: (x) => x.progress, cell: dlProgress },
  { key: 'state', title: t('Status'), value: (x) => (DL_STATES()[x.state] || x.state), cell: dlState },
  { key: 'seeds', title: t('Seeds'), tip: t('Peers that have the whole torrent: connected, then announced by the trackers in brackets'),
    value: (x) => (dlRuns(x) ? x.seeds : null), cell: (x) => esc(swarm(x, x.seeds, x.swarmSeeds)) },
  { key: 'peers', title: t('Peers'), tip: t('Peers that are still downloading the torrent: connected, then announced by the trackers in brackets'),
    value: (x) => (dlRuns(x) ? x.peers : null), cell: (x) => esc(swarm(x, x.peers, x.swarmPeers)) },
  { key: 'down', title: t('Down speed'), value: (x) => (dlRuns(x) ? x.downRate : null), cell: (x) => esc(dlRuns(x) ? rate(x.downRate) : NONE) + (dlRuns(x) && x.upRate ? `<div class="dl-up muted">↑ ${esc(rate(x.upRate))}</div>` : '') },
  { key: 'up', title: t('Up speed'), value: (x) => (dlRuns(x) ? x.upRate : null), cell: (x) => esc(dlRuns(x) ? rate(x.upRate) : NONE) },
  { key: 'eta', title: t('Time left'), value: (x) => (dlLeft(x) ? (x.eta > 0 ? x.eta : Infinity) : null), cell: (x) => esc(dlEta(x)) },
  { key: 'uploaded', title: t('Shared'), tip: t('Total amount sent for this torrent'), value: (x) => x.uploaded, cell: (x) => esc(x.uploaded == null ? NONE : x.uploaded ? size(x.uploaded) : '0') },
  { key: 'ratio', title: t('Ratio'), value: (x) => x.ratio, cell: (x) => esc(dlRatio(x.ratio)) },
  { key: 'indexer', title: t('Indexer'), value: (x) => (x.indexer ? x.indexer.toLocaleLowerCase() : null), cell: (x) => (x.indexer ? `<div class="dl-site" title="${esc(x.indexer)}">${esc(x.indexer)}</div>` : NONE) },
];

const dlLeft = (x) => !['seeding', 'completed', 'importing', 'extracting'].includes(x.state) && x.progress < 1;
function dlEta(x) {
  if (!dlLeft(x)) return NONE;
  const s = eta(x.eta);
  return s === '—' ? '∞' : s;
}
const dlRatio = (r) => (r == null ? NONE : r.toLocaleString(LOCALES[LANG], { minimumFractionDigits: 2, maximumFractionDigits: 2 }));

function dlName(x) {
  const page = x.movie ? `#/movie/${x.movie}` : x.series ? `#/series/${x.series}` : '';
  const title = x.title ? `<a class="name" href="${page}" title="${esc(x.title)}">${esc(x.title)}</a><div class="rel-title muted" title="${esc(x.name)}">${esc(x.name)}</div>`
    : `<div class="rel-title name" title="${esc(x.name)}">${esc(x.name)}</div>`;
  const open = dlOpen.has(x.hash);
  return `<div class="dl-name"><button class="ghost dl-more" data-act="dl-open" data-hash="${esc(x.hash)}" aria-expanded="${open}" title="${esc(t('Details'))}" aria-label="${esc(t('Details'))}">${ICON.chevron}</button>
    <span class="dl-poster">${x.poster ? `<img src="${esc(IMG(x.poster, 'w92'))}" alt="">` : ''}</span><div class="dl-titles">${title}</div></div>`;
}

// dlNote is the error of a torrent, or that of its trackers while it finds
// nobody: shown under the row, across the table.
function dlNote(x) {
  if (x.error) return `<span class="bad-text">${esc(cap(x.error))}</span>`;
  return x.trackerError && !x.seeds && !x.peers && dlRuns(x) ? `<span class="warn-text">${esc(cap(x.trackerError))}</span>` : '';
}

function dlProgress(x) {
  const p = x.done ? 100 : Math.floor((x.progress || 0) * 100);
  return `<div class="dl-progress"><div class="progress"><i style="width:${p}%"></i></div><span>${p} %</span></div>`;
}

function dlState(x) {
  return `<span class="tag ${DL_TAG[x.state] || ''}">${esc(DL_STATES()[x.state] || x.state)}</span>${x.queue ? `<div class="dl-queue muted">${esc(t('#{n} in the queue', { n: x.queue }))}</div>` : ''}`;
}

// dlButtons are the actions: those of the integrated client, and the
// cancellation of a download of the library.
function dlButtons(x) {
  const b = (act, icon, label, cls = '', data = `data-hash="${esc(x.hash)}"`) => `<button class="ghost ${cls}" data-act="${act}" ${data} title="${esc(label)}" aria-label="${esc(label)}">${icon}</button>`;
  let out = '';
  if (x.integrated && !x.done) {
    out += x.paused || x.state === 'error' ? b('bt-resume', ICON.play, t('Resume')) : b('bt-pause', ICON.pause, t('Pause'));
    if (x.queue || x.paused) out += b('bt-top', ICON.top, t('Download now'));
  } else if (x.integrated) {
    out += x.state === 'seeding' ? b('bt-stop', ICON.pause, t('Stop seeding')) : b('bt-resume', ICON.play, t('Seed'));
  }
  if (x.share) out += b('bt-unshare', ICON.trash, t('Delete the sharing files'));
  if (x.followed) return out + (x.movie ? b('cancel', ICON.x, t('Cancel'), 'danger', `data-movie="${x.movie}"`) : b('sdl-cancel', ICON.x, t('Cancel'), 'danger', `data-series="${x.series}" data-hash="${esc(x.hash)}"`));
  return out + b('bt-remove', ICON.x, t('Remove'), 'danger');
}

/* -------------------------------------------------------------- details */

const TRACKER_STATE = () => ({ working: [t('Working'), 'ok-text'], waiting: [t('Not contacted yet'), 'muted'], error: [t('Error'), 'bad-text'], unused: [t('Not used'), 'muted'] });

function shareText(sh) {
  return sh.freeable >= MIB ? t('Separate copy: {size} freeable', { size: size(sh.freeable) }) : t('Same file as the library (no extra space)');
}

function dlDetails(x) {
  const tab = dlOpen.get(x.hash);
  const chip = (id, label) => `<button class="chip ${tab === id ? 'active' : ''}" role="tab" aria-selected="${tab === id}" data-act="dl-tab" data-hash="${esc(x.hash)}" data-t="${id}">${esc(label)}</button>`;
  const body = tab === 'general' ? dlGeneral(x) : dlList(x, tab);
  return `<div class="dl-details"><div class="chips" role="tablist">${chip('general', t('General'))}${chip('files', t('Files'))}${chip('trackers', t('Trackers'))}</div>${body}</div>`;
}

function dlGeneral(x) {
  const row = (label, value) => (value ? `<dt>${esc(label)}</dt><dd>${esc(value)}</dd>` : '');
  const seeding = x.state === 'seeding' && x.completed ? ` (${t('seeding for {time}', { time: ago(x.completed) })})` : '';
  return `<dl class="kv">${row(t('Release'), x.name)}${x.quality ? `<dt>${esc(t('Quality'))}</dt><dd><span class="tag q">${esc(x.quality)}</span>${hdrTags(x.hdr)}</dd>` : ''}
    ${row(t('Received'), x.integrated ? t('{done} of {size}', { done: size(x.progress * x.size, true), size: size(x.size) }) : '')}
    ${row(t('Transferred'), x.integrated ? t('{down} received, {up} sent', { down: size(x.downloaded, true), up: size(x.uploaded, true) }) : '')}
    ${row(t('Added'), date(x.added))}${row(t('Downloaded'), x.completed ? date(x.completed) + seeding : '')}
    ${row(t('Folder'), x.contentPath)}${row(t('Indexer'), x.indexer)}
    ${row(t('Tracker'), x.integrated ? cap(x.private ? t('private') : t('public')) : '')}
    ${row(t('Checked'), x.followed ? cap(x.checked ? t('safe content') : t('waiting for metadata')) : '')}
    ${row(t('Library'), x.share ? `${x.share.title} · ${shareText(x.share)}` : '')}</dl>`;
}

// dlList shows the files or the trackers, read when the tab is opened (and
// again every ten seconds for the trackers).
function dlList(x, tab) {
  const key = x.hash + '/' + tab;
  const d = dlDetail[key];
  if (!d || (!d.loading && Date.now() - d.at > (tab === 'trackers' ? 10000 : d.list?.length ? Infinity : 10000))) loadDlList(x.hash, tab);
  if (d?.error) return `<p class="bad-text">${esc(d.error)}</p>`;
  if (!d?.list) return `<p class="muted"><span class="spinner"></span> ${esc(t('Loading…'))}</p>`;
  if (!d.list.length) return `<p class="muted">${esc(tab === 'files' ? t('The list of the files is not known yet.') : t('No tracker'))}</p>`;
  const n = (v) => (v == null ? NONE : v);
  if (tab === 'files') {
    return `<table class="dl-sub"><thead><tr><th>${esc(t('Name'))}</th><th class="num">${esc(t('Size'))}</th></tr></thead><tbody>
      ${d.list.map((f) => `<tr><td class="rel-title">${esc(f.path)}</td><td class="num">${esc(size(f.size, true))}</td></tr>`).join('')}</tbody></table>`;
  }
  return `<table class="dl-sub"><thead><tr><th>${esc(t('Address'))}</th><th>${esc(t('Status'))}</th><th class="num">${esc(t('Seeds'))}</th><th class="num">${esc(t('Peers'))}</th></tr></thead><tbody>
    ${d.list.map((r) => {
      const [text, cls] = TRACKER_STATE()[r.status] || [NONE, 'muted'];
      return `<tr><td class="rel-title">${esc(r.site)}</td><td><span class="${cls}">${esc(text)}</span>${r.message ? `<div class="muted">${esc(cap(r.message))}</div>` : ''}</td><td class="num">${n(r.seeds)}</td><td class="num">${n(r.peers)}</td></tr>`;
    }).join('')}</tbody></table>`;
}

async function loadDlList(hash, tab) {
  const key = hash + '/' + tab;
  dlDetail[key] = { ...dlDetail[key], loading: true };
  try {
    const list = await api('GET', `/torrents/${encodeURIComponent(hash)}/${tab}`);
    dlDetail[key] = { at: Date.now(), list };
  } catch (e) { dlDetail[key] = { at: Date.now(), error: e.message }; }
  drawDownloads();
}

/* ---------------------------------------------------------------- page */

function viewDownloads(v) {
  v.innerHTML = `<div class="page"><div class="page-head"><h1>${esc(t('Downloads'))}</h1><div class="spacer"></div><div id="dl-top" class="muted"></div></div>
    <div id="dl-filters" class="chips"></div><div id="dl"></div></div>`;
  state.refresh = loadDownloads;
  if (dl) drawDownloads(); else setLoading($('#dl'));
  loadDownloads();
}

async function loadDownloads() {
  if (!$('#dl')) return;
  try { dl = await api('GET', '/torrents'); } catch (e) { return; }
  drawDownloads();
}

// dlOrder sorts the rows by the column chosen, the values not told last in
// both directions. By default: the downloads in progress (the active one,
// then the queue), then the others, the most recent first.
function dlOrder(list) {
  const recent = (a, b) => String(b.completed || b.added || '').localeCompare(String(a.completed || a.added || '')) || a.hash.localeCompare(b.hash);
  const col = dlSort && DL_COLUMNS().find((c) => c.key === dlSort.key);
  if (!col) {
    const rank = (x) => (['seeding', 'completed'].includes(dlGroup(x)) ? 2 : x.state === 'paused' || x.state === 'error' ? 1 : 0);
    return list.sort((a, b) => rank(a) - rank(b) || (a.queue || 0) - (b.queue || 0) || recent(a, b));
  }
  const way = dlSort.desc ? -1 : 1;
  return list.sort((a, b) => {
    const [x, y] = [col.value(a), col.value(b)];
    if (x == null || y == null) return (x == null) - (y == null) || recent(a, b);
    return way * (typeof x === 'string' ? x.localeCompare(y, LOCALES[LANG], { numeric: true }) : x === y ? 0 : x < y ? -1 : 1) || recent(a, b);
  });
}

function drawDownloads() {
  const box = $('#dl');
  if (!box || !dl) return;
  const all = dl.torrents;
  const total = (key) => { const known = all.filter((x) => x[key] != null); return known.length ? rate(known.reduce((a, x) => a + x[key], 0)) : NONE; };
  const net = dl.proxy ? t('through the proxy (VPN)') : dl.openPort ? t('port {port} open', { port: dl.openPort }) : dl.port ? t('listening on port {port}', { port: dl.port }) : t('no listening port');
  const dht = { on: plural(dl.dhtNodes || 0, 'DHT: {n} node', 'DHT: {n} nodes'), proxy: t('DHT stopped: proxy active'), off: t('DHT turned off') }[dl.dht];
  paint($('#dl-top'), `${all.length ? `<span class="dl-rates">↓ ${esc(total('downRate'))}</span><span class="dl-rates">↑ ${esc(total('upRate'))}</span>` : ''}${dl.integrated ? `<span>${esc(t('Integrated client'))} <span class="tag warn">${esc(t('beta'))}</span> ${esc(net)}</span>${dht ? `<span>${esc(dht)}</span>` : ''}
    ${dl.freeable >= MIB ? `<span>${esc(t('{size} freeable', { size: size(dl.freeable) }))}</span>` : ''}` : ''}`);
  const counts = {};
  all.forEach((x) => { counts[dlGroup(x)] = (counts[dlGroup(x)] || 0) + 1; });
  counts.all = all.length;
  paint($('#dl-filters'), all.length ? DL_FILTERS().map(([id, label]) => `<button class="chip ${dlFilter === id ? 'active' : ''}" data-act="dl-filter" data-f="${id}" aria-pressed="${dlFilter === id}">${esc(label)} <span class="n">${counts[id] || 0}</span></button>`).join('') : '');
  if (!all.length) {
    paint(box, `<div class="empty">${ICON.downloads}<h2>${esc(t('No download in progress'))}</h2><p>${te('Films and episodes appear here while {client} downloads them.', { client: clientName() })}</p></div>`);
    return;
  }
  const columns = DL_COLUMNS();
  const arrow = (c) => (dlSort?.key === c.key ? `<i>${dlSort.desc ? '▼' : '▲'}</i>` : '');
  const head = `<tr>${columns.map((c) => `<th class="c-${c.key}" aria-sort="${dlSort?.key === c.key ? (dlSort.desc ? 'descending' : 'ascending') : 'none'}"><button data-act="dl-sort" data-k="${c.key}" title="${esc(c.tip || c.title)}">${esc(c.title)}${arrow(c)}</button></th>`).join('')}<th class="c-act"></th></tr>`;
  let table = $('table.dl', box);
  if (!table) {
    box.innerHTML = '<table class="dl"><thead></thead></table>';
    box._html = null;
    table = $('table.dl', box);
  }
  paint($('thead', table), head);
  const rows = dlOrder(all.filter((x) => dlFilter === 'all' || dlGroup(x) === dlFilter));
  drawRows(table, rows.length ? rows.map((x) => [x.hash, `<tr class="dl-row ${dlNote(x) ? 'noted' : ''}" data-act="dl-open" data-hash="${esc(x.hash)}">${columns.map((c) => `<td class="c-${c.key}" data-label="${esc(c.title)}">${c.cell(x)}</td>`).join('')}<td class="c-act">${dlButtons(x)}</td></tr>
    ${dlNote(x) ? `<tr class="dl-note"><td colspan="${columns.length + 1}">${dlNote(x)}</td></tr>` : ''}
    ${dlOpen.has(x.hash) ? `<tr class="dl-open"><td colspan="${columns.length + 1}">${dlDetails(x)}</td></tr>` : ''}`])
    : [['none', `<tr><td colspan="${columns.length + 1}" class="muted dl-none">${esc(t('No torrent here.'))}</td></tr>`]]);
}

// drawRows gives each row a <tbody> of its own and only touches those that
// changed, so that the scroll, the focus and the pictures stay.
function drawRows(table, rows) {
  const old = new Map([...table.tBodies].map((b) => [b.dataset.row, b]));
  let after = table.tHead;
  rows.forEach(([key, html]) => {
    let body = old.get(key);
    old.delete(key);
    if (!body) {
      body = document.createElement('tbody');
      body.dataset.row = key;
    }
    if (body._html !== html) {
      const act = body.contains(document.activeElement) ? document.activeElement.dataset.act : '';
      body.innerHTML = html;
      body._html = html;
      if (act) $(`button[data-act="${act}"]`, body)?.focus({ preventScroll: true });
    }
    if (after.nextElementSibling !== body) after.after(body);
    after = body;
  });
  old.forEach((b) => b.remove());
}

async function btAction(hash, action, query = '') {
  try { await api('POST', `/torrents/${encodeURIComponent(hash)}/${action}${query}`); await loadDownloads(); } catch (e) { fail(e); }
}

// cancelDownload asks whether to blocklist the release too (off by default).
function cancelDownload(id) {
  const m = state.movies.find((x) => x.tmdbId === +id);
  cancelModal(m?.download?.releaseTitle || '', `/movies/${id}/cancel`);
}

Object.assign(actions, {
  'dl-open': (el, e) => {
    if (e.target.closest('a')) { location.hash = e.target.closest('a').getAttribute('href'); return; }
    if (dlOpen.has(el.dataset.hash)) dlOpen.delete(el.dataset.hash); else dlOpen.set(el.dataset.hash, 'general');
    drawDownloads();
  },
  'dl-tab': (el) => { dlOpen.set(el.dataset.hash, el.dataset.t); drawDownloads(); },
  'dl-filter': (el) => { dlFilter = el.dataset.f; drawDownloads(); },
  // a click sorts, a second one reverses, a third gives the default order back
  'dl-sort': (el) => {
    const key = el.dataset.k;
    const first = !['name', 'state', 'eta', 'indexer'].includes(key); // the largest first
    if (dlSort?.key !== key) dlSort = { key, desc: first };
    else dlSort = dlSort.desc === first ? { key, desc: !first } : null;
    try { localStorage.setItem('cinearr.downloads.sort', JSON.stringify(dlSort)); } catch (err) { /* kept until the page is closed */ }
    drawDownloads();
  },
  'bt-unshare': (el) => {
    const x = dl?.torrents.find((y) => y.hash === el.dataset.hash);
    const sh = x?.share;
    if (!sh) return;
    const effect = sh.freeable >= MIB ? t('Frees {size}.', { size: size(sh.freeable) }) : t('Stops seeding without freeing any space: these are the library files (hard link).');
    ask({ title: t('Delete the sharing files'), no: t('Back'), yes: t('Delete the sharing files'),
      body: `<p class="rel-title">${esc(x.name)}</p><p>${esc(t('The torrent is removed from the integrated client and its files are deleted from the download folder. {title} remains in the library and can still be played.', { title: sh.title }))}</p>
        <p><strong>${esc(effect)}</strong></p>${x.private ? `<p class="warn-text">${esc(t('Private tracker: your ratio on this tracker will no longer increase.'))}</p>` : ''}`,
      run: (m) => { m.close(); btAction(x.hash, 'remove', '?files=1'); } });
  },
  'bt-pause': (el) => btAction(el.dataset.hash, 'pause'),
  'bt-resume': (el) => btAction(el.dataset.hash, 'resume'),
  'bt-top': (el) => btAction(el.dataset.hash, 'top'),
  'bt-stop': (el) => btAction(el.dataset.hash, 'stop'),
  'bt-remove': (el) => {
    const x = dl?.torrents.find((y) => y.hash === el.dataset.hash);
    ask({ title: t('Remove the torrent'), no: t('Back'), yes: t('Remove'),
      body: `<p class="rel-title">${esc(x?.name || '')}</p><p>${esc(t('The torrent is removed from the integrated client. If Cinearr is tracking it, the download is cancelled.'))}</p>
        <label class="check"><input type="checkbox" id="bt-files">${esc(t('Also delete the downloaded files (only this torrent’s files in the download folder; the library is not affected)'))}</label>`,
      run: (m) => {
        const files = $('#bt-files')?.checked ? '?files=1' : '';
        m.close();
        btAction(el.dataset.hash, 'remove', files);
      } });
  },
  'sdl-cancel': (el) => {
    const s = state.series.find((x) => x.tmdbId === +el.dataset.series);
    const d = (s?.downloads || []).find((x) => x.hash.toUpperCase() === el.dataset.hash);
    if (d) cancelModal(d.releaseTitle || '', `/series/${el.dataset.series}/cancel?hash=${encodeURIComponent(d.hash)}`);
  },
});
