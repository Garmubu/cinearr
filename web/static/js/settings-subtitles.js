'use strict';
/* Settings › Subtitles: the providers (also a step of the setup). */

let SUBCAT = null; // catalog of providers
let subEdit = null; // subtitle settings being edited (settings or wizard draft)

async function loadSubCatalog() {
  if (!SUBCAT || SUBCAT.lang !== LANG) {
    SUBCAT = { lang: LANG, list: await api('GET', '/subtitles/providers') };
  }
  return SUBCAT.list;
}
const subInfo = (id) => (SUBCAT?.list || []).find((p) => p.id === id);
// providerScope tells whether a provider has films, series or both.
function providerScope(p) {
  const label = p.films && p.series ? t('Films and series') : p.series ? t('Series only') : t('Films only');
  return `<span class="tag ${p.series ? 'g' : ''}">${esc(label)}</span>`;
}
function subNeeds(p) {
  const req = (p.fields || []).filter((f) => f.required);
  if (!req.length) return (p.fields || []).length ? t('Account optional') : t('No account needed');
  return req.some((f) => f.type === 'password' && /key/i.test(f.key)) ? t('API key required') : t('Account required');
}

async function drawSubProviders() {
  const box = $('#sub-providers');
  if (!box) return;
  try { await loadSubCatalog(); } catch (e) { box.innerHTML = `<p class="bad-text">${esc(e.message)}</p>`; return; }
  const list = subEdit.providers || [];
  const paused = state.view === 'setup' ? {} : (await sourceStatus()).subtitles || {};
  box.innerHTML = `${list.length ? `<div class="list">${list.map((c, i) => {
    const p = subInfo(c.id) || { name: c.id, description: '' };
    const own = p.multiple && c.settings?.name;
    // OpenSubtitles.com without a key of the user's own uses the one of Cinearr
    const builtin = c.id === 'opensubtitles' && state.status?.openSubtitlesBuiltin && !(c.settings?.apiKey || '').trim();
    return `<div class="item">
      <input type="checkbox" data-act="sub-toggle" data-i="${i}" ${c.enabled ? 'checked' : ''} title="${esc(t('Enabled'))}">
      <div class="grow"><div class="name">${esc(own ? c.settings.name : p.name)} ${providerScope(p)}${builtin ? ` <span class="tag g">${esc(cap(t('key provided by Cinearr')))}</span>` : ''}</div>
        <div class="det" title="${esc(p.description || '')}">${esc(builtin ? t('Edit it to enter your own key or your account.') : own ? (p.link ? c.settings.url : p.name) : p.description || '')}</div></div>
      ${pauseBadge(paused[own ? c.settings.name : p.name], 'subtitles', own ? c.settings.name : p.name)}
      <span id="sub-test-${i}" class="muted"></span>
      ${p.link ? '' : `<button class="small" data-act="sub-test" data-i="${i}">${esc(t('Test'))}</button>`}
      ${(p.fields || []).length ? `<button class="small" data-act="sub-edit" data-i="${i}">${esc(t('Edit'))}</button>` : ''}
      <button class="small ghost danger" data-act="sub-del" data-i="${i}" aria-label="${esc(t('Delete'))}">${ICON.trash}</button></div>`;
  }).join('')}</div>` : `<div class="callout warn">${esc(t('No provider yet: subtitles cannot be searched until you add one.'))}</div>`}
    <div class="row" style="margin-top:12px"><button class="primary" data-act="sub-add">${ICON.plus}${esc(t('Add a provider'))}</button></div>`;
}

async function persistSubtitles(msg) {
  if (state.view === 'setup') { drawSubProviders(); return; }
  try { await saveSettings(true); drawSubProviders(); if (msg) toast(msg, 'ok'); } catch (e) { fail(e); }
}

async function subAddModal() {
  await loadSubCatalog();
  const used = new Set((subEdit.providers || []).map((c) => c.id));
  const avail = SUBCAT.list.filter((p) => p.multiple || !used.has(p.id));
  const m = modal({ title: t('Add a subtitle provider'), wide: true,
    body: avail.length ? `<div class="pcards">${avail.map((p) => `<div class="pcard" data-pick-sub="${esc(p.id)}" tabindex="0" role="button">
      <div class="row"><b>${esc(p.name)}</b><span class="spacer"></span>${p.multiple ? '' : `<span class="tag ${(p.fields || []).some((f) => f.required) ? '' : 'g'}">${esc(subNeeds(p))}</span>`}</div>
      <div class="muted pdesc">${esc(p.description)}</div>
      <div class="muted" style="font-size:12px">${providerScope(p)}${p.multiple ? '' : ` ${esc(p.languages && p.languages.length ? t('Languages: {list}', { list: p.languages.join(', ').toUpperCase() }) : t('Many languages'))} · <span class="mono">${esc((p.url || '').replace(/^https?:\/\//, ''))}</span>`}</div></div>`).join('')}</div>` :
      `<p class="muted">${esc(t('Every available provider is already added.'))}</p>` });
  m.body.addEventListener('click', (e) => {
    const el = e.target.closest('[data-pick-sub]');
    if (!el) return;
    m.close();
    const p = subInfo(el.dataset.pickSub);
    const cfg = { id: p.id, enabled: true, settings: {} };
    if (!(p.fields || []).length) {
      subEdit.providers = [...(subEdit.providers || []), cfg];
      persistSubtitles(t('{name} added', { name: p.name }));
    } else subConfigModal(cfg, -1);
  });
  m.body.addEventListener('keydown', (e) => { if ((e.key === 'Enter' || e.key === ' ') && e.target.matches('[data-pick-sub]')) { e.preventDefault(); e.target.click(); } });
}

