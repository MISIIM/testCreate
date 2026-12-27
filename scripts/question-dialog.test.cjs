'use strict';
const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const {JSDOM} = require('jsdom');
const root = path.join(__dirname,'..');
const question = fs.readFileSync(path.join(root,'web/static/js/question.js'),'utf8');
const dialogJS = fs.readFileSync(path.join(root,'web/static/js/question-dialog.js'),'utf8');
const template = fs.readFileSync(path.join(root,'web/templates/question_new.html'),'utf8').replace(/\{\{[\s\S]*?\}\}/g,'');
const tick = () => new Promise(r => setTimeout(r, 0));
function setup(post) {
 const dom = new JSDOM(`<!doctype html><section id="questions"><a data-question-open href="/app/exams/1/questions/new">Add</a></section><p id="question-list-status"></p><dialog id="question-dialog"><button data-question-close>Close</button><p id="question-dialog-error" hidden></p><p id="question-dialog-status"></p><div id="question-dialog-content"></div></dialog>`,{url:'https://example.test/app/exams/1',runScripts:'outside-only',pretendToBeVisual:true});
 const w=dom.window, d=w.document, dlg=d.querySelector('dialog');
 dlg.showModal=function(){this.setAttribute('open','');}; dlg.close=function(){this.removeAttribute('open');};
 w.confirm=()=>false; w.alert=()=>{};
 w.fetch=async (url,opts={})=>{
  if(opts.method==='POST') return post(url,opts);
  if(String(url).endsWith('/questions/new')) return {ok:true,redirected:false,text:async()=>template};
  return {ok:true,redirected:false,text:async()=>'<section id="questions"><a data-question-open href="/app/exams/1/questions/new">Add</a><p id="new-question">Saved</p></section>'};
 };
 w.eval(question); w.eval(dialogJS);
 return {w,d,dlg,close:()=>w.close()};
}
async function open(page) {page.d.querySelector('[data-question-open]').click(); await tick(); await tick(); assert.ok(page.d.querySelector('#qform'));}
function fill(page) {
 const {d,w}=page; const type=d.querySelector('#type'); type.value='descriptive'; type.dispatchEvent(new w.Event('change',{bubbles:true}));
 const body=d.querySelector('#body'); body.value='Question'; body.dispatchEvent(new w.Event('input',{bubbles:true})); d.querySelector('#score').value='1';
}
function submit(page,again) {
 const form=page.d.querySelector('#qform'), button=again ? [...form.querySelectorAll('button[type=submit]')].find(b=>b.value==='again') : form.querySelector('button[type=submit]');
 form.dispatchEvent(new page.w.SubmitEvent('submit',{bubbles:true,cancelable:true,submitter:button}));
}
const response=(status,result)=>({ok:status>=200&&status<300,status,redirected:false,headers:{get:()=> 'application/json'},json:async()=>result});
test('opens the existing form, guards unsaved edits and saves another question without navigation',async()=>{
 let calls=0; const p=setup(async()=>{calls++;return response(201,{created:true});});
 await open(p); assert.equal(p.d.activeElement.id,'type'); fill(p); p.d.querySelector('#score').value='2.5';
 p.d.querySelector('[data-question-close]').click(); assert.equal(p.dlg.open,true);
 submit(p,true); await tick(); await tick(); assert.equal(calls,1); assert.ok(p.d.querySelector('#new-question')); assert.equal(p.dlg.open,true); assert.equal(p.d.querySelector('#body').value,''); assert.equal(p.d.querySelector('#score').value,'2.5'); assert.equal(p.d.activeElement.id,'body'); assert.match(p.d.querySelector('#question-dialog-status').textContent,/سؤال ذخیره شد/); assert.ok([...p.d.querySelectorAll('#qform button')].some(b=>b.type==='button'&&b.textContent==='انصراف'));
 fill(p); submit(p,false); await tick(); await tick(); assert.equal(calls,2); assert.equal(p.dlg.open,false); assert.ok(p.d.activeElement.hasAttribute('data-question-open')); p.close();
});
test('server validation keeps values and connects the field to its error',async()=>{
 const p=setup(async()=>response(422,{message:'Invalid',errors:[{Field:'body',Msg:'Required'}]})); await open(p); fill(p); submit(p,false); await tick(); await tick();
 assert.equal(p.d.querySelector('#body').value,'Question'); assert.match(p.d.querySelector('#body').getAttribute('aria-describedby'),/dialog-error-body/); assert.equal(p.d.querySelector('#dialog-error-body').textContent,'Required'); assert.equal(p.dlg.open,true); p.close();
});
test('an uncertain network result blocks re-submission until the list is reviewed',async()=>{
 let calls=0; const p=setup(async()=>{calls++;throw Error('network');}); await open(p); fill(p); submit(p,false); await tick(); await tick(); submit(p,false); await tick();
 assert.equal(calls,1); assert.match(p.d.querySelector('#question-dialog-error').textContent,/نتیجه ذخیره مشخص نیست/); assert.equal(p.d.querySelector('button[type=submit]').disabled,true); p.close();
});
test('sends the CSRF token in the header for multipart image requests',async()=>{
 let headers;const p=setup(async(_url,opts)=>{headers=opts.headers;return response(201,{created:true});});
 await open(p);fill(p);p.d.querySelector('[name="_csrf"]').value='token-for-test';submit(p,false);await tick();await tick();
 assert.equal(headers['X-CSRF-Token'],'token-for-test');assert.equal(headers['X-Question-Dialog'],'1');p.close();
});
test('shows preparation failures without submitting or blocking a retry',async()=>{
 let calls=0;const p=setup(async()=>{calls++;return response(201,{created:true});});await open(p);fill(p);
 const input=p.d.querySelector('#question_image');Object.defineProperty(input,'files',{configurable:true,value:[new p.w.File(['x'],'image.png',{type:'image/png'})]});
 p.w.OmegaPrepareQuestionImage=async()=>{throw new Error('خطای تست تصویر')};submit(p,false);await tick();
 assert.equal(calls,0);assert.equal(p.d.querySelector('#question-dialog-error').textContent,'خطای تست تصویر');assert.equal(p.d.querySelector('button[type=submit]').disabled,false);p.close();
});
test('displays a definite server upload rejection and allows correction',async()=>{
 let calls=0;const p=setup(async()=>{calls++;return response(413,{message:'تصویر خیلی بزرگ است'});});await open(p);fill(p);submit(p,false);await tick();await tick();
 assert.equal(p.d.querySelector('#question-dialog-error').textContent,'تصویر خیلی بزرگ است');assert.equal(p.d.querySelector('button[type=submit]').disabled,false);submit(p,false);await tick();assert.equal(calls,2);p.close();
});
