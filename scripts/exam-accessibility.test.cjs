const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const root = path.join(__dirname, '..');
const script = fs.readFileSync(path.join(root,'web/static/js/exam.js'),'utf8');
const template = fs.readFileSync(path.join(root,'web/templates/exam_take.html'),'utf8');
let JSDOM; try { ({JSDOM} = require('jsdom')); } catch {}
const domTest = JSDOM ? test : test.skip;
const tick = () => new Promise(r=>setImmediate(r));
const q = (id,type='descriptive',extra={}) => ({id,index:id,score:1,body:'Question',type,options:type==='descriptive'?[]:[{id:'a',text:'A'},{id:'b',text:'B'}],selected:[],text:'',...extra});

function setup({questions=[q(1)], remaining=600,lastSeq=0,drafts={}, clockHandler,allowBack=true,position=0,monitorMode="count",monitorLimit=3,exitCount=0,queuedEventIds=[]}={}) {
  const dom=new JSDOM(`<div class="tk" data-exam="EXAM"><div id="timer" role="timer" aria-live="off"><span id="timer-value"></span></div><p id="timer-alert" role="status" aria-live="polite"></p><p id="clock-status"></p><div id="finished-notice" hidden><pre id="finished-draft"></pre></div><div id="progress"></div><div id="save-status" aria-live="polite"></div><p id="monitor-alert" hidden></p><div id="qmap" hidden><span id="qcount" aria-live="polite"></span><div id="qmap-grid"></div><p id="answer-save-status" role="status" aria-live="polite"></p></div><p id="navigation-status"></p><div id="questions"></div><div id="navbar" hidden><button id="prev"></button><button id="next"></button><span id="pos"></span><button id="submit" hidden></button></div></div><div id="modal" hidden><div id="modal-title"></div><div id="modal-text"></div><button id="modal-ok"></button><button id="modal-cancel"></button></div>`,{url:'https://example.test/e/EXAM/take',runScripts:'outside-only',pretendToBeVisual:true});
  const w=dom.window,d=w.document,requests=[];let now=0,id=0;const tasks=new Map();
  w.HTMLElement.prototype.scrollIntoView=function(){};
  const epoch=Date.parse('2026-01-01T00:00:00Z');
  Object.defineProperty(w.performance,'now',{value:()=>now});
  w.Date.now=()=>epoch+now;
  const clock=(phase='active',at=now)=>({status:phase==='finished'?'graded':'in_progress',phase,server_now:new Date(epoch+at).toISOString(),deadline:new Date(epoch+remaining*1000).toISOString(),accept_until:new Date(epoch+remaining*1000+10000).toISOString()});
  function register(fn,delay,interval){const key=++id;tasks.set(key,{fn,at:now+(Number(delay)||0),interval});return key;}
  w.setTimeout=(fn,delay)=>register(fn,delay,0);w.setInterval=(fn,delay)=>register(fn,delay,Number(delay));
  w.clearTimeout=w.clearInterval=key=>tasks.delete(key);
  const advance=ms=>{const end=now+ms;while(true){let key,task;for(const [k,v] of tasks){if(v.at<=end&&(!task||v.at<task.at)){key=k;task=v}}if(!task)break;now=task.at;if(task.interval)task.at+=task.interval;else tasks.delete(key);task.fn()}now=end};
  w.localStorage.setItem('of-draft-EXAM',JSON.stringify(drafts));
  queuedEventIds.forEach(id=>w.localStorage.setItem('of-exit-EXAM-7-'+id,'1'));
  w.fetch=(url,options)=>{
    if(url.endsWith('/state'))return Promise.resolve({ok:true,status:200,json:async()=>({status:'in_progress',remaining,last_seq:lastSeq,questions,allow_back:allowBack,position,monitor_mode:monitorMode,monitor_limit:monitorLimit,exit_count:exitCount,attempt_id:7,clock:clock()})});
    if(url.endsWith('/clock') && !clockHandler)return Promise.resolve({ok:true,status:200,json:async()=>clock(now<remaining*1000?'active':now<(remaining+10)*1000?'grace':'finished')});
    if(url.endsWith('/clock') && clockHandler)return clockHandler({now,clock});
    return new Promise((resolve,reject)=>requests.push({url,options,resolve,reject}));
  };
  w.eval(script);
  const ok=(request,body={ok:true})=>request.resolve({ok:true,status:200,json:async()=>body});
  return {w,d,requests,advance,ok,clock,close:()=>w.close()};
}

