/* Settings › Lists: the import lists that fill the library (Letterboxd,
   Trakt, TMDB, RSS…), as in Radarr and Sonarr, and the import of a CSV
   file. The lists are saved with the settings; their state comes from
   /api/lists. */

let LISTKINDS = null; // the kinds of lists, in the language of the interface
async function loadListKinds() {
  if (!LISTKINDS || LISTKINDS.lang !== LANG) LISTKINDS = { lang: LANG, list: await api('GET', '/lists/kinds') };
  return LISTKINDS.list;
}
const listKind = (id) => (LISTKINDS?.list || []).find((k) => k.id === id);
let listTimer = null;

// listsTab is the content of the tab.
function listsTab(s) {
  return `<div class="card"><h2>${esc(t('Import lists'))}</h2>
      <p class="card-sub">${esc(t('Lists that fill the library: every title of a list is added, then its new titles at each reading. A title you delete from the library is not added again.'))}</p>
      <div id="import-lists"><div class="loading"><span class="spinner"></span></div></div>
      <div class="grid2" style="margin-top:14px">${field(s, 'listIntervalHours', t('Read the lists again every (hours)'), esc(t('Between 6 and 168 hours. A list is also read as soon as it is added, and with Read now.')), 'number')}</div></div>
    <div class="card"><h2>${esc(t('Import a file'))}</h2>
      <p class="card-sub">${esc(t('A CSV file exported from Letterboxd (Settings › Data › Export your data: watchlist.csv, or a file of the lists folder), from IMDb (export of a list, of the watchlist or of the ratings), or any table with a title and a year, or IMDb or TMDB ids. Its titles are added once.'))}</p>
      <div class="row wrap"><input type="file" id="list-file" accept=".csv,.tsv,.txt,text/csv" aria-label="${esc(t('CSV file'))}">
        <button data-act="list-file">${ICON.plus}${esc(t('Import the file'))}</button></div>
      <label class="check" style="margin-top:10px"><input type="checkbox" id="list-file-search">${esc(t('Search the films as soon as they are added'))}</label>
      <div id="list-file-state" class="muted"></div></div>`;
}

// listState describes the last reading of a list.
function listState(st) {
  if (st.running) return `<span class="spinner"></span> ${esc(st.progress || t('Reading the list…'))}`;
  if (!st.lastSync || st.lastSync.startsWith('0001')) return esc(t('Not read yet'));
  const parts = [esc(t('Read {date}', { date: date(st.lastSync) })), esc(plural(st.items, '{n} title', '{n} titles')),
    esc(plural(st.added, '1 added', '{n} added'))];
  if ((st.notFound || []).length) {
    parts.push(`<span class="warn-text" title="${esc(st.notFound.join('\n'))}">${esc(plural(st.notFound.length, '1 not found on TMDB', '{n} not found on TMDB'))}</span>`);
  }
  return parts.join(' · ') + (st.error ? `<div class="bad-text">${esc(cap(st.error))}</div>` : '');
}

async function drawImportLists() {
  const box = $('#import-lists');
  if (!box || !edit) return;
  let infos;
  try { [, infos] = await Promise.all([loadListKinds(), api('GET', '/lists')]); }
  catch (e) { box.innerHTML = `<p class="bad-text">${esc(e.message)}</p>`; return; }
  if (!$('#import-lists')) return;
  const byId = Object.fromEntries(infos.map((x) => [x.id, x]));
  const ls = edit.importLists || [];
  box.innerHTML = `${ls.length ? `<div class="list">${ls.map((c, i) => {
    const k = listKind(c.kind) || { name: c.kind, description: '' };
    const st = byId[c.id] || {};
    const name = c.name || k.name;
    return `<div class="item">
      <input type="checkbox" data-act="list-toggle" data-i="${i}" ${c.enabled ? 'checked' : ''} title="${esc(t('Enabled'))}">
      <div class="grow"><div class="name">${esc(name)} ${name !== k.name ? `<span class="tag">${esc(k.name)}</span>` : ''}${providerScope(k)}</div>
        <div class="det">${listState(st)}</div></div>
      <button class="small" data-act="list-sync" data-i="${i}" ${st.running ? 'disabled' : ''}>${ICON.refresh}${esc(t('Read now'))}</button>
      <button class="small" data-act="list-edit" data-i="${i}">${esc(t('Edit'))}</button>
      <button class="small ghost danger" data-act="list-del" data-i="${i}" aria-label="${esc(t('Delete'))}">${ICON.trash}</button></div>`;
  }).join('')}</div>` : `<p class="muted">${esc(t('No list yet.'))}</p>`}
    <div class="row" style="margin-top:12px"><button class="primary" data-act="list-add">${ICON.plus}${esc(t('Add a list'))}</button></div>`;
  const file = byId.file;
  const fs = $('#list-file-state');
  if (fs) fs.innerHTML = file ? `<div style="margin-top:10px">${te('Last file: {name}', { name: file.name })} · ${listState(file)}</div>` : '';
  // the state follows a reading in progress
  clearTimeout(listTimer);
  if (infos.some((x) => x.running)) listTimer = setTimeout(drawImportLists, 3000);
}

