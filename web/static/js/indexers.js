'use strict';
/* Indexers: list, definitions and settings of each site; the file that takes
   them elsewhere. */

function viewIndexers(v) {
  v.innerHTML = `<div class="page"><div class="page-head"><h1>${esc(t('Indexers'))}</h1><div class="spacer"></div>
    <div class="row wrap"><button data-act="idx-export" disabled>${esc(t('Export the list'))}</button>
      <button data-act="idx-import">${esc(t('Import a list'))}</button><input type="file" id="idx-file" accept=".json,application/json" hidden>
      <button class="primary" data-act="add-indexer">${ICON.plus}${esc(t('Add an indexer'))}</button></div></div><div id="idx"></div></div>`;
  $('#idx-file').addEventListener('change', (e) => {
    const [file] = e.target.files;
    e.target.value = ''; // the same file may be chosen again
    if (file) importIndexers(file);
  });
  drawIndexers();
}

// pauseBadge shows a source paused after failures in a row (automatic
// searches leave it alone until then), with a button to resume it now.
function pauseBadge(st, kind, id) {
  if (!st || !st.pausedUntil || new Date(st.pausedUntil) <= new Date()) return '';
  const until = new Date(st.pausedUntil).toLocaleTimeString(LOCALES[LANG], { hour: '2-digit', minute: '2-digit' });
  return `<span class="tag warn" title="${esc(st.lastError || '')}">${esc(t('Paused until {time} ({n} failures in a row)', { time: until, n: st.failures }))}</span>
    <button class="small ghost" data-act="resume-source" data-kind="${kind}" data-id="${esc(id)}">${esc(t('Resume'))}</button>`;
}

async function sourceStatus() {
  try { return await api('GET', '/sources/status'); } catch (e) { return {}; }
}

async function drawIndexers() {
  const box = $('#idx');
  if (!box) return;
  // from the most preferred indexer (priority 1) to the least
  const [settings, list] = await Promise.all([api('GET', '/settings'), api('GET', '/indexers')]);
  state.settings = settings;
  const paused = (await sourceStatus()).indexers || {};
  if ($('[data-act=idx-export]')) $('[data-act=idx-export]').disabled = !list.length;
  box.innerHTML = list.length ? `<div class="list">${list.map((c) => `<div class="item">
      <input type="checkbox" data-act="idx-toggle" data-id="${esc(c.id)}" ${c.enabled ? 'checked' : ''} title="${esc(t('Enabled'))}">
      <div class="grow"><div class="name">${esc(c.name)}${c.private ? ` <span class="tag r" title="${esc(t('Its results appear in the manual search only when “Private indexers” is ticked.'))}">${esc(cap(t('private')))}</span>` : ''}</div><div class="det">${esc(c.kind === 'torznab' ? 'Torznab · ' + c.baseUrl : (c.definitionId + (c.kind === 'native' ? ' · ' + t('built-in') : '') + (c.baseUrl ? ' · ' + c.baseUrl : '')))} · ${esc(t('priority {n}', { n: c.priority }))}${c.noProxy && state.settings.proxy?.type ? ' · ' + esc(t('without proxy')) : ''}</div></div>
      ${pauseBadge(paused[c.id], 'indexers', c.id)}
      <span id="test-${esc(c.id)}" class="muted"></span>
      <button class="small" data-act="idx-test" data-id="${esc(c.id)}">${esc(t('Test'))}</button>
      <button class="small" data-act="idx-edit" data-id="${esc(c.id)}">${esc(t('Edit'))}</button>
      <button class="small ghost danger" data-act="idx-del" data-id="${esc(c.id)}" aria-label="${esc(t('Delete'))}">${ICON.trash}</button></div>`).join('')}</div>` :
    `<div class="empty">${ICON.indexers}<h2>${esc(t('No indexer'))}</h2><p>${esc(t('Add at least one site. The list of sites comes from the Prowlarr project and is updated automatically.'))}</p>
     <p><button class="primary" data-act="add-indexer">${ICON.plus}${esc(t('Add an indexer'))}</button></p></div>`;
}

