'use strict';

// Optional real-browser regression: set PANEL_NAV_BROWSER_EXECUTABLE to a
// Chromium executable and provide playwright-core via NODE_PATH.
const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
let chromium;
try { ({chromium} = require('playwright-core')); } catch (_) {}
const executablePath = process.env.PANEL_NAV_BROWSER_EXECUTABLE;
const root = path.join(__dirname, '..');
const css = ['app', 'forms', 'panel', 'auth', 'checkbox'].map(n => fs.readFileSync(path.join(root, `web/static/css/${n}.css`), 'utf8')).join('\n');
const app = fs.readFileSync(path.join(root, 'web/static/js/app.js'), 'utf8');

function template(name) {
  return fs.readFileSync(path.join(root, `web/templates/${name}.html`), 'utf8')
    .replace(/\{\{[\s\S]*?\}\}/g, '')
    .replace(/<script\b[^>]*>[\s\S]*?<\/script>/gi, '')
    .replace(/<link\b[^>]*>/gi, '');
}

test('real browser: drawer focus, resizing, motion and no-script fallback', {skip: !chromium || !executablePath, timeout: 120000}, async () => {
  const browser = await chromium.launch({executablePath, headless: true, args: ['--no-sandbox', '--no-zygote', '--disable-dev-shm-usage']});
  try {
    for (const layout of ['panel', 'admin']) for (const motion of ['reduce', 'no-preference']) {
      const ctx = await browser.newContext({viewport: {width: 375, height: 400}, reducedMotion: motion});
      const page = await ctx.newPage();
      await page.setContent(template(layout));
      await page.addStyleTag({content: css});
      const side = page.locator('#p-side'), toggle = page.locator('.p-burger');
      assert.equal(await side.isVisible(), true, `${layout}: no-script navigation`);
      assert.equal(await toggle.isVisible(), false, `${layout}: no-script control`);
      await page.addScriptTag({content: app});
      await page.waitForFunction(() => document.documentElement.classList.contains('nav-ready'));
      assert.equal(await side.isVisible(), false, `${layout}: closed drawer`);
      await toggle.focus(); await page.keyboard.press('Enter');
      const close = page.locator('.p-side-close');
      assert.equal(await close.evaluate(el => el === document.activeElement), true, `${layout}: initial focus with ${motion}`);
      assert.equal(await side.getAttribute('role'), 'dialog');
      assert.equal(await side.getAttribute('aria-modal'), 'true');
      assert.equal(await page.locator('#main').evaluate(el => el.inert), true);
      const first = page.locator('#p-side a').first(), last = page.locator('.p-logout-btn');
      await first.focus(); await page.keyboard.press('Shift+Tab');
      assert.equal(await last.evaluate(el => el === document.activeElement), true, `${layout}: reverse wrap`);
      const lastVisible = await last.evaluate(el => {
        const rect = el.getBoundingClientRect(), drawer = el.closest('#p-side').getBoundingClientRect();
        return rect.top >= Math.max(0, drawer.top) && rect.bottom <= Math.min(innerHeight, drawer.bottom);
      });
      assert.equal(lastVisible, true, `${layout}: wrapped focus must scroll into view`);
      await page.keyboard.press('Tab');
      assert.equal(await first.evaluate(el => el === document.activeElement), true, `${layout}: forward wrap`);
      await page.keyboard.press('Escape');
      assert.equal(await toggle.evaluate(el => el === document.activeElement), true, `${layout}: restore focus`);
      assert.equal(await page.locator('#main').evaluate(el => el.inert), false);
      await page.evaluate(() => {
        const filler = document.createElement('div'); filler.style.height = '2200px';
        document.getElementById('main').append(filler); window.scrollTo(0, 600);
      });
      const scroll = await page.evaluate(() => window.scrollY);
      const rect = await toggle.boundingBox();
      await page.mouse.click(rect.x + rect.width / 2, rect.y + rect.height / 2);
      await page.keyboard.press('Escape');
      assert.equal(await page.evaluate(() => window.scrollY), scroll, `${layout}: scroll preserved`);
      await toggle.click();
      const navLink = page.locator('#p-side .p-nav-item').first();
      await navLink.focus(); await page.setViewportSize({width: 1000, height: 740});
      await page.waitForFunction(() => !document.documentElement.classList.contains('nav-open'));
      assert.equal(await navLink.evaluate(el => el === document.activeElement), true, `${layout}: desktop focus`);
      assert.equal(await side.getAttribute('role'), null);
      await page.setViewportSize({width: 375, height: 400});
      await page.waitForFunction(() => document.activeElement && document.activeElement.hasAttribute('data-nav-toggle'));
      await ctx.close();
    }
  } finally {
    await browser.close();
  }
});
