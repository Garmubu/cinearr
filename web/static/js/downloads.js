'use strict';
/* Downloads in progress. */

function viewDownloads(v) {
  v.innerHTML = `<div class="page"><div class="page-head"><h1>${esc(t('Downloads'))}</h1><span class="sub" id="dl-sync"></span></div><div id="dl"></div></div>`;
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
    const st0 = state.status;
    $('#dl-sync').textContent = st0?.syncError || '';
    paint(box, items.length ? `<div class="list">${items.map((x) => {
      const d = x.d;
      const p = Math.floor((d.progress || 0) * 100);
      const st = d.state && d.state !== 'downloading' ? DL_STATE()[d.state] : '';
      return `<div class="item"><a class="thumb" href="${x.href}">${x.poster ? `<img src="${esc(IMG(x.poster, 'w92'))}" alt="">` : ''}</a>
        <div class="grow"><div class="row"><a class="name" href="${x.href}" style="color:var(--text)">${esc(x.name)}</a>
          <span class="tag q">${esc(d.qualityName || '')}</span>${d.checked ? `<span class="tag g" title="${esc(t('File list checked'))}">${ICON.shield.replace('<svg', '<svg width="11" height="11"')} ${esc(t('safe'))}</span>` : ''}
          ${st ? `<span class="tag ${d.state === 'error' ? 'r' : ''}">${esc(st)}</span>` : ''}<span class="spacer"></span>
          <span class="muted">${x.importing ? esc(t('Importing…')) : `${p} % · ${speed(d.dlSpeed)} · ${eta(d.eta)} · ${esc(plural(d.seeds ?? 0, '{n} seed', '{n} seeds'))}`}</span></div>
          <div class="progress" style="margin:8px 0 6px"><i style="width:${p}%"></i></div>
          <div class="det rel-title">${esc(d.releaseTitle || '')}</div></div>
        <button class="ghost danger" ${x.cancel} title="${esc(t('Cancel'))}" aria-label="${esc(t('Cancel'))}">${ICON.x}</button></div>`;
    }).join('')}</div>` : `<div class="empty">${ICON.downloads}<h2>${esc(t('No download in progress'))}</h2><p>${te('Films and episodes appear here while {client} downloads them.', { client: clientName() })}</p></div>`);
  };
  state.refresh = draw;
  draw();
}

// cancelDownload asks whether to blocklist the release too (off by default).
function cancelDownload(id) {
  const m = state.movies.find((x) => x.tmdbId === +id);
  cancelModal(m?.download?.releaseTitle || '', `/movies/${id}/cancel`);
}

Object.assign(actions, {
  'sdl-cancel': (el) => {
    const s = state.series.find((x) => x.tmdbId === +el.dataset.series);
    const d = (s?.downloads || []).find((x) => x.hash === el.dataset.hash);
    cancelModal(d?.releaseTitle || '', `/series/${el.dataset.series}/cancel?hash=${encodeURIComponent(el.dataset.hash)}`);
  },
});
