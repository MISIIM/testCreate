const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const root = path.join(__dirname, '..');
const read = file => fs.readFileSync(path.join(root, 'web', file), 'utf8');
const nav = read('static/js/participants-navigation.js');
const scripts = ['participants.js','group-members.js','group-management.js','roster-list.js'].map(f=>read('static/js/'+f));
let JSDOM;
try { ({JSDOM}=require('jsdom')); } catch (_) {}
const domTest = JSDOM ? test : test.skip;
const tick=()=>new Promise(resolve=>setTimeout(resolve,0));
function page(kind, row='Alice', csrf='csrf1') {
  const isGroup=kind==='group';
  return `<!doctype html><html><head><title>${kind} title</title></head><body><main id="main"><div class="participants-page"><nav class="participants-nav"><a href="/app/participants" ${isGroup?'aria-current="page"':''}>گروه‌ها</a><a href="/app/participants/exams" ${!isGroup?'aria-current="page"':''}>اتصال‌ها</a></nav>
  ${isGroup?`<form method="get" action="/app/participants" data-participants-exam-form><select name="group" data-participants-exam-select><option value="42" selected>Group</option><option value="43">Other</option></select><button type="submit">select</button></form><form method="post" id="edit"><input name="_csrf" type="hidden" value="${csrf}"><input name="name" value="old"><input type="file" name="file"></form><form data-group-filters action="/app/participants"><input name="group" value="42"><input name="q"><select name="sort"><option value="name">name</option></select><button data-group-filter-submit>filter</button><a data-group-clear hidden></a></form><p data-group-live-status></p><a data-group-reload hidden></a><div data-group-results><div class="group-list-summary"><span>${row}</span></div><div data-participant-row>${row}</div></div>`:`<form data-roster-filters action="/app/participants/exams"><input name="exam" value="7"><input name="q"><select name="sort"><option value="name">name</option></select><button data-roster-apply>apply</button><a data-roster-clear hidden></a></form><p data-roster-status></p><a data-roster-reload hidden></a><div data-roster-results data-roster-exam="7" data-roster-url="/app/participants/exams?exam=7&sort=name"><div data-roster-summary>${row}</div><div data-participant-row>${row}</div></div>`}
  </div></main></body></html>`;
}
function setup() {
  const dom=new JSDOM(page('group'),{url:'https://example.test/app/participants?group=42&sort=name&page=2',runScripts:'outside-only'});
  const w=dom.window, requests=[];Object.defineProperty(w.HTMLElement.prototype,'inert',{configurable:true,writable:true,value:false});
  w.fetch=(url,options)=>new Promise((resolve,reject)=>requests.push({url:String(url),options,resolve,reject}));
  w.scrollTo=(x,y)=>{Object.defineProperty(w,'scrollX',{value:x,configurable:true});Object.defineProperty(w,'scrollY',{value:y,configurable:true})};
  w.requestAnimationFrame=fn=>{fn();return 1};w.confirm=()=>false;
  w.eval(nav);for(const script of scripts)w.eval(script);
  const click = selector => w.document.querySelector(selector).dispatchEvent(new w.MouseEvent('click',{button:0,bubbles:true,cancelable:true}));
  return {w,d:w.document,requests,click,close:()=>w.close()};
}
const response=html=>({ok:true,redirected:false,text:async()=>html});

test('both pages retain ordinary links and include the same lifecycle modules',()=>{
  for(const name of ['groups.html','participants.html']) {
    const t=read('templates/'+name);assert.match(t,/<nav class="participants-nav"/);assert.match(t,/href="\/app\/participants\/exams"/);
    for(const script of ['participants-navigation.js','participants.js','group-members.js','group-management.js','roster-list.js'])assert.ok(t.includes(script));
  }
});

domTest('switching refreshes the target, reinitializes controls, retains context and restores unchanged scroll',async()=>{
  const {w,d,requests,click,close}=setup();w.scrollTo(0,320);
  assert.equal(d.querySelector('[data-group-filter-submit]').hidden,true);
  click('a[href="/app/participants/exams"]');assert.equal(requests.length,1);assert.equal(requests[0].options.cache,'no-store');assert.equal(d.querySelector('.participants-page').inert,true);
  requests[0].resolve(response(page('exam','Exam Alice','csrf2')));await tick();
  assert.equal(w.location.pathname,'/app/participants/exams');assert.equal(d.querySelector('[data-roster-apply]').hidden,true);assert.match(d.querySelector('[data-roster-results]').textContent,/Exam Alice/);assert.equal(d.querySelector('.participants-page').inert,false);
  w.scrollTo(0,210);click('a[href="/app/participants"]');assert.match(requests[1].url,/group=42/);assert.match(requests[1].url,/page=2/);
  requests[1].resolve(response(page('group','Alice','fresh-csrf')));await tick();
  assert.equal(w.scrollY,320);assert.equal(d.querySelector('[name="_csrf"]').value,'fresh-csrf');assert.equal(d.querySelector('[data-group-filter-submit]').hidden,true);
  click('a[href="/app/participants/exams"]');requests[2].resolve(response(page('exam','Updated Exam')));await tick();assert.equal(w.scrollY,0);assert.match(d.querySelector('[data-roster-results]').textContent,/Updated Exam/);close();
});

