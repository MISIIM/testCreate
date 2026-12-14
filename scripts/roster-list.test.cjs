const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const root = path.join(__dirname, '..');
const script = fs.readFileSync(path.join(root, 'web/static/js/roster-list.js'), 'utf8');
const template = fs.readFileSync(path.join(root, 'web/templates/participants.html'), 'utf8');
let JSDOM;
try { ({JSDOM} = require('jsdom')); } catch (_) {}
const domTest = JSDOM ? test : test.skip;
const wait = ms => new Promise(resolve=>setTimeout(resolve,ms));
const tick = () => wait(0);
function page(name='Alice', query='', sort='name', pageNum=1, exam=7) {
  const u = new URL('https://example.test/app/participants/exams');u.searchParams.set('exam',exam);if(query)u.searchParams.set('q',query);u.searchParams.set('sort',sort);if(pageNum>1)u.searchParams.set('page',pageNum);
  const next = new URL(u);next.searchParams.set('page',pageNum+1);
  return `<div data-roster-results data-roster-exam="${exam}" data-roster-url="${u.pathname+u.search}" tabindex="-1"><div data-roster-summary>${name}</div><nav class="roster-pagination"><a href="${next.pathname+next.search}">next</a></nav></div>`;
}
function setup() {
  const html=`<form data-roster-filters action="/app/participants/exams"><input name="exam" value="7"><input name="q"><select name="sort"><option value="name">name</option><option value="newest">newest</option><option value="oldest">oldest</option></select><button data-roster-apply>apply</button><a data-roster-clear hidden>clear</a></form><p data-roster-status></p><a data-roster-reload hidden></a><form><input data-roster-context="q"><input data-roster-context="sort"><input data-roster-context="page"></form>${page()}`;
  const dom=new JSDOM(html,{url:'https://example.test/app/participants/exams?exam=7&sort=name',runScripts:'outside-only'});
  const w=dom.window,requests=[];
  w.fetch=(url,options)=>new Promise((resolve,reject)=>requests.push({url:String(url),options,resolve,reject}));
  w.eval(script);
  return {w,d:w.document,requests,close:()=>w.close()};
}
const response = html => ({ok:true,redirected:false,text:async()=>html});

test('server forms and real links remain usable without JavaScript', () => {
  assert.match(template, /<form method="get" action="\/app\/participants\/exams"[^>]*data-roster-filters/);
  assert.match(template, /name="q" value="\{\{\$d.RosterSearch\}\}"/);
  assert.match(template, /data-roster-apply>اعمال<\/button>/);
  assert.match(template, /class="group-pagination roster-pagination"/);
  assert.match(template, /aria-current="page"/);
  assert.match(template, /data-roster-context="page"/);
});

domTest('debounced whole-roster search discards stale responses; sort, page and group return context track the applied result', async () => {
  const {w,d,requests,close}=setup();assert.equal(d.querySelector('[data-roster-apply]').hidden,true);
  const search=d.querySelector('[name="q"]');search.value='A';search.dispatchEvent(new w.Event('input',{bubbles:true}));
  await wait(380);assert.equal(requests.length,1);
  search.value='Ali';search.dispatchEvent(new w.Event('input',{bubbles:true}));
  requests[0].resolve(response(page('STALE','A')));await tick();assert.doesNotMatch(d.querySelector('[data-roster-results]').textContent,/STALE/);
  await wait(380);assert.equal(requests.length,2);assert.match(requests[1].url,/q=Ali/);
  requests[1].resolve(response(page('MATCH','Ali')));await tick();
  assert.match(d.querySelector('[data-roster-results]').textContent,/MATCH/);assert.equal(d.querySelector('[data-roster-results]').inert,false);assert.equal(d.querySelector('[data-roster-context="q"]').value,'Ali');assert.match(w.location.search,/q=Ali/);
  const sort=d.querySelector('[name="sort"]');sort.value='newest';sort.dispatchEvent(new w.Event('change',{bubbles:true}));assert.match(requests[2].url,/sort=newest/);
  requests[2].resolve(response(page('SORTED','Ali','newest')));await tick();
  d.querySelector('.roster-pagination a').dispatchEvent(new w.MouseEvent('click',{bubbles:true,cancelable:true,button:0}));assert.match(requests[3].url,/page=2/);
  requests[3].resolve(response(page('SECOND','Ali','newest',2)));await tick();
  assert.equal(d.querySelector('[data-roster-context="page"]').value,'2');assert.equal(d.querySelector('[data-roster-context="sort"]').value,'newest');assert.match(w.location.search,/page=2/);assert.equal(d.activeElement,d.querySelector('[data-roster-results]'));close();
});