test('timer is not a live countdown, with separate live warning and save regions',()=>{
  assert.match(template,/id="timer" role="timer" aria-live="off"/);
  assert.match(template,/id="timer-alert" role="status" aria-live="polite"/);
  assert.match(template,/id="answer-save-status" role="status" aria-live="polite"/);
  assert.match(template,/id="finished-draft"/);
  assert.match(template,/برخی پاسخ‌ها تأیید نشده‌اند/);
});

domTest('restored answers and changes have truthful labels, symbols, counts and keyboard navigation',async()=>{
  const {w,d,requests,advance,ok,close}=setup({questions:[q(1,'single_choice',{selected:['a']}),q(2),q(3,'multi_choice')],drafts:{2:{text:'local draft',options:[]},3:{options:['b']}}});await tick();
  const buttons=d.querySelectorAll('.tk-jump-btn');assert.equal(buttons.length,3);
  assert.match(buttons[0].getAttribute('aria-label'),/سؤال ۱، پاسخ‌داده/);assert.equal(buttons[0].querySelector('.tk-jump-mark').hidden,false);assert.equal(buttons[0].getAttribute('aria-current'),'true');
  assert.match(buttons[1].getAttribute('aria-label'),/پاسخ‌داده، ذخیره تأیید نشده/);assert.equal(buttons[1].querySelector('.tk-jump-save-mark').hidden,false);assert.match(d.querySelector('#qcount').textContent,/۳ از ۳/);
  assert.match(d.querySelector('#q-2 .tk-question-save-status').textContent,/تأیید نشده/);assert.equal(d.querySelector('#q-2 textarea').getAttribute('aria-describedby'),'answer-save-2');
  buttons[1].focus();buttons[1].click();assert.equal(d.activeElement,d.querySelector('#q-2 textarea'));assert.equal(buttons[1].getAttribute('aria-current'),'true');
  const input=d.querySelector('#q-2 textarea');input.value='';input.dispatchEvent(new w.Event('input',{bubbles:true}));assert.match(buttons[1].getAttribute('aria-label'),/بی‌پاسخ، در حال ذخیره/);assert.equal(buttons[1].querySelector('.tk-jump-mark').hidden,true);assert.match(d.querySelector('#qcount').textContent,/۲ از ۳/);
  advance(350);ok(requests[0]);await tick();assert.match(buttons[1].getAttribute('aria-label'),/بی‌پاسخ، ذخیره تأیید شده/);assert.match(d.querySelector('#answer-save-status').textContent,/تأیید نشده/);close();
});

domTest('warning milestones use elapsed time and grace does not submit early',async()=>{
  const {d,requests,advance,close}=setup({remaining:301});await tick();assert.equal(d.querySelector('#timer-value').textContent,'05:01');
  advance(1000);assert.equal(d.querySelector('#timer-value').textContent,'05:00');assert.match(d.querySelector('#timer-alert').textContent,/۵ دقیقه/);
  advance(239000);assert.equal(d.querySelector('#timer-value').textContent,'01:01');
  advance(1000);assert.match(d.querySelector('#timer-alert').textContent,/۱ دقیقه/);advance(60000);await tick();advance(0);await tick();assert.equal(d.querySelector('#timer-value').textContent,'00:00');assert.match(d.querySelector('#clock-status').textContent,/در حال ثبت پاسخ/);assert.equal(requests.filter(x=>x.url.endsWith('/submit')).length,0);close();
});

domTest('initial short sessions show one appropriate warning without changing the countdown',async()=>{
  for (const [seconds,pattern] of [[250,/۵ دقیقه/],[30,/۱ دقیقه/]]) {const {d,advance,close}=setup({remaining:seconds});await tick();assert.match(d.querySelector('#timer-alert').textContent,pattern);const text=d.querySelector('#timer-alert').textContent;advance(1000);assert.equal(d.querySelector('#timer-alert').textContent,text);close();}
});