domTest('unsaved data and pending mutations are not silently lost',()=>{
  const {d,w,requests,click,close}=setup();const input=d.querySelector('#edit [name="name"]');input.value='new';click('a[href="/app/participants/exams"]');assert.equal(requests.length,0);assert.equal(input.value,'new');
  input.value='old';d.querySelector('.participants-page').dataset.navMutation='pending';click('a[href="/app/participants/exams"]');assert.equal(requests.length,0);assert.match(d.querySelector('[role="status"]').textContent,/ابتدا/);close();
});

domTest('network errors keep the original view and offer a full-page fallback',async()=>{
  const {d,requests,click,close}=setup();click('a[href="/app/participants/exams"]');requests[0].reject(new Error('offline'));await tick();
  assert.equal(d.querySelector('.participants-page').inert,false);assert.match(d.querySelector('#edit').textContent,/^/);const link=d.querySelector('.participants-navigation-status a');assert.equal(link.pathname,'/app/participants/exams');close();
});

domTest('back navigation swaps views and stale responses cannot overwrite the current tab',async()=>{
  const {w,d,requests,click,close}=setup();click('a[href="/app/participants/exams"]');requests[0].resolve(response(page('exam','First')));await tick();
  w.history.pushState(null,'','/app/participants?group=42&sort=name&page=2');w.dispatchEvent(new w.PopStateEvent('popstate'));
  assert.equal(requests.length,2);requests[1].resolve(response(page('group','Back')));await tick();assert.match(d.querySelector('[data-group-results]').textContent,/Back/);assert.equal(w.location.pathname,'/app/participants');
  click('a[href="/app/participants/exams"]');const stale=requests[2];w.history.pushState(null,'','/app/participants?group=42');w.dispatchEvent(new w.PopStateEvent('popstate'));stale.resolve(response(page('exam','STALE')));await tick();assert.doesNotMatch(d.querySelector('.participants-page').textContent,/STALE/);close();
});

domTest('modified clicks and browsers without inert keep ordinary links',()=>{
  const {w,d,requests,close}=setup();const e=new w.MouseEvent('click',{bubbles:true,cancelable:true,button:0,ctrlKey:true});assert.equal(d.querySelector('a[href="/app/participants/exams"]').dispatchEvent(e),true);assert.equal(requests.length,0);close();
  const dom=new JSDOM(page('group'),{url:'https://example.test/app/participants',runScripts:'outside-only'});dom.window.fetch=()=>{throw new Error('unexpected')};dom.window.eval(nav);assert.equal(dom.window.OmegaParticipantsTabs,undefined);dom.window.close();
});


domTest('redirects and unexpected responses never replace the authenticated page',async()=>{
  for (const responseValue of [
    {ok:true,redirected:true,url:'https://example.test/login',text:async()=>page('exam')},
    {ok:true,redirected:false,url:'https://other.test/app/participants/exams',text:async()=>page('exam')},
    {ok:true,redirected:false,url:'https://example.test/app/participants/exams',text:async()=>page('group')}
  ]) {
    const {d,requests,click,close}=setup();click('a[href="/app/participants/exams"]');requests[0].resolve(responseValue);await tick();
    assert.ok(d.querySelector('#edit'));assert.ok(d.querySelector('.participants-navigation-status a'));close();
  }
});

domTest('repeated tab mounts remove old window listeners and initialize uploads once',async()=>{
  const {w,d,requests,click,close}=setup();
  const upload=read('static/js/uploads.js');w.eval(upload);
  for(let i=0;i<3;i++){
    click('a[href="/app/participants/exams"]');requests.at(-1).resolve(response(page('exam')));await tick();
    click('a[href="/app/participants"]');requests.at(-1).resolve(response(page('group').replace('<form method="post" id="edit">','<form method="post" id="edit" enctype="multipart/form-data"><button type="submit">Upload</button>')));await tick();
    const form=d.querySelector('#edit');assert.equal(form.querySelectorAll('.upload-progress').length,1);
    w.OmegaMountUploads(d.querySelector('.participants-page'));assert.equal(form.querySelectorAll('.upload-progress').length,1);
  }
  const before=requests.length;w.history.pushState(null,'','/app/participants?group=42&sort=name&page=3');w.dispatchEvent(new w.PopStateEvent('popstate'));assert.equal(requests.length,before+1);close();
});
