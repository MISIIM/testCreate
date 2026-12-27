'use strict';

const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const { JSDOM } = require('jsdom');

const root = path.join(__dirname, '..');
const css = (name) => fs.readFileSync(path.join(root, 'web/static/css', name + '.css'), 'utf8');
const app = css('app'), forms = css('forms'), panel = css('panel'), exam = css('exam');
const prop = (block, name) => {
  const match = block.match(new RegExp(`--${name}:\\s*(#[0-9a-fA-F]{6})\\s*;`));
  assert.ok(match, `missing --${name}`);
  return match[1];
};
const dark = app.match(/html\[data-theme="dark"\]\s*\{([^}]*)\}/)[1];
const light = app.match(/:root\s*\{([^}]*)\}/)[1];
const rgb = (hex) => [1, 3, 5].map((offset) => parseInt(hex.slice(offset, offset + 2), 16));
const blend = (foreground, background, alpha) => rgb(foreground).map((v, i) => (v * alpha + rgb(background)[i] * (1 - alpha)) / 255);
const luminance = (components) => components.map((v) => v <= 0.04045 ? v / 12.92 : ((v + 0.055) / 1.055) ** 2.4)
  .reduce((sum, v, i) => sum + v * [0.2126, 0.7152, 0.0722][i], 0);
const contrast = (a, b) => {
  const [lo, hi] = [luminance(a), luminance(b)].sort((x, y) => x - y);
  return (hi + 0.05) / (lo + 0.05);
};
const asRGB = (hex) => rgb(hex).map((v) => v / 255);

function checkContrast(fg, bg, description) {
  const ratio = contrast(asRGB(fg), bg);
  assert.ok(ratio >= 4.5, `${description}: ${ratio.toFixed(2)}:1`);
}

test('text tokens meet normal-text contrast on surfaces and status backgrounds in both themes', () => {
  for (const [theme, block] of [['light', light], ['dark', dark]]) {
    const surface = prop(block, 'surface'), surface2 = prop(block, 'surface-2');
    const text = prop(block, 'text-2'), accent = prop(block, 'accent-text');
    const error = prop(block, 'error-text'), success = prop(block, 'success-text');
    const warning = prop(block, 'warning-text');
    for (const bg of [surface, surface2]) {
      for (const [name, fg] of Object.entries({ text, accent, error, success, warning })) {
        checkContrast(fg, asRGB(bg), `${theme}: ${name} on ${bg}`);
      }
    }
    checkContrast(error, blend('#dc2626', surface, .07), `${theme}: error alert`);
    checkContrast(error, blend('#dc2626', surface, .10), `${theme}: destructive hover`);
    checkContrast(success, blend('#0f9d58', surface, .08), `${theme}: success alert`);
    // Brand is customizable; even extreme brand colors are mixed into the surface.
    for (const brand of ['#ffffff', '#000000']) {
      checkContrast(accent, blend(brand, surface, .10), `${theme}: custom-brand selected control`);
    }
  }
});

test('shared forms and panel retain readable sizes and responsive layouts', () => {
  const dom = new JSDOM(`<!doctype html><style>${app}\n${forms}\n${panel}</style>
    <div class="p-hint">Help</div><div class="p-field"><label>Label</label></div>
    <div class="p-field-err">Error</div><div class="p-dt-control"><label>Time</label></div>
    <p class="jdp-hint">Manual entry</p><div class="group-row-fields"><div class="p-field"><label>Name</label></div></div>
    <p class="group-cell-error">Error</p><table class="p-table"><thead><tr><th>Column</th></tr></thead></table>`);
  for (const selector of ['.p-hint', '.p-field > label', '.p-field-err', '.p-dt-control > label', '.jdp-hint', '.group-row-fields label', '.group-cell-error', '.p-table th']) {
    const style = dom.window.getComputedStyle(dom.window.document.querySelector(selector));
    assert.equal(style.fontSize, '0.875rem', selector);
  }
  assert.match(panel, /\.p-table-results td\s*\{[^}]*flex-wrap:\s*wrap/);
  assert.match(panel, /\.group-members-table td\s*\{[^}]*flex-wrap:\s*wrap/);
  assert.match(panel, /\.group-row-removed\s*\{\s*background:/);
  assert.match(panel, /\.group-pagination \.p-btn[^}]*white-space:\s*normal/);
  // The roster's scrollable table must not force the parent grid wider than the viewport.
  assert.match(panel, /\.participants-list-card\s*\{[^}]*grid-template-columns:\s*minmax\(0,\s*1fr\)/);
  dom.window.close();
});

test('exam warnings remain legible without changing their live-region semantics', () => {
  for (const selector of ['.tk-jump-hint, .tk-save-status, .tk-timer-alert', '.tk-question-save-status']) {
    const start = exam.indexOf(selector + ' {');
    assert.notEqual(start, -1);
    assert.match(exam.slice(start, exam.indexOf('}', start)), /font-size:\s*\.875rem/);
  }
  const template = fs.readFileSync(path.join(root, 'web/templates/exam_take.html'), 'utf8');
  assert.match(template, /id="timer-alert" role="status" aria-live="polite"/);
  assert.match(template, /id="clock-status" role="status" aria-live="polite"/);
  assert.match(exam, /\.tk-save-status\.is-error\s*\{\s*color:\s*var\(--error-text\)/);
});

test('exam section links have a visible theme-aware keyboard focus and custom brands are not overridden in dark mode', () => {
  const detail = css('exam_detail');
  assert.match(detail, /\.xd-tab:focus-visible\s*\{[^}]*outline:\s*2px solid var\(--accent-text\)/);
  assert.doesNotMatch(dark, /--brand-(500|600|700)\s*:/);
  const panelTemplate = fs.readFileSync(path.join(root, 'web/templates/panel.html'), 'utf8');
  assert.match(panelTemplate, /:root\{\s*\{\{siteStyle\}\}/);
});

test('redesigned completion and grading controls retain theme-aware readable styles', () => {
  const done = css('exam_done'), auth = css('auth');
  assert.match(auth, /\.auth-eye\.is-on\s*\{\s*color:\s*var\(--accent-text\)/);
  assert.match(done, /\.done-icon\.is-pending\s*\{[^}]*color:\s*var\(--warning-text\)/);
  assert.match(done, /\.done-icon\.is-ok\s*\{[^}]*color:\s*var\(--success-text\)/);
  assert.match(panel, /\.grade-answer-label\s*\{\s*font-size:\s*\.875rem/);
  assert.match(panel, /@media \(max-height:\s*500px\),\s*print\s*\{\s*\.grade-sticky-bar\s*\{\s*position:\s*static/);
});
