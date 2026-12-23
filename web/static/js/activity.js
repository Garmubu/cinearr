'use strict';
/* Activity: history, blocklist, log and, when it is on, the cross-seed
   (its content is in crossseed.js). */

let activityTab = 'history';
function viewActivity(v, arg) {
  if (arg === 'cross-seed') activityTab = arg;
  const tabs = [['history', t('History')], ['blocklist', t('Blocklist')], ...(csOn() ? [['cross-seed', t('Cross-seed')]] : []), ['log', t('Log')]];
  if (!tabs.some(([id]) => id === activityTab)) activityTab = 'history';
  v.innerHTML = `<div class="page"><div class="page-head"><h1>${esc(t('Activity'))}</h1><div class="chips">
    ${tabs.map(([id, label]) => `<span class="chip ${activityTab === id ? 'active' : ''}" data-act="act-tab" data-t="${id}">${esc(label)}</span>`).join('')}</div></div><div id="act"></div></div>`;
  state.refresh = null;
  if (activityTab === 'log') { drawLog(true); state.refresh = () => drawLog(false); return; }
  if (activityTab === 'cross-seed') { viewCrossSeedActivity(); return; }
  drawActivity();
}

let logErrorsOnly = false;
const LOG_BAD = /PANIC|\[api\]|\[http\]|\[indexer\]|\[interface\]|error|failed|impossible|unreachable|refused|not readable|could not/i;
async function drawLog(first) {
  const box = $('#act');
  if (!box) return;
  if (first) {
    box.innerHTML = `<div class="row" style="flex-wrap:wrap;margin-bottom:12px">
      <label class="check" style="margin:0"><input type="checkbox" id="log-errors" ${logErrorsOnly ? 'checked' : ''}>${esc(t('Errors only'))}</label>
      <label class="check" style="margin:0 0 0 14px" title="${esc(t('Records every request to the sites, TMDB and the torrent client (passwords and keys hidden)'))}"><input type="checkbox" id="log-debug" ${state.status?.debug ? 'checked' : ''}>${esc(t('Detailed log'))}</label>
      <span class="spacer"></span><button data-act="open-logs">${ICON.folder}${esc(t('Open the folder'))}</button>
      <a class="btn primary" href="/api/diagnostic" download data-act-dl>${ICON.downloads}${esc(t('Export a diagnostic'))}</a></div>
      <pre class="logview" id="logview">${esc(t('Loading…'))}</pre><div class="muted" id="logfile" style="margin-top:8px"></div>`;
    $('#log-errors').addEventListener('change', (e) => { logErrorsOnly = e.target.checked; drawLog(false); });
    $('#log-debug').addEventListener('change', async (e) => {
      try { await api('POST', '/debug', { on: e.target.checked }); toast(e.target.checked ? t('Detailed log enabled') : t('Detailed log disabled')); } catch (err) { fail(err); }
    });
    box.querySelector('[data-act-dl]').addEventListener('click', () => toast(t('Diagnostic saved in your Downloads folder')));
  }
  try {
    const r = await api('GET', '/logs?lines=600');
    const pre = $('#logview');
    if (!pre) return;
    const atBottom = pre.scrollTop + pre.clientHeight >= pre.scrollHeight - 30;
    const isDebug = (l) => /\[debug\]/.test(l) && !/PANIC/.test(l);
    const isBad = (l) => !isDebug(l) && LOG_BAD.test(l);
    const lines = logErrorsOnly ? r.lines.filter(isBad) : r.lines;
    pre.innerHTML = lines.length ? lines.map((l) => `<span class="${isBad(l) ? 'bad-text' : isDebug(l) ? 'dimline' : /\[warning\]/.test(l) ? 'warn-text' : ''}">${esc(l)}</span>`).join('\n') : esc(t('No line.'));
    $('#logfile').textContent = t('File: {path}', { path: r.file });
    if (first || atBottom) pre.scrollTop = pre.scrollHeight;
  } catch (e) { const pre = $('#logview'); if (pre) pre.textContent = e.message; }
}

async function drawActivity() {
  const box = $('#act');
  setLoading(box);
  try {
    if (activityTab === 'history') {
      const h = await api('GET', '/history');
      box.innerHTML = h.length ? `<div class="card" style="padding:6px 0"><table><tbody>${h.map((e) => `<tr><td style="width:150px" class="muted">${date(e.date)}</td>
        <td style="width:110px">${kindTag(e.kind)}</td>
        <td>${e.tmdbId ? `<a href="#/movie/${e.tmdbId}">${esc(e.message)}</a>` : e.seriesId ? `<a href="#/series/${e.seriesId}">${esc(e.message)}</a>` : esc(e.message)}</td></tr>`).join('')}</tbody></table></div>` :
        `<div class="empty">${ICON.activity}<h2>${esc(t('Nothing yet'))}</h2></div>`;
    } else {
      const b = await api('GET', '/blocklist');
      box.innerHTML = b.length ? `<div class="callout">${esc(t('The releases below will never be downloaded again (dangerous content, failure, or manual removal).'))}</div>
        <div class="card" style="padding:6px 0"><table><thead><tr><th>${esc(t('Date'))}</th><th>Release</th><th>${esc(t('Reason'))}</th><th></th></tr></thead><tbody>${b.map((e, i) => `<tr><td class="muted" style="width:140px">${date(e.date)}</td>
        <td class="rel-title">${esc(e.title)}<div class="muted">${esc(e.indexer || '')}</div></td><td>${esc(cap(e.reason))}</td>
        <td><button class="small ghost" data-act="unblock" data-i="${i}">${esc(t('Remove'))}</button></td></tr>`).join('')}</tbody></table></div>` :
        `<div class="empty">${ICON.shield}<h2>${esc(t('Empty blocklist'))}</h2><p>${esc(t('Releases refused for safety reasons will appear here.'))}</p></div>`;
    }
  } catch (e) { box.innerHTML = `<p class="bad-text">${esc(e.message)}</p>`; }
}

Object.assign(actions, {
  'act-tab': (el) => { activityTab = el.dataset.t; viewActivity($('#view')); },
  'open-logs': async () => { try { await api('POST', '/logs/open'); } catch (e) { fail(e); } },
  unblock: async (el) => { try { await api('DELETE', '/blocklist/' + el.dataset.i); drawActivity(); } catch (e) { fail(e); } },
});
