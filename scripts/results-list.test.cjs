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
  return `<time data-results-updated datetime="${options.time || '2026-01-01T09:00:00Z'}">${options.time || 'initial time'}</time><div data-results-stats><span>All ${options.total||41}</span></div><div data-results-list data-results-exam="${options.exam||7}" data-results-url="${u.pathname+u.search}" tabindex="-1"><p data-results-summary>${label}</p><nav class="results-pagination"><a href="${next.pathname+next.search}">Next</a></nav></div>`;
}
function setup(url=base, fake=false) {
  const html=`<form method="get" data-results-filters action="/app/exams/7/results"><input name="q"><select name="sort"><option value="oldest">oldest</option><option value="newest">newest</option><option value="name">name</option></select><select name="status"><option value="">all</option><option value="in_progress">in progress</option><option value="pending_manual">pending</option><option value="graded">graded</option><option value="submitted">submitted</option><option value="voided">voided</option></select><button data-results-apply>apply</button><a data-results-clear hidden href="/app/exams/7/results">clear</a></form><p data-results-status></p><a data-results-reload hidden></a><a data-results-refresh href="/app/exams/7/results">refresh</a><p data-results-refresh-status></p><p data-results-auto-note hidden></p>${page()}`;
  const dom=new JSDOM(html,{url,runScripts:'outside-only',pretendToBeVisual:true,virtualConsole:new VirtualConsole()});const w=dom.window, requests=[];
  let now=0, id=0; const tasks=new Map();
  if(fake) {
    w.Date.now=()=>now; w.Math.random=()=>0;
    w.setTimeout=(fn,delay)=>{const key=++id;tasks.set(key,{fn,at:now+(Number(delay)||0)});return key};
    w.clearTimeout=key=>tasks.delete(key);
  }
  const advance=ms=>{const end=now+ms;while(true){let key,task;for(const [k,v] of tasks){if(v.at<=end&&(!task||v.at<task.at)){key=k;task=v}}if(!task)break;tasks.delete(key);now=task.at;task.fn()}now=end};
  w.fetch=(url,options)=>new Promise((resolve,reject)=>requests.push({url:String(url),options,resolve,reject}));w.eval(script);
  return {w,d:w.document,requests,advance,close:()=>w.close()};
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
  const dom=new JSDOM(`<form data-results-filters action="/app/exams/7/results"><input name="q"><select name="sort"><option>oldest</option></select><select name="status"><option value="">all</option></select><button data-results-apply>apply</button><a data-results-clear>clear</a></form><p data-results-status></p><a data-results-reload></a><a data-results-refresh href="/app/exams/7/results">refresh</a><p data-results-refresh-status></p><p data-results-auto-note hidden></p>${page()}`,{url:base,runScripts:'outside-only'});dom.window.eval(script);assert.equal(dom.window.document.querySelector('[data-results-apply]').hidden,false);dom.window.close();
});


test('automatic refresh is described honestly and real refresh links work without JavaScript',()=>{
  assert.match(template,/data-results-refresh>به‌روزرسانی نتایج/);
  assert.match(template,/data-results-auto-note hidden/);
  assert.doesNotMatch(template,/نتایج همین‌جا زنده به‌روز می‌شوند/);
  assert.match(template,/data-results-updated/);
});

domTest('periodic refresh updates the current results and server time without adding history',async()=>{
  const {w,d,requests,advance,close}=setup(base,true);assert.equal(d.querySelector('[data-results-auto-note]').hidden,false);
  const h=w.history.length, time=d.querySelector('[data-results-updated]');assert.equal(time.dateTime,'2026-01-01T09:00:00Z');
  advance(29999);assert.equal(requests.length,0);advance(1);assert.equal(requests.length,1);assert.equal(requests[0].options.cache,'no-store');assert.equal(d.querySelector('[data-results-list]').inert,undefined);
  requests[0].resolve(response(page('FRESH',{total:42,time:'2026-01-01T09:00:30Z'})));await tick();
  assert.match(d.querySelector('[data-results-list]').textContent,/FRESH/);assert.match(d.querySelector('[data-results-stats]').textContent,/42/);assert.equal(time.dateTime,'2026-01-01T09:00:30Z');assert.equal(w.history.length,h);assert.equal(d.querySelector('[data-results-refresh-status]').textContent,'');close();
});

domTest('focused controls and mid-request interaction defer updates without losing focus or scroll',async()=>{
  const {w,d,requests,advance,close}=setup(base,true);const input=d.querySelector('[name=q]');input.focus();advance(30000);assert.equal(requests.length,0);assert.match(d.querySelector('[data-results-refresh-status]').textContent,/متوقف/);
  input.blur();advance(30000);assert.equal(requests.length,1);const list=d.querySelector('[data-results-list]');list.focus();requests[0].resolve(response(page('SHOULD NOT REPLACE',{time:'2026-01-01T09:01:00Z'})));await tick();assert.doesNotMatch(list.textContent,/SHOULD NOT REPLACE/);assert.equal(d.activeElement,list);assert.equal(d.querySelector('[data-results-updated]').dateTime,'2026-01-01T09:00:00Z');
  list.blur();advance(30000);assert.equal(requests.length,2);requests[1].resolve(response(page('UPDATED',{time:'2026-01-01T09:01:30Z'})));await tick();assert.match(list.textContent,/UPDATED/);close();
});

