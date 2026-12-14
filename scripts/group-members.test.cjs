const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');
const root = path.join(__dirname, '..');
const script = fs.readFileSync(path.join(root, 'web/static/js/group-members.js'), 'utf8');
const template = fs.readFileSync(path.join(root, 'web/templates/groups.html'), 'utf8');
function checkbox() {
  const listeners = {};
  return {checked:false, indeterminate:false, addEventListener: (type, cb) => { listeners[type] = cb; }, change() { listeners.change(); }};
}
function setup() {
  const members = [checkbox(), checkbox(), checkbox()];
  const all = checkbox(), wrap = {hidden:true}, count = {textContent:''};
  const document = {querySelector(s) {return ({'[data-group-select-all]':all, '[data-group-select-all-wrap]':wrap, '[data-group-selected-count]':count})[s] || null;}, querySelectorAll: () => members};
  vm.runInNewContext(script, {document});
  return {all, wrap, members, count};
}
test('select all and individual selection reflect current page only', () => {
  const ui = setup(); assert.equal(ui.wrap.hidden, false);
  ui.all.checked = true; ui.all.change(); assert.ok(ui.members.every(x=>x.checked)); assert.equal(ui.all.indeterminate,false); assert.match(ui.count.textContent,/۳/);
  ui.members[0].checked = false; ui.members[0].change(); assert.equal(ui.all.checked,false); assert.equal(ui.all.indeterminate,true); assert.match(ui.count.textContent,/۲/);
  ui.all.checked = false; ui.all.change(); assert.ok(ui.members.every(x=>!x.checked)); assert.equal(ui.count.textContent,'');
});
test('search, sort and row selection remain usable without JavaScript', () => {
  assert.match(template, /<form method="get" action="\/app\/participants" class="group-list-filters">/);
  assert.match(template, /name="q"/); assert.match(template, /name="sort"/);
  assert.match(template, /form="group-bulk-select" name="person"/);
  assert.match(template, /data-group-select-all-wrap hidden/);
});
test('script safely ignores pages without group members', () => {
  assert.doesNotThrow(() => vm.runInNewContext(script, {document:{querySelector:()=>null,querySelectorAll:()=>[]}}));
});
