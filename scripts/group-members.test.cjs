const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const root = path.join(__dirname, '..');
const script = fs.readFileSync(path.join(root, 'web/static/js/group-members.js'), 'utf8');
const template = fs.readFileSync(path.join(root, 'web/templates/groups.html'), 'utf8');

// Optional DOM integration tests: npm install --prefix /tmp/omega-js-test jsdom@26
// NODE_PATH=/tmp/omega-js-test/node_modules node --test scripts/group-members.test.cjs
let JSDOM;
try { ({ JSDOM } = require('jsdom')); } catch (_) { /* structural tests remain dependency-free */ }
const domTest = JSDOM ? test : test.skip;
const tick = () => new Promise(resolve => setTimeout(resolve, 0));
const pause = ms => new Promise(resolve => setTimeout(resolve, ms));
const response = (html, url = 'https://example.test/app/participants?group=42&sort=name', redirected = false) => ({ok:true, redirected, url, text: async () => html});
function table(names = ['Ali', 'Sara'], query = '', sort = 'name') {
  return `<form data-group-filters action="/app/participants"><input name="group" value="42"><input name="q" value="${query}"><select name="sort"><option ${sort === 'name' ? 'selected' : ''} value="name">name</option><option ${sort === 'newest' ? 'selected' : ''} value="newest">newest</option></select><button data-group-filter-submit>اعمال</button><a data-group-clear href="/app/participants?group=42" hidden>clear</a></form>
  <p data-group-live-status></p><a data-group-reload hidden></a><div data-group-results tabindex="-1">
  <div class="group-list-summary"><span>${names.join(',')}</span></div>
  <form id="group-bulk-select" action="/app/participants/groups/people/bulk" method="post"><input name="_csrf" value="csrf"><input name="group" value="42"></form>
  <label data-group-select-all-wrap hidden><input type="checkbox" data-group-select-all></label>
  <button form="group-bulk-select" name="operation" value="remove">حذف انتخاب‌شده‌ها</button><span data-group-selected-count></span>
  ${names.map((name, i) => `<input type="checkbox" form="group-bulk-select" name="person" value="${i + 1}" data-group-select-person><span>${name}</span>`).join('')}
  <nav class="group-pagination"><a href="/app/participants?group=42&sort=${sort}&page=2">next</a></nav></div>
  <dialog data-group-remove-dialog><p data-group-dialog-status></p><ul data-group-dialog-names></ul><button data-group-dialog-confirm disabled>confirm</button><button data-group-dialog-cancel>cancel</button><a data-group-dialog-reload hidden></a></dialog>`;
}
function review() {
  return `<form class="group-bulk-form"><input name="_csrf" value="csrf"><input name="operation" value="remove"><input name="stage" value="commit"><input name="group" value="42"><div class="group-bulk-person"><input name="person" value="1"><input name="old_name_1" value="Ali"><input name="old_mobile_1" value="09120000000"><input name="groups_version_1" value="42,"><strong>Ali</strong></div></form>`;
}
function setup() {
  const dom = new JSDOM(`<!doctype html>${table()}`, {url:'https://example.test/app/participants?group=42&sort=name', runScripts:'outside-only'});
  const { window: w } = dom;
  const requests = [];
  w.fetch = (url, options = {}) => new Promise((resolve, reject) => requests.push({ url:String(url), options, resolve, reject }));
  w.confirm = () => true;
  w.HTMLDialogElement.prototype.showModal = function () { this.setAttribute('open', ''); };
  w.HTMLDialogElement.prototype.close = function () { this.removeAttribute('open'); this.dispatchEvent(new w.Event('close')); };
  w.eval(script);
  return { w, d:w.document, requests, close:() => dom.window.close() };
}

test('fallback form, confirmation and styled selection stay in the template', () => {
  assert.match(template, /data-group-filter-submit>اعمال<\/button>/);
  assert.match(template, /method="get" action="\/app\/participants" class="group-list-filters"/);
  assert.match(template, /form="group-bulk-select" name="person"/);
  assert.match(template, /data-group-select-all-wrap hidden/);
  assert.match(template, /group-remove-button[^>]*>حذف انتخاب‌شده‌ها<\/button>/);
  assert.match(template, /<dialog[^>]+data-group-remove-dialog/);
});