domTest('failure or invalid exam leaves old results inert and exposes a usable fallback', async () => {
  const {w,d,requests,close}=setup();const sort=d.querySelector('[name="sort"]');sort.value='oldest';sort.dispatchEvent(new w.Event('change',{bubbles:true}));
  requests[0].reject(new Error('offline'));await tick();assert.equal(d.querySelector('[data-roster-results]').inert,true);assert.equal(d.querySelector('[data-roster-reload]').hidden,false);assert.match(d.querySelector('[data-roster-reload]').href,/sort=oldest/);
  sort.value='newest';sort.dispatchEvent(new w.Event('change',{bubbles:true}));requests[1].resolve(response(page('FOREIGN','','newest',1,8)));await tick();assert.doesNotMatch(d.querySelector('[data-roster-results]').textContent,/FOREIGN/);assert.equal(d.querySelector('[data-roster-reload]').hidden,false);close();
});

domTest('history restores filters and uses the server-clamped page URL', async () => {
  const {w,d,requests,close}=setup();w.history.pushState(null,'','/app/participants/exams?exam=7&q=Sara&sort=oldest&page=99');w.dispatchEvent(new w.PopStateEvent('popstate'));
  assert.match(requests[0].url,/page=99/);requests[0].resolve(response(page('LAST','Sara','oldest',4)));await tick();
  assert.equal(d.querySelector('[name="q"]').value,'Sara');assert.equal(d.querySelector('[name="sort"]').value,'oldest');assert.equal(d.querySelector('[data-roster-context="page"]').value,'4');assert.match(w.location.search,/page=4/);assert.match(d.querySelector('[data-roster-results]').textContent,/LAST/);close();
});

domTest('without fetch the normal submit and pagination remain available', () => {
  const dom=new JSDOM(`<form data-roster-filters action="/app/participants/exams"><input name="exam" value="7"><input name="q"><select name="sort"><option value="name">name</option></select><button data-roster-apply>apply</button><a data-roster-clear>clear</a></form><p data-roster-status></p><a data-roster-reload></a>${page()}`,{url:'https://example.test',runScripts:'outside-only'});
  dom.window.eval(script);assert.equal(dom.window.document.querySelector('[data-roster-apply]').hidden,false);assert.equal(dom.window.document.querySelector('.roster-pagination a').getAttribute('href').includes('page=2'),true);dom.window.close();
});

domTest('roster changes preserve the separate exam and group filters in forms and links', async () => {
  const {w,d,requests,close}=setup();const filters=d.querySelector('[data-roster-filters]');
  for (const [name,value] of Object.entries({group_q:'Class',group_page:'2',exam_q:'Final',exam_page:'3'})) {const el=d.createElement('input');el.name=name;el.value=value;filters.appendChild(el)}
  const link=d.createElement('a');link.dataset.preserveRoster='';link.href='/app/participants/exams?exam=7&group_page=3&group_q=Class&exam_q=Final&exam_page=3';d.body.appendChild(link);
  const search=d.querySelector('[name="q"]');search.value='Ali';search.dispatchEvent(new w.Event('input',{bubbles:true}));await wait(380);
  const requestURL=new URL(requests[0].url);assert.equal(requestURL.searchParams.get('group_page'),'2');assert.equal(requestURL.searchParams.get('exam_q'),'Final');
  let incoming=page('MATCH','Ali').replace('sort=name','sort=name&group_q=Class&group_page=2&exam_q=Final&exam_page=3');requests[0].resolve(response(incoming));await tick();
  const linkURL=new URL(link.href);assert.equal(linkURL.searchParams.get('q'),'Ali');assert.equal(linkURL.searchParams.get('group_page'),'3');assert.equal(linkURL.searchParams.get('exam_page'),'3');close();
});
