const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const root = path.join(__dirname, '..');
const template = fs.readFileSync(path.join(root, 'web/templates/participants.html'), 'utf8');

test('connection, confirmation and sync forms work without JavaScript', () => {
  assert.match(template, /name="group_q"/);
  assert.match(template, /class="group-list-filters exam-group-filters"/);
  assert.match(template, /صفحه‌های گروه‌های آزمون/);
  assert.match(template, /name="action" value="attach"/);
  assert.match(template, /<details class="exam-group-detach">/);
  assert.match(template, /name="action" value="detach"/);
  assert.match(template, /name="confirm_detach" required/);
  assert.match(template, /name="force" required/);
  assert.match(template, /name="_csrf" value="\{\{\$\.CSRF\}\}"/);
  assert.match(template, /data-roster-differs/);
});
