const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const root = path.join(__dirname, '..');
const css = fs.readFileSync(path.join(root, 'web/static/css/checkbox.css'), 'utf8');
const exam = fs.readFileSync(path.join(root, 'web/static/css/exam.css'), 'utf8');
const questionJS = fs.readFileSync(path.join(root, 'web/static/js/question.js'), 'utf8');
const styles = ['app.css','forms.css','panel.css','auth.css','checkbox.css'].map(name=>fs.readFileSync(path.join(root,'web/static/css',name),'utf8')).join('\n');
// Optional DOM tests: npm install --prefix /tmp/omega-js-test jsdom@26
// NODE_PATH=/tmp/omega-js-test/node_modules node --test scripts/checkbox-style.test.cjs
let JSDOM;
try { ({JSDOM} = require('jsdom')); } catch (_) { /* static tests remain available */ }
const domTest = JSDOM ? test : test.skip;

test('shared checkboxes include checked, partial, disabled, focus and forced-colors states', () => {
  for (const selector of ['input[type="checkbox"]:checked','input[type="checkbox"]:indeterminate','input[type="checkbox"]:disabled','input[type="checkbox"]:focus-visible']) assert.ok(css.includes(selector), selector);
  assert.match(css, /data:image\/svg\+xml/); assert.match(css, /forced-colors:\s*active/); assert.match(css, /appearance:\s*auto/);
  assert.doesNotMatch(exam, /\.tk-opt\s+input\s*\{/); assert.match(exam, /\.tk-opt input\[type="radio"\]/);
});

domTest('same size and styling in group, settings, question editor and exam; radio stays circular', () => {
  const dom = new JSDOM(`<style>${styles}\n${exam}</style>
    <label class="group-check"><input type="checkbox" id="group"></label>
    <label class="p-check"><input type="checkbox" id="settings"></label>
    <label class="p-correct-choice"><input type="checkbox" id="editor"></label>
    <label class="tk-opt"><input type="checkbox" id="exam"></label>
    <label class="tk-opt"><input type="radio" id="radio"></label>`);
  const w=dom.window;
  for (const id of ['group','settings','editor','exam']) {
    const style=w.getComputedStyle(w.document.getElementById(id));
    assert.equal(style.width,'21px',id);assert.equal(style.height,'21px',id);assert.equal(style.appearance,'none',id);assert.equal(style.borderRadius,'6px',id);
  }
  const radio=w.getComputedStyle(w.document.getElementById('radio'));
  assert.equal(radio.appearance,'none');assert.equal(radio.width,'21px');assert.equal(radio.height,'21px');assert.equal(radio.borderRadius,'50%');w.close();
});

domTest('labels, keyboard focus, required validation, disabled and native form submission still work', () => {
  const dom=new JSDOM(`<style>${styles}</style><form><label for="a">عضو</label><input id="a" name="member" type="checkbox" required><input id="b" type="checkbox" name="disabled" checked disabled></form>`, {url:'https://example.test'});
  const w=dom.window,d=w.document,form=d.querySelector('form'),a=d.querySelector('#a');
  assert.equal(form.checkValidity(),false);a.focus();assert.equal(d.activeElement,a);
  d.querySelector('label').click();assert.equal(a.checked,true);assert.equal(form.checkValidity(),true);
  assert.equal(new w.FormData(form).get('member'),'on');assert.equal(new w.FormData(form).has('disabled'),false);
  assert.equal(w.getComputedStyle(d.querySelector('#b')).cursor,'not-allowed');
  a.indeterminate=true;assert.equal(a.indeterminate,true);a.click();assert.equal(a.indeterminate,false);w.close();
});

domTest('question editor switches and creates correctly styled multi-choice inputs without changing radio behavior', () => {
  const dom=new JSDOM(`<style>${styles}</style><form id="qform"><select id="type"><option value="single_choice">single</option><option value="multi_choice">multi</option><option value="descriptive">text</option></select><div id="options-block"><div id="options"><div class="p-question-option"><label class="p-correct-choice"><input type="radio" name="opt_correct" value="0"></label><input name="opt_text"></div><div class="p-question-option"><label class="p-correct-choice"><input type="radio" name="opt_correct" value="1"></label><input name="opt_text"></div></div></div><span id="correct-hint"></span><input type="file" id="question_image"><div id="image-preview"><img id="image-preview-img"></div><button type="button" id="remove-image"></button><button type="button" id="add-opt"></button><textarea id="body"></textarea></form>`, {url:'https://example.test',runScripts:'outside-only'});
  const w=dom.window,d=w.document;w.eval(questionJS);
  const type=d.querySelector('#type');type.value='multi_choice';type.dispatchEvent(new w.Event('change'));
  let choices=Array.from(d.querySelectorAll('[name="opt_correct"]'));assert.equal(choices[0].type,'checkbox');choices[0].checked=true;choices[1].checked=true;assert.equal(choices.filter(x=>x.checked).length,2);assert.equal(w.getComputedStyle(choices[0]).width,'21px');
  d.querySelector('#add-opt').click();choices=Array.from(d.querySelectorAll('[name="opt_correct"]'));assert.equal(choices[2].type,'checkbox');assert.equal(w.getComputedStyle(choices[2]).width,'21px');
  type.value='single_choice';type.dispatchEvent(new w.Event('change'));assert.ok(choices.every(x=>x.type==='radio'));assert.ok(choices.filter(x=>x.checked).length<=1);assert.equal(w.getComputedStyle(choices[0]).appearance,'none');assert.equal(w.getComputedStyle(choices[0]).borderRadius,'50%');w.close();
});

domTest('multi-choice exam controls keep autosave and single-choice radios work', async () => {
  const ids=['questions','timer','timer-value','progress','save-status','modal','modal-title','modal-text','modal-ok','modal-cancel','qmap','qmap-grid','qcount','navbar','prev','next','pos','submit','submit2'];
  const dom=new JSDOM(`<style>${styles}\n${exam}</style><div class="tk" data-exam="EXAM">${ids.map(id=>`<div id="${id}"></div>`).join('')}</div>`,{url:'https://example.test',runScripts:'outside-only'});
  const w=dom.window,d=w.document,calls=[];
  const state={status:'in_progress',remaining:1200,questions:[{id:10,index:1,score:1,body:'multi',type:'multi_choice',options:[{id:'a',text:'A'},{id:'b',text:'B'}],selected:[]},{id:11,index:2,score:1,body:'single',type:'single_choice',options:[{id:'c',text:'C'},{id:'d',text:'D'}],selected:[]}]};
  w.fetch=async (url,options)=>{calls.push({url,options});return {ok:true,status:200,json:async()=>url.endsWith('/state')?state:{}}};
  w.eval(fs.readFileSync(path.join(root,'web/static/js/exam.js'),'utf8'));
  await new Promise(resolve=>setTimeout(resolve,20));
  const multi=d.querySelectorAll('#q-10 input');assert.equal(multi.length,2);assert.equal(multi[0].type,'checkbox');
  assert.equal(w.getComputedStyle(multi[0]).width,'21px');multi[0].click();multi[1].click();assert.equal(d.querySelectorAll('#q-10 input:checked').length,2);
  await new Promise(resolve=>setTimeout(resolve,400));
  const sent=calls.filter(call=>call.url.endsWith('/answer'));assert.equal(sent.length,1);assert.deepEqual(JSON.parse(sent[0].options.body).options,['a','b']);
  const radio=d.querySelectorAll('#q-11 input');assert.equal(radio[0].type,'radio');radio[0].click();radio[1].click();assert.equal(d.querySelectorAll('#q-11 input:checked').length,1);assert.equal(w.getComputedStyle(radio[0]).appearance,'none');assert.equal(w.getComputedStyle(radio[0]).width,'21px');assert.equal(w.getComputedStyle(radio[0]).borderRadius,'50%');
  await new Promise(resolve=>setTimeout(resolve,400));
  const savedRadio=calls.filter(call=>call.url.endsWith('/answer')).at(-1);assert.deepEqual(JSON.parse(savedRadio.options.body).options,['d']);w.close();
});

test('radio rules include checked dot, focus, disabled and native forced-colors fallback', () => {
  for (const selector of ['input[type="radio"]:checked','input[type="radio"]:disabled','input[type="radio"]:focus-visible']) assert.ok(css.includes(selector), selector);
  assert.match(css, /input\[type="radio"\]\s*\{\s*border-radius:\s*50%/);
  assert.match(css, /input\[type="radio"\]:checked\s*\{\s*background-image:\s*radial-gradient/);
  assert.match(css, /-webkit-appearance:\s*radio/);
});

domTest('radio controls are circular and uniform across themes and contexts, preserving form semantics', () => {
  for (const theme of ['light','dark']) {
    const dom=new JSDOM(`<html data-theme="${theme}"><head><style>${styles}\n${exam}</style></head><body><form>
      <label class="p-correct-choice" for="r1">One</label><input id="r1" name="answer" type="radio" value="one" required>
      <label class="tk-opt" for="r2">Two <input id="r2" name="answer" type="radio" value="two"></label>
      <input class="u-opt-check" type="radio" name="disabled" value="excluded" checked disabled>
      </form></body></html>`, {url:'https://example.test'});
    const w=dom.window,d=w.document,form=d.querySelector('form'),a=d.querySelector('#r1'),b=d.querySelector('#r2');
    for (const input of d.querySelectorAll('input')) {
      const style=w.getComputedStyle(input);assert.equal(style.width,'21px');assert.equal(style.height,'21px');assert.equal(style.borderRadius,'50%');assert.equal(style.appearance,'none');
    }
    assert.equal(form.checkValidity(),false);a.focus();assert.equal(d.activeElement,a);
    d.querySelector('[for="r1"]').click();assert.equal(a.checked,true);assert.equal(form.checkValidity(),true);assert.equal(new w.FormData(form).get('answer'),'one');
    b.click();assert.equal(a.checked,false);assert.equal(b.checked,true);assert.equal(new w.FormData(form).get('answer'),'two');assert.equal(new w.FormData(form).has('disabled'),false);
    assert.equal(w.getComputedStyle(d.querySelector('[disabled]')).cursor,'not-allowed');w.close();
  }
});
