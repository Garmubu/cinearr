/* Settings › Recycle bin: what the recycle bins of the films and series
   folders hold (the files removed from the library or replaced by a
   better release), their return to the library, and their deletion for good
   before the delay. The content comes from /api/recycle; the items are
   restored and deleted by their id. */

let recycleData = null; // the last listing
const recycleSel = new Set(); // ids of the ticked items

// recycleTab is the content of the tab.
function recycleTab(s) {
  return `<div class="card"><h2>${esc(t('Recycle bin'))}</h2>
      <div class="grid2">${field(s, 'recycleDays', t('Recycle bin (days)'), esc(t('Number of days files removed from the library or replaced by a better release are kept in the hidden “.cinearr-recycle” folder of the film or series folder. 0 = delete immediately.')), 'number')}</div></div>
    <div class="card"><div id="recycle-box"><div class="loading"><span class="spinner"></span></div></div></div>`;
}

const recycleSelected = () => (recycleData?.items || []).filter((it) => recycleSel.has(it.id));

async function drawRecycle() {
  const box = $('#recycle-box');
  if (!box) return;
  try { recycleData = await api('GET', '/recycle'); } catch (e) { box.innerHTML = `<p class="bad-text">${esc(e.message)}</p>`; return; }
  renderRecycle();
}

function renderRecycle() {
  const box = $('#recycle-box');
  if (!box || !recycleData) return;
  const b = recycleData;
  const ids = new Set(b.items.map((it) => it.id));
  [...recycleSel].forEach((id) => { if (!ids.has(id)) recycleSel.delete(id); });
  if (!b.items.length) {
    box.innerHTML = `<h2>${esc(t('Content'))}</h2><p class="muted" style="margin:0">${esc(b.days > 0 ? t('The recycle bin is empty.') : t('The recycle bin is disabled: files removed from the library are deleted immediately.'))}</p>`;
    return;
  }
  const kind = (k) => k === 'series' ? t('Series') : t('Films');
  box.innerHTML = `<div class="row wrap" style="margin-bottom:10px"><h2 style="margin:0">${esc(t('Content'))}</h2>
      <span class="muted" id="recycle-total">${esc(plural(b.items.length, '1 item', '{n} items'))} · ${esc(size(b.size))}</span><div class="spacer"></div>
      <button class="small" data-act="recycle-restore" id="recycle-restore">${ICON.undo}${esc(t('Restore'))}</button>
      <button class="small danger" data-act="recycle-delete" id="recycle-delete"></button>
      <button class="small danger" data-act="recycle-empty">${ICON.trash}${esc(t('Empty the recycle bin'))}</button></div>
    <table><thead><tr><th style="width:28px"><input type="checkbox" data-act="recycle-all" id="recycle-all" aria-label="${esc(t('Select all'))}"></th>
      <th>${esc(t('Name'))}</th><th>${esc(t('Size'))}</th><th>${esc(t('Date'))}</th></tr></thead><tbody>
    ${b.items.map((it) => `<tr><td><input type="checkbox" data-act="recycle-check" data-id="${esc(it.id)}" ${recycleSel.has(it.id) ? 'checked' : ''} aria-label="${esc(it.name)}"></td>
      <td class="rel-title">${esc(it.name)}<div class="muted">${esc([kind(it.kind), it.folder, it.others ? plural(it.others, '+ 1 associated file', '+ {n} associated files') : ''].filter(Boolean).join(' · '))}</div></td>
      <td class="nowrap">${esc(size(it.size))}</td><td class="nowrap muted">${esc(dayDate(it.day))}</td></tr>`).join('')}</tbody></table>`;
  recycleButtons();
}

// recycleButtons shows the selection on its button and on the box that
// ticks every item.
function recycleButtons() {
  const sel = recycleSelected();
  if ($('#recycle-restore')) $('#recycle-restore').disabled = !sel.length;
  const btn = $('#recycle-delete');
  if (btn) {
    btn.disabled = !sel.length;
    btn.innerHTML = ICON.trash + esc(sel.length ? plural(sel.length, 'Delete the selection (1)', 'Delete the selection ({n})') : t('Delete the selection'));
  }
  const all = $('#recycle-all');
  if (all) {
    all.checked = sel.length > 0 && sel.length === recycleData.items.length;
    all.indeterminate = sel.length > 0 && !all.checked;
  }
}

// recycleRemove deletes items for good (all of them with all), after a
// confirmation that gives their number and the space freed.
async function recycleRemove(items, all) {
  const n = items.length;
  const freed = size(items.reduce((x, it) => x + it.size, 0));
  const text = all
    ? plural(n, 'The item in the recycle bin will be permanently deleted, freeing {size}. It cannot be recovered.', 'The {n} items in the recycle bin will be permanently deleted, freeing {size}. They cannot be recovered.')
    : plural(n, 'The selected item will be permanently deleted, freeing {size}. It cannot be recovered.', 'The {n} selected items will be permanently deleted, freeing {size}. They cannot be recovered.');
  if (!await confirmBox(all ? t('Empty the recycle bin') : t('Delete the selection'), esc(text.replace('{size}', freed)), t('Delete permanently'))) return;
  try {
    const res = await api('POST', '/recycle/delete', all ? { all: true } : { ids: items.map((it) => it.id) });
    recycleData = res;
    toast(plural(res.deleted || 0, '1 item deleted, {size} freed', '{n} items deleted, {size} freed').replace('{size}', size(res.freed || 0)), 'ok');
    renderRecycle();
  } catch (e) { fail(e); drawRecycle(); }
}