domTest('an in-flight background result cannot overwrite a later filter change',async()=>{
  const {w,d,requests,advance,close}=setup(base,true);advance(30000);assert.equal(requests.length,1);
  const input=d.querySelector('[name=q]');input.value='Sara';input.dispatchEvent(new w.Event('input',{bubbles:true}));assert.equal(requests[0].options.signal.aborted,true);advance(350);assert.equal(requests.length,2);
  requests[0].resolve(response(page('STALE',{time:'2026-01-01T09:00:30Z'})));await tick();assert.doesNotMatch(d.querySelector('[data-results-list]').textContent,/STALE/);
  requests[1].resolve(response(page('MATCH',{q:'Sara',time:'2026-01-01T09:00:31Z'})));await tick();assert.match(d.querySelector('[data-results-list]').textContent,/MATCH/);assert.equal(new URL(w.location.href).searchParams.get('q'),'Sara');advance(30000);assert.equal(requests.length,3);assert.equal(new URL(requests[2].url).searchParams.get('q'),'Sara');close();
});

domTest('hidden tabs stop polling, abort background requests and resume when visible',async()=>{
  const {w,d,requests,advance,close}=setup(base,true);advance(30000);assert.equal(requests.length,1);
  Object.defineProperty(d,'hidden',{value:true,configurable:true});d.dispatchEvent(new w.Event('visibilitychange'));assert.equal(requests[0].options.signal.aborted,true);requests[0].resolve(response(page('STALE')));await tick();advance(90000);assert.equal(requests.length,1);assert.doesNotMatch(d.querySelector('[data-results-list]').textContent,/STALE/);
  Object.defineProperty(d,'hidden',{value:false,configurable:true});d.dispatchEvent(new w.Event('visibilitychange'));advance(0);assert.equal(requests.length,2);requests[1].resolve(response(page('RESUMED',{time:'2026-01-01T09:02:00Z'})));await tick();assert.match(d.querySelector('[data-results-list]').textContent,/RESUMED/);close();
});

domTest('manual refresh retains last good timestamp on failure and retries with backoff',async()=>{
  const {w,d,requests,advance,close}=setup(base,true);const link=d.querySelector('[data-results-refresh]');const original=d.querySelector('[data-results-updated]').dateTime;
  link.dispatchEvent(new w.MouseEvent('click',{bubbles:true,cancelable:true,button:0}));assert.equal(requests.length,1);requests[0].reject(new Error('offline'));await tick();
  assert.equal(d.querySelector('[data-results-updated]').dateTime,original);assert.match(d.querySelector('[data-results-refresh-status]').textContent,/ناموفق/);assert.match(d.querySelector('[data-results-list]').textContent,/Alice/);assert.notEqual(d.querySelector('[data-results-list]').inert,true);
  advance(59999);assert.equal(requests.length,1);advance(1);assert.equal(requests.length,2);requests[1].resolve(response(page('RECOVERED',{time:'2026-01-01T09:01:00Z'})));await tick();assert.equal(d.querySelector('[data-results-updated]').dateTime,'2026-01-01T09:01:00Z');assert.equal(d.querySelector('[data-results-refresh-status]').textContent,'');close();
});

domTest('a timed out or redirected background response never updates the last success time',async()=>{
  for(const kind of ['timeout','redirect']) {
    const {w,d,requests,advance,close}=setup(base,true);advance(30000);const original=d.querySelector('[data-results-updated]').dateTime;
    if(kind==='timeout'){advance(15000);assert.equal(requests[0].options.signal.aborted,true);requests[0].reject(new w.DOMException('aborted','AbortError'));}
    else requests[0].resolve({ok:true,redirected:true,url:'https://example.test/login',text:async()=>page('BAD')});
    await tick();assert.equal(d.querySelector('[data-results-updated]').dateTime,original);assert.match(d.querySelector('[data-results-refresh-status]').textContent,/ناموفق/);assert.doesNotMatch(d.querySelector('[data-results-list]').textContent,/BAD/);close();
  }
});

domTest('pagehide aborts refresh and pageshow resumes polling',async()=>{
  const {w,d,requests,advance,close}=setup(base,true);advance(30000);assert.equal(requests.length,1);w.dispatchEvent(new w.Event('pagehide'));assert.equal(requests[0].options.signal.aborted,true);requests[0].resolve(response(page('STALE')));await tick();advance(90000);assert.equal(requests.length,1);
  w.dispatchEvent(new w.Event('pageshow'));advance(0);assert.equal(requests.length,2);requests[1].resolve(response(page('RETURNED',{time:'2026-01-01T09:02:00Z'})));await tick();assert.match(d.querySelector('[data-results-list]').textContent,/RETURNED/);close();
});

