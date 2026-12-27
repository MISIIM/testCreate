const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
let JSDOM; try { ({JSDOM} = require('jsdom')); } catch {}
const domTest = JSDOM ? test : test.skip;
const root = path.join(__dirname, '..');
const examScript = fs.readFileSync(path.join(root,'web/static/js/exam.js'),'utf8');
const questionScript = fs.readFileSync(path.join(root,'web/static/js/question.js'),'utf8');
const template = fs.readFileSync(path.join(root,'web/templates/question_new.html'),'utf8');

test('the form includes labelled no-JavaScript controls and long description support',()=>{
  assert.match(template,/<fieldset aria-describedby=/);assert.match(template,/name="image_kind" value="described"/);assert.match(template,/name="image_kind" value="decorative"/);assert.match(template,/<label for="image_description">/);assert.match(template,/name="image_description" maxlength="5000"/);
  assert.doesNotMatch(template,/<div id="image-accessibility" hidden/);
});

domTest('exam renders informative, decorative, and legacy images without treating description as HTML',async()=>{
  const ids=['questions','timer','timer-value','progress','save-status','modal','modal-title','modal-text','modal-ok','modal-cancel','qmap','qmap-grid','qcount','navbar','prev','next','pos','submit','submit2'];
  const dom=new JSDOM(`<div class="tk" data-exam="EXAM">${ids.map(id=>`<div id="${id}"></div>`).join('')}</div>`,{url:'https://example.test',runScripts:'outside-only'});
  const w=dom.window,d=w.document;
  const question=(id,desc)=>({id,index:id,score:1,body:'متن',type:'descriptive',options:[],selected:[],image_url:'/media/x',image_description:desc});
  const description='نمودار خطی\n<script>alert(1)</script>';
  const state={status:'in_progress',remaining:1200,questions:[question(1,description),question(2,''),question(3,null)]};
  w.fetch=async()=>({ok:true,status:200,json:async()=>state});w.eval(examScript);await new Promise(r=>setTimeout(r,30));
  const informative=d.querySelector('#q-1 img'), para=d.querySelector('#q-1 .p-image-description');
  assert.equal(informative.getAttribute('aria-describedby'),para.id);assert.equal(para.textContent,description);assert.equal(para.querySelector('script'),null);assert.equal(d.querySelector('#q-2 img').getAttribute('alt'),'');assert.match(d.querySelector('#q-3 img').alt,/ثبت نشده/);w.close();
});

domTest('image metadata controls appear on selection and remain usable without required JS',()=>{
  const dom=new JSDOM(`<form id="qform"><select id="type"><option value="descriptive">text</option></select><div id="options-block"><div id="options"></div></div><span id="correct-hint"></span><input type="file" id="question_image"><div id="image-accessibility"><input type="radio" name="image_kind" value="described"><textarea name="image_description"></textarea></div><div id="image-preview"><img id="image-preview-img"></div><button type="button" id="remove-image"></button><button type="button" id="add-opt"></button><textarea id="body"></textarea></form>`,{url:'https://example.test',runScripts:'outside-only'});
  const w=dom.window,d=w.document;w.URL.createObjectURL=()=> 'blob:test';w.URL.revokeObjectURL=()=>{};w.eval(questionScript);
  assert.equal(d.querySelector('#image-accessibility').hidden,true);
  const file=d.querySelector('#question_image');Object.defineProperty(file,'files',{configurable:true,value:[new w.File(['x'],'a.png',{type:'image/png'})]});file.dispatchEvent(new w.Event('change'));
  assert.equal(d.querySelector('#image-accessibility').hidden,false);Object.defineProperty(file,'files',{configurable:true,value:[]});d.querySelector('#remove-image').click();assert.equal(d.querySelector('#image-accessibility').hidden,true);
  w.close();
});

