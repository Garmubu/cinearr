'use strict';
/* The cross-seed: its section of Settings › Torrent client, and, only
   when it is turned on, the cross-seeds of a film or a series on its page
   with the button that looks for them, and the result of every search in
   Activity. While it is off, nothing of it appears outside its section of
   the settings. */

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
    <div class="hint check-hint muted">${esc(t('When a film or an episode is already downloaded, Cinearr looks for the same release on the trackers ticked below and also shares it from them, from the files already there. Nothing is downloaded.'))}</div>
    <div class="hint check-hint muted">${esc(t('Only the films and episodes downloaded by Cinearr and still seeding are concerned. Titles already imported are only searched with the option “Also look for the downloads imported before” or the button “Find where to share” on their page.'))}</div>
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
    ${list.map((c) => `<label class="check"><input type="checkbox" data-act="cs-tick" data-cs-indexer="${esc(c.id)}" data-private="${c.private ? 1 : 0}" ${sel.has(c.id) ? 'checked' : ''}>${esc(c.name)}
      ${c.private ? `<span class="tag">${esc(cap(t('private')))}</span>` : `<span class="muted">${esc(t('of little use on a public tracker'))}</span>`}${c.enabled ? '' : ` <span class="muted">${esc(t('(disabled)'))}</span>`}</label>`).join('')}`
    : `<p class="muted">${esc(t('No indexer'))}</p>`}<div id="cs-warning"></div></div>
    <label class="check"><input type="checkbox" id="cs-backfill" ${cs.backfill ? 'checked' : ''}>${esc(t('Also look for the downloads imported before'))}</label>
    <div class="hint check-hint muted">${esc(t('At most 50 downloads a day, the most recent first.'))}</div>`;
  drawCSWarning();
}

