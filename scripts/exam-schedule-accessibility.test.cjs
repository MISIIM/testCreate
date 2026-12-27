const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
let JSDOM; try { ({JSDOM} = require('jsdom')); } catch {}
const domTest = JSDOM ? test : test.skip;
const root = path.join(__dirname, '..');
const script = fs.readFileSync(path.join(root, 'web/static/js/datepicker.js'), 'utf8');
const create = fs.readFileSync(path.join(root, 'web/templates/exam_new.html'), 'utf8');
const detail = fs.readFileSync(path.join(root, 'web/templates/exam_detail.html'), 'utf8');

test('both forms keep real labelled inputs and normal server-side POST fallbacks', () => {
  for (const [html, prefix] of [[create, ''], [detail, 'schedule_']]) {
    for (const part of ['starts', 'ends']) for (const kind of ['date', 'time']) {
      const id = `${prefix}${part}_${kind}`;
      assert.ok(html.includes(`<label for="${id}">`), id);
      assert.match(html, new RegExp(`id="${id}" name="${part}_${kind}" data-j${kind}`));
      assert.ok(html.includes(`data-pick="${id}"`), id);
    }
    assert.match(html, /<form[^>]*method="post"/);
  }
});

domTest('date and time picker still populate labelled editable inputs', async () => {
  const dom = new JSDOM(`<form><label for="starts_date">تاریخ شروع</label><input id="starts_date" name="starts_date" data-jdate value="1404/09/12"><button type="button" data-pick="starts_date">date</button><label for="starts_time">ساعت شروع</label><input id="starts_time" name="starts_time" data-jtime value="09:30"><button type="button" data-pick="starts_time">time</button></form>`, {url:'https://example.test',runScripts:'outside-only',pretendToBeVisual:true});
  const w=dom.window,d=w.document; w.eval(script);
  if (d.readyState==='loading') await new Promise(resolve=>d.addEventListener('DOMContentLoaded',resolve,{once:true}));
  d.querySelector('[data-pick=starts_date]').click(); assert.equal(d.querySelector('#starts_date').getAttribute('aria-expanded'),'true');
  d.querySelector('[data-day="5"]').click(); assert.match(d.querySelector('#starts_date').value,/۰۵$/); assert.equal(d.querySelector('#starts_date').getAttribute('aria-expanded'),'false');
  d.querySelector('[data-pick=starts_time]').click(); d.querySelector('[data-time="12:30"]').click(); assert.equal(d.querySelector('#starts_time').value,'۱۲:۳۰');
  d.querySelector('#starts_time').value='17:45'; assert.equal(d.querySelector('#starts_time').value,'17:45'); w.close();
});

domTest('calendar uses Tehran date across midnight and a correct weekday grid', async () => {
  const dom = new JSDOM('<input id="date" data-jdate><button type="button" data-pick="date">date</button>', {url:'https://example.test',runScripts:'outside-only',pretendToBeVisual:true});
  const w=dom.window, NativeDate=w.Date;
  w.Date=class extends NativeDate { constructor(...args) { super(...(args.length ? args : ['2025-03-20T20:45:00Z'])); } };
  w.eval(script);
  if(w.document.readyState==='loading') await new Promise(resolve=>w.document.addEventListener('DOMContentLoaded',resolve,{once:true}));
  w.document.querySelector('[data-pick=date]').click();
  assert.equal(w.document.querySelector('.jdp-title').textContent,'فروردین ۱۴۰۴');
  assert.equal(w.document.querySelector('.is-today').dataset.day,'1');
  // 21 March 2025 was Friday: six leading cells from Saturday.
  const grid=[...w.document.querySelector('.jdp-grid').children];
  assert.equal(grid.findIndex(el=>el.dataset.day==='1'),6);
  w.document.querySelector('[data-today]').click();
  assert.equal(w.document.querySelector('#date').value,'۱۴۰۴/۰۱/۰۱');
  w.close();
});

domTest('calendar falls back gracefully if Tehran time zone is unavailable', async () => {
  const dom = new JSDOM('<input id="date" data-jdate><button type="button" data-pick="date">date</button>', {url:'https://example.test',runScripts:'outside-only',pretendToBeVisual:true});
  const w=dom.window, NativeDate=w.Date;
  w.Date=class extends NativeDate { constructor(...args) { super(...(args.length ? args : [2025,2,21,12])); } };
  w.Intl.DateTimeFormat=function(){throw new RangeError('unsupported time zone')};
  w.eval(script);
  if(w.document.readyState==='loading') await new Promise(resolve=>w.document.addEventListener('DOMContentLoaded',resolve,{once:true}));
  w.document.querySelector('[data-pick=date]').click();
  assert.equal(w.document.querySelector('.jdp-title').textContent,'فروردین ۱۴۰۴');
  assert.equal(w.document.querySelector('.is-today').dataset.day,'1');
  w.close();
});
