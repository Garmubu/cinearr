'use strict';
/* Manual search of a film, an episode or a season. The results come as the
   indexers answer (a stream of JSON lines, /search/stream): each line holds
   every release found so far, evaluated and ranked as in the final list.
   Every indexer is queried; the releases of the private trackers are shown
   on demand ("Private indexers"), ranked among the others. */

// lastDecisions are the rows of the table on screen: the download buttons
// point at them by index.
let lastDecisions = [];
let currentSearch = null; // the manual search open, if any

// manualSearch opens the window of a manual search. path is the streamed
// search, grabAttrs the attributes of the download buttons, series adds the
// episodes column.
async function manualSearch(title, path, grabAttrs, series) {
  const ctrl = new AbortController();
  const v = { ctrl, data: null, showPrivate: false, held: false, grabAttrs, series, error: '' };
  const m = modal({ title, wide: true,
    body: `<div class="dt-head"></div><div class="dt-body"><div class="loading"><span class="spinner"></span>${esc(t('Querying the indexers… (up to a minute)'))}</div></div><div class="dt-foot"></div>`,
    // closing the window stops the search on the server
    onClose: () => { ctrl.abort(); if (currentSearch === v) currentSearch = null; } });
  v.box = m.body;
  currentSearch = v;
  lastDecisions = [];
  try {
    await readLines('/api' + path, ctrl.signal, (p) => {
      if (p.error) { v.error = p.error; drawSearchFoot(v); return; }
      searchUpdate(v, p);
    });
  } catch (e) {
    if (e.name === 'AbortError') return;
    if (v.data) { v.error = e.message; drawSearchFoot(v); } else m.body.innerHTML = `<p class="bad-text">${esc(e.message)}</p>`;
  }
}

// closeManualSearch closes the window after a download was sent.
function closeManualSearch() {
  currentSearch?.ctrl.abort();
  currentSearch = null;
  $('#modal-root').innerHTML = '';
}