// newIndexer is a site just chosen in the list; testMark the result of a test.
const newIndexer = (id, kind) => ({ definitionId: id, kind, enabled: true, priority: 25 });
const testMark = (error) => error ? `<span class="bad-text" title="${esc(error)}">${esc(cap(t('failed')))}</span>` : `<span class="ok-text">✓ ${esc(cap(t('site reachable')))}</span>`;
const loadDefinition = (id, kind, signal) => api('GET', '/indexers/definitions/' + encodeURIComponent(id) + (kind === 'native' ? '?kind=native' : ''), undefined, signal);

// siteTests runs the tests asked in the list of sites, three at a time, each
// one as the card of the site would do with nothing changed in it. The
// results stay until stop, which gives up the tests in progress.
function siteTests(redraw) {
  const results = new Map(), waiting = [], abort = new AbortController();
  let running = 0;
  const key = (id, kind) => kind + ':' + id;
  const next = async () => {
    if (running >= 3 || !waiting.length || abort.signal.aborted) return;
    const { id, kind } = waiting.shift();
    let error = '';
    running++;
    try {
      const def = await loadDefinition(id, kind, abort.signal);
      const form = document.createElement('div');
      form.innerHTML = (def.settings || []).map((f) => settingField(f)).join('');
      await api('POST', '/indexers/test', { ...newIndexer(id, kind), name: def.name, baseUrl: '', noProxy: false, settings: readSettingFields(form) }, abort.signal);
    } catch (e) { error = e.message || t('failed'); }
    running--;
    if (abort.signal.aborted) return;
    results.set(key(id, kind), testMark(error));
    redraw(id, kind);
    next();
  };
  const busy = () => `<span class="spinner"></span> ${esc(t('Testing…'))}`;
  return {
    result: (id, kind) => results.has(key(id, kind)) ? results.get(key(id, kind)) || busy() : '',
    start(id, kind) {
      if (results.get(key(id, kind)) === '') return; // already asked
      results.set(key(id, kind), '');
      waiting.push({ id, kind });
      redraw(id, kind);
      next();
    },
    stop: () => abort.abort(),
  };
}

let defsCache = null;
async function addIndexerModal() {
  const tests = siteTests((id, kind) => {
    const row = $$('#def-list .def').find((x) => x.dataset.id === id && x.dataset.kind === kind);
    if (row) row.querySelector('.res').innerHTML = tests.result(id, kind); // else left out by the filters
  });
  const m = modal({ title: t('Add an indexer'), wide: true, onClose: tests.stop, body: `<div class="loading"><span class="spinner"></span>${esc(t('Fetching the list of sites…'))}</div>` });
  try {
    if (!defsCache) defsCache = await api('GET', '/indexers/definitions');
    const defs = defsCache.definitions || [];
    m.body.innerHTML = `${defsCache.warning ? `<div class="callout warn">${esc(defsCache.warning)}</div>` : ''}
      <div class="row" style="margin-bottom:12px"><input id="def-q" placeholder="${esc(t('Search for a site ({n} available)', { n: defs.length }))}">
        <select id="def-type" style="max-width:170px"><option value="">${esc(t('All types'))}</option><option value="public">${esc(t('Public'))}</option><option value="semi-private">${esc(t('Semi-private'))}</option><option value="private">${esc(t('Private'))}</option></select>
        <select id="def-lang" style="max-width:150px"><option value="">${esc(t('All languages'))}</option><option value="en">English</option><option value="fr">Français</option><option value="es">Español</option><option value="it">Italiano</option><option value="de">Deutsch</option><option value="ru">Русский</option></select></div>
      <div class="def-list" id="def-list"></div>
      <p class="muted" style="margin-top:10px">${te('Custom definitions: place your .yml files in {dir}', { dir: defsCache.customDir })}</p>`;
    const torznab = `<div class="def" data-act="pick-torznab"><div class="grow"><div class="n">${esc(t('Generic Torznab'))}</div>
      <div class="d">${esc(t('For an indexer you already use through Jackett, Prowlarr or any Torznab-compatible service: paste its Torznab address and API key.'))}</div></div><span class="tag">Torznab</span></div>`;
    let lastKey = null;
    const draw = () => {
      const q = $('#def-q').value.toLowerCase(), ty = $('#def-type').value, l = $('#def-lang').value;
      const key = q + '|' + ty + '|' + l;
      if (key === lastKey) return; // "change" fires on blur: do not re-render under the pointer
      lastKey = key;
      const list = defs.filter((d) => (!q || (d.name + ' ' + d.description + ' ' + d.id).toLowerCase().includes(q)) && (!ty || d.type === ty) &&
        (!l || (d.language || '').toLowerCase().startsWith(l)));
      const showTorznab = !ty && !l && (!q || 'torznab jackett prowlarr'.includes(q) || q.includes('torznab'));
      const kind = (d) => d.native ? 'native' : 'cardigann';
      $('#def-list').innerHTML = (showTorznab ? torznab : '') + (list.slice(0, 300).map((d) => `<div class="def" data-act="pick-def" data-id="${esc(d.id)}" data-kind="${kind(d)}">
        <div class="grow"><div class="n">${esc(d.name)}</div><div class="d">${esc(d.description || '')}</div></div>
        <span class="res muted" aria-live="polite">${tests.result(d.id, kind(d))}</span>
        ${d.native ? `<span class="tag" title="${esc(t('Indexer built into Cinearr, ported from Prowlarr'))}">${esc(cap(t('built-in')))}</span>` : ''}<span class="tag">${esc(d.language || '')}</span><span class="tag ${d.type === 'public' ? 'g' : d.type === 'private' ? 'r' : ''}">${esc(d.type)}</span>
        <button class="small" data-act="def-test" aria-label="${esc(t('Test') + ' ' + d.name)}">${esc(t('Test'))}</button></div>`).join('') ||
        (showTorznab ? '' : `<div class="empty">${esc(t('No site matches.'))}</div>`));
    };
    ['input', 'change'].forEach((ev) => m.body.addEventListener(ev, (e) => { if (e.target.closest('#def-q,#def-type,#def-lang')) draw(); }));
    draw();
    $('#def-q').focus();
    m.body.addEventListener('click', (e) => {
      const d = e.target.closest('[data-act="pick-def"]');
      if (d) {
        e.stopPropagation();
        if (e.target.closest('[data-act="def-test"]')) { tests.start(d.dataset.id, d.dataset.kind); return; }
        m.close(); indexerConfigModal(newIndexer(d.dataset.id, d.dataset.kind));
      }
      if (e.target.closest('[data-act="pick-torznab"]')) { e.stopPropagation(); m.close(); indexerConfigModal({ kind: 'torznab', enabled: true, priority: 25 }); }
    });
  } catch (e) { m.body.innerHTML = `<p class="bad-text">${esc(e.message)}</p>`; }
}

