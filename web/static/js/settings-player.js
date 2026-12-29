'use strict';
/* Settings › Player (also a step of the setup). */

let plEdit = null; // player settings being edited
let playersInfo = null;
let playersTimer = null;

function readPlayerForm(p) {
  const el = $('#m-path');
  if (el) p.path = el.value.trim();
  const auto = $('#pl-watched');
  if (auto) { if (auto.checked) delete p.noAutoWatched; else p.noAutoWatched = true; } // absent by default, as the server gives it
  return p;
}

async function drawPlayers() {
  const box = $('#player-box');
  if (!box) { clearTimeout(playersTimer); return; }
  readPlayerForm(plEdit);
  try {
    playersInfo = await api('GET', '/players?' + (plEdit.bundled ? 'bundled=1&' : '') + 'kind=' + encodeURIComponent(plEdit.kind || '') + '&path=' + encodeURIComponent(plEdit.path || ''));
  } catch (e) { box.innerHTML = `<p class="bad-text">${esc(e.message)}</p>`; return; }
  if (!$('#player-box')) return;
  const r = playersInfo;
  const kind = plEdit.kind || (plEdit.path ? 'custom' : '');
  const auto = !kind && r.active ? r.players.find((p) => p.path === r.active.path) : null;
  const card = (p) => {
    const sel = kind === p.id || (auto && auto.id === p.id);
    const ins = p.install || {};
    let status = p.path ? `<span class="tag g">${esc(t('Installed'))}</span>` : `<span class="tag">${esc(t('Not installed'))}</span>`;
    if (sel && !kind && p.id !== 'cinearr') status += ` <span class="tag q">${esc(cap(t('chosen automatically')))}</span>`;
    let action = '';
    if (ins.running) {
      const pc = ins.total > 0 ? Math.floor(ins.done * 100 / ins.total) : 0;
      action = `<div class="muted" style="font-size:12.5px">${esc(t(ins.step || ''))}${ins.total > 0 ? ' · ' + esc(t('{p} % of {size}', { p: pc, size: size(ins.total) })) : ''}</div><div class="progress" style="margin-top:6px"><i style="width:${pc}%"></i></div>`;
    } else if (!p.path && p.canInstall) {
      action = `<button class="${sel ? 'primary' : ''} small" data-act="player-install" data-id="${esc(p.id)}">${ICON.downloads}${esc(t('Install {name}', { name: p.name }))}</button>`;
    } else if (!p.path && p.hint) {
      action = `<div class="muted mono" style="font-size:12px">${esc(p.hint)}</div>`;
    }
    if (ins.error && !ins.running) action += `<div class="bad-text" style="font-size:12.5px;margin-top:6px">${esc(ins.error)}</div>`;
    return `<div class="pcard ${sel ? 'active' : ''}" data-act="player-pick" data-id="${esc(p.id)}" role="radio" aria-checked="${!!sel}" tabindex="0">
      <div class="row"><b>${esc(p.name)}</b><span class="spacer"></span>${status}</div>
      <div class="muted pdesc">${esc(t(p.desc))}</div>
      ${p.path ? `<div class="mono ppath" title="${esc(p.path)}">${esc(p.path)}</div>` : ''}${action}</div>`;
  };
  const custom = kind === 'custom';
  const installing = r.players.find((p) => p.install && p.install.running);
  box.innerHTML = `<div class="pcards" role="radiogroup" aria-label="${esc(t('Player'))}">${r.players.map(card).join('')}
    <div class="pcard ${custom ? 'active' : ''}" data-act="player-pick" data-id="custom" role="radio" aria-checked="${custom}" tabindex="0">
      <div class="row"><b>${esc(t('Other player'))}</b><span class="spacer"></span>${custom && r.customFound ? `<span class="tag g">${esc(t('Found'))}</span>` : ''}</div>
      <div class="muted pdesc">${esc(t('Choose any program; it receives the path of the film.'))}</div>
      ${custom ? `<div class="row" style="margin-top:8px"><input id="m-path" value="${esc(plEdit.path || '')}" placeholder="${esc(t('Path of the program'))}"><button data-act="pick-file" data-target="m-path" aria-label="${esc(t('Browse'))}">${ICON.folder}</button></div>` : ''}</div></div>
    ${r.bundledProblem ? `<div class="callout">${esc(r.bundledProblem.why)}${r.bundledProblem.command ? ` <code>${esc(r.bundledProblem.command)}</code>` : ''}</div>` : ''}
    <div id="player-res" style="margin-top:10px">${installing ? `<span class="muted"><span class="spinner"></span> ${esc(t('Installing {name}…', { name: installing.name }))}</span>` :
      custom && !plEdit.path ? '' : // the field to fill in says it
      r.error ? `<span class="${kind ? 'bad-text' : 'warn-text'}">${esc(r.error)}</span>` : `<span class="ok-text">✓ ${esc(t('Films will open with {path}', { path: r.active.path }))}</span>`}</div>`;
  clearTimeout(playersTimer);
  if (installing) playersTimer = setTimeout(drawPlayers, 700);
}

