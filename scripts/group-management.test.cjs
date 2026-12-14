const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const root = path.join(__dirname, '..');
const script = fs.readFileSync(path.join(root, 'web/static/js/group-management.js'), 'utf8');
const template = fs.readFileSync(path.join(root, 'web/templates/groups.html'), 'utf8');
// Optional DOM tests: npm install --prefix /tmp/omega-js-test jsdom@26
// NODE_PATH=/tmp/omega-js-test/node_modules node --test scripts/group-management.test.cjs
let JSDOM;
try { ({JSDOM} = require('jsdom')); } catch (_) { /* static fallback test remains available */ }
const domTest = JSDOM ? test : test.skip;
const tick = () => new Promise(resolve => setTimeout(resolve, 0));
function markup(name = 'گروه اول') {
  return `<select data-participants-exam-select><option selected value="42" data-group-name="${name}">${name} — ۲ نفر</option></select>
  <h2>اعضای <span data-group-current-name>${name}</span></h2><p data-group-current-name>${name}</p>
  <ul data-group-person-groups><li>${name}</li><li>دیگر</li></ul>
  <div data-group-management><div data-group-management-tabs hidden><button type="button" data-group-tab="rename" aria-expanded="false" aria-controls="group-panel-rename">تغییر نام گروه</button><button type="button" data-group-tab="delete" aria-expanded="false" aria-controls="group-panel-delete">حذف گروه</button></div>
  <details name="group-management" data-group-action="rename"><summary>تغییر نام گروه</summary><div data-group-action-content><form data-group-rename action="/app/participants/groups/rename" method="post"><input type="hidden" name="_csrf" value="csrf"><input type="hidden" name="group" value="42"><input id="rename-group" name="name" value="${name}" required><button type="submit">ذخیره</button></form></div></details>
  <details name="group-management" data-group-action="delete"><summary>حذف گروه</summary><div data-group-action-content><form action="/app/participants/groups/delete" method="post"><input name="_csrf" value="csrf"><input name="group" value="42"><input name="exams_version" value="9,"><input type="checkbox" name="confirm" required><button type="submit">تأیید حذف</button></form></div></details>
  <p data-group-management-status></p><a data-group-management-reload hidden></a></div>`;
}
function setup({ fetchEnabled = true } = {}) {
  const dom = new JSDOM(`<!doctype html>${markup()}`, {url:'https://example.test/app/participants?group=42&q=test&sort=newest&page=2',runScripts:'outside-only'});
  const {window:w} = dom, requests = [];
  if (fetchEnabled) w.fetch = (url, options) => new Promise((resolve,reject) => requests.push({url,options,resolve,reject}));
  w.confirm = () => true;
  w.eval(script);
  return {w,d:w.document,requests,close:()=>w.close()};
}
function ok(name = 'نام جدید') { return {ok:true,redirected:true,url:'https://example.test/app/participants?group=42&ok=saved',text:async()=>markup(name)}; }
function submit(w,d) { return d.querySelector('[data-group-rename]').dispatchEvent(new w.Event('submit',{bubbles:true,cancelable:true})); }

test('native disclosure, secure delete and form fallbacks are in the template', () => {
  assert.match(template, /<details name="group-management" data-group-action="rename">/);
  assert.match(template, /<details name="group-management" data-group-action="delete">/);
  assert.match(template, /data-group-management-tabs hidden/);
  assert.match(template, /name="exams_version" value="\{\{\$d.ExamsVersion\}\}"/);
  assert.match(template, /name="confirm" required/);
  assert.match(template, /آزمونی متصل نیست/);
});