function settingField(f, value) {
  const id = 'set-' + f.name;
  const v = value ?? f.default ?? '';
  switch (f.type) {
    case 'info': case 'info_cookie': case 'info_flaresolverr': case 'info_useragent': case 'info_category_8000':
      return `<div class="callout">${f.label ? `<b>${esc(f.label)}</b><br>` : ''}${esc(String(f.default || '').replace(/<[^>]+>/g, ' '))}</div>`;
    case 'checkbox':
      return `<label class="check"><input type="checkbox" data-setting="${esc(f.name)}" ${String(v) === 'true' ? 'checked' : ''}>${esc(f.label || f.name)}</label>`;
    case 'select': {
      const opts = Object.entries(f.options || {});
      return `<div class="field"><label for="${esc(id)}">${esc(f.label || f.name)}</label><select id="${esc(id)}" data-setting="${esc(f.name)}">
        ${opts.map(([k, lab]) => `<option value="${esc(k)}" ${String(v) === k ? 'selected' : ''}>${esc(lab)}</option>`).join('')}</select></div>`;
    }
    case 'multi-select': {
      const sel = String(value ?? (f.defaults || []).join(',')).split(',');
      return `<div class="field"><label>${esc(f.label || f.name)}</label><div class="qlist">${Object.entries(f.options || {}).map(([k, lab]) =>
        `<label class="check"><input type="checkbox" data-multi="${esc(f.name)}" value="${esc(k)}" ${sel.includes(k) ? 'checked' : ''}>${esc(lab)}</label>`).join('')}</div></div>`;
    }
    default:
      return `<div class="field"><label for="${esc(id)}">${esc(f.label || f.name)}</label>
        <input id="${esc(id)}" data-setting="${esc(f.name)}" type="${f.type === 'password' ? 'password' : 'text'}" value="${esc(v)}" autocomplete="off"></div>`;
  }
}