domTest('debounced search discards stale requests and resets selection; sort and pages use fetch', async () => {
  const {w,d,requests,close} = setup();
  assert.equal(d.querySelector('[data-group-filter-submit]').hidden, true);
  const selectAll = d.querySelector('[data-group-select-all]');
  selectAll.checked=true; selectAll.dispatchEvent(new w.Event('change',{bubbles:true}));
  assert.equal(d.querySelectorAll('[data-group-select-person]:checked').length,2);
  const search=d.querySelector('[name="q"]'); search.value='A'; search.dispatchEvent(new w.Event('input',{bubbles:true}));
  assert.equal(d.querySelectorAll('[data-group-select-person]:checked').length,0);
  assert.equal(requests.length,0); await pause(380); assert.equal(requests.length,1);
  search.value='Al'; search.dispatchEvent(new w.Event('input',{bubbles:true}));
  requests[0].resolve(response(table(['STALE'], 'A'))); await tick();
  assert.equal(d.querySelector('[data-group-results]').textContent.includes('STALE'),false);
  await pause(380); assert.equal(requests.length,2); assert.match(requests[1].url,/q=Al/);
  requests[1].resolve(response(table(['Alice'], 'Al'))); await tick();
  assert.match(d.querySelector('[data-group-results]').textContent,/Alice/); assert.equal(d.querySelector('[data-group-results]').inert,false);
  assert.equal(search, d.querySelector('[name="q"]')); assert.match(w.location.search,/q=Al/);
  const sort=d.querySelector('[name="sort"]');sort.value='newest';sort.dispatchEvent(new w.Event('change',{bubbles:true}));assert.equal(requests.length,3);assert.match(requests[2].url,/sort=newest/);
  requests[2].resolve(response(table(['Bob'], 'Al','newest')));await tick();
  d.querySelector('.group-pagination a').dispatchEvent(new w.MouseEvent('click',{bubbles:true,button:0,cancelable:true}));assert.equal(requests.length,4);assert.match(requests[3].url,/page=2/);
  requests[3].resolve(response(table(['Carol'], 'Al','newest')));await tick();assert.match(d.querySelector('[data-group-results]').textContent,/Carol/);close();
});

domTest('failed search leaves old rows inert and exposes full-page fallback', async () => {
  const {w,d,requests,close}=setup(); const sort=d.querySelector('[name="sort"]');sort.value='newest';sort.dispatchEvent(new w.Event('change',{bubbles:true}));
  requests[0].reject(new Error('offline'));await tick();assert.equal(d.querySelector('[data-group-results]').inert,true);assert.equal(d.querySelector('[data-group-reload]').hidden,false);assert.match(d.querySelector('[data-group-live-status]').textContent,/ناموفق/);close();
});

domTest('bulk removal reviews names, then commits only after confirmation', async () => {
  const {w,d,requests,close}=setup(); const selected=d.querySelector('[data-group-select-person]');selected.checked=true;selected.dispatchEvent(new w.Event('change',{bubbles:true}));
  const form=d.querySelector('#group-bulk-select'),button=d.querySelector('[value="remove"]');
  form.dispatchEvent(new w.SubmitEvent('submit',{bubbles:true,cancelable:true,submitter:button}));
  assert.equal(requests.length,1);assert.equal(requests[0].options.body.get('operation'),'remove');assert.equal(requests[0].options.body.get('stage'),null);
  requests[0].resolve(response(review(),'https://example.test/app/participants/groups/people/bulk'));await tick();
  assert.match(d.querySelector('[data-group-dialog-names]').textContent,/Ali/);assert.equal(d.querySelector('[data-group-dialog-confirm]').disabled,false);
  d.querySelector('[data-group-dialog-confirm]').click();assert.equal(requests.length,2);assert.equal(requests[1].options.body.get('stage'),'commit');assert.equal(requests[1].options.body.get('confirm'),'on');assert.equal(requests[1].options.body.get('old_name_1'),'Ali');
  requests[1].resolve(response(table(['Sara']),'https://example.test/app/participants?group=42&sort=name&ok=done',true));await tick();
  assert.equal(d.querySelector('[data-group-remove-dialog]').open,false);assert.match(d.querySelector('[data-group-live-status]').textContent,/حذف شدند/);assert.equal(d.querySelector('[data-group-results]').textContent.includes('Ali'),false);close();
});

domTest('cancelling review does not send a commit; uncertain commit requires a reload', async () => {
  const {w,d,requests,close}=setup(); const form=d.querySelector('#group-bulk-select'),button=d.querySelector('[value="remove"]');d.querySelector('[data-group-select-person]').checked=true;
  const submit=()=>form.dispatchEvent(new w.SubmitEvent('submit',{bubbles:true,cancelable:true,submitter:button}));
  submit();d.querySelector('[data-group-dialog-cancel]').click();assert.equal(requests.length,1);
  submit();requests[1].resolve(response(review(),'https://example.test/app/participants/groups/people/bulk'));await tick();d.querySelector('[data-group-dialog-confirm]').click();requests[2].reject(new Error('connection lost'));await tick();
  assert.match(d.querySelector('[data-group-dialog-status]').textContent,/مشخص نیست/);assert.equal(d.querySelector('[data-group-dialog-confirm]').disabled,true);assert.equal(d.querySelector('[data-group-dialog-reload]').hidden,false);assert.equal(d.querySelector('[data-group-reload]').hidden,false);close();
});

