const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
let JSDOM; try { ({JSDOM} = require('jsdom')); } catch {}
const domTest = JSDOM ? test : test.skip;
const root = path.join(__dirname, '..');
const template = fs.readFileSync(path.join(root, 'web/templates/exam_new.html'), 'utf8');
const script = fs.readFileSync(path.join(root, 'web/static/js/exam-create.js'), 'utf8');

function fixture() {
  return `<form class="p-exam-form" method="post" novalidate>
    <input name="exam_options_present" value="1">
    <details data-setting="access"><summary>دسترسی <span data-summary="access">برای مشاهده تنظیمات باز کنید</span></summary>
      <select name="access_mode"><option value="open">آزاد</option><option value="password">رمز</option></select>
      <input type="checkbox" name="one_attempt_only"></details>
    <details data-setting="questions"><summary>سؤال‌ها <span data-summary="questions">برای مشاهده تنظیمات باز کنید</span></summary>
      <select name="allow_back"><option value="yes">فعال</option><option value="no">غیرفعال</option></select>
      <select name="negative_ratio"><option value="0">ندارد</option><option value="0.5">نصف (۰٫۵)</option></select>
      <input type="checkbox" name="show_result" checked><input type="checkbox" name="shuffle" checked></details>
    <details data-setting="monitor"><summary>نظارت <span data-summary="monitor">برای مشاهده تنظیمات باز کنید</span></summary>
      <select name="monitor_mode"><option value="off">خاموش</option><option value="count" selected>ثبت</option><option value="terminate">قطع</option></select>
      <div data-monitor-limit><input name="monitor_limit" type="number" min="0" max="100" value="3"></div></details>
    <section data-exam-review hidden><span data-review="access"></span><span data-review="questions"></span><span data-review="monitor"></span><p data-review-warning hidden>خطای احتمالی</p></section>
    <button type="submit">ساخت</button></form>`;
}
function setup(enhance = true) {
  const dom = new JSDOM(fixture(), {url:'https://example.test/app/exams/new', runScripts:'outside-only'});
  if (enhance) dom.window.eval(script);
  return dom;
}
function change(w, el, value) { el.value = value; el.dispatchEvent(new w.Event('change', {bubbles:true})); }

test('form keeps native details, server POST, fallback instructions and review locked until enhanced', () => {
  assert.match(template, /<form class="p-form p-exam-form" method="post" action="\/app\/exams" novalidate>/);
  for (const name of ['access', 'questions', 'monitor']) {
    assert.match(template, new RegExp(`<details[^>]*data-setting="${name}"`));
    assert.match(template, new RegExp(`data-summary="${name}"`));
    assert.match(template, new RegExp(`data-review="${name}"`));
  }
  assert.match(template, /data-exam-review hidden/);
  assert.match(template, /<noscript>/);
  assert.match(template, /fieldErr \$d.Errors "allow_back"}}open/);
  assert.match(template, /fieldErr \$d.Errors "monitor"}}open/);
});

domTest('without JavaScript controls remain available and their unchanged defaults are submitted', () => {
  const dom = setup(false), d=dom.window.document, form=d.querySelector('form');
  assert.equal(form.noValidate,true);
  assert.equal(d.querySelector('[data-exam-review]').hidden, true);
  assert.equal(d.querySelector('[data-monitor-limit]').hidden, false);
  const data = new dom.window.FormData(form);
  assert.equal(data.get('monitor_mode'), 'count'); assert.equal(data.get('monitor_limit'), '3');
  assert.equal(data.get('allow_back'), 'yes'); assert.equal(data.get('show_result'), 'on'); assert.equal(data.get('shuffle'), 'on');
  assert.equal(data.has('one_attempt_only'), false); dom.window.close();
});

domTest('summaries and review reflect all controls, and limit is hidden only when appropriate', () => {
  const dom=setup(), w=dom.window, d=w.document, form=d.querySelector('form');
  assert.equal(form.noValidate,false);
  assert.equal(d.querySelector('[data-exam-review]').hidden,false);
  assert.equal(d.querySelector('[data-monitor-limit]').hidden,true);
  assert.match(d.querySelector('[data-review=monitor]').textContent,/فقط ثبت تعداد/);
  change(w,form.elements.access_mode,'password'); form.elements.one_attempt_only.checked=true;
  form.elements.one_attempt_only.dispatchEvent(new w.Event('change',{bubbles:true}));
  change(w,form.elements.allow_back,'no'); change(w,form.elements.negative_ratio,'0.5');
  form.elements.show_result.checked=false; form.elements.shuffle.checked=false; form.elements.shuffle.dispatchEvent(new w.Event('change',{bubbles:true}));
  change(w,form.elements.monitor_mode,'terminate'); change(w,form.elements.monitor_limit,'0');
  assert.equal(d.querySelector('[data-monitor-limit]').hidden,false);
  assert.equal(d.querySelector('[data-review-warning]').hidden,false);
  assert.match(d.querySelector('[data-review=access]').textContent,/فهرست مجاز با رمز.*یک‌بار/);
  assert.match(d.querySelector('[data-review=questions]').textContent,/بازگشت غیرفعال.*ترتیب تصادفی غیرفعال.*نمایش فوری نتیجه غیرفعال.*نصف/);
  assert.match(d.querySelector('[data-summary=monitor]').textContent,/بیش از ۰ خروج/);
  let data=new w.FormData(form); assert.equal(data.get('monitor_limit'),'0'); assert.equal(data.get('monitor_mode'),'terminate'); assert.equal(data.get('allow_back'),'no');
  change(w,form.elements.monitor_mode,'off'); assert.equal(d.querySelector('[data-monitor-limit]').hidden,true); assert.equal(d.querySelector('[data-review-warning]').hidden,true);
  assert.equal(new w.FormData(form).get('monitor_limit'),'0');
  change(w,form.elements.monitor_mode,'terminate'); assert.equal(form.elements.monitor_limit.value,'0');
  dom.window.close();
});

domTest('an invalid limit remains visible and native validation opens its collapsed section', () => {
  const dom=setup(), w=dom.window, d=w.document, form=d.querySelector('form');
  change(w,form.elements.monitor_mode,'terminate'); change(w,form.elements.monitor_limit,'101');
  change(w,form.elements.monitor_mode,'count');
  assert.equal(d.querySelector('[data-monitor-limit]').hidden,false);
  assert.equal(d.querySelector('[data-setting=monitor]').open,false);
  assert.equal(form.checkValidity(),false);
  assert.equal(d.querySelector('[data-setting=monitor]').open,true);
  dom.window.close();
});


domTest('a server-side limit error stays visible even when number input sanitizes the value', () => {
  const dom=setup(false), w=dom.window, form=w.document.querySelector('form');
  form.elements.monitor_limit.value=''; form.elements.monitor_limit.setAttribute('aria-invalid','true');
  w.eval(script);
  assert.equal(w.document.querySelector('[data-monitor-limit]').hidden,false);
  dom.window.close();
});
