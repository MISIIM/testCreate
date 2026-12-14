const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const script = fs.readFileSync(path.join(__dirname,'../web/static/js/results-list.js'),'utf8');
const template = fs.readFileSync(path.join(__dirname,'../web/templates/results.html'),'utf8');
let JSDOM, VirtualConsole; try {({JSDOM, VirtualConsole}=require('jsdom'));} catch (_) {}
const domTest=JSDOM?test:test.skip;
const wait=ms=>new Promise(resolve=>setTimeout(resolve,ms));
const tick=()=>wait(0);
const base='https://example.test/app/exams/7/results';
function page(label='Alice', options={}) {
  const u=new URL(base); if(options.q)u.searchParams.set('q',options.q);if(options.sort && options.sort!=='oldest')u.searchParams.set('sort',options.sort);if(options.status)u.searchParams.set('status',options.status);if(options.page>1)u.searchParams.set('page',options.page);
  const next=new URL(u);next.searchParams.set('page',String((options.page||1)+1));
  return `<div data-results-stats><span>All ${options.total||41}</span></div><div data-results-list data-results-exam="${options.exam||7}" data-results-url="${u.pathname+u.search}" tabindex="-1"><p data-results-summary>${label}</p><nav class="results-pagination"><a href="${next.pathname+next.search}">Next</a></nav></div>`;
}
function setup(url=base) {
  const html=`<form method="get" data-results-filters action="/app/exams/7/results"><input name="q"><select name="sort"><option value="oldest">oldest</option><option value="newest">newest</option><option value="name">name</option></select><select name="status"><option value="">all</option><option value="in_progress">in progress</option><option value="pending_manual">pending</option><option value="graded">graded</option><option value="submitted">submitted</option><option value="voided">voided</option></select><button data-results-apply>apply</button><a data-results-clear hidden href="/app/exams/7/results">clear</a></form><p data-results-status></p><a data-results-reload hidden></a>${page()}`;
  const dom=new JSDOM(html,{url,runScripts:'outside-only',virtualConsole:new VirtualConsole()});const w=dom.window, requests=[];
  w.fetch=(url,options)=>new Promise((resolve,reject)=>requests.push({url:String(url),options,resolve,reject}));w.eval(script);
  return {w,d:w.document,requests,close:()=>w.close()};
}
const response=html=>({ok:true,redirected:false,text:async()=>html});

