'use strict';
/* A film or an episode sent to a television of the network: the list of the
   televisions, and the bar that controls the playback. Nothing is shown
   while the option of Settings › Player is off. */

const castOn = () => !!state.status?.castOn;

// castButton opens the list; attrs name the film or the episode.
function castButton(act, attrs = '', small = false) {
  if (!castOn()) return '';
  const label = t('Send to a television');
  return small ? `<button class="ghost" data-act="${act}" ${attrs} title="${esc(label)}" aria-label="${esc(label)}">${ICON.tv}</button>`
    : `<button data-act="${act}" ${attrs}>${ICON.tv}${esc(label)}</button>`;
}

// castModal lists the televisions and sends to the one chosen. path is that of
// the film or the episode, query its own parameters, pick the list of
// subtitles of the page.
function castModal({ path, query = '', title, subs, embedded, pick }) {
  subs = subs || [];
  const prefs = (state.settings?.subtitles?.languages || []).map((l) => l.toLowerCase());
  const chosen = document.getElementById(pick)?.value;
  let def = 'none';
  if (chosen !== undefined) { if (/^\d+$/.test(chosen)) def = chosen; } else {
    for (const l of prefs) {
      const i = subs.findIndex((x) => (x.language || '').toLowerCase() === l);
      if (i >= 0) { def = String(i); break; }
    }
  }
  const label = (x) => [langName(x.language), x.hi ? t('HI') : '', x.forced ? t('forced') : '', subSource(x)].filter(Boolean).join(' · ');
  const option = (value, text) => `<option value="${value}" ${value === def ? 'selected' : ''}>${esc(text)}</option>`;
  const m = modal({ title: t('Send to a television'), body: `<p class="muted" style="margin-top:0">${esc(title)}</p>
    ${subs.length ? `<div class="field"><label for="cast-sub">${esc(t('Subtitles'))}</label><select id="cast-sub">${option('none', t('No subtitles'))}${subs.map((x, i) => option(String(i), label(x))).join('')}</select></div>` : ''}
    ${(embedded || []).length ? `<p class="hint">${esc(t('The subtitles inside the video are chosen on the television.'))}</p>` : ''}
    <div id="cast-list" aria-live="polite"></div>` });
  const box = $('#cast-list', m.el);
  const send = async (d) => {
    const sub = $('#cast-sub', m.el)?.value || 'none';
    box.innerHTML = `<div class="loading"><span class="spinner"></span>${esc(t('Sending to {name}…', { name: d.name }))}</div>`;
    try {
      await api('POST', `${path}/cast?${query ? query + '&' : ''}device=${encodeURIComponent(d.id)}&sub=${encodeURIComponent(sub)}`);
      m.close();
      refreshStatus();
    } catch (e) { again(e.message); }
  };
  const again = (error) => {
    box.innerHTML = `<p class="bad-text">${esc(error)}</p><button data-again>${ICON.refresh}${esc(t('Search again'))}</button>`;
    $('[data-again]', box).onclick = search;
  };
  const search = async () => {
    box.innerHTML = `<div class="loading"><span class="spinner"></span>${esc(t('Searching for televisions…'))}</div>`;
    let list;
    try { list = await api('GET', '/cast/devices'); } catch (e) { again(e.message); return; }
    if (!list.length) { again(t('No television found. Check that it is turned on and connected to the same network as Cinearr.')); return; }
    const about = (d) => [d.model, d.model.includes(d.kind) ? '' : d.kind].filter(Boolean).join(' · ');
    box.innerHTML = `<div class="list">${list.map((d, i) => `<button class="cast-device" data-i="${i}">${ICON.tv}<span class="grow"><b>${esc(d.name)}</b><span class="muted">${esc(about(d))}</span></span></button>`).join('')}</div>
      <button class="ghost small" data-again>${ICON.refresh}${esc(t('Search again'))}</button>`;
    $('[data-again]', box).onclick = search;
    $$('.cast-device', box).forEach((b) => { b.onclick = () => send(list[+b.dataset.i]); });
  };
  search();
}

/* --------------------------------------------------------------- the bar */
let castShown = ''; // the playback that the bar was made for
let castAt = null; // its last status, and when it came
let castHeld = 0; // a slider was just moved: its value is kept meanwhile

