const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');

const code = fs.readFileSync(path.join(__dirname, '../web/static/js/group-preview.js'), 'utf8');

test('warns before expiration and shows progress while submitting', () => {
  let now = 1000;
  let tick;
  let submit;
  const el = { dataset: { groupDraftSeconds: '125' }, textContent: '' };
  const busy = { hidden: true };
  const form = { addEventListener: (event, fn) => { if (event === 'submit') submit = fn; } };
  const document = { querySelector(selector) {
    if (selector === '[data-group-draft-seconds]') return el;
    if (selector === '[data-group-preview-form]') return form;
    if (selector === '[data-group-preview-busy]') return busy;
    return null;
  } };
  const window = { setInterval: (fn) => { tick = fn; } };
  vm.runInNewContext(code, { document, window, Date: { now: () => now } });
  assert.match(el.textContent, /۳|3/);
  submit();
  assert.equal(busy.hidden, false);
  now += 70000;
  tick();
  assert.match(el.textContent, /کمتر از یک دقیقه/);
  now += 60000;
  tick();
  assert.match(el.textContent, /زمان پیش‌نمایش تمام شد/);
});

test('does nothing when no preview is present', () => {
  vm.runInNewContext(code, { document: { querySelector: () => null } });
});

test('filter hides only reviewed valid rows without changing input values', () => {
  let change;
  const filter = { checked: false, addEventListener: (event, fn) => { if (event === 'change') change = fn; } };
  const wrap = { hidden: true };
  const valid = { hidden: false, dataset: { groupError: 'false' }, input: { value: 'unsaved edit' } };
  const invalid = { hidden: false, dataset: { groupError: 'true' } };
  const document = { querySelector(selector) {
    if (selector === '[data-group-filter-errors]') return filter;
    if (selector === '[data-group-filter-wrap]') return wrap;
    return null;
  }, querySelectorAll: () => [valid, invalid] };
  vm.runInNewContext(code, { document });
  assert.equal(wrap.hidden, false);
  filter.checked = true; change();
  assert.equal(valid.hidden, true); assert.equal(invalid.hidden, false);
  assert.equal(valid.input.value, 'unsaved edit');
  filter.checked = false; change(); assert.equal(valid.hidden, false);
});