test('real form and pagination links preserve server fallback, CSV stays unfiltered',()=>{
  assert.match(template,/<form method="get"[^>]*data-results-filters>/);assert.match(template,/data-results-apply>اعمال/);assert.match(template,/results\.csv/);assert.match(template,/دانلود CSV همه نتایج/);assert.match(template,/href="\{\{\$d.List.Next\}\}"/);assert.match(template,/aria-current="page"/);
});
domTest('search, status, sorting, paging and statistics update with stale responses ignored',async()=>{
  const {w,d,requests,close}=setup();assert.equal(d.querySelector('[data-results-apply]').hidden,true);
  const search=d.querySelector('[name=q]');search.value='A';search.dispatchEvent(new w.Event('input',{bubbles:true}));await wait(380);assert.equal(requests.length,1);
  search.value='Ali';search.dispatchEvent(new w.Event('input',{bubbles:true}));requests[0].resolve(response(page('STALE',{q:'A'})));await tick();assert.doesNotMatch(d.querySelector('[data-results-list]').textContent,/STALE/);await wait(380);
  requests[1].resolve(response(page('MATCH',{q:'Ali',total:43})));await tick();assert.match(d.querySelector('[data-results-list]').textContent,/MATCH/);assert.match(d.querySelector('[data-results-stats]').textContent,/43/);assert.equal(new URL(w.location.href).searchParams.get('q'),'Ali');
  const status=d.querySelector('[name=status]');status.value='graded';status.dispatchEvent(new w.Event('change',{bubbles:true}));assert.equal(new URL(requests[2].url).searchParams.get('status'),'graded');requests[2].resolve(response(page('GRADED',{q:'Ali',status:'graded'})));await tick();
  const sort=d.querySelector('[name=sort]');sort.value='name';sort.dispatchEvent(new w.Event('change',{bubbles:true}));requests[3].resolve(response(page('SORTED',{q:'Ali',status:'graded',sort:'name'})));await tick();
  d.querySelector('.results-pagination a').dispatchEvent(new w.MouseEvent('click',{bubbles:true,cancelable:true,button:0}));assert.equal(new URL(requests[4].url).searchParams.get('page'),'2');requests[4].resolve(response(page('SECOND',{q:'Ali',status:'graded',sort:'name',page:2})));await tick();assert.equal(d.activeElement,d.querySelector('[data-results-list]'));assert.equal(new URL(w.location.href).searchParams.get('page'),'2');close();
});
domTest('failed, redirected or wrong exam response keeps the old page with full-page fallback',async()=>{
  const bad=[null,{ok:true,redirected:true,url:'https://example.test/login',text:async()=>page('BAD')},response(page('BAD',{exam:8})),{ok:true,redirected:false,url:'https://other.test/app/exams/7/results?sort=name',text:async()=>page('BAD')}];
  for(const value of bad){const {w,d,requests,close}=setup();const sort=d.querySelector('[name=sort]');sort.value='name';sort.dispatchEvent(new w.Event('change',{bubbles:true}));if(value)requests[0].resolve(value);else requests[0].reject(new Error('offline'));await tick();assert.equal(d.querySelector('[data-results-list]').inert,true);assert.equal(d.querySelector('[data-results-reload]').hidden,false);assert.equal(new URL(d.querySelector('[data-results-reload]').href).searchParams.get('sort'),'name');assert.doesNotMatch(d.querySelector('[data-results-list]').textContent,/BAD/);close()}
});
domTest('history uses the server-clamped page and restores all filter controls',async()=>{
  const {w,d,requests,close}=setup();w.history.pushState(null,'','/app/exams/7/results?q=Sara&sort=newest&status=graded&page=99');w.dispatchEvent(new w.PopStateEvent('popstate'));
  assert.equal(new URL(requests[0].url).searchParams.get('page'),'99');requests[0].resolve(response(page('LAST',{q:'Sara',sort:'newest',status:'graded',page:3})));await tick();
  assert.equal(d.querySelector('[name=q]').value,'Sara');assert.equal(d.querySelector('[name=sort]').value,'newest');assert.equal(d.querySelector('[name=status]').value,'graded');assert.equal(new URL(w.location.href).searchParams.get('page'),'3');close();
});
domTest('clear preserves status and sorting; modified navigation remains native',async()=>{
  const {w,d,requests,close}=setup();const input=d.querySelector('[name=q]');input.value='Sara';const status=d.querySelector('[name=status]');status.value='graded';const sort=d.querySelector('[name=sort]');sort.value='newest';
  const clear=d.querySelector('[data-results-clear]');const modified=new w.MouseEvent('click',{bubbles:true,cancelable:true,button:0,ctrlKey:true});assert.equal(clear.dispatchEvent(modified),true);assert.equal(requests.length,0);
  clear.dispatchEvent(new w.MouseEvent('click',{bubbles:true,cancelable:true,button:0}));const u=new URL(requests[0].url);assert.equal(u.searchParams.has('q'),false);assert.equal(u.searchParams.get('status'),'graded');assert.equal(u.searchParams.get('sort'),'newest');requests[0].resolve(response(page('CLEARED',{status:'graded',sort:'newest'})));await tick();close();
});
domTest('without fetch the ordinary form remains usable',()=>{
  const dom=new JSDOM(`<form data-results-filters action="/app/exams/7/results"><input name="q"><select name="sort"><option>oldest</option></select><select name="status"><option value="">all</option></select><button data-results-apply>apply</button><a data-results-clear>clear</a></form><p data-results-status></p><a data-results-reload></a>${page()}`,{url:base,runScripts:'outside-only'});dom.window.eval(script);assert.equal(dom.window.document.querySelector('[data-results-apply]').hidden,false);dom.window.close();
});