domTest('errors, stale acknowledgements and races cannot masquerade as saved answers',async()=>{
  const {w,d,requests,advance,ok,close}=setup({questions:[q(1),q(2)],lastSeq:41});await tick();const a=d.querySelector('#q-1 textarea'),b=d.querySelector('#q-2 textarea'),status=d.querySelector('#answer-save-status');
  a.value='first';a.dispatchEvent(new w.Event('input',{bubbles:true}));b.value='second';b.dispatchEvent(new w.Event('input',{bubbles:true}));assert.match(status.textContent,/در حال ذخیره/);advance(350);assert.equal(JSON.parse(requests[0].options.body).seq,42);assert.equal(JSON.parse(requests[1].options.body).seq,43);
  requests[0].reject(new Error('offline'));ok(requests[1]);await tick();assert.match(status.textContent,/تأیید نشده/);assert.match(d.querySelectorAll('.tk-jump-btn')[0].getAttribute('aria-label'),/ذخیره تأیید نشده/);
  d.querySelector('#submit').click();assert.match(d.querySelector('#modal-text').textContent,/هنوز ذخیره نشده/);d.querySelector('#modal-cancel').click();
  a.value='retry';a.dispatchEvent(new w.Event('input',{bubbles:true}));advance(350);ok(requests[2],{ok:true,stale:true});await tick();assert.match(status.textContent,/تأیید نشده/);
  a.value='new A';a.dispatchEvent(new w.Event('input',{bubbles:true}));advance(350);a.value='new B';a.dispatchEvent(new w.Event('input',{bubbles:true}));advance(350);ok(requests[4]);await tick();assert.match(status.textContent,/ذخیره شد/);
  requests[3].reject(new Error('late error'));await tick();assert.match(status.textContent,/ذخیره شد/);assert.match(d.querySelector('#q-1 .tk-question-save-status').textContent,/ذخیره شد/);close();
});

domTest('a conflicting local draft does not overwrite the server answer or claim it was saved',async()=>{
  const {d,close}=setup({questions:[q(1,'descriptive',{text:'server'}),q(2,'multi_choice',{selected:['a']})],drafts:{1:{text:'unsaved',options:[]},2:{options:['b']}}});await tick();assert.equal(d.querySelector('#q-1 textarea').value,'server');assert.match(d.querySelector('#q-1 .tk-question-save-status').textContent,/پیش‌نویس با پاسخ ثبت‌شده متفاوت/);assert.equal(d.querySelector('#q-2 input[value=a]').checked,true);assert.match(d.querySelector('#answer-save-status').textContent,/تأیید نشده/);close();
});

domTest('a malformed local draft does not break exam navigation',async()=>{
  const {d,close}=setup({questions:[q(1,'multi_choice')],drafts:{1:{options:'invalid'}}});await tick();assert.equal(d.querySelectorAll('.tk-jump-btn').length,1);assert.match(d.querySelector('.tk-jump-btn').getAttribute('aria-label'),/بی‌پاسخ/);close();
});

domTest('manual submission flushes debounce and waits for an answer acknowledgement',async()=>{
  const {w,d,requests,ok,close}=setup();await tick();
  const input=d.querySelector('textarea');input.value='last response';input.dispatchEvent(new w.Event('input',{bubbles:true}));
  d.querySelector('#submit').click();d.querySelector('#modal-ok').click();await tick();
  assert.equal(requests.filter(r=>r.url.endsWith('/answer')).length,1);
  assert.equal(requests.filter(r=>r.url.endsWith('/submit')).length,0);
  ok(requests.find(r=>r.url.endsWith('/answer')));await tick();
  assert.equal(requests.filter(r=>r.url.endsWith('/submit')).length,1);
  close();
});

domTest('the grace window keeps inputs usable and preserves a draft if the server finishes without confirmation',async()=>{
  let clockResolve;
  const {w,d,requests,advance,ok,clock,close}=setup({remaining:1,clockHandler:()=>new Promise(resolve=>{clockResolve=resolve})});await tick();
  const input=d.querySelector('textarea');input.value='unsent';input.dispatchEvent(new w.Event('input',{bubbles:true}));
  advance(1000);await tick();advance(0);await tick();
  clockResolve({ok:true,json:async()=>clock('grace')});await tick();
  assert.equal(input.disabled,false);assert.equal(input.readOnly,false);assert.match(d.querySelector('#clock-status').textContent,/در حال ثبت پاسخ/);
  assert.equal(requests.filter(r=>r.url.endsWith('/submit')).length,0);
  advance(2000);await tick();clockResolve({ok:true,json:async()=>clock('finished')});await tick();
  assert.equal(input.readOnly,true);assert.equal(d.querySelector('#finished-notice').hidden,false);
  assert.match(d.querySelector('#finished-draft').textContent,/unsent/);assert.match(w.localStorage.getItem('of-draft-EXAM'),/unsent/);
  ok(requests.find(r=>r.url.endsWith('/answer')));await tick();close();
});