domTest('unsaved edits can block live filtering without losing the edit', async () => {
  const {w,d,requests,close}=setup();
  const detail=d.createElement('div');detail.className='group-person-edit';detail.innerHTML='<input value="old">';d.querySelector('[data-group-results]').append(detail);
  const edit=detail.querySelector('input');edit.value='new';w.confirm=()=>false;
  const search=d.querySelector('[name="q"]');search.value='Ali';search.dispatchEvent(new w.Event('input',{bubbles:true}));await pause(400);
  assert.equal(requests.length,0);assert.equal(search.value,'');assert.equal(edit.value,'new');close();
});

domTest('server rejection is shown without a success message or second deletion', async () => {
  const {w,d,requests,close}=setup();d.querySelector('[data-group-select-person]').checked=true;
  d.querySelector('#group-bulk-select').dispatchEvent(new w.SubmitEvent('submit',{bubbles:true,cancelable:true,submitter:d.querySelector('[value="remove"]')}));
  requests[0].resolve(response(review(),'https://example.test/app/participants/groups/people/bulk'));await tick();
  d.querySelector('[data-group-dialog-confirm]').click();requests[1].resolve(response(table(),'https://example.test/app/participants?group=42&err=conflict',true));await tick();
  assert.match(d.querySelector('[data-group-dialog-status]').textContent,/conflict/);assert.equal(d.querySelector('[data-group-dialog-confirm]').disabled,true);assert.equal(requests.length,2);assert.equal(d.querySelector('[data-group-results]').textContent.includes('Ali'),true);close();
});

domTest('without native dialog the original server review remains the fallback', () => {
  const dom = new JSDOM(`<!doctype html>${table()}`, {url:'https://example.test/app/participants?group=42', runScripts:'outside-only'});
  const {window:w}=dom;let called=false;w.fetch=()=>{called=true};w.eval(script);
  const form=w.document.querySelector('#group-bulk-select'),button=w.document.querySelector('[value="remove"]');w.document.querySelector('[data-group-select-person]').checked=true;
  const event=new w.SubmitEvent('submit',{bubbles:true,cancelable:true,submitter:button});assert.equal(form.dispatchEvent(event),true);assert.equal(called,false);w.close();
});

domTest('browser history restores the filters and closes a pending review', async () => {
  const {w,d,requests,close}=setup();
  d.querySelector('[data-group-select-person]').checked=true;
  d.querySelector('#group-bulk-select').dispatchEvent(new w.SubmitEvent('submit',{bubbles:true,cancelable:true,submitter:d.querySelector('[value="remove"]')}));
  assert.equal(d.querySelector('[data-group-remove-dialog]').open,true);
  w.history.pushState(null,'','/app/participants?group=42&q=Sara&sort=newest&page=2');w.dispatchEvent(new w.PopStateEvent('popstate'));
  assert.equal(d.querySelector('[data-group-remove-dialog]').open,false);assert.equal(requests.length,2);assert.match(requests[1].url,/page=2/);
  requests[1].resolve(response(table(['Sara'],'Sara','newest')));await tick();
  assert.equal(d.querySelector('[name="q"]').value,'Sara');assert.equal(d.querySelector('[name="sort"]').value,'newest');assert.match(d.querySelector('[data-group-results]').textContent,/Sara/);close();
});

domTest('an older search response cannot overwrite a locally renamed group', async () => {
  const {w,d,requests,close} = setup();
  const groupSelect=d.createElement('select');groupSelect.setAttribute('data-participants-exam-select','');groupSelect.innerHTML='<option value="42" selected data-group-name="نام قبلی">نام قبلی — ۲ نفر</option>';d.body.append(groupSelect);
  const option=groupSelect.selectedOptions[0];
  const sort=d.querySelector('[name="sort"]');sort.value='newest';sort.dispatchEvent(new w.Event('change',{bubbles:true}));
  option.dataset.groupName='نام جدید';option.dataset.renameVersion='1';option.textContent='نام جدید — ۲ نفر';
  const oldSelect='<select data-participants-exam-select><option value="42" selected data-group-name="نام قبلی">نام قبلی — ۳ نفر</option></select>';
  const incoming=table(['Sara'],'','newest').replace('<div class="group-list-summary">','<ul data-group-person-groups><li>نام قبلی</li></ul><div class="group-list-summary">');
  requests[0].resolve(response(oldSelect+incoming));await tick();
  assert.equal(option.textContent,'نام جدید — ۳ نفر');assert.equal(d.querySelector('[data-group-person-groups] li').textContent,'نام جدید');close();
});
