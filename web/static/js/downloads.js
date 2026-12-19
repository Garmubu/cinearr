'use strict';
/* Downloads in progress. */

function viewDownloads(v) {
  v.innerHTML = `<div class="page"><div class="page-head"><h1>${esc(t('Downloads'))}</h1></div><div id="dl"></div><div id="bt"></div></div>`;
  const draw = () => {
    const box = $('#dl');
    if (!box) return;
    const items = [];
    state.movies.filter((m) => m.download || m.status === 'importing').forEach((m) => items.push({
      href: `#/movie/${m.tmdbId}`, poster: m.posterPath, name: `${m.title} (${m.year})`, d: m.download || {}, importing: m.status === 'importing',
      cancel: `data-act="cancel" data-movie="${m.tmdbId}"`, added: m.download?.added || '' }));
    state.series.forEach((s) => (s.downloads || []).forEach((d) => items.push({
      href: `#/series/${s.tmdbId}`, poster: s.posterPath, name: `${s.title} · ${d.label}`, d, importing: !!d.importing,
      cancel: `data-act="sdl-cancel" data-series="${s.tmdbId}" data-hash="${esc(d.hash)}"`, added: d.added || '' })));
    items.sort((a, b) => String(b.added).localeCompare(String(a.added)));
    paint(box, items.length ? `<div class="list">${items.map((x) => {
      const d = x.d;
      const p = Math.floor((d.progress || 0) * 100);
      const st = d.state && d.state !== 'downloading' ? DL_STATE()[d.state] : '';
      return `<div class="item"><a class="thumb" href="${x.href}">${x.poster ? `<img src="${esc(IMG(x.poster, 'w92'))}" alt="">` : ''}</a>
        <div class="grow"><div class="row"><a class="name" href="${x.href}" style="color:var(--text)">${esc(x.name)}</a>
          <span class="tag q">${esc(d.qualityName || '')}</span>${d.checked ? `<span class="tag g" title="${esc(t('File list checked'))}">${ICON.shield.replace('<svg', '<svg width="11" height="11"')} ${esc(cap(t('safe')))}</span>` : ''}
          ${st ? `<span class="tag ${d.state === 'error' ? 'r' : ''}">${esc(st)}</span>` : ''}<span class="spacer"></span>
          <span class="muted">${x.importing ? esc(t('Importing…')) : `${p} % · ${speed(d.dlSpeed)} · ${eta(d.eta)} · ${esc(plural(d.seeds ?? 0, '{n} seed', '{n} seeds'))}${d.peers != null ? ` · ${esc(plural(d.peers, '{n} peer', '{n} peers'))}` : ''}`}</span></div>
          <div class="progress" style="margin:8px 0 6px"><i style="width:${p}%"></i></div>
          <div class="det rel-title">${esc(d.releaseTitle || '')}</div></div>
        <button class="ghost danger" ${x.cancel} title="${esc(t('Cancel'))}" aria-label="${esc(t('Cancel'))}">${ICON.x}</button></div>`;
    }).join('')}</div>` : `<div class="empty">${ICON.downloads}<h2>${esc(t('No download in progress'))}</h2><p>${te('Films and episodes appear here while {client} downloads them.', { client: clientName() })}</p></div>`);
  };
  state.refresh = () => { draw(); drawTorrents(); };
  draw();
  drawTorrents();
}

/* The integrated client: all its torrents (the one downloading, the
   queue, the finished ones seeding), with their peers and speeds, and
   the buttons to pause, resume, download first, seed and remove. */

const BT_STATE = () => ({ queued: t('Queued'), paused: t('Paused'), metadata: t('Fetching metadata'), checking: t('Checking the files'),
  downloading: t('Downloading'), stalled: t('Stalled'), seeding: t('Seeding'), completed: t('Completed'), error: t('Error') });
let btData = null;

async function drawTorrents() {
  if (!$('#bt')) return;
  let r;
  try { r = await api('GET', '/torrents'); } catch (e) { return; }
  const box = $('#bt');
  if (!box) return;
  btData = r;
  if (!r.active && !r.torrents.length) { box.innerHTML = ''; return; }
  const down = r.torrents.reduce((a, x) => a + x.downRate, 0);
  const up = r.torrents.reduce((a, x) => a + x.upRate, 0);
  const net = r.proxy ? t('through the proxy (VPN)') : r.port ? t('listening on port {port}', { port: r.port }) : t('no listening port');
  const free = r.freeable >= MIB ? ` · ${t('{size} freeable', { size: size(r.freeable) })}` : '';
  box.innerHTML = `<div class="page-head" style="margin-top:28px"><h2 style="margin:0">${esc(t('Integrated client'))} <span class="tag warn">${esc(t('beta'))}</span></h2><div class="spacer"></div>
      <span class="muted">↓ ${esc(speed(down))} · ↑ ${esc(speed(up))} · ${esc(net)}${esc(free)}</span></div>
    ${r.torrents.length ? `<div class="list">${r.torrents.map(btItem).join('')}</div>` : `<p class="muted">${esc(t('No torrent in the integrated client.'))}</p>`}`;
}