const clock = (s) => {
  s = Math.max(0, Math.floor(s));
  const h = Math.floor(s / 3600), rest = `${pad2(Math.floor(s / 60) % 60)}:${pad2(s % 60)}`;
  return h ? `${h}:${rest}` : rest;
};

async function castOrder(action, value = 0) {
  try { await api('POST', '/cast', { action, value }); } catch (e) { fail(e); }
  refreshStatus();
}

// drawCast shows the status of the playback; it is made once, then its values
// change: a slider being moved must stay under the pointer.
function drawCast() {
  const bar = $('#cast-bar');
  const c = state.status?.cast;
  document.body.classList.toggle('casting', !!c);
  if (!c) { castShown = ''; castAt = null; bar.innerHTML = ''; return; }
  const page = c.movie ? `#/movie/${c.movie}` : `#/series/${c.series}`;
  const key = [c.title, c.device, !!c.error, c.volume >= 0, c.duration > 0].join('\n');
  if (key !== castShown) {
    castShown = key;
    bar.innerHTML = `${ICON.tv}<div class="cast-title"><a href="${page}">${esc(c.title)}</a><span class="muted" id="cast-state"></span></div>
      ${c.error ? `<span class="bad-text grow">${esc(c.error)}</span><button class="ghost" data-act="cast-stop" title="${esc(t('Close'))}" aria-label="${esc(t('Close'))}">${ICON.x}</button>` : `
      <button class="primary" id="cast-toggle" data-act="cast-toggle"></button>
      <span class="mono" id="cast-pos"></span>
      ${c.duration > 0 ? `<input type="range" id="cast-seek" class="grow" min="0" step="1" aria-label="${esc(t('Position'))}"><span class="mono" id="cast-end"></span>` : '<span class="grow"></span>'}
      ${c.volume >= 0 ? `<label class="cast-volume" title="${esc(t('Volume'))}">${ICON.volume}<input type="range" id="cast-volume" min="0" max="100" step="1" aria-label="${esc(t('Volume'))}"></label>` : ''}
      <button data-act="cast-stop">${ICON.stop}${esc(t('Stop'))}</button>`}`;
    const slider = (id, action, shown) => {
      const el = $(id);
      if (!el) return;
      el.oninput = () => { castHeld = Date.now() + 60000; shown(+el.value); };
      el.onchange = () => { castHeld = Date.now() + 4000; castOrder(action, +el.value); };
    };
    slider('#cast-seek', 'seek', (v) => { $('#cast-pos').textContent = clock(v); });
    slider('#cast-volume', 'volume', () => {});
  }
  castAt = { ...c, seen: Date.now() };
  $('#cast-state').textContent = c.error ? c.device : `${c.device}${c.state === 'loading' ? ' · ' + t('Loading…') : c.state === 'paused' ? ' · ' + t('Paused') : ''}`;
  if (c.error) return;
  const playing = c.state !== 'paused';
  const toggle = $('#cast-toggle');
  toggle.disabled = c.state === 'loading';
  toggle.innerHTML = c.state === 'loading' ? '<span class="spinner"></span>' : playing ? ICON.pause : ICON.play;
  toggle.dataset.order = playing ? 'pause' : 'resume';
  toggle.title = playing ? t('Pause') : t('Resume');
  toggle.setAttribute('aria-label', toggle.title);
  moveCast();
}

// moveCast shows the time that passes between two statuses.
function moveCast() {
  if (!castAt || castAt.error || !$('#cast-pos') || Date.now() < castHeld) return;
  const gone = castAt.state === 'playing' ? (Date.now() - castAt.seen) / 1000 : 0;
  const at = castAt.duration > 0 ? Math.min(castAt.position + gone, castAt.duration) : castAt.position + gone;
  $('#cast-pos').textContent = clock(at);
  const seek = $('#cast-seek');
  if (seek) { seek.max = Math.floor(castAt.duration); seek.value = Math.floor(at); $('#cast-end').textContent = clock(castAt.duration); }
  const volume = $('#cast-volume');
  if (volume) volume.value = castAt.volume;
}
setInterval(moveCast, 1000);

Object.assign(actions, {
  'cast-toggle': (el) => castOrder(el.dataset.order),
  'cast-stop': () => castOrder('stop'),
});