// drawCSWarning warns that a private tracker may refuse the integrated
// client, while it is the one chosen and a private tracker is ticked.
function drawCSWarning() {
  const box = $('#cs-warning');
  if (!box) return;
  const kind = dcEdit?.kind || state.settings?.client?.kind;
  const ticked = $$('#cs-more [data-cs-indexer]').some((e) => e.checked && e.dataset.private === '1');
  box.innerHTML = kind === 'builtin' && ticked
    ? `<p class="warn-text">${esc(t('Some private trackers only accept the torrent clients they have approved: they may refuse the integrated client, or even sanction your account. Check their rules before ticking them.'))}</p>` : '';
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

const CS_STATE = () => ({ seeding: t('Seeding'), stopped: t('Stopped'), checking: t('Checking the files'), missing: t('Not in the client'), tracker: t('Tracker error') });
const csCache = {}; // key → { at, data }
const csAsked = {}; // key → time (of the server) of the last search started here

// crossSeedBox is the place of the cross-seeds of a film or a series.
function crossSeedBox(key) {
  return `<div id="cs-${key}" data-keep="cs-${key}"></div>`;
}

// loadCrossSeeds fills the box (at most every 15 s, since the client is
// asked, or every 3 s while a search started from the page runs).
async function loadCrossSeeds(key, query, force) {
  const c = csCache[key];
  let data = c?.data;
  if (force || !c || Date.now() - c.at > (csAsked[key] && data?.searching ? 2500 : 15000)) {
    csCache[key] = { at: Date.now(), data };
    try { data = await api('GET', '/crossseeds?' + query); } catch (e) { return; }
    csCache[key] = { at: Date.now(), data };
  }
  const box = document.getElementById('cs-' + key);
  if (!box || !data) return;
  const list = data.seeds.length ? `<div class="cs-list"><span class="muted">${esc(t('Also seeded on:'))}</span>
    ${data.seeds.map((x) => `<span class="tag${x.state === 'tracker' ? ' warn' : ''}" title="${esc(x.name)}">${esc(x.indexer)} · ${esc(CS_STATE()[x.state] || x.state)}${x.ratio ? ' · ' + esc(t('ratio {n}', { n: x.ratio.toFixed(2) })) : ''}
      <button class="ghost small" data-act="cs-remove" data-hash="${esc(x.hash)}" data-key="${esc(key)}" data-query="${esc(query)}" title="${esc(t('Remove this cross-seed'))}" aria-label="${esc(t('Remove this cross-seed'))}">${ICON.x}</button></span>`).join('')}</div>
    ${data.seeds.filter((x) => x.error).map((x) => `<div class="cs-res"><b>${esc(x.indexer)}</b> <span class="warn-text">${esc(x.error)}</span></div>`).join('')}` : '';
  const html = list + (csAsked[key] ? csAnswer(data, csAsked[key], key.startsWith('series-')) : '');
  // on the page of a series, in a card of its own
  box.innerHTML = html && key.startsWith('series-') ? `<div class="card"><h2>${esc(t('Cross-seed'))}</h2>${html}</div>` : html;
}

// csAnswer is the result of the search started from the page since the
// time from.
function csAnswer(data, from, series) {
  if (data.searching) return `<p class="muted cs-answer"><span class="spinner"></span> ${esc(t('Searching the other trackers…'))}</p>`;
  const found = data.reports.filter((r) => Date.parse(r.date) >= Date.parse(from));
  if (!found.length) return '';
  return `<div class="cs-answer">${found.map((r) => `${series ? `<div class="muted">${esc(csEpisode(r))}</div>` : ''}${csResults(r)}`).join('')}
    <a href="#/activity/cross-seed">${esc(t('See all the searches'))}</a></div>`;
}

/* ------------------------------------------------- results of the searches */

const CS_KIND = () => ({ import: t('After the import'), manual: t('On request'), catchup: t('Catch-up') });
const csEpisode = (r) => (r.season || r.episode ? `S${String(r.season || 0).padStart(2, '0')}${r.episode ? 'E' + String(r.episode).padStart(2, '0') : ''}` : '');

// csOutcome is the text of the result of a tracker, and its color.
function csOutcome(x) {
  const more = (text) => (x.detail ? t('{text}: {detail}', { text, detail: x.detail }) : text);
  switch (x.outcome) {
    case 'added': return [t('Added'), 'ok-text'];
    case 'present': return [t('Already present')];
    case 'none': return [t('No result')];
    case 'size': return [plural(x.count, '{n} result, of another size', '{n} results, none of the same size')];
    case 'files': return [t('Same size, but different files')];
    case 'unsafe': return [more(t('Refused by the safety check')), 'bad-text'];
    case 'fetch': return [more(t('.torrent file not fetched')), 'warn-text'];
    case 'links': return [more(t('Hard links impossible (another disk, for instance)')), 'warn-text'];
    case 'data': return [t('Different data after the check')];
    case 'client': return [more(t('Refused by the torrent client')), 'warn-text'];
    case 'error': return [more(t('Error')) + (x.nextTry ? ' ' + t('(next attempt after {date})', { date: date(x.nextTry) }) : ''), 'bad-text'];
    case 'origin': return [t('Skipped: the file comes from this tracker')];
    case 'recent': return [t('Skipped: already searched on {date}', { date: date(x.searched) })];
    case 'disabled': return [t('Skipped: indexer disabled')];
  }
  return [x.outcome];
}

function csReason(r) {
  switch (r.reason) {
    case 'noTracker': return t('Not searched: no tracker is ticked in the settings');
    case 'unreachable': return t('Not searched: the torrent client is unreachable') + (r.detail ? ` (${r.detail})` : '');
    case 'absent': return t('Not searched: the torrent is no longer in the torrent client');
    case 'incomplete': return t('Not searched: the torrent is incomplete in the torrent client');
    case 'stopped': return t('Not searched: the torrent is no longer seeding');
  }
  return r.reason;
}

// csResults lists the results of a report, one line per tracker.
function csResults(r) {
  if (r.reason) return `<div class="cs-res warn-text">${esc(csReason(r))}</div>`;
  return (r.trackers || []).map((x) => {
    const [text, cls] = csOutcome(x);
    return `<div class="cs-res"><b>${esc(x.indexer)}</b> <span class="${cls || 'muted'}">${esc(text)}</span></div>`;
  }).join('');
}

// viewCrossSeedActivity is the Cross-seed tab of Activity.
function viewCrossSeedActivity() {
  setLoading($('#act'));
  let scope = '';
  let scopeAt = 0;
  const load = async () => {
    let r;
    try { r = await api('GET', '/crossseeds/activity'); } catch (e) { return; }
    if (activityTab !== 'cross-seed' || state.view !== 'activity') return;
    if (Date.now() - scopeAt > 30000) { // the client is asked
      scopeAt = Date.now();
      api('GET', '/crossseeds/scope').then((s) => { scope = csScope(s); }, () => { scope = `<p class="warn-text">${esc(t('{name} unreachable', { name: clientName() }))}</p>`; }).then(() => draw(r));
    }
    draw(r);
  };
  const draw = (r) => paint($('#act'), csActivity(r, scope));
  state.refresh = load;
  load();
}

function csScope(s) {
  const line = (label, yes, no) => (yes || no ? `<div>${esc(label)} ${esc(t('{yes} concerned, {no} not concerned', { yes, no }))}</div>` : '');
  return line(t('Films:'), s.movies, s.otherMovies) + line(t('Episodes:'), s.episodes, s.otherEpisodes)
    + (s.otherMovies || s.otherEpisodes ? `<div class="muted">${esc(t('Not concerned: not downloaded by Cinearr, or no longer seeding.'))}</div>` : '');
}

function csActivity(r, scope) {
  const running = r.running ? `<span class="spinner"></span> ${esc(t('Search in progress'))}${r.waiting ? ' · ' + esc(plural(r.waiting, '{n} waiting', '{n} waiting')) : ''}` : esc(t('No search in progress'));
  const title = (x) => {
    const there = x.movie ? state.movies.some((m) => m.tmdbId === x.movie) : state.series.some((s) => s.tmdbId === x.series);
    const text = esc([x.title, csEpisode(x)].filter(Boolean).join(' · '));
    return there ? `<a href="#/${x.movie ? 'movie/' + x.movie : 'series/' + x.series}">${text}</a>` : text;
  };
  return `<div class="card cs-top"><div>${running}</div>${scope}</div>
    ${r.reports.length ? `<div class="card cs-reports"><table><thead><tr><th>${esc(t('Date'))}</th><th>${esc(t('Title'))}</th><th>${esc(t('Origin'))}</th><th>${esc(t('Result'))}</th></tr></thead>
      <tbody>${r.reports.map((x) => `<tr><td class="muted" style="width:140px">${date(x.date)}</td><td>${title(x)}</td><td class="muted">${esc(CS_KIND()[x.kind] || x.kind)}</td><td>${csResults(x)}</td></tr>`).join('')}</tbody></table></div>` :
    `<div class="empty">${ICON.activity}<h2>${esc(t('No search yet'))}</h2><p>${esc(t('The result of each search appears here, tracker by tracker.'))}</p></div>`}`;
}

Object.assign(actions, {
  'cs-toggle': async () => {
    readCrossSeed();
    await drawCrossSeed();
  },
  'cs-private': () => {
    $$('#cs-more [data-cs-indexer]').forEach((e) => { if (e.dataset.private === '1') e.checked = true; });
    drawCSWarning();
  },
  'cs-tick': () => drawCSWarning(),
  'cs-search': async (el) => {
    const q = el.dataset.series ? `series=${el.dataset.series}&season=${el.dataset.season || 0}` : `movie=${el.dataset.movie}`;
    el.disabled = true;
    try {
      const r = await api('POST', '/crossseeds/search?' + q);
      const key = el.dataset.series ? 'series-' + el.dataset.series : 'movie-' + el.dataset.movie;
      csAsked[key] = r.at;
      toast(t('Search started: the cross-seeds appear here once their data are checked.'), 'ok');
      loadCrossSeeds(key, el.dataset.series ? 'series=' + el.dataset.series : q, true);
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
