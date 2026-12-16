'use strict';

const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
let JSDOM, VirtualConsole;
try { ({JSDOM, VirtualConsole} = require('jsdom')); } catch (_) {}

const root = path.join(__dirname, '..');
const script = fs.readFileSync(path.join(root, 'web/static/js/app.js'), 'utf8');
const css = fs.readFileSync(path.join(root, 'web/static/css/panel.css'), 'utf8');
const wait = () => new Promise(resolve => setTimeout(resolve, 10));

function setup({wide = false, legacy = false, noMedia = false, admin = false, focusFallback = false} = {}) {
  const html = `<!doctype html><html lang="fa" dir="rtl"><head></head><body>
    <a class="skip-link" href="#main">Skip</a>
    <div class="p-shell"><div class="p-bar"><button data-nav-toggle aria-expanded="false" aria-controls="p-side">Menu</button></div>
      <aside id="p-side" class="p-side"><div><a href="${admin ? '/admin' : '/app'}">Brand</a><button class="p-side-close" data-nav-close>Close</button></div>
        <nav aria-label="${admin ? 'منوی مدیر' : 'منوی پنل'}"><a href="/app" aria-current="page">Dashboard</a><a href="/app/exams">Exams</a><a href="#main" id="same">Skip to main</a></nav>
        <select id="workspace"><option>Workspace</option></select><button id="theme" data-theme-toggle>Theme</button><button id="logout">Logout</button>
      </aside><div class="p-scrim" data-nav-close aria-hidden="true"></div>
      <main id="main" tabindex="-1"><button id="outside">Outside</button></main></div>
    <div id="already-hidden" aria-hidden="true" inert><button>Existing inert</button></div>
  </body></html>`;
  const virtualConsole = new VirtualConsole();
  const dom = new JSDOM(html, {url: 'https://example.test/app', runScripts: 'outside-only', pretendToBeVisual: true, virtualConsole});
  const {window: w} = dom, {document: d} = w;
  let matches = wide, listener;
  const media = {get matches() { return matches; }};
  if (legacy) media.addListener = fn => { assert.equal(typeof fn, 'function'); listener = fn; };
  else media.addEventListener = (type, fn) => { assert.equal(type, 'change'); listener = fn; };
  if (noMedia) w.matchMedia = undefined;
  else w.matchMedia = () => media;
  w.HTMLElement.prototype.getClientRects = function () {
    const style = w.getComputedStyle(this);
    return this.hidden || style.display === 'none' || style.visibility === 'hidden' ? [] : [{}];
  };
  if (focusFallback) d.querySelector('#p-side a').focus();
  w.eval(script);
  const changeWidth = value => { matches = value; if (listener) listener({matches: value}); };
  return {w, d, changeWidth, close: () => w.close()};
}

function key(w, target, keyName, shiftKey = false) {
  const event = new w.KeyboardEvent('keydown', {key: keyName, shiftKey, bubbles: true, cancelable: true});
  target.dispatchEvent(event);
  return event;
}

for (const admin of [false, true]) {
  test(`mobile ${admin ? 'admin' : 'customer'} drawer moves, traps and restores focus`, {skip: !JSDOM}, () => {
    const {w, d, close} = setup({admin});
    const toggle = d.querySelector('[data-nav-toggle]'), side = d.getElementById('p-side');
    const closeButton = d.querySelector('.p-side-close'), main = d.getElementById('main');
    toggle.focus(); toggle.click();
    assert.equal(d.documentElement.classList.contains('nav-open'), true);
    assert.equal(toggle.getAttribute('aria-expanded'), 'true');
    assert.equal(side.getAttribute('role'), 'dialog');
    assert.equal(side.getAttribute('aria-modal'), 'true');
    assert.equal(side.getAttribute('aria-label'), admin ? 'منوی مدیر' : 'منوی پنل');
    assert.equal(d.activeElement, closeButton);
    assert.equal(main.hasAttribute('inert'), true);
    assert.equal(main.getAttribute('aria-hidden'), 'true');
    const first = side.querySelector('a'), last = d.getElementById('logout');
    const hidden = d.createElement('button'); hidden.hidden = true; side.appendChild(hidden);
    const disabled = d.createElement('button'); disabled.disabled = true; side.appendChild(disabled);
    first.focus(); assert.equal(key(w, first, 'Tab', true).defaultPrevented, true); assert.equal(d.activeElement, last);
    last.focus(); assert.equal(key(w, last, 'Tab').defaultPrevented, true); assert.equal(d.activeElement, first);
    d.getElementById('outside').focus(); assert.equal(d.activeElement, closeButton);
    key(w, closeButton, 'Escape');
    assert.equal(d.activeElement, toggle); assert.equal(toggle.getAttribute('aria-expanded'), 'false');
    assert.equal(side.hasAttribute('role'), false); assert.equal(side.hasAttribute('aria-modal'), false);
    assert.equal(main.hasAttribute('inert'), false); assert.equal(main.hasAttribute('aria-hidden'), false);
    assert.equal(d.getElementById('already-hidden').getAttribute('aria-hidden'), 'true');
    assert.equal(d.getElementById('already-hidden').hasAttribute('inert'), true);
    close();
  });
}

