const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const root = path.join(__dirname, '..');
const template = fs.readFileSync(path.join(root, 'web/templates/participants.html'), 'utf8');
const script = fs.readFileSync(path.join(root, 'web/static/js/participants.js'), 'utf8');
let JSDOM;
try { ({JSDOM} = require('jsdom')); } catch (_) { /* static coverage without optional jsdom */ }

test('connection, confirmation and sync forms work without JavaScript', () => {
  assert.match(template, /data-exam-group-search-wrap hidden/);
  assert.match(template, /name="action" value="attach"/);
  assert.match(template, /<details class="exam-group-detach">/);
  assert.match(template, /name="action" value="detach"/);
  assert.match(template, /name="confirm_detach" required/);
  assert.match(template, /name="force" required/);
  assert.match(template, /name="_csrf" value="\{\{\$\.CSRF\}\}"/);
  assert.match(template, /data-roster-differs/);
});

(JSDOM ? test : test.skip)('group search finds Persian and Arabic variants without affecting connection forms', () => {
  const dom = new JSDOM(`<div data-exam-group-search-wrap hidden><input data-exam-group-search><p data-exam-group-search-status></p></div><p data-exam-group-no-results hidden></p>
    <div data-exam-group-row><strong data-exam-group-name>کلاس ۱۲</strong><form><input name="action" value="attach"></form></div>
    <div data-exam-group-row><strong data-exam-group-name>گروه الف</strong><form><input name="action" value="detach"></form></div>`, {runScripts:'outside-only'});
  const w=dom.window,d=w.document;w.eval(script);
  const search=d.querySelector('[data-exam-group-search]'),rows=d.querySelectorAll('[data-exam-group-row]');
  assert.equal(d.querySelector('[data-exam-group-search-wrap]').hidden,false);
  search.value='كلاس 12';search.dispatchEvent(new w.Event('input'));
  assert.equal(rows[0].hidden,false);assert.equal(rows[1].hidden,true);
  assert.equal(d.querySelector('[data-exam-group-search-status]').textContent,'۱ گروه پیدا شد.');
  search.value='missing';search.dispatchEvent(new w.Event('input'));
  assert.equal(d.querySelector('[data-exam-group-no-results]').hidden,false);
  search.value='';search.dispatchEvent(new w.Event('input'));
  assert.equal(rows[0].hidden,false);assert.equal(rows[1].hidden,false);
  assert.equal(d.querySelector('[name="action"]').value,'attach');w.close();
});
