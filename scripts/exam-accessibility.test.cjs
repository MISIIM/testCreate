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

function setup({questions=[q(1)], remaining=600,lastSeq=0,drafts={}}={}) {
  const dom=new JSDOM(`<div class="tk" data-exam="EXAM"><div id="timer" role="timer" aria-live="off"><span id="timer-value"></span></div><p id="timer-alert" role="status" aria-live="polite"></p><div id="progress"></div><div id="save-status" aria-live="polite"></div><div id="qmap" hidden><span id="qcount" aria-live="polite"></span><div id="qmap-grid"></div><p id="answer-save-status" role="status" aria-live="polite"></p></div><div id="questions"></div><div id="navbar" hidden><button id="prev"></button><button id="next"></button><span id="pos"></span></div><button id="submit"></button><button id="submit2"></button></div><div id="modal" hidden><div id="modal-title"></div><div id="modal-text"></div><button id="modal-ok"></button><button id="modal-cancel"></button></div>`,{url:'https://example.test/e/EXAM/take',runScripts:'outside-only',pretendToBeVisual:true});
  const w=dom.window,d=w.document,requests=[];let now=0,id=0;const tasks=new Map();
  w.HTMLElement.prototype.scrollIntoView=function(){};
  function register(fn,delay,interval){const key=++id;tasks.set(key,{fn,at:now+(Number(delay)||0),interval});return key;}
  w.setTimeout=(fn,delay)=>register(fn,delay,0);w.setInterval=(fn,delay)=>register(fn,delay,Number(delay));
  w.clearTimeout=w.clearInterval=key=>tasks.delete(key);
  const advance=ms=>{const end=now+ms;while(true){let key,task;for(const [k,v] of tasks){if(v.at<=end&&(!task||v.at<task.at)){key=k;task=v}}if(!task)break;now=task.at;if(task.interval)task.at+=task.interval;else tasks.delete(key);task.fn()}now=end};
  w.localStorage.setItem('of-draft-EXAM',JSON.stringify(drafts));
  w.fetch=(url,options)=>{
    if(url.endsWith('/state'))return Promise.resolve({ok:true,status:200,json:async()=>({status:'in_progress',remaining,last_seq:lastSeq,questions})});
    return new Promise((resolve,reject)=>requests.push({url,options,resolve,reject}));
  };
  w.eval(script);
  const ok=(request,body={ok:true})=>request.resolve({ok:true,status:200,json:async()=>body});
  return {w,d,requests,advance,ok,close:()=>w.close()};
}

test('timer is not a live countdown, with separate live warning and save regions',()=>{
  assert.match(template,/id="timer" role="timer" aria-live="off"/);
  assert.match(template,/id="timer-alert" role="status" aria-live="polite"/);
  assert.match(template,/id="answer-save-status" role="status" aria-live="polite"/);
  assert.match(template,/وضعیت ذخیره روی سرور جداگانه/);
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

domTest('warning milestones are separate from the visual ticking clock and submission failures stay honest',async()=>{
  const {d,requests,advance,close}=setup({remaining:301});await tick();assert.equal(d.querySelector('#timer-value').textContent,'05:01');assert.equal(d.querySelector('#timer-alert').textContent,'');
  advance(1000);assert.equal(d.querySelector('#timer-value').textContent,'05:00');assert.match(d.querySelector('#timer-alert').textContent,/۵ دقیقه/);
  advance(239000);assert.match(d.querySelector('#timer-alert').textContent,/۵ دقیقه/);assert.equal(d.querySelector('#timer-value').textContent,'01:01');
  advance(1000);assert.match(d.querySelector('#timer-alert').textContent,/۱ دقیقه/);advance(60000);assert.match(d.querySelector('#timer-alert').textContent,/تمام شد/);assert.equal(requests.filter(x=>x.url.endsWith('/submit')).length,1);
  requests.find(x=>x.url.endsWith('/submit')).reject(new Error('offline'));await tick();assert.match(d.querySelector('#timer-alert').textContent,/ارسال ناموفق/);close();
});

domTest('initial short sessions show one appropriate warning without changing the countdown',async()=>{
  for (const [seconds,pattern] of [[250,/۵ دقیقه/],[30,/۱ دقیقه/]]) {const {d,advance,close}=setup({remaining:seconds});await tick();assert.match(d.querySelector('#timer-alert').textContent,pattern);const text=d.querySelector('#timer-alert').textContent;advance(1000);assert.equal(d.querySelector('#timer-alert').textContent,text);close();}
});

domTest('errors, stale acknowledgements and races cannot masquerade as saved answers',async()=>{
  const {w,d,requests,advance,ok,close}=setup({questions:[q(1),q(2)],lastSeq:41});await tick();const a=d.querySelector('#q-1 textarea'),b=d.querySelector('#q-2 textarea'),status=d.querySelector('#answer-save-status');
  a.value='first';a.dispatchEvent(new w.Event('input',{bubbles:true}));b.value='second';b.dispatchEvent(new w.Event('input',{bubbles:true}));assert.match(status.textContent,/در حال ذخیره/);advance(350);assert.equal(JSON.parse(requests[0].options.body).seq,42);assert.equal(JSON.parse(requests[1].options.body).seq,43);
  requests[0].reject(new Error('offline'));ok(requests[1]);await tick();assert.match(status.textContent,/تأیید نشده/);assert.match(d.querySelectorAll('.tk-jump-btn')[0].getAttribute('aria-label'),/ذخیره تأیید نشده/);
  d.querySelector('#submit').click();assert.match(d.querySelector('#modal-text').textContent,/هنوز روی سرور تأیید نشده/);d.querySelector('#modal-cancel').click();
  a.value='retry';a.dispatchEvent(new w.Event('input',{bubbles:true}));advance(350);ok(requests[2],{ok:true,stale:true});await tick();assert.match(status.textContent,/تأیید نشده/);
  a.value='new A';a.dispatchEvent(new w.Event('input',{bubbles:true}));advance(350);a.value='new B';a.dispatchEvent(new w.Event('input',{bubbles:true}));advance(350);ok(requests[4]);await tick();assert.match(status.textContent,/تأیید شدند/);
  requests[3].reject(new Error('late error'));await tick();assert.match(status.textContent,/تأیید شدند/);assert.match(d.querySelector('#q-1 .tk-question-save-status').textContent,/تأیید شد/);close();
});

domTest('a conflicting local draft does not overwrite the server answer or claim it was saved',async()=>{
  const {d,close}=setup({questions:[q(1,'descriptive',{text:'server'}),q(2,'multi_choice',{selected:['a']})],drafts:{1:{text:'unsaved',options:[]},2:{options:['b']}}});await tick();assert.equal(d.querySelector('#q-1 textarea').value,'server');assert.match(d.querySelector('#q-1 .tk-question-save-status').textContent,/با پاسخ سرور متفاوت/);assert.equal(d.querySelector('#q-2 input[value=a]').checked,true);assert.match(d.querySelector('#answer-save-status').textContent,/تأیید نشده/);close();
});

domTest('a malformed local draft does not break exam navigation',async()=>{
  const {d,close}=setup({questions:[q(1,'multi_choice')],drafts:{1:{options:'invalid'}}});await tick();assert.equal(d.querySelectorAll('.tk-jump-btn').length,1);assert.match(d.querySelector('.tk-jump-btn').getAttribute('aria-label'),/بی‌پاسخ/);close();
});
