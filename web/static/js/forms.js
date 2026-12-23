'use strict';
/* Fields of the forms: those bound to a path of the settings (field, check,
   select, read back by readBinds) and the plain ones (inputRow, checkRow). */

const list = (s) => String(s || '').split(',').map((x) => x.trim()).filter(Boolean);
const fieldId = (path) => 'f-' + path.replace(/\./g, '-');

function getPath(obj, path) { return path.split('.').reduce((o, k) => (o == null ? undefined : o[k]), obj); }
function setPath(obj, path, v) {
  const keys = path.split('.');
  const last = keys.pop();
  const o = keys.reduce((x, k) => (x[k] = x[k] || {}), obj);
  o[last] = v;
}

// field renders an input bound to a settings path (read back by readBinds).
function field(obj, path, label, hint = '', type = 'text', extra = '') {
  let v = getPath(obj, path);
  if (type === 'list' || type === 'lower-list') v = (v || []).join(', ');
  const inputType = type === 'number' ? 'number' : type === 'password' ? 'password' : 'text';
  return `<div class="field"><label for="${fieldId(path)}">${esc(label)}</label><div class="row"><input id="${fieldId(path)}" type="${inputType}" data-bind="${esc(path)}" data-kind="${type}" value="${esc(v ?? '')}" autocomplete="off">${extra}</div>${hint ? `<div class="hint">${hint}</div>` : ''}</div>`;
}
function check(obj, path, label, hint = '') {
  return `<label class="check"><input type="checkbox" id="${fieldId(path)}" data-bind="${esc(path)}" data-kind="bool" ${getPath(obj, path) ? 'checked' : ''}>${esc(label)}</label>${hint ? `<div class="hint check-hint muted">${esc(hint)}</div>` : ''}`;
}
function select(obj, path, label, options, kind = 'text', hint = '') {
  const v = String(getPath(obj, path) ?? '');
  return `<div class="field"><label for="${fieldId(path)}">${esc(label)}</label><select id="${fieldId(path)}" data-bind="${esc(path)}" data-kind="${kind}">
    ${options.map(([k, l]) => `<option value="${esc(k)}" ${v === String(k) ? 'selected' : ''}>${esc(l)}</option>`).join('')}</select>${hint ? `<div class="hint">${esc(hint)}</div>` : ''}</div>`;
}
function readBinds(obj, root = document) {
  $$('[data-bind]', root).forEach((el) => {
    const k = el.dataset.kind;
    let v = el.value;
    if (k === 'bool') v = el.checked;
    else if (k === 'number') v = +el.value || 0;
    else if (k === 'list') v = list(el.value);
    else if (k === 'lower-list') v = list(el.value).map((x) => x.toLowerCase());
    else if (k !== 'password') v = el.value.trim();
    setPath(obj, el.dataset.bind, v);
  });
}

function inputRow(id, label, value, hint = '', type = 'text', extra = '') {
  return `<div class="field"><label for="${id}">${esc(label)}</label><div class="row"><input id="${id}" type="${type}" value="${esc(value ?? '')}" autocomplete="off">${extra}</div>${hint ? `<div class="hint">${hint}</div>` : ''}</div>`;
}
function checkRow(id, label, on, hint = '') {
  return `<label class="check"><input type="checkbox" id="${id}" ${on ? 'checked' : ''}>${esc(label)}</label>${hint ? `<div class="hint check-hint muted">${esc(hint)}</div>` : ''}`;
}