domTest('image selection handles blank MIME types, preview errors and replacement',()=>{
 const dom=new JSDOM(`<form id="qform"><select id="type"><option value="descriptive">text</option></select><div id="options-block"><div id="options"></div></div><span id="correct-hint"></span><input type="file" id="question_image"><div id="image-accessibility"></div><p id="image-upload-note"></p><div id="image-preview" hidden><img id="image-preview-img"></div><button type="button" id="remove-image"></button><button type="button" id="add-opt"></button><textarea id="body"></textarea></form>`,{url:'https://example.test',runScripts:'outside-only'});
 const w=dom.window,d=w.document,revoked=[];let counter=0;w.URL.createObjectURL=()=>`blob:${++counter}`;w.URL.revokeObjectURL=url=>revoked.push(url);w.eval(questionScript);
 const file=d.querySelector('#question_image'), img=d.querySelector('#image-preview-img'), note=d.querySelector('#image-upload-note');
 const choose=f=>{Object.defineProperty(file,'files',{configurable:true,value:f?[f]:[]});file.dispatchEvent(new w.Event('change'));};
 choose(new w.File(['x'],'picture.JPG'));assert.equal(d.querySelector('#image-preview').hidden,false);assert.equal(img.getAttribute('src'),'blob:1');
 choose(new w.File(['x'],'next.jpg',{type:'image/jpg'}));assert.deepEqual(revoked,['blob:1']);assert.equal(img.getAttribute('src'),'blob:2');
 img.dispatchEvent(new w.Event('error'));assert.equal(d.querySelector('#image-preview').hidden,true);assert.equal(img.hasAttribute('src'),false);assert.match(note.textContent,/قابل نمایش نیست/);assert.deepEqual(revoked,['blob:1','blob:2']);
 choose(new w.File(['x'],'bad.gif',{type:'image/gif'}));assert.equal(d.querySelector('#image-preview').hidden,true);assert.match(note.textContent,/PNG یا JPEG/);
 choose(null);assert.equal(note.textContent,'');w.close();
});

domTest('image preparation falls back to an image element when createImageBitmap fails',async()=>{
 const dom=new JSDOM('<body></body>',{url:'https://example.test',runScripts:'outside-only'}),w=dom.window;
 let revoked='';w.createImageBitmap=async()=>{throw Error('unsupported')};w.URL.createObjectURL=()=> 'blob:fallback';w.URL.revokeObjectURL=u=>{revoked=u};
 w.Image=class { constructor(){this.width=400;this.height=300;} set src(v){this._src=v;queueMicrotask(()=>this.onload());} };
 w.eval(fs.readFileSync(path.join(root,'web/static/js/uploads.js'),'utf8'));
 const f=new w.File(['image'],'example.jpg',{type:'image/jpg'});assert.equal(await w.OmegaPrepareQuestionImage(f),f);assert.equal(revoked,'blob:fallback');w.close();
});

domTest('pasting and dropping images assigns real files; plain text and unsupported browsers are safe',()=>{
 const dom=new JSDOM(`<form id="qform"><select id="type"><option value="descriptive">text</option></select><div id="options-block"><div id="options"></div></div><span id="correct-hint"></span><label id="image-dropzone"><input type="file" id="question_image"></label><div id="image-accessibility"></div><p id="image-upload-note"></p><div id="image-preview" hidden><img id="image-preview-img"><button type="button" id="change-image"></button><button type="button" id="remove-image"></button></div><button type="button" id="add-opt"></button><textarea id="body"></textarea></form>`,{url:'https://example.test',runScripts:'outside-only'});
 const w=dom.window,d=w.document,file=d.querySelector('#question_image');let files=[];
 Object.defineProperty(file,'files',{configurable:true,get(){return files},set(value){files=Array.from(value)}});
 w.DataTransfer=class{constructor(){this.files=[];this.items={add:f=>this.files.push(f)}}};
 w.URL.createObjectURL=()=> 'blob:preview';w.URL.revokeObjectURL=()=>{};w.eval(questionScript);
 const form=d.querySelector('#qform'), zone=d.querySelector('#image-dropzone'),note=d.querySelector('#image-upload-note');
 const text=new w.Event('paste',{bubbles:true,cancelable:true});Object.defineProperty(text,'clipboardData',{value:{items:[]}});form.dispatchEvent(text);assert.equal(text.defaultPrevented,false);
 const image=new w.File(['image'],'image.png',{type:'image/png'});const paste=new w.Event('paste',{bubbles:true,cancelable:true});Object.defineProperty(paste,'clipboardData',{value:{items:[{kind:'file',type:'image/png',getAsFile:()=>image}]}});form.dispatchEvent(paste);
 assert.equal(paste.defaultPrevented,true);assert.equal(file.files[0],image);assert.equal(d.querySelector('#image-preview').hidden,false);assert.equal(zone.classList.contains('has-image'),true);
 const dropped=new w.File(['x'],'other.jpg',{type:'image/jpeg'}),drop=new w.Event('drop',{bubbles:true,cancelable:true});Object.defineProperty(drop,'dataTransfer',{value:{files:[dropped]}});zone.dispatchEvent(drop);assert.equal(file.files[0],dropped);
 delete w.DataTransfer;const unsupported=new w.Event('paste',{bubbles:true,cancelable:true});Object.defineProperty(unsupported,'clipboardData',{value:{items:[{kind:'file',type:'image/png',getAsFile:()=>image}]}});form.dispatchEvent(unsupported);assert.equal(file.files[0],dropped);assert.match(note.textContent,/مرورگر/);w.close();
});
