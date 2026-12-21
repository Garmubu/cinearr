'use strict';
/* The cross-seed: its section of Settings › Torrent client, and, only
   when it is turned on, the cross-seeds of a film or a series on its page
   with the button that looks for them. While it is off, nothing of it
   appears outside its section of the settings. */

const csOn = () => !!state.settings?.crossSeed?.enabled;

// csProblem is why the cross-seed cannot run with the settings being
// edited ('' when it can).
function csProblem() {
  if ((edit?.importMode || state.settings?.importMode) === 'move') return t('The cross-seed needs the import mode Hard link or Copy.');
  const kind = dcEdit?.kind || state.settings?.client?.kind;
  if (kind === 'utorrent') return t('{name} cannot share the files of another torrent: the cross-seed is not available with it.', { name: 'µTorrent' });
  return '';
}

// crossSeedCard is the section of the settings; the list of the trackers
// only appears once the option is ticked.
function crossSeedCard() {
  const cs = edit.crossSeed || {};
  const problem = csProblem();
  return `<div class="card" id="cs-card"><h2>${esc(t('Cross-seed'))}</h2>
    <label class="check"><input type="checkbox" id="cs-on" data-act="cs-toggle" ${cs.enabled ? 'checked' : ''}>${esc(t('Also share my downloads on other trackers (cross-seed)'))}</label>
    <div class="hint muted" style="margin:-4px 0 10px 30px;font-size:12.5px">${esc(t('When a film or an episode is already downloaded, Cinearr looks for the same release on the trackers ticked below and also shares it from them, from the files already there. Nothing is downloaded.'))}</div>
    ${problem ? `<p class="warn-text" id="cs-problem">${esc(problem)}</p>` : ''}
    <div id="cs-more"></div></div>`;
}

async function drawCrossSeed() {
  const box = $('#cs-more');
  if (!box) return;
  const cs = edit.crossSeed || {};
  if (!cs.enabled) { box.innerHTML = ''; return; }
  let list;
  try { list = await api('GET', '/indexers'); } catch (e) { box.innerHTML = `<p class="bad-text">${esc(e.message)}</p>`; return; }
  if (!$('#cs-on')?.checked) return;
  const sel = new Set(cs.indexers || []);
  box.innerHTML = `<div class="field"><label>${esc(t('Trackers searched'))}</label>
    ${list.length ? `<div class="row" style="margin-bottom:8px"><button class="small" data-act="cs-private">${esc(t('Tick the private trackers'))}</button></div>
    ${list.map((c) => `<label class="check"><input type="checkbox" data-cs-indexer="${esc(c.id)}" data-private="${c.private ? 1 : 0}" ${sel.has(c.id) ? 'checked' : ''}>${esc(c.name)}
      ${c.private ? `<span class="tag">${esc(cap(t('private')))}</span>` : `<span class="muted">${esc(t('of little use on a public tracker'))}</span>`}${c.enabled ? '' : ` <span class="muted">${esc(t('(disabled)'))}</span>`}</label>`).join('')}`
    : `<p class="muted">${esc(t('No indexer'))}</p>`}</div>
    <label class="check"><input type="checkbox" id="cs-backfill" ${cs.backfill ? 'checked' : ''}>${esc(t('Also look for the downloads imported before'))}</label>
    <div class="hint muted" style="margin:-4px 0 10px 30px;font-size:12.5px">${esc(t('At most 50 downloads a day, the most recent first.'))}</div>`;
}

// readCrossSeed copies the section into the edited settings.
function readCrossSeed() {
  if (!$('#cs-card')) return;
  const cs = { ...(edit.crossSeed || {}) };
  cs.enabled = $('#cs-on').checked;
  if ($('#cs-more [data-cs-indexer]')) cs.indexers = $$('#cs-more [data-cs-indexer]').filter((e) => e.checked).map((e) => e.dataset.csIndexer);
  if ($('#cs-backfill')) cs.backfill = $('#cs-backfill').checked;
  edit.crossSeed = cs;
  // never used: left out, as the server keeps it (no unsaved change)
  if (!cs.enabled && !(cs.indexers || []).length && !cs.backfill) delete edit.crossSeed;
}