// readLines posts to url and calls onLine with each JSON line of the answer.
async function readLines(url, signal, onLine) {
  const r = await fetch(url, { method: 'POST', headers: { 'X-Cinearr': '1' }, signal });
  if (!r.ok) {
    const j = await r.json().catch(() => ({}));
    throw new Error(cap(j.error || r.statusText));
  }
  const reader = r.body.getReader();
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

// the releases of the search: those of other titles left out, those of the
// private trackers unless asked for
function searchRows(v) {
  const all = (v.data?.decisions || []).filter((d) => d.titleMatched !== false);
  return v.showPrivate ? all : all.filter((d) => !d.release.private);
}

// searchUpdate takes a new line of the search. The table is not redrawn
// while the pointer or the focus is on it, so that a row does not move
// under a click: the new results come when the pointer leaves it.
function searchUpdate(v, p) {
  v.data = p;
  v.box.dataset.done = p.done ? '1' : '';
  const sc = $('.dt-body .scroll', v.box);
  if (sc && (sc.matches(':hover') || sc.contains(document.activeElement))) {
    // nothing to wait for when the rows are the same, in the same order
    v.held = rowsKey(searchRows(v)) !== rowsKey(lastDecisions);
  } else drawSearchBody(v);
  drawSearchHead(v);
  drawSearchFoot(v);
}

const rowsKey = (rows) => rows.map((d) => `${d.release.indexerId}|${d.release.guid}|${d.release.title}`).join('\n');

function releaseSearch(v) {
  if (!v.held) return;
  v.held = false;
  drawSearchBody(v);
  drawSearchHead(v);
}

function drawSearchHead(v) {
  const head = $('.dt-head', v.box);
  if (!head || !v.data) return;
  const p = v.data;
  const all = (p.decisions || []).filter((d) => d.titleMatched !== false);
  const left = (p.decisions || []).length - all.length;
  const priv = all.filter((d) => d.release.private).length;
  const shown = searchRows(v);
  const ok = shown.filter((d) => d.approved).length;
  const hasPrivate = (p.indexers || []).some((i) => i.private) || priv > 0;
  const fresh = v.held ? shown.length - lastDecisions.length : 0;
  head.innerHTML = `<div class="row" style="flex-wrap:wrap;margin-bottom:12px">
    ${(p.indexers || []).map((i) => `<span class="tag ${i.error ? 'r' : 'g'}" title="${esc(i.error || '')}">${esc(i.name)}${i.private ? ` · ${esc(t('private'))}` : ''} : ${i.error ? esc(t('error')) : i.count}</span>`).join('')}
    <span class="spacer"></span>
    ${hasPrivate ? `<label class="check dt-private"><input type="checkbox" data-act="search-private" ${v.showPrivate ? 'checked' : ''}>${esc(t('Private indexers'))}<span class="muted">${esc(plural(priv, '{n} result', '{n} results'))}</span></label>` : ''}
    <span class="muted">${esc(plural(shown.length, '{n} result', '{n} results'))} · <b class="ok-text">${esc(plural(ok, '{n} accepted', '{n} accepted'))}</b>${left ? ` · ${esc(plural(left, '{n} result for another title hidden', '{n} results for other titles hidden'))}` : ''}</span></div>
    ${v.held ? `<div class="dt-held muted">${esc(fresh > 0 ? plural(fresh, '{n} new result: it appears when the pointer leaves the list', '{n} new results: they appear when the pointer leaves the list') : t('The list is updated when the pointer leaves it'))}</div>` : ''}`;
}

function drawSearchFoot(v) {
  const foot = $('.dt-foot', v.box);
  if (!foot) return;
  const p = v.data;
  foot.innerHTML = `${p && !p.done && p.pending > 0 ? `<div class="dt-pending"><span class="spinner"></span>${esc(plural(p.pending, 'Searching on {n} indexer…', 'Searching on {n} indexers…'))}</div>` : ''}
    ${v.error ? `<div class="callout warn">${esc(cap(v.error))}</div>` : ''}`;
}

// drawSearchBody draws the table, keeping where the list was scrolled.
function drawSearchBody(v) {
  const body = $('.dt-body', v.box);
  if (!body || !v.data) return;
  const p = v.data;
  const rows = searchRows(v);
  const old = $('.scroll', body);
  const scroll = old ? old.scrollTop : 0;
  const pageScroll = v.box.scrollTop;
  lastDecisions = rows;
  const all = (p.decisions || []).filter((d) => d.titleMatched !== false);
  const left = (p.decisions || []).length - all.length;
  const series = v.series;
  if (!rows.length) {
    if (!p.done) {
      body.innerHTML = `<div class="loading"><span class="spinner"></span>${esc(t('Querying the indexers… (up to a minute)'))}</div>`;
    } else if (all.length) {
      body.innerHTML = `<div class="empty"><h2>${esc(t('No release found'))}</h2><p>${esc(t('Only private indexers have results: tick “Private indexers” to see them.'))}</p></div>`;
    } else {
      body.innerHTML = `<div class="empty"><h2>${esc(t('No release found'))}</h2><p>${esc(left ? (series ? t('Your sites only returned releases of other titles: this series is probably not on them.') : t('Your sites only returned releases of other titles: this film is probably not on them.')) :
        (series ? t('Check your indexers, or the series title on the sites.') : t('Check your indexers, or the film title on the sites.')))}</p></div>`;
    }
    return;
  }
  body.innerHTML = `<div class="scroll"><table><thead><tr><th>Release</th>${series ? `<th>${esc(t('Episodes'))}</th>` : ''}<th>${esc(t('Quality'))}</th><th>${esc(t('Size'))}</th><th>${esc(t('Seeds'))}</th><th>${esc(t('Age'))}</th><th>${esc(t('Indexer'))}</th><th title="${esc(t('Higher scores rank first. The score combines quality, revision, languages, preferred terms and seeds (see “Release score” in the guide). Hover over a score to see the details.'))}">${esc(t('Score'))}</th><th></th></tr></thead><tbody>
    ${rows.map((d, i) => `<tr class="${d.approved ? '' : 'rejected'}">
      <td><div class="rel-title">${safeUrl(d.release.infoUrl) ? `<a href="${esc(safeUrl(d.release.infoUrl))}" target="_blank" rel="noopener">${esc(d.release.title)}</a>` : esc(d.release.title)}</div>
        <div>${(d.languages || []).map((l) => `<span class="tag l">${esc(l)}</span>`).join('')}${(d.parsed?.releaseGroup || d.episode?.releaseGroup) ? `<span class="tag">${esc(d.parsed?.releaseGroup || d.episode?.releaseGroup)}</span>` : ''}${d.release.downloadVolumeFactor === 0 ? '<span class="tag g">freeleech</span>' : ''}${d.release.private ? `<span class="tag r">${esc(cap(t('private')))}</span>` : ''}</div>
        ${(d.rejections || []).map((x) => `<div class="why">✕ ${esc(x)}</div>`).join('')}${(d.warnings || []).map((x) => `<div class="warn">⚠ ${esc(x)}</div>`).join('')}</td>
      ${series ? `<td class="nowrap">${d.label ? `<span class="tag">${esc(d.label === 'Complete' ? t('Complete series') : d.label)}</span>` : ''}</td>` : ''}
      <td><span class="tag q">${esc(d.quality.name)}</span></td><td>${size(d.release.size)}</td>
      <td>${d.release.seeders}</td><td>${ago(d.release.publishDate)}</td><td>${esc(d.release.indexer)}</td><td title="${esc(scoreDetail(d))}">${d.score}</td>
      <td><button class="${d.approved ? 'primary' : ''} small nowrap" ${v.grabAttrs} data-i="${i}" title="${esc(d.approved ? '' : t('Download despite the reasons above'))}">${ICON.downloads}${esc(d.approved ? t('Download') : t('Download anyway'))}</button></td></tr>`).join('')}
    </tbody></table></div>`;
  const sc = $('.scroll', body);
  sc.scrollTop = scroll;
  v.box.scrollTop = pageScroll;
  sc.addEventListener('mouseleave', () => releaseSearch(v));
  sc.addEventListener('focusout', (e) => { if (!sc.contains(e.relatedTarget)) releaseSearch(v); });
}

Object.assign(actions, {
  'search-private': (el) => {
    const v = currentSearch;
    if (!v) return;
    v.showPrivate = el.checked;
    v.held = false;
    drawSearchBody(v);
    drawSearchHead(v);
  },
});