const btOpen = new Set(); // torrents whose details are shown
const MIB = 1 << 20;

// btShare is what deleting the files of an imported torrent would do.
const btShare = (x) => (x.done ? btData?.shares?.[x.hash] : null);
function shareText(sh) {
  return sh.freeable >= MIB ? t('Separate copy: {size} freeable', { size: size(sh.freeable) }) : t('Same file as the library (no extra space)');
}

// connectedOf says how many sources (or peers) are connected, out of those
// the trackers announce.
function connectedOf(n, total, one, many) {
  return plural(n, one, many).replace('{total}', Math.max(total, n));
}

function btItem(x) {
  const p = x.done ? 100 : Math.floor(x.progress * 100);
  const active = ['downloading', 'stalled', 'metadata'].includes(x.state);
  const parts = [];
  if (!x.done) {
    parts.push(t('{done} of {size} ({pct} %)', { done: size(x.progress * x.size, true), size: size(x.size), pct: p }));
    if (active) parts.push('↓ ' + speed(x.downRate), eta(x.eta));
  } else {
    if (x.state === 'seeding') parts.push('↑ ' + speed(x.upRate));
    parts.push(t('sent: {size}', { size: size(x.uploaded, true) }), t('ratio {ratio}', { ratio: x.ratio.toFixed(2) }));
    if (x.state === 'seeding' && x.completed) parts.push(t('seeding for {time}', { time: ago(x.completed) }));
  }
  if (active || x.state === 'seeding') {
    parts.push(connectedOf(x.seeds, x.swarmSeeds, 'Sources: 1 connected of {total}', 'Sources: {n} connected of {total}'),
      connectedOf(x.peers - x.seeds, x.swarmPeers, 'Peers: 1 connected of {total}', 'Peers: {n} connected of {total}'));
  }
  const b = (act, icon, label, cls = '') => `<button class="ghost ${cls}" data-act="${act}" data-hash="${esc(x.hash)}" title="${esc(label)}" aria-label="${esc(label)}">${icon}</button>`;
  let buttons = '';
  if (!x.done) {
    buttons += x.paused || x.state === 'error' ? b('bt-resume', ICON.play, t('Resume')) : b('bt-pause', ICON.pause, t('Pause'));
    if (x.queue || x.paused) buttons += b('bt-top', ICON.top, t('Download now'));
  } else {
    buttons += x.state === 'seeding' ? b('bt-stop', ICON.pause, t('Stop seeding')) : b('bt-resume', ICON.play, t('Seed'));
  }
  const sh = btShare(x);
  if (sh) buttons += b('bt-unshare', ICON.trash, t('Delete the sharing files'));
  buttons += b('bt-remove', ICON.x, t('Remove'), 'danger');
  const tag = x.state === 'error' ? 'r' : x.done ? 'g' : '';
  const note = x.error ? `<div class="det bad-text">${esc(x.error)}</div>` : x.trackerError && !x.peers && active ? `<div class="det warn-text">${esc(x.trackerError)}</div>` : '';
  const open = btOpen.has(x.hash);
  const row = (label, value) => value ? `<div><span class="muted">${esc(label)}</span> ${esc(value)}</div>` : '';
  const details = open ? `<div class="bt-details">
      ${row(t('Added:'), date(x.added))}${x.done ? row(t('Downloaded:'), date(x.completed)) : ''}
      ${row(t('Folder:'), x.contentPath)}${row(t('Indexer:'), (x.labels || []).join(', '))}
      ${row(t('Tracker:'), x.private ? cap(t('private')) : cap(t('public')))}
      ${row(t('Transferred:'), t('{down} received, {up} sent', { down: size(x.downloaded, true), up: size(x.uploaded, true) }))}</div>` : '';
  return `<div class="item" data-torrent="${esc(x.hash)}"><div class="grow bt-head" data-act="bt-open" data-hash="${esc(x.hash)}" aria-expanded="${open}" title="${esc(t('Details'))}"><div class="row"><span class="name rel-title">${esc(x.name)}</span>
      <span class="tag ${tag}">${esc(BT_STATE()[x.state] || x.state)}</span>${x.queue ? `<span class="tag">${esc(t('#{n} in the queue', { n: x.queue }))}</span>` : ''}${x.private ? `<span class="tag">${esc(cap(t('private')))}</span>` : ''}
      <span class="spacer"></span><span class="muted">${esc(size(x.size))}</span></div>
    <div class="progress" style="margin:8px 0 6px"><i style="width:${p}%"></i></div>
    <div class="det muted">${esc(parts.join(' · '))}</div>${sh ? `<div class="det muted">${esc(t('In the library: {title}', { title: sh.title }))} · ${esc(shareText(sh))}</div>` : ''}${note}${details}</div>
    <div class="row" style="gap:2px">${buttons}</div></div>`;
}

