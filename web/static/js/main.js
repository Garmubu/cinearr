'use strict';
/* Start: delegated clicks and keys, routing, first load. Loaded last. */

document.addEventListener('click', (e) => {
  const el = e.target.closest('[data-act]');
  if (!el || !actions[el.dataset.act]) return;
  if (el.tagName !== 'INPUT') e.preventDefault();
  actions[el.dataset.act](el, e);
});

document.addEventListener('keydown', (e) => {
  if ((e.key === 'Enter' || e.key === ' ') && e.target.matches('[role="radio"][data-act]')) { e.preventDefault(); e.target.click(); }
});

window.addEventListener('hashchange', route);

(async function init() {
  try {
    state.status = await api('GET', '/status');
    state.movies = await api('GET', '/movies');
    state.series = await api('GET', '/series');
    state.settings = await api('GET', '/settings');
  } catch (e) { /* first paint without data */ }
  let lang = state.settings?.uiLanguage;
  if (!lang) { try { lang = localStorage.getItem('cinearr.lang'); } catch (e) { /* ignore */ } }
  await setLanguage(lang || 'en');
  route();
  checkCrash();
  setTimeout(updateNotice, 2000);
  setInterval(refreshStatus, 3000);
})();
console.error('trial of the checks, never merged');
