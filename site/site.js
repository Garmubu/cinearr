'use strict';
// The page works without this script. It only points the main button at the
// file of the visitor's system and, on a first visit, opens the page in the
// language of the browser. Nothing is stored nor sent.

(() => {
  const root = document.querySelector('link[hreflang="x-default"]');
  const here = document.documentElement.lang.toLowerCase();
  const inside = document.referrer.startsWith(location.origin + '/');
  // from the English page only, and never against a choice made in the menu
  if (root && here === 'en' && !inside && !location.hash) {
    const links = [...document.querySelectorAll('.lang a')];
    for (const wanted of navigator.languages || [navigator.language]) {
      const code = wanted.toLowerCase();
      const tag = (l) => l.lang.toLowerCase();
      const link = links.find((l) => tag(l) === code) || links.find((l) => tag(l) === code.split('-')[0]);
      if (!link) continue;
      if (tag(link) !== here) { location.replace(link.href); return; }
      break;
    }
  }

  const button = document.getElementById('get');
  const agent = navigator.userAgent;
  let os = '';
  if (/Windows NT/.test(agent)) os = 'windows';
  else if (/Macintosh/.test(agent) && navigator.maxTouchPoints < 2) os = 'macos'; // an iPad says Macintosh
  else if (/Linux/.test(agent) && !/Android/.test(agent)) os = 'linux';
  if (os && button.dataset[os]) {
    button.href = button.dataset[os];
    button.textContent = button.dataset[os + 'Label'];
  }
})();