// crossSeedTurnedOff offers to remove the cross-seeds already added once
// the option was turned off and saved; otherwise they keep following
// their source until it goes.
async function crossSeedTurnedOff() {
  let st;
  try { st = await api('GET', '/crossseeds/state'); } catch (e) { return; }
  if (!st.count) return;
  const ok = await confirmBox(t('Remove the existing cross-seeds?'),
    esc(plural(st.count, '{n} cross-seed is removed from the torrent client, without its files. Otherwise, it keeps seeding until its source is removed.',
      '{n} cross-seeds are removed from the torrent client, without their files. Otherwise, they keep seeding until their source is removed.')),
    t('Remove the cross-seeds'));
  if (!ok) return;
  try {
    const r = await api('POST', '/crossseeds/remove-all');
    toast(plural(r.removed, '{n} cross-seed removed', '{n} cross-seeds removed'), 'ok');
  } catch (e) { fail(e); }
}

/* -------------------------------------------- pages of films and series */

const CS_STATE = () => ({ seeding: t('Seeding'), stopped: t('Stopped'), checking: t('Checking the files'), missing: t('Not in the client') });
const csCache = {}; // key → { at, seeds }

// crossSeedBox is the place of the cross-seeds of a film or a series.
function crossSeedBox(key) {
  return `<div id="cs-${key}" data-keep="cs-${key}"></div>`;
}

// loadCrossSeeds fills the box (at most every 15 s: the client is asked).
async function loadCrossSeeds(key, query, force) {
  const c = csCache[key];
  let seeds = c?.seeds;
  if (force || !c || Date.now() - c.at > 15000) {
    csCache[key] = { at: Date.now(), seeds };
    try { seeds = (await api('GET', '/crossseeds?' + query)).seeds; } catch (e) { return; }
    csCache[key] = { at: Date.now(), seeds };
  }
  const box = document.getElementById('cs-' + key);
  if (!box || !seeds) return;
  const list = seeds.length ? `<div class="cs-list"><span class="muted">${esc(t('Also seeded on:'))}</span>
    ${seeds.map((x) => `<span class="tag" title="${esc(x.name)}">${esc(x.indexer)} · ${esc(CS_STATE()[x.state] || x.state)}${x.ratio ? ' · ' + esc(t('ratio {n}', { n: x.ratio.toFixed(2) })) : ''}
      <button class="ghost small" data-act="cs-remove" data-hash="${esc(x.hash)}" data-key="${esc(key)}" data-query="${esc(query)}" title="${esc(t('Remove this cross-seed'))}" aria-label="${esc(t('Remove this cross-seed'))}">${ICON.x}</button></span>`).join('')}</div>` : '';
  // on the page of a series, in a card of its own
  box.innerHTML = list && key.startsWith('series-') ? `<div class="card"><h2>${esc(t('Cross-seed'))}</h2>${list}</div>` : list;
}

Object.assign(actions, {
  'cs-toggle': async () => {
    readCrossSeed();
    await drawCrossSeed();
  },
  'cs-private': () => { $$('#cs-more [data-cs-indexer]').forEach((e) => { if (e.dataset.private === '1') e.checked = true; }); },
  'cs-search': async (el) => {
    const q = el.dataset.series ? `series=${el.dataset.series}&season=${el.dataset.season || 0}` : `movie=${el.dataset.movie}`;
    el.disabled = true;
    try {
      await api('POST', '/crossseeds/search?' + q);
      toast(t('Search started: the cross-seeds appear here once their data are checked.'), 'ok');
    } catch (e) { fail(e); }
    el.disabled = false;
  },
  'cs-remove': async (el) => {
    if (!await confirmBox(t('Remove this cross-seed'), esc(t('The torrent is removed from the torrent client, without its files. The film and its own torrent are not affected.')), t('Remove'))) return;
    try {
      await api('POST', `/crossseeds/${encodeURIComponent(el.dataset.hash)}/remove`);
      loadCrossSeeds(el.dataset.key, el.dataset.query, true);
    } catch (e) { fail(e); }
  },
});
