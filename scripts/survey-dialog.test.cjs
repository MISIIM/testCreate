'use strict';
const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const {JSDOM} = require('jsdom');
const root = path.join(__dirname, '..');
const script = fs.readFileSync(path.join(root,'web/static/js/survey-question-dialog.js'),'utf8');
const template = fs.readFileSync(path.join(root,'web/templates/survey_question_new.html'),'utf8').replace(/\{\{[\s\S]*?\}\}/g,'');
const tick=()=>new Promise(resolve=>setTimeout(resolve,0));
function page(post) {
 const dom=new JSDOM(`<!doctype html><section id="survey-questions"><a data-survey-question-open href="/app/surveys/1/questions/new">Add</a></section><p id="survey-question-list-status"></p><dialog id="survey-question-dialog"><button data-survey-question-close>Close</button><p id="survey-question-error" hidden></p><p id="survey-question-status"></p><div id="survey-question-content"></div></dialog>`,{url:'https://example.test/app/surveys/1',runScripts:'outside-only',pretendToBeVisual:true});
 const w=dom.window,d=w.document,dialog=d.querySelector('dialog');dialog.showModal=function(){this.setAttribute('open','');};dialog.close=function(){this.removeAttribute('open');};w.confirm=()=>false;
 w.fetch=async(url,opts={})=>{if(opts.method==='POST')return post();if(String(url).endsWith('/questions/new'))return {ok:true,redirected:false,text:async()=>template};return {ok:true,redirected:false,text:async()=>'<section id="survey-questions"><a data-survey-question-open href="/app/surveys/1/questions/new">Add</a><p id="saved">Saved</p></section>'};};w.eval(script);return {w,d,dialog,close:()=>w.close()};
}
const response=(status,data)=>({ok:status>=200&&status<300,redirected:false,headers:{get:()=> 'application/json'},json:async()=>data});
async function open(p){p.d.querySelector('[data-survey-question-open]').click();await tick();await tick();assert.ok(p.d.querySelector('#survey-question-form'));}
function change(p){let input=p.d.querySelector('#survey-question-body');input.value='Test';input.dispatchEvent(new p.w.Event('input',{bubbles:true}));}
function submit(p,again){const f=p.d.querySelector('form'),b=again?[...f.querySelectorAll('button[type=submit]')].find(x=>x.value==='again'):f.querySelector('button[type=submit]');f.dispatchEvent(new p.w.SubmitEvent('submit',{bubbles:true,cancelable:true,submitter:b}));}
test('dialog guards unsaved changes and updates the question list without navigation',async()=>{const p=page(async()=>response(201,{created:true}));await open(p);change(p);p.d.querySelector('[data-survey-question-close]').click();assert.equal(p.dialog.open,true);submit(p,true);await tick();await tick();assert.ok(p.d.querySelector('#saved'));assert.equal(p.dialog.open,true);assert.equal(p.d.querySelector('#survey-question-body').value,'');change(p);submit(p,false);await tick();await tick();assert.equal(p.dialog.open,false);assert.ok(p.d.activeElement.hasAttribute('data-survey-question-open'));p.close();});
test('validation errors preserve input; uncertain network errors disable retry',async()=>{let calls=0;const p=page(async()=>++calls===1?response(422,{error:'Invalid'}):Promise.reject(Error('offline')));await open(p);change(p);submit(p,false);await tick();await tick();assert.equal(p.d.querySelector('#survey-question-body').value,'Test');assert.equal(p.d.querySelector('#survey-question-error').textContent,'Invalid');submit(p,false);await tick();await tick();submit(p,false);await tick();assert.equal(calls,2);assert.equal(p.d.querySelector('button[type=submit]').disabled,true);assert.match(p.d.querySelector('#survey-question-error').textContent,/نتیجه ذخیره مشخص نیست/);p.close();});