// persistLists saves the settings with the lists; a new list is read at once.
async function persistLists(msg, readIndex) {
  try {
    await saveSettings(true);
    if (msg) toast(msg, 'ok');
    const c = readIndex >= 0 ? edit.importLists[readIndex] : null;
    if (c?.id && c.enabled) await api('POST', `/lists/${encodeURIComponent(c.id)}/sync`);
  } catch (e) { fail(e); }
  drawImportLists();
}

async function listAddModal() {
  await loadListKinds();
  const m = modal({ title: t('Add an import list'), wide: true,
    body: `<div class="pcards">${LISTKINDS.list.map((k) => `<div class="pcard" data-pick-list="${esc(k.id)}" tabindex="0" role="button">
      <div class="row"><b>${esc(k.name)}</b><span class="spacer"></span>${providerScope(k)}</div>
      <div class="muted pdesc">${esc(k.description)}</div>
      ${k.url ? `<div class="muted mono" style="font-size:12px">${esc(k.url.replace(/^https?:\/\//, ''))}</div>` : ''}</div>`).join('')}</div>` });
  m.body.addEventListener('click', (e) => {
    const el = e.target.closest('[data-pick-list]');
    if (!el) return;
    m.close();
    const k = listKind(el.dataset.pickList);
    listConfigModal({ kind: k.id, name: k.name, enabled: true, search: false, settings: {} }, -1);
  });
  m.body.addEventListener('keydown', (e) => { if ((e.key === 'Enter' || e.key === ' ') && e.target.matches('[data-pick-list]')) { e.preventDefault(); e.target.click(); } });
}

