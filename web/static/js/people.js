'use strict';
/* People tab of Discover: search by name, and page of a person (#/person/<TMDB
   id>) with their films and series, by trade. Menu of a portrait, on the pages
   of films and series. */

let peopleQuery = ''; // last search, found again when coming back from a person

// portrait is the photo of a person, or their initials.
function portrait(p, sz) {
  const initials = (p.name || '?').trim().split(/\s+/).map((w) => [...w][0]).slice(0, 2).join('').toUpperCase();
  return p.profile_path ? `<img loading="lazy" src="${esc(IMG(p.profile_path, sz))}" alt="">` : `<span>${esc(initials)}</span>`;
}

// personCard is a person of a list; the job is left out in a row of one trade.
function personCard(p, job = true) {
  const known = (p.knownFor || []).join(' · ');
  return `<a class="poster person-card" href="#/person/${p.id}"><div class="img ph">${portrait(p)}</div>
    <div class="t" title="${esc(p.name)}">${esc(p.name)}</div>
    ${job && p.job ? `<div class="y">${esc(p.job)}</div>` : ''}${known ? `<div class="role known" title="${esc(known)}">${esc(known)}</div>` : ''}</a>`;
}

async function viewPerson(v, id) {
  discoverKind = 'person';
  disc.token++; // the lists left behind are not loaded further
  const token = disc.token;
  if (disc.observer) disc.observer.disconnect();
  v.innerHTML = `<div class="page">${discoverHead('')}
    <div class="row" style="margin-bottom:16px"><button data-act="go-back">${ICON.back}${esc(t('Back'))}</button></div>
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
    posterQueue(box, () => token === disc.token)();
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

/* Menu of a portrait: outside the page, which is redrawn every few seconds. */
let personMenu = null; // while it is open: its element el, the portrait at, the id of the person, the scroll of the page
const wikiPages = new Map(); // address of the Wikipedia page of a person, '' without one

// openPersonMenu opens the menu of the person of the portrait at, near the pointer,
// or under the portrait when it is opened from the keyboard.
function openPersonMenu(at, e) {
  const id = at.dataset.id;
  const same = personMenu?.id === id;
  closePersonMenu();
  if (same) return;
  const wiki = t('View the Wikipedia page');
  const el = document.createElement('div');
  el.className = 'person-menu';
  el.setAttribute('role', 'menu');
  el.innerHTML = `<a role="menuitem" href="#/person/${esc(id)}">${ICON.person}<span>${esc(t('Discover their films and series'))}</span></a>
    <span role="menuitem" aria-disabled="true"><span class="spinner"></span><span>${esc(wiki)}</span></span>`;
  document.body.append(el);
  // whole, whatever the place of the pointer: above it when there is no room below
  const r = at.getBoundingClientRect();
  const [x, y] = e.detail ? [e.clientX, e.clientY] : [r.left, r.bottom];
  const room = 8;
  el.style.left = Math.max(room, Math.min(x, innerWidth - el.offsetWidth - room)) + 'px';
  if (y + el.offsetHeight + room <= innerHeight) el.style.top = y + 'px';
  else el.style.bottom = Math.min(innerHeight - y, innerHeight - el.offsetHeight - room) + 'px';
  personMenu = { id, el, at, top: $('#view').scrollTop };
  $('a', el).focus({ preventScroll: true });
  const key = LANG + id;
  const show = (url) => {
    wikiPages.set(key, url);
    const entry = $('[aria-disabled]', el);
    if (!url) entry.remove();
    else entry.outerHTML = `<a role="menuitem" href="${esc(url)}" target="_blank" rel="noopener">${ICON.globe}<span>${esc(wiki)}</span></a>`;
  };
  if (wikiPages.has(key)) show(wikiPages.get(key));
  else {
    api('GET', `/people/${encodeURIComponent(id)}/wikipedia`).then((page) => show(safeUrl(page.url) ? page.url : ''))
      .catch(() => { show(''); wikiPages.delete(key); }); // asked again the next time
  }
}

// closePersonMenu closes it; the keyboard goes back to the portrait, which may have
// been drawn again since.
function closePersonMenu() {
  if (!personMenu) return;
  const { el, at, id } = personMenu;
  const focus = el.contains(document.activeElement);
  personMenu = null;
  el.remove();
  if (focus) (at.isConnected ? at : $(`[data-act=person-menu][data-id="${id}"]`))?.focus({ preventScroll: true });
}

// a click elsewhere closes the menu; on a portrait, its action does it
document.addEventListener('click', (e) => {
  if (personMenu && !e.target.closest('[data-act=person-menu], .person-menu [aria-disabled]')) closePersonMenu();
});
document.addEventListener('keydown', (e) => {
  if (!personMenu) return;
  const items = $$('a', personMenu.el);
  const at = items.indexOf(document.activeElement);
  const to = { ArrowDown: at + 1, ArrowUp: at < 0 ? items.length - 1 : at - 1 + items.length, Home: 0, End: items.length - 1 }[e.key];
  if (to !== undefined) { e.preventDefault(); items[to % items.length].focus(); return; }
  if (e.key === 'Escape' || e.key === 'Tab') closePersonMenu();
});
document.addEventListener('scroll', (e) => {
  // a page drawn again keeps its place: that is no scroll of the user
  if (personMenu && !(e.target.id === 'view' && e.target.scrollTop === personMenu.top)) closePersonMenu();
}, true);
window.addEventListener('resize', closePersonMenu);
window.addEventListener('hashchange', closePersonMenu);

Object.assign(actions, {
  'person-menu': openPersonMenu,
  'go-back': () => { if (history.length > 1) history.back(); else location.hash = '#/discover'; },
  'person-retry': () => route(),
  'person-kind': (el) => { $$('.chip', el.parentElement).forEach((c) => c.classList.toggle('active', c === el)); filterPerson(el.dataset.kind); },
});