function subConfigModal(cfg, index) {
  const p = subInfo(cfg.id);
  const st = cfg.settings || {};
  const fields = (p.fields || []).map((f) => f.type === 'checkbox' ?
    `<label class="check"><input type="checkbox" data-sf="${esc(f.key)}" ${st[f.key] === 'true' ? 'checked' : ''}>${esc(f.label)}</label>${f.hint ? `<div class="hint muted" style="margin:-4px 0 10px 30px">${esc(f.hint)}</div>` : ''}` :
    `<div class="field"><label>${esc(f.label)}${f.required ? ' *' : ''}</label><input data-sf="${esc(f.key)}" type="${f.type === 'password' ? 'password' : 'text'}" value="${esc(st[f.key] || '')}" autocomplete="off">${f.hint ? `<div class="hint">${esc(f.hint)}</div>` : ''}</div>`).join('');
  const m = modal({ title: p.name,
    body: `<p class="muted" style="margin-top:0">${esc(p.description)}</p>
      ${p.signUp ? `<p><a href="${esc(p.signUp)}" target="_blank" rel="noopener">${esc(t('Create the account or the key on {site}', { site: p.signUp.replace(/^https?:\/\//, '').split('/')[0] }))}</a></p>` : ''}
      ${fields}`,
    footer: `<span id="sub-cfg-res" class="muted spacer"></span>${p.link ? '' : `<button data-test>${esc(t('Test'))}</button>`}<button class="primary" data-save>${esc(index < 0 ? t('Add') : t('Save'))}</button>` });
  const read = () => {
    const out = { ...cfg, settings: {} };
    $$('[data-sf]', m.body).forEach((el) => { out.settings[el.dataset.sf] = el.type === 'checkbox' ? String(el.checked) : el.value.trim(); });
    return out;
  };
  const res = $('#sub-cfg-res', m.el);
  if (!p.link) m.el.querySelector('[data-test]').onclick = (e) => testInto(res, e.currentTarget, async () => cap((await api('POST', '/subtitles/test', read())).message));
  m.el.querySelector('[data-save]').onclick = () => {
    const c = read();
    const missing = (p.fields || []).filter((f) => f.required && !c.settings[f.key]);
    if (missing.length) { res.innerHTML = `<span class="bad-text">${esc(t('Required: {list}', { list: missing.map((f) => f.label).join(', ') }))}</span>`; return; }
    const listp = [...(subEdit.providers || [])];
    if (index < 0) listp.push(c); else listp[index] = c;
    subEdit.providers = listp;
    m.close();
    const label = (p.multiple && c.settings.name) || p.name;
    persistSubtitles(index < 0 ? t('{name} added', { name: label }) : t('{name} saved', { name: label }));
  };
}

// subtitlesTab: the automatic subtitles and the providers.
function subtitlesTab(s) {
  return `<div class="card"><h2>${esc(t('Subtitles'))}</h2><p class="card-sub">${esc(t('Search and score taken from Bazarr.'))}</p>
    ${check(s, 'subtitles.auto', t('Download automatically after the import'))}
    <div class="grid2">${field(s, 'subtitles.languages', t('Languages (ISO codes, in order)'), esc(t('E.g. en, fr')), 'lower-list')}
    ${field(s, 'subtitles.minPercent', t('Minimum score (%)'), esc(t('Below it, nothing is downloaded automatically.')), 'number')}</div>
    ${check(s, 'subtitles.hearingImpaired', t('Prefer subtitles for the deaf and hard of hearing'))}</div>
    <div class="card"><h2>${esc(t('Providers'))}</h2><p class="card-sub">${esc(t('The sites where subtitles are searched. Add the ones you want, with their account or key when they need one.'))}</p>${keyProblem('subtitles')}
    <div id="sub-providers"></div></div>`;
}

Object.assign(actions, {
  'sub-add': () => subAddModal(),
  'sub-edit': (el) => { const i = +el.dataset.i; subConfigModal(JSON.parse(JSON.stringify(subEdit.providers[i])), i); },
  'sub-del': async (el) => {
    const i = +el.dataset.i;
    const p = subInfo(subEdit.providers[i].id);
    if (!(await confirmBox(t('Remove the provider'), te('{name} will no longer be queried.', { name: p?.name || '' }), t('Remove')))) return;
    subEdit.providers = subEdit.providers.filter((_, j) => j !== i);
    persistSubtitles(t('{name} removed', { name: p?.name || '' }));
  },
  'sub-toggle': (el) => { subEdit.providers[+el.dataset.i].enabled = el.checked; persistSubtitles(); },
  'sub-test': async (el) => {
    const i = +el.dataset.i;
    const out = $('#sub-test-' + i);
    out.innerHTML = '<span class="spinner"></span>';
    try { const r = await api('POST', '/subtitles/test', subEdit.providers[i]); out.innerHTML = `<span class="ok-text">✓ ${esc(cap(r.message))}</span>`; }
    catch (e) { out.innerHTML = `<span class="bad-text">${esc(e.message)}</span>`; }
  },
});