function listConfigModal(cfg, index) {
  const k = listKind(cfg.kind);
  if (!k) return;
  const st = cfg.settings || {};
  const hint = (f) => (f.hint ? `<div class="hint">${esc(f.hint)}</div>` : '');
  const fields = (k.fields || []).map((f) => {
    const v = st[f.key] ?? f.default ?? '';
    if (f.type === 'select') {
      return `<div class="field"><label>${esc(f.label)}</label><select data-lf="${esc(f.key)}">${(f.options || []).map((o) =>
        `<option value="${esc(o.value)}" ${o.value === v ? 'selected' : ''}>${esc(o.label)}</option>`).join('')}</select>${hint(f)}</div>`;
    }
    return `<div class="field"><label>${esc(f.label)}${f.required ? ' *' : ''}</label><input data-lf="${esc(f.key)}" type="${f.type === 'password' ? 'password' : 'text'}" value="${esc(v)}" autocomplete="off">${hint(f)}</div>`;
  }).join('');
  const m = modal({ title: k.name,
    body: `<p class="muted" style="margin-top:0">${esc(k.description)}</p>
      ${k.signUp ? `<p><a href="${esc(k.signUp)}" target="_blank" rel="noopener">${esc(t('Create the account or the key on {site}', { site: k.signUp.replace(/^https?:\/\//, '').split('/')[0] }))}</a></p>` : ''}
      <div class="field"><label>${esc(t('Name'))}</label><input data-ln value="${esc(cfg.name || k.name)}" autocomplete="off"></div>
      ${fields}
      ${k.films ? `<label class="check"><input type="checkbox" data-lsearch ${cfg.search ? 'checked' : ''}>${esc(t('Search the films as soon as they are added'))}</label>
        ${k.series ? `<div class="hint muted" style="margin:-4px 0 10px 30px">${esc(t('Series are added without a search: choose their episodes on their page.'))}</div>` : ''}` : ''}`,
    footer: `<span id="list-cfg-res" class="muted spacer"></span><button data-test>${esc(t('Test'))}</button><button class="primary" data-save>${esc(index < 0 ? t('Add') : t('Save'))}</button>` });
  const read = () => {
    const out = { ...cfg, settings: {} };
    $$('[data-lf]', m.body).forEach((el) => { out.settings[el.dataset.lf] = el.value.trim(); });
    out.name = $('[data-ln]', m.body).value.trim() || k.name;
    const s = $('[data-lsearch]', m.body);
    out.search = !!s?.checked;
    return out;
  };
  const res = $('#list-cfg-res', m.el);
  m.el.querySelector('[data-test]').onclick = async (e) => {
    const btn = e.currentTarget;
    btn.disabled = true;
    res.innerHTML = `<span class="spinner"></span> ${esc(t('Testing…'))}`;
    try { const r = await api('POST', '/lists/test', read()); res.innerHTML = `<span class="ok-text">✓ ${esc(cap(r.message))}</span>`; }
    catch (err) { res.innerHTML = `<span class="bad-text">${esc(err.message)}</span>`; }
    btn.disabled = false;
  };
  m.el.querySelector('[data-save]').onclick = () => {
    const c = read();
    const missing = (k.fields || []).filter((f) => f.required && !c.settings[f.key]);
    if (missing.length) { res.innerHTML = `<span class="bad-text">${esc(t('Required: {list}', { list: missing.map((f) => f.label).join(', ') }))}</span>`; return; }
    const ls = [...(edit.importLists || [])];
    if (index < 0) ls.push(c); else ls[index] = c;
    edit.importLists = ls;
    m.close();
    persistLists(index < 0 ? t('{name} added', { name: c.name }) : t('{name} saved', { name: c.name }), index < 0 ? ls.length - 1 : -1);
  };
}

Object.assign(actions, {
  'list-add': () => listAddModal(),
  'list-edit': async (el) => { await loadListKinds(); listConfigModal(JSON.parse(JSON.stringify(edit.importLists[+el.dataset.i])), +el.dataset.i); },
  'list-del': async (el) => {
    const i = +el.dataset.i;
    const c = edit.importLists[i];
    if (!(await confirmBox(t('Remove the list'), te('{name} will no longer be read. The titles it added stay in the library.', { name: c.name || c.kind }), t('Remove')))) return;
    edit.importLists = edit.importLists.filter((_, j) => j !== i);
    persistLists(t('{name} removed', { name: c.name || c.kind }), -1);
  },
  'list-toggle': (el) => { edit.importLists[+el.dataset.i].enabled = el.checked; persistLists('', -1); },
  'list-sync': async (el) => {
    el.disabled = true;
    try { await api('POST', `/lists/${encodeURIComponent(edit.importLists[+el.dataset.i].id)}/sync`); } catch (e) { fail(e); }
    drawImportLists();
  },
  'list-file': async (el) => {
    const file = $('#list-file')?.files?.[0];
    if (!file) { toast(t('Choose a CSV file first.')); return; }
    el.disabled = true;
    try {
      const q = new URLSearchParams({ name: file.name, search: $('#list-file-search')?.checked ? '1' : '0' });
      const r = await fetch('/api/lists/file?' + q.toString(), { method: 'POST', headers: { 'Content-Type': 'application/octet-stream', 'X-Cinearr': '1' }, body: await file.arrayBuffer() });
      const j = await r.json().catch(() => ({}));
      if (!r.ok) throw new Error(cap(j.error || r.statusText));
      toast(t('Import of {name} started: the titles appear in the library one after the other.', { name: file.name }), 'ok');
      $('#list-file').value = '';
    } catch (e) { fail(e); }
    el.disabled = false;
    drawImportLists();
  },
});
