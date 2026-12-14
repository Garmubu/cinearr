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
          <span class="muted">${x.importing ? esc(t('Importing…')) : `${p} % · ${speed(d.dlSpeed)} · ${eta(d.eta)} · ${esc(plural(d.seeds ?? 0, '{n} seed', '{n} seeds'))}`}</span></div>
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
  box.innerHTML = `<div class="page-head" style="margin-top:28px"><h2 style="margin:0">${esc(t('Integrated client'))} <span class="tag warn">${esc(t('beta'))}</span></h2><div class="spacer"></div>
      <span class="muted">↓ ${esc(speed(down))} · ↑ ${esc(speed(up))} · ${esc(net)}</span></div>
    ${r.torrents.length ? `<div class="list">${r.torrents.map(btItem).join('')}</div>` : `<p class="muted">${esc(t('No torrent in the integrated client.'))}</p>`}`;
}

function btItem(x) {
  const p = x.done ? 100 : Math.floor(x.progress * 100);
  const active = ['downloading', 'stalled', 'metadata'].includes(x.state);
  const parts = [];
  if (!x.done) parts.push(`${p} %`);
  if (active) parts.push('↓ ' + speed(x.downRate), eta(x.eta));
  if (x.state === 'seeding' || x.upRate) parts.push('↑ ' + speed(x.upRate));
  if (active || x.state === 'seeding') parts.push(`${plural(x.peers, '{n} peer', '{n} peers')} (${plural(x.seeds, '{n} seed', '{n} seeds')})`);
  if (x.swarmSeeds || x.swarmPeers) parts.push(t('swarm: {seeds} seeds, {peers} leechers', { seeds: x.swarmSeeds, peers: x.swarmPeers }));
  if (x.uploaded) parts.push(t('ratio {ratio}', { ratio: x.ratio.toFixed(2) }));
  const b = (act, icon, label, cls = '') => `<button class="ghost ${cls}" data-act="${act}" data-hash="${esc(x.hash)}" title="${esc(label)}" aria-label="${esc(label)}">${icon}</button>`;
  let buttons = '';
  if (!x.done) {
    buttons += x.paused || x.state === 'error' ? b('bt-resume', ICON.play, t('Resume')) : b('bt-pause', ICON.pause, t('Pause'));
    if (x.queue || x.paused) buttons += b('bt-top', ICON.top, t('Download now'));
  } else {
    buttons += x.state === 'seeding' ? b('bt-stop', ICON.pause, t('Stop seeding')) : b('bt-resume', ICON.play, t('Seed'));
  }
  buttons += b('bt-remove', ICON.x, t('Remove'), 'danger');
  const tag = x.state === 'error' ? 'r' : x.done ? 'g' : '';
  const note = x.error ? `<div class="det bad-text">${esc(x.error)}</div>` : x.trackerError && !x.peers && active ? `<div class="det warn-text">${esc(x.trackerError)}</div>` : '';
  return `<div class="item" data-torrent="${esc(x.hash)}"><div class="grow"><div class="row"><span class="name rel-title">${esc(x.name)}</span>
      <span class="tag ${tag}">${esc(BT_STATE()[x.state] || x.state)}</span>${x.queue ? `<span class="tag">${esc(t('#{n} in the queue', { n: x.queue }))}</span>` : ''}${x.private ? `<span class="tag">${esc(cap(t('private')))}</span>` : ''}
      <span class="spacer"></span><span class="muted">${esc(size(x.size))}</span></div>
    <div class="progress" style="margin:8px 0 6px"><i style="width:${p}%"></i></div>
    <div class="det muted">${esc(parts.join(' · '))}</div>${note}</div>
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
  'bt-pause': (el) => btAction(el.dataset.hash, 'pause'),
  'bt-resume': (el) => btAction(el.dataset.hash, 'resume'),
  'bt-top': (el) => btAction(el.dataset.hash, 'top'),
  'bt-stop': (el) => btAction(el.dataset.hash, 'stop'),
  'bt-remove': (el) => {
    const x = btData?.torrents.find((y) => y.hash === el.dataset.hash);
    const md = modal({ title: t('Remove the torrent'),
      body: `<p class="rel-title">${esc(x?.name || '')}</p><p>${esc(t('The torrent leaves the integrated client. If Cinearr follows it, its download is cancelled.'))}</p>
        <label class="check"><input type="checkbox" id="bt-files">${esc(t('Also delete the downloaded files (those of this torrent only, in the download folder; the library is not touched)'))}</label>`,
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
