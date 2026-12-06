/* Settings › Recycle bin: what the recycle bins of the films and series
   folders hold (the files removed from the library or replaced by a
   better release), and their deletion for good before the delay. The
   content comes from /api/recycle; the items are deleted by their id. */

let recycleData = null; // the last listing
const recycleSel = new Set(); // ids of the ticked items

// recycleTab is the content of the tab.
function recycleTab(s) {
  return `<div class="card"><h2>${esc(t('Recycle bin'))}</h2>
      <div class="grid2">${field(s, 'recycleDays', t('Recycle bin (days)'), esc(t('Files removed from the library or replaced by a better release are kept this many days in the hidden folder “.cinearr-recycle” of the films or series folder. 0 = deleted at once.')), 'number')}</div></div>
    <div class="card"><div id="recycle-box"><div class="loading"><span class="spinner"></span></div></div></div>`;
}

const recycleDay = (d) => { const x = new Date(d + 'T00:00:00'); return isNaN(x) ? d : x.toLocaleDateString(LOCALES[LANG], { dateStyle: 'medium' }); };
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
    box.innerHTML = `<h2>${esc(t('Content'))}</h2><p class="muted" style="margin:0">${esc(b.days > 0 ? t('The recycle bin is empty.') : t('The recycle bin is disabled: the files removed from the library are deleted at once.'))}</p>`;
    return;
  }
  const kind = (k) => k === 'series' ? t('Series') : t('Films');
  box.innerHTML = `<div class="row wrap" style="margin-bottom:10px"><h2 style="margin:0">${esc(t('Content'))}</h2>
      <span class="muted" id="recycle-total">${esc(plural(b.items.length, '1 item', '{n} items'))} · ${esc(size(b.size))}</span><div class="spacer"></div>
      <button class="small danger" data-act="recycle-delete" id="recycle-delete"></button>
      <button class="small danger" data-act="recycle-empty">${ICON.trash}${esc(t('Empty the recycle bin'))}</button></div>
    <table><thead><tr><th style="width:28px"><input type="checkbox" data-act="recycle-all" id="recycle-all" aria-label="${esc(t('Select all'))}"></th>
      <th>${esc(t('Name'))}</th><th>${esc(t('Size'))}</th><th>${esc(t('Date'))}</th></tr></thead><tbody>
    ${b.items.map((it) => `<tr><td><input type="checkbox" data-act="recycle-check" data-id="${esc(it.id)}" ${recycleSel.has(it.id) ? 'checked' : ''} aria-label="${esc(it.name)}"></td>
      <td class="rel-title">${esc(it.name)}<div class="muted">${esc([kind(it.kind), it.folder, it.others ? plural(it.others, '+ 1 associated file', '+ {n} associated files') : ''].filter(Boolean).join(' · '))}</div></td>
      <td class="nowrap">${esc(size(it.size))}</td><td class="nowrap muted">${esc(recycleDay(it.day))}</td></tr>`).join('')}</tbody></table>`;
  recycleButtons();
}

// recycleButtons shows the selection on its button and on the box that
// ticks every item.
function recycleButtons() {
  const sel = recycleSelected();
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
    ? plural(n, 'The item of the recycle bin will be deleted for good, freeing {size}. It cannot be recovered.', 'The {n} items of the recycle bin will be deleted for good, freeing {size}. They cannot be recovered.')
    : plural(n, 'The selected item will be deleted for good, freeing {size}. It cannot be recovered.', 'The {n} selected items will be deleted for good, freeing {size}. They cannot be recovered.');
  if (!await confirmBox(all ? t('Empty the recycle bin') : t('Delete the selection'), esc(text.replace('{size}', freed)), t('Delete for good'))) return;
  try {
    const res = await api('POST', '/recycle/delete', all ? { all: true } : { ids: items.map((it) => it.id) });
    recycleData = res;
    toast(plural(res.deleted || 0, '1 item deleted, {size} freed', '{n} items deleted, {size} freed').replace('{size}', size(res.freed || 0)), 'ok');
    renderRecycle();
  } catch (e) { fail(e); drawRecycle(); }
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
  'recycle-delete': () => { const sel = recycleSelected(); if (sel.length) recycleRemove(sel, false); },
  'recycle-empty': () => { if (recycleData?.items.length) recycleRemove(recycleData.items, true); },
});
