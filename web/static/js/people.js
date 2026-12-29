'use strict';
/* People tab of Discover: search by name, and page of a person (#/person/<TMDB
   id>) with their films and series, by trade. */

let peopleQuery = ''; // last search, found again when coming back from a person

// portrait is the photo of a person, or their initials.
function portrait(p, sz) {
  const initials = (p.name || '?').trim().split(/\s+/).map((w) => [...w][0]).slice(0, 2).join('').toUpperCase();
  return p.profile_path ? `<img loading="lazy" src="${esc(IMG(p.profile_path, sz))}" alt="">` : `<span>${esc(initials)}</span>`;
}

function personCard(p) {
  const known = (p.knownFor || []).join(' · ');
  return `<a class="poster person-card" href="#/person/${p.id}"><div class="img ph">${portrait(p)}</div>
    <div class="t" title="${esc(p.name)}">${esc(p.name)}</div>
    ${p.job ? `<div class="y">${esc(p.job)}</div>` : ''}${known ? `<div class="role known" title="${esc(known)}">${esc(known)}</div>` : ''}</a>`;
}

// peopleHome is the tab when nothing is searched.
function peopleHome(box) {
  disc.token++;
  if (disc.observer) disc.observer.disconnect();
  $('#disc-title').textContent = '';
  box.innerHTML = `<div class="empty">${ICON.person}<h2>${esc(t('Search for a person'))}</h2><p>${esc(t('Actors, directors, writers, composers: all their films and series.'))}</p></div>`;
}

async function viewPerson(v, id) {
  discoverKind = 'person';
  disc.token++; // the lists left behind are not loaded further
  const token = disc.token;
  if (disc.observer) disc.observer.disconnect();
  v.innerHTML = `<div class="page">${discoverHead('')}
    <div class="row" style="margin-bottom:16px"><button data-act="person-back">${ICON.back}${esc(t('Back'))}</button></div>
    <div id="person"></div></div>`;
  // a new search is made on the page of the searches
  $('#lookup').addEventListener('input', (e) => {
    clearTimeout(lookupTimer);
    peopleQuery = e.target.value;
    lookupTimer = setTimeout(() => { if (state.view === 'person') location.hash = '#/discover'; }, 350);
  });
  const box = $('#person');
  setLoading(box);
  try {
    const p = await api('GET', '/people/' + encodeURIComponent(id));
    if (token !== disc.token || !box.isConnected) return;
    const kinds = new Set(p.groups.flatMap((g) => g.items.map((x) => x.kind)));
    const chip = (kind, label) => `<span class="chip ${kind ? '' : 'active'}" data-act="person-kind" data-kind="${kind}">${esc(label)}</span>`;
    box.innerHTML = `<div class="person-head"><div class="ph">${portrait(p)}</div>
        <div><h1>${esc(p.name)}</h1>${p.job ? `<div class="muted">${esc(p.job)}</div>` : ''}
          ${kinds.size > 1 ? `<div class="chips">${chip('', t('All'))}${chip('movie', t('Films'))}${chip('tv', t('Series'))}</div>` : ''}</div></div>
      ${p.groups.map((g) => `<section class="drow" data-trade="${esc(g.key)}"><h2>${esc(g.title)} <span class="muted count">${g.items.length}</span></h2>
        <div class="posters">${g.items.map((x) => summaryCard(x)).join('')}</div></section>`).join('') ||
        `<div class="empty">${ICON.film}<h2>${esc(t('No film or series'))}</h2><p>${esc(t('TMDB lists no title for this person.'))}</p></div>`}`;
    askPosters(box, token);
  } catch (e) {
    if (token !== disc.token || !box.isConnected) return;
    box.innerHTML = `<div class="empty">${ICON.person}<h2>${esc(t('Could not display this person'))}</h2><p>${esc(e.message)}</p>
      <p><button data-act="person-retry">${esc(t('Retry'))}</button></p></div>`;
  }
}

// filterPerson shows the films, the series or both ('') of the person.
function filterPerson(kind) {
  $$('#person .drow').forEach((row) => {
    let n = 0;
    $$('.poster', row).forEach((c) => { c.hidden = !!kind && c.dataset.kind !== kind; if (!c.hidden) n++; });
    row.hidden = !n;
    $('.count', row).textContent = n;
  });
}

Object.assign(actions, {
  'person-back': () => { if (history.length > 1) history.back(); else location.hash = '#/discover'; },
  'person-retry': () => route(),
  'person-kind': (el) => { $$('.chip', el.parentElement).forEach((c) => c.classList.toggle('active', c === el)); filterPerson(el.dataset.kind); },
});
