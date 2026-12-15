'use strict';

const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const { JSDOM } = require('jsdom');
const root = path.join(__dirname, '..');
const panel = fs.readFileSync(path.join(root, 'web/static/js/panel.js'), 'utf8');
const template = fs.readFileSync(path.join(root, 'web/templates/members.html'), 'utf8');
const css = fs.readFileSync(path.join(root, 'web/static/css/panel.css'), 'utf8');
const tick = () => new Promise(resolve => setTimeout(resolve, 0));
const row = (number) => `<div class="p-invite"><div class="p-invite-row">
  <input data-invite-copy-source readonly value="https://example.test/join/secret${number}" aria-label="لینک دعوت برای 0912345678${number}" aria-describedby="invite-copy-help">
  <button type="button" class="p-btn sm" data-invite-copy aria-label="کپی لینک دعوت برای 0912345678${number}" hidden>کپی</button>
  </div><p role="status" aria-live="polite" aria-atomic="true" data-invite-copy-status></p></div>`;
function setup(clipboard, mount = true) {
  const dom = new JSDOM(`<!doctype html><p id="invite-copy-help">برای کپی دستی، لینک دعوت را انتخاب و کپی کنید.</p>${row(1)}${row(2)}`, {
    url: 'https://example.test/app/members', runScripts: 'outside-only', pretendToBeVisual: true
  });
  const w = dom.window;
  if (clipboard !== undefined) Object.defineProperty(w.navigator, 'clipboard', { configurable: true, value: clipboard });
  if (mount) w.eval(panel);
  const rows = [...w.document.querySelectorAll('.p-invite')];
  const button = n => rows[n].querySelector('[data-invite-copy]');
  const status = n => rows[n].querySelector('[data-invite-copy-status]');
  const input = n => rows[n].querySelector('[data-invite-copy-source]');
  return { w, rows, button, status, input, close: () => w.close() };
}

test('the template offers manual copying without JavaScript and keeps live regions mounted', () => {
  assert.match(template, /id="invite-copy-help"[^>]*>[^<]*کپی دستی/);
  assert.match(template, /readonly value="\{\{\.Link\}\}"[^>]*aria-label="لینک دعوت برای \{\{\.Mobile\}\}"[^>]*data-invite-copy-source/);
  assert.match(template, /aria-label="کپی لینک دعوت برای \{\{\.Mobile\}\}" data-invite-copy hidden>کپی<\/button>/);
  assert.match(template, /role="status" aria-live="polite" aria-atomic="true" data-invite-copy-status/);
  assert.match(css, /\.p-invite-row \.p-btn\[hidden\]\s*\{\s*display:\s*none/);
  const page = setup(undefined, false);
  assert.equal(page.button(0).hidden, true);
  assert.equal(page.input(0).readOnly, true);
  assert.equal(page.input(0).value, 'https://example.test/join/secret1');
  page.input(0).focus(); page.input(0).select();
  assert.equal(page.input(0).selectionEnd, page.input(0).value.length);
  page.close();
});

test('copy succeeds only after its promise resolves, independently for each invitation', async () => {
  const calls = [];
  const page = setup({ writeText: value => new Promise((resolve, reject) => calls.push({ value, resolve, reject })) });
  const { w, button, status, input } = page;
  assert.equal(button(0).hidden, false); assert.equal(button(1).hidden, false);
  button(0).focus(); button(0).click(); button(0).click();
  assert.equal(calls.length, 1); assert.equal(calls[0].value, input(0).value);
  assert.equal(w.document.activeElement, button(0));
  assert.equal(button(0).getAttribute('aria-disabled'), 'true');
  assert.match(status(0).textContent, /در حال کپی/);
  assert.equal(status(1).textContent, '');
  button(1).click(); assert.equal(calls.length, 2);
  assert.equal(calls[1].value, input(1).value);
  calls[1].reject(new Error('denied')); await tick();
  assert.match(status(1).textContent, /ممکن نشد.*دستی/);
  assert.match(status(0).textContent, /در حال کپی/);
  calls[0].resolve(); await tick();
  assert.equal(status(0).textContent, 'لینک دعوت کپی شد.');
  assert.equal(button(0).hasAttribute('aria-disabled'), false);
  assert.equal(button(0).textContent, 'کپی');
  assert.doesNotMatch(status(0).textContent + status(1).textContent, /secret/);
  button(0).click(); assert.equal(calls.length, 3);
  calls[2].reject(new Error('denied later')); await tick();
  assert.match(status(0).textContent, /ممکن نشد.*دستی/);
  assert.equal(button(0).hasAttribute('aria-disabled'), false);
  page.close();
});

test('missing clipboard, missing writeText, synchronous errors and invalid results offer manual copying', () => {
  for (const clipboard of [undefined, {}, { writeText() { throw new Error('denied'); } }, { writeText() {} }]) {
    const page = setup(clipboard);
    page.button(0).focus(); page.button(0).click();
    assert.match(page.status(0).textContent, /ممکن نشد.*دستی/);
    assert.equal(page.button(0).hasAttribute('aria-disabled'), false);
    assert.equal(page.w.document.activeElement, page.button(0));
    assert.equal(page.input(0).readOnly, true);
    page.close();
  }
});

test('other panel confirmation and submit protection stay functional', async () => {
  const page = setup(); const { w } = page;
  w.document.body.insertAdjacentHTML('beforeend', '<form data-confirm="Confirm?"><button type="submit">Send</button></form>');
  const form = w.document.querySelector('form'); const button = form.querySelector('button');
  w.confirm = () => false;
  let event = new w.Event('submit', { bubbles: true, cancelable: true }); form.dispatchEvent(event);
  await tick(); assert.equal(event.defaultPrevented, true); assert.equal(button.disabled, false);
  w.confirm = () => true;
  event = new w.Event('submit', { bubbles: true, cancelable: true }); form.dispatchEvent(event);
  await tick(); assert.equal(event.defaultPrevented, false); assert.equal(button.disabled, true);
  page.close();
});