test('close button and backdrop restore focus without changing existing attributes', {skip: !JSDOM}, () => {
  const {d, close} = setup();
  const toggle = d.querySelector('[data-nav-toggle]'), side = d.getElementById('p-side');
  side.setAttribute('role', 'complementary'); side.setAttribute('aria-label', 'Original');
  for (const closeSelector of ['.p-side-close', '.p-scrim']) {
    toggle.focus(); toggle.click(); d.querySelector(closeSelector).click();
    assert.equal(d.activeElement, toggle); assert.equal(side.getAttribute('role'), 'complementary');
    assert.equal(side.getAttribute('aria-label'), 'Original');
  }
  close();
});

test('responsive transitions preserve or move focus only to visible destinations', {skip: !JSDOM}, () => {
  const {d, changeWidth, close} = setup();
  const toggle = d.querySelector('[data-nav-toggle]'), side = d.getElementById('p-side');
  toggle.focus(); toggle.click(); const activeLink = side.querySelector('[aria-current]'); activeLink.focus();
  changeWidth(true); assert.equal(d.documentElement.classList.contains('nav-open'), false);
  assert.equal(d.activeElement, activeLink); assert.equal(side.hasAttribute('role'), false);
  changeWidth(false); assert.equal(d.activeElement, toggle);
  toggle.focus(); changeWidth(true); assert.equal(d.activeElement, activeLink);
  close();
});

test('modified or cancelled link clicks leave the drawer open; same-page navigation closes it', {skip: !JSDOM}, async () => {
  const {w, d, close} = setup(); const toggle = d.querySelector('[data-nav-toggle]');
  const same = d.getElementById('same'); toggle.focus(); toggle.click();
  same.dispatchEvent(new w.MouseEvent('click', {bubbles: true, cancelable: true, ctrlKey: true}));
  await wait(); assert.equal(d.documentElement.classList.contains('nav-open'), true);
  d.addEventListener('click', e => { if (e.target === same) e.preventDefault(); }, {once: true});
  same.click(); await wait(); assert.equal(d.documentElement.classList.contains('nav-open'), true);
  same.click(); await wait(); assert.equal(d.documentElement.classList.contains('nav-open'), false);
  assert.equal(d.activeElement, toggle);
  close();
});

test('other dialogs receive Escape and pagehide clears the modal state', {skip: !JSDOM}, () => {
  const {w, d, close} = setup(); const toggle = d.querySelector('[data-nav-toggle]');
  const dialog = d.createElement('dialog'); dialog.setAttribute('open', ''); d.body.appendChild(dialog);
  toggle.click(); assert.equal(d.documentElement.classList.contains('nav-open'), false);
  dialog.remove(); toggle.click();
  const nested = d.createElement('dialog'); nested.setAttribute('open', ''); d.getElementById('p-side').appendChild(nested);
  const e = key(w, nested, 'Escape'); assert.equal(e.defaultPrevented, false);
  assert.equal(d.documentElement.classList.contains('nav-open'), true);
  nested.remove(); w.dispatchEvent(new w.Event('pagehide'));
  assert.equal(d.documentElement.classList.contains('nav-open'), false);
  assert.equal(d.getElementById('main').hasAttribute('inert'), false);
  close();
});

test('legacy matchMedia change listener works; absent matchMedia keeps fallback navigation', {skip: !JSDOM}, () => {
  let ctx = setup({legacy: true});
  ctx.d.querySelector('[data-nav-toggle]').click(); ctx.changeWidth(true);
  assert.equal(ctx.d.documentElement.classList.contains('nav-open'), false); ctx.close();
  ctx = setup({noMedia: true});
  assert.equal(ctx.d.documentElement.classList.contains('nav-ready'), false); ctx.close();
  ctx = setup({focusFallback: true});
  assert.equal(ctx.d.documentElement.classList.contains('nav-ready'), false, 'focused fallback must not be hidden during initialization'); ctx.close();
});

test('resize restores a destination even if the browser has already blurred the hidden sidebar', {skip: !JSDOM}, () => {
  const {d, changeWidth, close} = setup({wide: true});
  const link = d.querySelector('#p-side a'), toggle = d.querySelector('[data-nav-toggle]');
  link.focus(); link.blur(); assert.equal(d.activeElement, d.body);
  changeWidth(false); assert.equal(d.activeElement, toggle); close();
});

test('no-script navigation is visible by default and drawer hiding requires successful initialization', () => {
  const baseSide = css.match(/\.p-side\s*\{([^}]*)\}/)[1];
  assert.doesNotMatch(baseSide, /visibility\s*:\s*hidden|translateX/);
  assert.match(css, /html\.nav-ready\s+\.p-side\s*\{[^}]*visibility\s*:\s*hidden/s);
  assert.match(css, /\.p-burger\s*\{[^}]*display\s*:\s*none/s);
  assert.match(css, /html\.nav-ready\s+\.p-burger\s*\{\s*display\s*:\s*grid/s);
});