domTest('automatic refresh keeps filters, clamps a deleted last page, and replaces rather than adds history',async()=>{
  const {w,d,requests,advance,close}=setup(base,true);
  const search=d.querySelector('[name=q]');search.value='Sara';search.dispatchEvent(new w.Event('input',{bubbles:true}));advance(350);requests[0].resolve(response(page('SEARCH',{q:'Sara'})));await tick();
  const status=d.querySelector('[name=status]');status.value='graded';status.dispatchEvent(new w.Event('change',{bubbles:true}));requests[1].resolve(response(page('GRADED',{q:'Sara',status:'graded'})));await tick();
  const sort=d.querySelector('[name=sort]');sort.value='name';sort.dispatchEvent(new w.Event('change',{bubbles:true}));requests[2].resolve(response(page('ORDERED',{q:'Sara',status:'graded',sort:'name'})));await tick();
  d.querySelector('.results-pagination a').dispatchEvent(new w.MouseEvent('click',{bubbles:true,cancelable:true,button:0}));requests[3].resolve(response(page('PAGE TWO',{q:'Sara',status:'graded',sort:'name',page:2})));await tick();d.querySelector('[data-results-list]').blur();
  const length=w.history.length;advance(30000);const requested=new URL(requests[4].url);assert.equal(requested.searchParams.get('q'),'Sara');assert.equal(requested.searchParams.get('status'),'graded');assert.equal(requested.searchParams.get('sort'),'name');assert.equal(requested.searchParams.get('page'),'2');
  requests[4].resolve(response(page('CLAMPED',{q:'Sara',status:'graded',sort:'name',page:1,time:'2026-01-01T09:00:30Z'})));await tick();assert.equal(new URL(w.location.href).searchParams.has('page'),false);assert.equal(w.history.length,length);assert.equal(d.querySelector('[name=q]').value,'Sara');assert.match(d.querySelector('[data-results-list]').textContent,/CLAMPED/);close();
});

domTest('refresh preserves the scroll position if page content shifts during replacement',async()=>{
  const {w,d,requests,advance,close}=setup(base,true);let pos=500, restored=false;
  Object.defineProperty(w,'scrollY',{get:()=>pos,configurable:true});Object.defineProperty(w,'scrollX',{get:()=>0,configurable:true});w.scrollTo=(x,y)=>{assert.equal(x,0);pos=y;restored=true};
  const list=d.querySelector('[data-results-list]'),replace=list.replaceChildren.bind(list);list.replaceChildren=(...nodes)=>{replace(...nodes);pos=310};
  advance(30000);requests[0].resolve(response(page('FRESH',{time:'2026-01-01T09:00:30Z'})));await tick();assert.equal(restored,true);assert.equal(pos,500);close();
});

domTest('a history-restored page interrupted during filtering exposes a recovery link',()=>{
  const {w,d,requests,advance,close}=setup(base,true);const search=d.querySelector('[name=q]');search.value='Sara';search.dispatchEvent(new w.Event('input',{bubbles:true}));advance(350);assert.equal(requests.length,1);
  w.dispatchEvent(new w.Event('pagehide'));w.dispatchEvent(new w.Event('pageshow'));assert.equal(d.querySelector('[data-results-reload]').hidden,false);assert.equal(new URL(d.querySelector('[data-results-reload]').href).searchParams.get('q'),'Sara');assert.match(d.querySelector('[data-results-status]').textContent,/متوقف/);close();
});

domTest('manual refresh remains a usable full-page link after a filter failure',async()=>{
  const {w,d,requests,advance,close}=setup(base,true);const search=d.querySelector('[name=q]');search.value='Sara';search.dispatchEvent(new w.Event('input',{bubbles:true}));advance(350);requests[0].reject(new Error('offline'));await tick();
  const refresh=d.querySelector('[data-results-refresh]');assert.equal(new URL(refresh.href).searchParams.get('q'),'Sara');const click=new w.MouseEvent('click',{bubbles:true,cancelable:true,button:0});assert.equal(refresh.dispatchEvent(click),true);close();
});

domTest('hiding a tab aborts a filter request and preserves the recovery link',()=>{
  const {w,d,requests,advance,close}=setup(base,true);const input=d.querySelector('[name=q]');input.value='Sara';input.dispatchEvent(new w.Event('input',{bubbles:true}));advance(350);
  Object.defineProperty(d,'hidden',{value:true,configurable:true});d.dispatchEvent(new w.Event('visibilitychange'));assert.equal(requests[0].options.signal.aborted,true);assert.equal(d.querySelector('[data-results-reload]').hidden,false);assert.equal(new URL(d.querySelector('[data-results-refresh]').href).searchParams.get('q'),'Sara');close();
});