domTest('only one section opens and unsaved name is protected on switching', () => {
  const {w,d,close}=setup(); const rename=d.querySelector('[data-group-tab="rename"]'),remove=d.querySelector('[data-group-tab="delete"]');
  assert.equal(d.querySelector('[data-group-management-tabs]').hidden,false);
  assert.equal(d.querySelector('#group-panel-rename').hidden,true);assert.equal(d.querySelector('#group-panel-delete').hidden,true);
  rename.click();assert.equal(rename.getAttribute('aria-expanded'),'true');assert.equal(d.querySelector('#group-panel-rename').hidden,false);
  const input=d.querySelector('#rename-group');input.value='نام ویرایش‌شده';w.confirm=()=>false;remove.click();
  assert.equal(d.querySelector('#group-panel-rename').hidden,false);assert.equal(d.querySelector('#group-panel-delete').hidden,true);assert.equal(input.value,'نام ویرایش‌شده');
  w.confirm=()=>true;remove.click();assert.equal(d.querySelector('#group-panel-rename').hidden,true);assert.equal(d.querySelector('#group-panel-delete').hidden,false);assert.equal(input.value,'نام ویرایش‌شده');
  remove.click();assert.equal(d.querySelector('#group-panel-delete').hidden,true);assert.equal(remove.getAttribute('aria-expanded'),'false');
  rename.click();assert.equal(input.value,'نام ویرایش‌شده');close();
});

domTest('rename posts CSRF and context, then updates group labels without replacing member controls', async () => {
  const {w,d,requests,close}=setup();d.querySelector('[data-group-tab="rename"]').click();d.querySelector('#rename-group').value='نام جدید';
  const oldList=d.querySelector('[data-group-person-groups]');assert.equal(submit(w,d),false);assert.equal(requests.length,1);
  assert.equal(requests[0].options.body.get('_csrf'),'csrf');assert.equal(requests[0].options.body.get('group'),'42');assert.equal(requests[0].options.body.get('return_page'),'2');
  assert.equal(d.querySelector('[data-group-tab="delete"]').disabled,true);requests[0].resolve(ok());await tick();
  assert.equal(d.querySelector('#rename-group').value,'نام جدید');assert.equal(d.querySelector('#rename-group').defaultValue,'نام جدید');
  assert.equal(d.querySelectorAll('[data-group-current-name]')[0].textContent,'نام جدید');assert.equal(d.querySelector('option').textContent,'نام جدید — ۲ نفر');assert.equal(d.querySelector('option').dataset.renameVersion,'1');
  assert.equal(d.querySelector('[data-group-person-groups]'),oldList);assert.equal(oldList.firstElementChild.textContent,'نام جدید');assert.match(d.querySelector('[data-group-management-status]').textContent,/ذخیره شد/);close();
});

domTest('server validation error preserves input and allows correction', async () => {
  const {w,d,requests,close}=setup();d.querySelector('[data-group-tab="rename"]').click();d.querySelector('#rename-group').value='bad';submit(w,d);
  requests[0].resolve({ok:true,redirected:true,url:'https://example.test/app/participants?group=42&err=invalid',text:async()=>''});await tick();
  assert.equal(d.querySelector('#rename-group').value,'bad');assert.match(d.querySelector('[data-group-management-status]').textContent,/invalid/);assert.equal(d.querySelector('[data-group-rename] button').disabled,false);close();
});

domTest('network interruption never asserts failure or resubmits an uncertain rename', async () => {
  const {w,d,requests,close}=setup();d.querySelector('[data-group-tab="rename"]').click();d.querySelector('#rename-group').value='another';submit(w,d);requests[0].reject(new Error('offline'));await tick();
  assert.match(d.querySelector('[data-group-management-status]').textContent,/مشخص نیست/);assert.equal(d.querySelector('[data-group-management-reload]').hidden,false);assert.equal(d.querySelector('[data-group-rename] button').disabled,true);submit(w,d);assert.equal(requests.length,1);close();
});

domTest('without fetch original POST forms stay usable', () => {
  const {w,d,requests,close}=setup({fetchEnabled:false});d.querySelector('[data-group-tab="rename"]').click();assert.equal(submit(w,d),true);assert.equal(requests.length,0);
  d.querySelector('[data-group-tab="delete"]').click();const f=d.querySelector('#group-panel-delete form');assert.equal(f.querySelector('[name="confirm"]').required,true);assert.equal(f.getAttribute('method'),'post');close();
});