async function btAction(hash, action, query = '') {
  try { await api('POST', `/torrents/${encodeURIComponent(hash)}/${action}${query}`); await drawTorrents(); } catch (e) { fail(e); }
}

// cancelDownload asks whether to blocklist the release too (off by default).
function cancelDownload(id) {
  const m = state.movies.find((x) => x.tmdbId === +id);
  cancelModal(m?.download?.releaseTitle || '', `/movies/${id}/cancel`);
}

Object.assign(actions, {
  'bt-open': (el) => {
    if (btOpen.has(el.dataset.hash)) btOpen.delete(el.dataset.hash); else btOpen.add(el.dataset.hash);
    drawTorrents();
  },
  'bt-unshare': (el) => {
    const x = btData?.torrents.find((y) => y.hash === el.dataset.hash);
    const sh = x && btShare(x);
    if (!sh) return;
    const effect = sh.freeable >= MIB ? t('Frees {size}.', { size: size(sh.freeable) }) : t('Stops seeding without freeing any space: these are the library files (hard link).');
    const md = modal({ title: t('Delete the sharing files'),
      body: `<p class="rel-title">${esc(x.name)}</p><p>${esc(t('The torrent is removed from the integrated client and its files are deleted from the download folder. {title} remains in the library and can still be played.', { title: sh.title }))}</p>
        <p><strong>${esc(effect)}</strong></p>${x.private ? `<p class="warn-text">${esc(t('Private tracker: your ratio on this tracker will no longer increase.'))}</p>` : ''}`,
      footer: `<button data-no>${esc(t('Back'))}</button><button class="primary" data-yes>${esc(t('Delete the sharing files'))}</button>` });
    md.el.querySelector('[data-no]').onclick = md.close;
    md.el.querySelector('[data-yes]').onclick = async () => { md.close(); await btAction(x.hash, 'remove', '?files=1'); };
  },
  'bt-pause': (el) => btAction(el.dataset.hash, 'pause'),
  'bt-resume': (el) => btAction(el.dataset.hash, 'resume'),
  'bt-top': (el) => btAction(el.dataset.hash, 'top'),
  'bt-stop': (el) => btAction(el.dataset.hash, 'stop'),
  'bt-remove': (el) => {
    const x = btData?.torrents.find((y) => y.hash === el.dataset.hash);
    const md = modal({ title: t('Remove the torrent'),
      body: `<p class="rel-title">${esc(x?.name || '')}</p><p>${esc(t('The torrent is removed from the integrated client. If Cinearr is tracking it, the download is cancelled.'))}</p>
        <label class="check"><input type="checkbox" id="bt-files">${esc(t('Also delete the downloaded files (only this torrent’s files in the download folder; the library is not affected)'))}</label>`,
      footer: `<button data-no>${esc(t('Back'))}</button><button class="primary" data-yes>${esc(t('Remove'))}</button>` });
    md.el.querySelector('[data-no]').onclick = md.close;
    md.el.querySelector('[data-yes]').onclick = async () => {
      const files = $('#bt-files')?.checked ? '?files=1' : '';
      md.close();
      await btAction(el.dataset.hash, 'remove', files);
    };
  },
  'sdl-cancel': (el) => {
    const s = state.series.find((x) => x.tmdbId === +el.dataset.series);
    const d = (s?.downloads || []).find((x) => x.hash === el.dataset.hash);
    cancelModal(d?.releaseTitle || '', `/series/${el.dataset.series}/cancel?hash=${encodeURIComponent(el.dataset.hash)}`);
  },
});
