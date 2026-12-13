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