domTest('offline clock errors warn and reconnect triggers a fresh authoritative check',async()=>{
  let calls=0;
  const {w,d,advance,clock,close}=setup({remaining:5,clockHandler:({now})=>{calls++;return calls===1?Promise.reject(new Error('offline')):Promise.resolve({ok:true,json:async()=>clock('grace',now)});}});await tick();
  advance(5000);await tick();advance(0);await tick();assert.match(d.querySelector('#clock-status').textContent,/اتصال/);
  w.dispatchEvent(new w.Event('online'));advance(0);await tick();assert.equal(calls,2);assert.match(d.querySelector('#clock-status').textContent,/در حال ثبت پاسخ/);close();
});


domTest('one question at a time and direct jumps when returning is allowed',async()=>{
 const {d,close}=setup({questions:[q(1),q(2),q(3)]});await tick();
 assert.deepEqual([...d.querySelectorAll('.tk-q')].map(x=>x.hidden),[false,true,true]);
 d.querySelectorAll('.tk-jump-btn')[2].click();assert.deepEqual([...d.querySelectorAll('.tk-q')].map(x=>x.hidden),[true,true,false]);assert.match(d.querySelector('#pos').textContent,/۳ از ۳/);assert.match(d.querySelector('#qcount').textContent,/۳ بی‌پاسخ/);close();
});

domTest('redesigned navigation shows final submission only on the last question',async()=>{
 const {d,close}=setup({questions:[q(1),q(2),q(3)]});await tick();
 const next=d.querySelector('#next'), submit=d.querySelector('#submit'), prev=d.querySelector('#prev');
 assert.equal(next.hidden,false);assert.equal(submit.hidden,true);
 next.click();assert.equal(next.hidden,false);assert.equal(submit.hidden,true);
 next.click();assert.equal(next.hidden,true);assert.equal(submit.hidden,false);
 prev.click();assert.equal(next.hidden,false);assert.equal(submit.hidden,true);
 close();
 const single=setup({questions:[q(1)]});await tick();assert.equal(single.d.querySelector('#next').hidden,true);assert.equal(single.d.querySelector('#submit').hidden,false);single.close();
});

domTest('forward-only warns, waits for atomic confirmation, and safely retries a lost response',async()=>{
 const {w,d,requests,ok,close}=setup({questions:[q(1),q(2),q(3)],allowBack:false});await tick();
 assert.equal(d.querySelector('#prev').hidden,true);assert.equal(d.querySelector('#qmap-grid').hidden,true);d.querySelector('#next').click();
 assert.match(d.querySelector('#modal-text').textContent,/بی‌پاسخ/);assert.equal(requests.length,0);d.querySelector('#modal-ok').click();await tick();
 assert.equal(d.querySelector('textarea').disabled,true);assert.equal(d.querySelector('#submit').disabled,true);
 const first=requests.find(r=>r.url.endsWith('/advance'));const body=first.options.body;assert.equal(JSON.parse(body).position,0);first.reject(new Error('offline'));await tick();assert.equal(d.querySelector('#q-1').hidden,false);assert.match(d.querySelector('#navigation-status').textContent,/خطا در اتصال/);
 d.querySelector('#next').click();await tick();const next=requests.filter(r=>r.url.endsWith('/advance'))[1];assert.equal(next.options.body,body);ok(next,{ok:true,position:1});await tick();assert.equal(d.querySelector('#q-2').hidden,false);assert.equal(d.querySelector('#q-1').hidden,true);assert.equal(d.querySelector('#submit').disabled,false);
 d.dispatchEvent(new w.KeyboardEvent('keydown',{key:'ArrowRight',bubbles:true}));assert.equal(d.querySelector('#q-2').hidden,false);close();
});

domTest('forward-only resumes the server cursor after refresh',async()=>{
 const {d,close}=setup({questions:[q(1),q(2),q(3)],allowBack:false,position:1});await tick();assert.deepEqual([...d.querySelectorAll('.tk-q')].map(x=>x.hidden),[true,false,true]);assert.match(d.querySelector('#pos').textContent,/۲ از ۳/);close();
});


