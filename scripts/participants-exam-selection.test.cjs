const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');

const root = path.join(__dirname, '..');
const script = fs.readFileSync(path.join(root, 'web/static/js/participants.js'), 'utf8');
const template = fs.readFileSync(path.join(root, 'web/templates/participants.html'), 'utf8');

function setup({ disabled = false, requestSubmit = true } = {}) {
  let submitted = 0;
  let change;
  const button = { hidden: false };
  const classes = new Set();
  const select = {
    disabled,
    addEventListener(type, listener) {
      if (type === 'change') change = listener;
    },
  };
  const form = {
    querySelector: () => button,
    classList: { add: (value) => classes.add(value) },
    submit: () => submitted++,
  };
  if (requestSubmit) form.requestSubmit = () => submitted++;
  const document = {
    querySelector(selector) {
      if (selector === '[data-participants-exam-form]') return form;
      if (selector === '[data-participants-exam-select]') return select;
      return null;
    },
    querySelectorAll: () => [],
  };
  vm.runInNewContext(script, { document });
  return { button, classes, change, submitted: () => submitted };
}

test('changing the selected exam submits once and hides the fallback button', () => {
  const ui = setup();
  assert.equal(ui.submitted(), 0);
  assert.equal(ui.button.hidden, true);
  assert.equal(ui.classes.has('is-auto-submit'), true);
  ui.change();
  assert.equal(ui.submitted(), 1);
});

test('older browsers can submit without requestSubmit', () => {
  const ui = setup({ requestSubmit: false });
  ui.change();
  assert.equal(ui.submitted(), 1);
});

test('disabled exam selector is not enhanced', () => {
  const ui = setup({ disabled: true });
  assert.equal(ui.button.hidden, false);
  assert.equal(ui.change, undefined);
  assert.equal(ui.submitted(), 0);
});

test('exam search, selection and page links remain available without JavaScript', () => {
  assert.match(template, /<details class="exam-picker"/);
  assert.match(template, /class="group-list-filters exam-picker-filters"/);
  assert.match(template, /name="exam_q"/);
  assert.match(template, /href="\{\{\.URL\}\}" aria-label="انتخاب آزمون \{\{\.Title\}\}">انتخاب آزمون/);
  assert.match(template, /صفحه‌های آزمون‌ها/);
});