// recycleRestore puts items back in the library. The server moves nothing while
// there is something to choose: one version of a title among several, then what to
// do with the titles that have a file in the library (replace: those that the user
// agreed to replace).
async function recycleRestore(ids, replace = []) {
  const btn = $('#recycle-restore');
  if (btn) {
    btn.disabled = true;
    btn.innerHTML = '<span class="spinner"></span>' + esc(t('Restore'));
  }
  try {
    const res = await api('POST', '/recycle/restore', { ids, replace });
    if (res.same) chooseVersion(res.same, ids);
    else if (res.conflicts) confirmReplace(res.conflicts, ids, res.days);
    else {
      recycleData = res;
      recycleSel.clear();
      const done = plural(res.restored, '1 title restored', '{n} titles restored');
      if (res.failed) {
        modal({ title: res.restored ? done : t('Nothing was restored'), body: `<p>${esc(plural(res.failed.length, 'This title could not be restored:', '{n} titles could not be restored:'))}</p>
          <div class="list">${res.failed.map((f) => `<div><b>${esc(f.title)}</b><div class="bad-text">${esc(cap(f.reason))}</div></div>`).join('')}</div>` });
      } else toast(done, 'ok');
      refreshStatus();
    }
    renderRecycle();
  } catch (e) { fail(e); drawRecycle(); }
}

const versionLine = (v) => `<span class="tag q">${esc(v.quality)}</span> ${esc(size(v.size))}<div class="rel-title muted">${esc(v.name)}</div>`;

// chooseVersion asks for one version of each title of which several are selected.
function chooseVersion(same, ids) {
  const m = ask({ title: t('Several versions of the same title'), yes: t('Restore'),
    body: `<p>${esc(t('Choose the version to restore. The others stay in the recycle bin.'))}</p>
      <div class="list">${same.map((s, i) => `<div><b>${esc(s.title)}</b>${s.versions.map((v) => `<label class="check version"><input type="radio" name="same-${i}" value="${esc(v.id)}"><span>${versionLine(v)}<span class="muted">${esc(dayDate(v.day))}</span></span></label>`).join('')}</div>`).join('')}</div>`,
    run: () => {
      const kept = $$('input:checked', m.body).map((x) => x.value);
      const all = new Set(same.flatMap((s) => s.versions.map((v) => v.id)));
      m.close();
      recycleRestore(ids.filter((id) => !all.has(id) || kept.includes(id)));
    } });
  const yes = m.el.querySelector('[data-yes]');
  yes.disabled = true;
  m.body.addEventListener('change', () => { yes.disabled = $$('input:checked', m.body).length < same.length; });
}

// confirmReplace lists the titles that have a file in the library: the two versions
// change places.
function confirmReplace(conflicts, ids, days) {
  const swapped = conflicts.map((c) => c.binned.id);
  const others = ids.filter((id) => !swapped.includes(id));
  const n = conflicts.length;
  const m = modal({ title: t('Already in the library'),
    body: `<p>${esc(days > 0
      ? plural(n, 'This title has another version in the library. The two versions change places: the one of the recycle bin goes back to the library, the current one goes to the recycle bin.',
        'These {n} titles have another version in the library. The two versions change places: the one of the recycle bin goes back to the library, the current one goes to the recycle bin.')
      : plural(n, 'This title has another version in the library. The one of the recycle bin takes its place.', 'These {n} titles have another version in the library. Those of the recycle bin take their place.'))}</p>
      ${days > 0 ? '' : `<div class="callout warn">${esc(plural(n, 'The recycle bin is disabled: the current version will be permanently deleted.', 'The recycle bin is disabled: the current versions will be permanently deleted.'))}</div>`}
      <div class="list">${conflicts.map((c) => `<div class="swap"><b>${esc(c.title)}</b>
        <dl class="kv"><dt>${esc(t('In library'))}</dt><dd>${c.current.map(versionLine).join('')}${c.left ? `<div class="warn-text">${esc(t('This file also holds {episodes}, which will no longer have a file.', { episodes: c.left }))}</div>` : ''}</dd>
          <dt>${esc(t('In the recycle bin'))}</dt><dd>${versionLine(c.binned)}</dd></dl></div>`).join('')}</div>`,
    footer: `<button data-no>${esc(t('Cancel'))}</button>${others.length ? `<button data-others>${esc(t('Restore only the others'))}</button>` : ''}<button class="primary" data-yes>${esc(t('Replace and restore'))}</button>` });
  const then = (fn) => () => { m.close(); fn(); };
  m.el.querySelector('[data-no]').onclick = m.close;
  if (others.length) m.el.querySelector('[data-others]').onclick = then(() => recycleRestore(others));
  m.el.querySelector('[data-yes]').onclick = then(() => recycleRestore(ids, swapped));
}

Object.assign(actions, {
  'recycle-check': (el) => {
    if (el.checked) recycleSel.add(el.dataset.id); else recycleSel.delete(el.dataset.id);
    recycleButtons();
  },
  'recycle-all': (el) => {
    (recycleData?.items || []).forEach((it) => { if (el.checked) recycleSel.add(it.id); else recycleSel.delete(it.id); });
    $$('[data-act="recycle-check"]').forEach((c) => { c.checked = el.checked; });
    recycleButtons();
  },
  'recycle-restore': () => { const sel = recycleSelected(); if (sel.length) recycleRestore(sel.map((it) => it.id)); },
  'recycle-delete': () => { const sel = recycleSelected(); if (sel.length) recycleRemove(sel, false); },
  'recycle-empty': () => { if (recycleData?.items.length) recycleRemove(recycleData.items, true); },
});