async function installPlayer(id) {
  try {
    await api('POST', `/players/${encodeURIComponent(id)}/install`);
    plEdit.kind = id;
    if (state.settings?.player) state.settings.player.kind = id; // the server chooses it once installed
    drawPlayers();
    const wait = async () => {
      const r = await api('GET', '/players').catch(() => null);
      const p = r && r.players.find((x) => x.id === id);
      if (!p) return;
      if (p.install.running) { setTimeout(wait, 1000); return; }
      if (p.install.error) toast(p.install.error, 'bad');
      else { toast(t('{name} is installed', { name: p.name }), 'ok'); refreshStatus(); }
    };
    setTimeout(wait, 1000);
  } catch (e) { fail(e); }
}

// playerTab: the player and its options, on the computer of the user only, and
// the televisions.
function playerTab(s) {
  const cast = `<div class="card"><h2>${esc(t('Television'))}</h2>${check(s, 'player.cast', t('Send to a television'),
    t('Adds a button that plays the films and episodes on a television, a Chromecast or a player of your network (DLNA). Cinearr must stay open during the film. Nothing is sent on the network while this option is off.'))}</div>`;
  if (!canPlay()) return cast;
  return `<div class="card"><h2>${esc(t('Player'))}</h2><p class="card-sub">${esc(t('The software that opens your films. If it is not installed, Cinearr can download it for you.'))}</p>
    <div id="player-box"></div>
    <div class="grid2" style="margin-top:14px">${field(s, 'player.audioLang', t('Preferred audio languages'), esc(t('Comma-separated codes (eng,en,fre,fr). Applies to VLC and mpv; for MPC-HC, set this in its own options.')))}
    ${field(s, 'player.extraArgs', t('Extra player options'), esc(state.status?.playerFamily === 'cinearr' ? t('Added to the command line (advanced). Not used by the Cinearr player.') : t('Added to the command line (advanced).')))}</div>
    ${check(s, 'player.fullscreen', t('Open in full screen'))}${check(s, 'player.resume', t('Resume where I stopped'))}
    ${checkRow('pl-watched', t('Mark the films and episodes as watched automatically'), !s.player.noAutoWatched, t('With the Cinearr player or on a television, once 90 % of the duration is reached. The mark changes nothing else: no file is deleted, no download is stopped.'))}</div>${cast}`;
}

Object.assign(actions, {
  'player-pick': (el, e) => {
    if (e.target.closest('button, input')) return;
    readPlayerForm(plEdit);
    plEdit.kind = el.dataset.id;
    // the Cinearr player is the automatic choice where it is installed: kept
    // as such, an older version falls back on a player it knows
    if (plEdit.kind === 'cinearr') {
      plEdit.kind = ''; plEdit.path = '';
      if (!el.classList.contains('active')) plEdit.bundled = true; // macOS and Linux (store.PlayerSettings)
    }
    drawPlayers();
  },
  'player-install': (el) => installPlayer(el.dataset.id),
  'pick-file': async (el) => { const p = await pick(false, t('Choose the player')); if (p) { $('#' + el.dataset.target).value = p; drawPlayers(); } },
});
