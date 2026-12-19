const {test}=require('node:test');
const assert=require('node:assert/strict');
const fs=require('node:fs');
const {JSDOM}=require('jsdom');
const script=fs.readFileSync('web/static/js/survey-charts.js','utf8');
const html=`<form id="survey-comparison-form"><details><input type="checkbox" name="compare_item" value="1"></details><p id="survey-comparison-error"></p></form><div data-chart-context data-survey-title="Survey" data-chart-scope="item" data-chart-filter="all"><section data-survey-chart><h3 data-chart-title>Chart</h3><p data-chart-description>Description</p><p data-chart-detail>Details</p><div data-chart-row data-chart-width="50"><span data-chart-label>Option</span><progress></progress><span data-chart-value>50% 1/2</span></div><button data-chart-download hidden></button><span data-chart-status></span></section></div>`;
function setup(fail=false){
 const dom=new JSDOM(html,{runScripts:'outside-only',url:'https://example.test'});const w=dom.window;let texts=[], revoked=[], clicks=[];
 const ctx={measureText:s=>({width:s.length*12}),fillRect(){},fillText(s){texts.push(s)}};
 w.HTMLCanvasElement.prototype.getContext=()=>ctx;
 w.HTMLCanvasElement.prototype.toBlob=function(cb){cb(fail?null:new w.Blob(['png'],{type:'image/png'}))};
 w.URL.createObjectURL=()=> 'blob:test';w.URL.revokeObjectURL=s=>revoked.push(s);w.HTMLAnchorElement.prototype.click=function(){clicks.push({href:this.href,download:this.download})};
 w.setTimeout=(cb)=>{cb()};w.eval(script);return {dom,w,texts,revoked,clicks};
}
test('PNG contains aggregate metadata and values and revokes its URL',async()=>{const {w,texts,revoked,clicks}=setup();const b=w.document.querySelector('[data-chart-download]');assert.equal(b.hidden,false);b.click();await new Promise(resolve=>setImmediate(resolve));assert.equal(clicks[0].download,'survey-chart.png');assert.deepEqual(revoked,['blob:test']);for(const s of ['Survey','Chart','Description','Details','Option','50% 1/2'])assert.ok(texts.some(t=>t.includes(s)),s);assert.match(w.document.querySelector('[data-chart-status]').textContent,/محرمانگی/)});
test('PNG errors are visible and button recovers',async()=>{const {w}=setup(true);const b=w.document.querySelector('[data-chart-download]');b.click();await new Promise(resolve=>setImmediate(resolve));assert.equal(b.disabled,false);assert.match(w.document.querySelector('[data-chart-status]').textContent,/ممکن نشد/)});
test('comparison selection is bounded and keyboard-visible',()=>{const {w}=setup();const f=w.document.querySelector('form');let ev=new w.Event('submit',{cancelable:true});f.dispatchEvent(ev);assert.equal(ev.defaultPrevented,true);assert.equal(f.querySelector('details').open,true);assert.match(f.querySelector('[role],#survey-comparison-error').textContent,/۱۰/);f.querySelector('input').checked=true;ev=new w.Event('submit',{cancelable:true});f.dispatchEvent(ev);assert.equal(ev.defaultPrevented,false);for(let i=0;i<10;i++){const input=w.document.createElement('input');input.type='checkbox';input.name='compare_item';input.checked=true;f.appendChild(input)}ev=new w.Event('submit',{cancelable:true});f.dispatchEvent(ev);assert.equal(ev.defaultPrevented,true)});