function readSettingFields(root) {
  const out = {};
  $$('[data-setting]', root).forEach((el) => { out[el.dataset.setting] = el.type === 'checkbox' ? String(el.checked) : el.value; });
  const multi = {};
  $$('[data-multi]', root).forEach((el) => { multi[el.dataset.multi] = multi[el.dataset.multi] || []; if (el.checked) multi[el.dataset.multi].push(el.value); });
  Object.entries(multi).forEach(([k, v]) => { out[k] = v.join(','); });
  return out;
}

async function indexerConfigModal(cfg) {
  const m = modal({ title: t('Configure the indexer'), body: `<div class="loading"><span class="spinner"></span>${esc(t('Loading the definition…'))}</div>`,
    footer: `<span id="cfg-result" class="muted spacer"></span><button data-test>${esc(t('Test'))}</button><button class="primary" data-save>${esc(t('Save'))}</button>` });
  let def = null;
  try {
    if (cfg.kind === 'torznab') {
      m.el.querySelector('h2').textContent = t('Generic Torznab');
      m.body.innerHTML = `<p class="muted" style="margin-top:0">${esc(t('Torznab is the standard protocol of Jackett and Prowlarr: if you already configured a site there, Cinearr can query it through them.'))}</p>
        <div class="field"><label>${esc(t('Name'))}</label><input id="cfg-name" value="${esc(cfg.name || 'Torznab')}"></div>
        <div class="field"><label>${esc(t('Torznab address'))}</label><input id="cfg-url" value="${esc(cfg.baseUrl || '')}" placeholder="http://127.0.0.1:9117/api/v2.0/indexers/xxx/results/torznab/">
        <div class="hint">${esc(t('Jackett: “Copy Torznab Feed” button. Prowlarr: indexer › “Torznab URL” (e.g. http://localhost:9696/1/api).'))}</div></div>
        <div class="field"><label>${esc(t('API key'))}</label><input id="cfg-key" value="${esc(cfg.apiKey || '')}" autocomplete="off"></div>
        <div class="field"><label>${esc(t('Priority'))}</label><input id="cfg-prio" type="number" min="1" max="50" value="${cfg.priority || 25}"><div class="hint">${esc(t('1 = preferred, 50 = last resort.'))}</div></div>
        <label class="check"><input type="checkbox" id="cfg-private" ${cfg.private ? 'checked' : ''}>${esc(t('Private tracker'))}</label><div class="hint check-hint muted">${esc(t('Its results appear in the manual search only when “Private indexers” is ticked. The automatic search uses it like the other indexers.'))}</div>
        <label class="check"><input type="checkbox" id="cfg-noproxy" ${cfg.noProxy ? 'checked' : ''}>${esc(t('Connect directly, without the proxy'))}</label><div class="hint check-hint muted">${esc(t('For a site that refuses VPN addresses (some private trackers). Only useful when a proxy is set in Settings › General.'))}</div>`;
    } else {
      def = await loadDefinition(cfg.definitionId, cfg.kind);
      m.el.querySelector('h2').textContent = def.name;
      const links = def.links || [];
      m.body.innerHTML = `<p class="muted" style="margin-top:0">${esc(def.description || '')}</p>
        <div class="row" style="margin-bottom:14px"><span class="tag ${def.type === 'public' ? 'g' : 'r'}">${esc(def.type)}</span><span class="tag">${esc(def.language || '')}</span>
          ${def.native ? `<span class="tag">${esc(cap(t('built-in')))}</span>` : ''}${def.imdbSearch ? `<span class="tag g">${esc(t('IMDb search'))}</span>` : `<span class="tag">${esc(cap(t('title search')))}</span>`}</div>
        ${def.captcha ? `<div class="callout warn">${esc(t('This site shows a captcha at login: use the session cookie if the definition allows it.'))}</div>` : ''}
        <div class="field"><label>${esc(t('Display name'))}</label><input id="cfg-name" value="${esc(cfg.name || def.name)}"></div>
        <div class="field"><label for="cfg-url">${esc(t('Site address'))}</label>
          <input id="cfg-url" list="cfg-links" value="${esc(cfg.baseUrl || links[0] || '')}" autocomplete="off">
          <datalist id="cfg-links">${links.map((l) => `<option value="${esc(l)}">`).join('')}</datalist>
          <div class="hint">${esc(t('Known mirrors:'))} ${links.map((l) => `<a href="#" data-mirror="${esc(l)}">${esc(l.replace(/^https?:\/\//, '').replace(/\/$/, ''))}</a>`).join(' · ')}.
          ${esc(t('You can also type another address (for example the one used in Prowlarr or Jackett).'))}</div></div>
        ${(def.settings || []).map((f) => settingField(f, cfg.settings?.[f.name])).join('')}
        <div class="field"><label>${esc(t('Priority'))}</label><input id="cfg-prio" type="number" min="1" max="50" value="${cfg.priority || 25}"><div class="hint">${esc(t('1 = preferred, 50 = last resort (breaks ties between equivalent releases).'))}</div></div>
        <label class="check"><input type="checkbox" id="cfg-noproxy" ${cfg.noProxy ? 'checked' : ''}>${esc(t('Connect directly, without the proxy'))}</label><div class="hint check-hint muted">${esc(t('For a site that refuses VPN addresses (some private trackers). Only useful when a proxy is set in Settings › General.'))}</div>`;
    }
  } catch (e) { m.body.innerHTML = `<p class="bad-text">${esc(e.message)}</p>`; return; }
  const collect = () => {
    const c = { ...cfg, name: $('#cfg-name', m.body).value.trim(), baseUrl: $('#cfg-url', m.body).value.trim(), priority: +$('#cfg-prio', m.body).value || 25, noProxy: !!$('#cfg-noproxy', m.body)?.checked };
    if (cfg.kind === 'torznab') { c.apiKey = $('#cfg-key', m.body).value.trim(); c.private = !!$('#cfg-private', m.body)?.checked; }
    else c.settings = readSettingFields(m.body);
    if (c.baseUrl && !/^https?:\/\//i.test(c.baseUrl)) c.baseUrl = 'https://' + c.baseUrl;
    if (c.baseUrl && !c.baseUrl.endsWith('/') && cfg.kind !== 'torznab') c.baseUrl += '/';
    if (def && c.baseUrl === (def.links || [])[0]) c.baseUrl = '';
    return c;
  };
  m.body.addEventListener('click', (e) => {
    const a = e.target.closest('[data-mirror]');
    if (a) { e.preventDefault(); $('#cfg-url', m.body).value = a.dataset.mirror; }
  });
  const res = $('#cfg-result', m.el);
  m.el.querySelector('[data-test]').onclick = (e) => testInto(res, e.currentTarget, async () => { await api('POST', '/indexers/test', collect()); return cap(t('site reachable')); });
  m.el.querySelector('[data-save]').onclick = async () => {
    try { await api('POST', '/indexers', collect()); toast(t('Indexer saved'), 'ok'); m.close(); refreshStatus(); drawIndexers(); }
    catch (err) { fail(err); }
  };
}

// exportIndexers makes the file in the page: its passwords go through no address
// that a history or a log could keep.
function exportIndexers() {
  ask({ title: t('Export the list'), yes: t('Export the list'),
    body: `<p>${esc(t('The file holds the passwords, keys and cookies of the indexers in clear text. Do not share it.'))}</p>`,
    run: async (m, yes) => {
      yes.disabled = true;
      try {
        const list = await api('POST', '/indexers/export');
        const a = document.createElement('a');
        a.href = URL.createObjectURL(new Blob([JSON.stringify(list, null, 2) + '\n'], { type: 'application/json' }));
        a.download = `indexers-${list.exportedAt.slice(0, 10)}.json`;
        a.click();
        setTimeout(() => URL.revokeObjectURL(a.href), 60000); // the browser has read it by then
        m.close();
      } catch (e) { fail(e); yes.disabled = false; }
    } });
}

// siteTags shows indexers of a file, sitesLeft those left aside, under the reason.
const siteTags = (list) => `<div>${list.map((x) => `<span class="tag" title="${esc(x.site)}">${esc(x.name)}</span>`).join('')}</div>`;
function sitesLeft(list) {
  const reasons = {};
  list.forEach((x) => { (reasons[x.reason] ||= []).push(x); });
  return Object.entries(reasons).map(([reason, sites]) => `<p class="muted">${esc(cap(reason))}</p>${siteTags(sites)}`).join('');
}

// importIndexers shows what a file holds, then imports it if the user agrees.
async function importIndexers(file) {
  let text;
  const run = async () => {
    yes.disabled = true;
    try {
      const replace = $('[name=idx-present]:checked', m.body)?.value === 'replace';
      const { indexers } = await api('POST', '/indexers/import', { file: text, replace });
      const of = (state) => indexers.filter((x) => x.state === state);
      end(`<div>${esc(t('Indexers added: {n}', { n: of('added').length }))}</div><div>${esc(t('Indexers replaced: {n}', { n: of('replaced').length }))}</div>
        <div>${esc(t('Indexers ignored: {n}', { n: of('ignored').length }))}</div>${sitesLeft(of('ignored'))}`);
      drawIndexers();
      refreshStatus();
    } catch (e) { fail(e); yes.disabled = false; }
  };
  const m = ask({ title: t('Import a list'), yes: t('Import the list'), run });
  const yes = m.el.querySelector('[data-yes]');
  const show = (html) => { m.body.innerHTML = `<div class="from-file">${html}</div>`; };
  const end = (html) => { show(html); yes.remove(); m.el.querySelector('[data-no]').textContent = t('Close'); };
  yes.disabled = true;
  setLoading(m.body);
  try {
    if (file.size > 1 << 20) throw new Error(cap(t('this file is too large to be a list of indexers')));
    text = await file.text();
    const { exportedBy, exportedAt, indexers } = await api('POST', '/indexers/import/check', { file: text });
    const date = new Date(exportedAt);
    const part = (title, state, html) => {
      const list = indexers.filter((x) => x.state === state);
      return list.length ? `<h3>${esc(title)} <span class="muted">${list.length}</span></h3>${html(list)}` : '';
    };
    show(`${exportedBy && +date ? `<p class="muted">${esc(t('File made by {app} on {date}', { app: exportedBy, date: date.toLocaleDateString(LOCALES[LANG], { dateStyle: 'long' }) }))}</p>` : ''}
      ${part(t('New'), 'new', siteTags)}
      ${part(cap(t('already configured')), 'present', (list) => `${siteTags(list)}
        <label class="check"><input type="radio" name="idx-present" value="replace" checked>${esc(t('Replace with those of the file'))}</label>
        <label class="check"><input type="radio" name="idx-present" value="keep">${esc(t('Keep mine'))}</label>`)}
      ${part(t('Not supported'), 'ignored', sitesLeft)}`);
    yes.disabled = indexers.every((x) => x.state === 'ignored');
  } catch (e) { end(`<p class="bad-text">${esc(e.message)}</p>`); }
}

Object.assign(actions, {
  'idx-export': exportIndexers,
  'idx-import': () => $('#idx-file').click(),
  'resume-source': async (el) => {
    try {
      await api('POST', `/sources/resume?kind=${encodeURIComponent(el.dataset.kind)}&id=${encodeURIComponent(el.dataset.id)}`);
      if (el.dataset.kind === 'subtitles') drawSubProviders(); else drawIndexers();
    } catch (e) { fail(e); }
  },
  'add-indexer': () => addIndexerModal(),
  'idx-edit': (el) => { const c = (state.settings.indexers || []).find((x) => x.id === el.dataset.id); if (c) indexerConfigModal(c); },
  'idx-del': async (el) => {
    if (!(await confirmBox(t('Delete the indexer'), esc(t('This indexer will no longer be queried.')), t('Delete')))) return;
    try { await api('DELETE', '/indexers/' + encodeURIComponent(el.dataset.id)); drawIndexers(); refreshStatus(); } catch (e) { fail(e); }
  },
  'idx-test': async (el) => {
    const c = (state.settings.indexers || []).find((x) => x.id === el.dataset.id);
    const out = document.getElementById('test-' + el.dataset.id);
    out.innerHTML = '<span class="spinner"></span>';
    try { await api('POST', '/indexers/test', c); out.innerHTML = testMark(''); el.closest('.item')?.querySelectorAll('[data-act=resume-source], .tag.warn').forEach((x) => x.remove()); }
    catch (e) { out.innerHTML = testMark(e.message); toast(e.message, 'bad'); }
  },
  'idx-toggle': async (el) => {
    const c = (state.settings.indexers || []).find((x) => x.id === el.dataset.id);
    if (!c) return;
    c.enabled = el.checked;
    try { await api('POST', '/indexers', c); } catch (e) { fail(e); }
  },
});