domTest('each observed exit warns and retry uses the same id; submission waits for acknowledgement',async()=>{
 const {w,d,requests,advance,ok,close}=setup({monitorMode:'terminate',monitorLimit:3});await tick();
 Object.defineProperty(d,'hidden',{value:true,configurable:true});d.dispatchEvent(new w.Event('visibilitychange'));let first=requests.find(r=>r.url.endsWith('/event'));assert.ok(first);assert.equal(first.options.keepalive,true);const id=JSON.parse(first.options.body).id;
 Object.defineProperty(d,'hidden',{value:false,configurable:true});d.dispatchEvent(new w.Event('visibilitychange'));assert.match(d.querySelector('#monitor-alert').textContent,/خروج.*تأیید نشده/);d.querySelector('#submit').click();assert.match(d.querySelector('#monitor-alert').textContent,/صبر کنید/);
 first.reject(new Error('offline'));await tick();advance(10000);await tick();let retry=requests.filter(r=>r.url.endsWith('/event'))[1];assert.equal(JSON.parse(retry.options.body).id,id);ok(retry,{ok:true,count:1,mode:'terminate',limit:3,terminated:false});await tick();assert.match(d.querySelector('#monitor-alert').textContent,/۱/);assert.equal(w.localStorage.getItem('of-exit-EXAM-7-'+id),null);
 d.querySelector('#submit').click();assert.equal(d.querySelector('#modal').hidden,false);close();
});

domTest('pending exits survive reload and disabled monitoring records nothing',async()=>{
 const pending=setup({queuedEventIds:['previous-id'],monitorMode:'count'});await tick();assert.equal(JSON.parse(pending.requests[0].options.body).id,'previous-id');pending.ok(pending.requests[0],{ok:true,count:1,mode:'count',limit:3,terminated:false});await tick();pending.close();
 const off=setup({monitorMode:'off'});await tick();Object.defineProperty(off.d,'hidden',{value:true,configurable:true});off.d.dispatchEvent(new off.w.Event('visibilitychange'));assert.equal(off.requests.filter(r=>r.url.endsWith('/event')).length,0);off.close();
});

domTest('termination retains unconfirmed drafts and visibly explains the cause',async()=>{
 const {w,d,requests,ok,close}=setup({monitorMode:'terminate',monitorLimit:0});await tick();const ta=d.querySelector('textarea');ta.value='pending response';ta.dispatchEvent(new w.Event('input',{bubbles:true}));Object.defineProperty(d,'hidden',{value:true,configurable:true});d.dispatchEvent(new w.Event('visibilitychange'));const event=requests.find(r=>r.url.endsWith('/event'));ok(event,{ok:true,count:1,mode:'terminate',limit:0,terminated:true});await tick();assert.equal(d.querySelector('#finished-notice').hidden,false);assert.match(d.querySelector('#monitor-alert').textContent,/پایان یافت/);assert.match(w.localStorage.getItem('of-draft-EXAM'),/pending response/);close();
});

domTest('an exit after the submit dialog opens or while answers flush blocks manual submission',async()=>{
 for (const duringFlush of [false,true]) {
  const {w,d,requests,ok,close}=setup({monitorMode:'terminate',monitorLimit:3});await tick();
  if (duringFlush) {const input=d.querySelector('textarea');input.value='answer';input.dispatchEvent(new w.Event('input',{bubbles:true}));}
  d.querySelector('#submit').click();
  if (duringFlush) {d.querySelector('#modal-ok').click();await tick();}
  Object.defineProperty(d,'hidden',{value:true,configurable:true});d.dispatchEvent(new w.Event('visibilitychange'));
  Object.defineProperty(d,'hidden',{value:false,configurable:true});d.dispatchEvent(new w.Event('visibilitychange'));
  if (duringFlush) {ok(requests.find(r=>r.url.endsWith('/answer')));await tick();}
  else {d.querySelector('#modal-ok').click();await tick();}
  assert.equal(requests.filter(r=>r.url.endsWith('/submit')).length,0);
  assert.match(d.querySelector('#monitor-alert').textContent,/صبر کنید/);
  ok(requests.find(r=>r.url.endsWith('/event')),{ok:true,count:1,mode:'terminate',limit:3,terminated:false});await tick();
  d.querySelector('#submit').click();d.querySelector('#modal-ok').click();await tick();
  assert.equal(requests.filter(r=>r.url.endsWith('/submit')).length,1);close();
 }
});
