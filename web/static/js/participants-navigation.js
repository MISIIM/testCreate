/* Progressive navigation between the two participant pages. Sensitive page
   content is always fetched afresh; only URL, scroll and an in-memory visual
   fingerprint are retained. Ordinary links remain the fallback. */
(() => {
  'use strict';
  const paths = ['/app/participants', '/app/participants/exams'];
  let root = document.querySelector('.participants-page');
  const main = document.getElementById('main');
  if (!root || !main || !paths.includes(window.location.pathname) ||
      typeof window.fetch !== 'function' || typeof DOMParser !== 'function' ||
      typeof AbortController !== 'function' || typeof URL !== 'function' ||
      !window.history || typeof window.history.pushState !== 'function' ||
      !('inert' in root) || typeof root.replaceWith !== 'function') return;

  const mounts = [], cleanups = [], saved = new Map();
  const status = document.createElement('p');
  status.className = 'participants-navigation-status p-hint';
  status.setAttribute('role', 'status');
  status.setAttribute('aria-live', 'polite');
  status.hidden = true;
  root.before(status);
  let activePath = window.location.pathname;
  let activeURL = window.location.href;
  let activeTitle = document.title;
  let request, sequence = 0, busy = false;

  const api = window.OmegaParticipantsTabs = {
    register(mount) { mounts.push(mount); mount(); },
    addCleanup(cleanup) { cleanups.push(cleanup); },
    urlChanged() { if (!busy && window.location.pathname === activePath) activeURL = window.location.href; }
  };

  function fingerprint(page) {
    // Compare only what the visitor can see, without keeping personal data in
    // storage or retaining the old DOM. A difference suppresses scroll restore.
    const selectors = ['.participants-context-summary', '.group-list-summary', '[data-participant-row]', '[data-exam-group-row]', '.exam-picker-item', '[data-roster-summary]'];
    let hash = 2166136261;
    const text = selectors.map((selector) => Array.from(page.querySelectorAll(selector), (el) => el.textContent.trim()).join('|')).join('~');
    for (let i = 0; i < text.length; i++) hash = Math.imul(hash ^ text.charCodeAt(i), 16777619);
    return hash >>> 0;
  }
  function remember(url = activeURL) {
    const savedURL = new URL(url, window.location.href);
    if (!paths.includes(savedURL.pathname) || savedURL.origin !== window.location.origin) return;
    savedURL.searchParams.delete('ok'); savedURL.searchParams.delete('err');
    saved.set(activePath, {url: savedURL.toString(), x: window.scrollX, y: window.scrollY, fingerprint: fingerprint(root)});
  }
  function dirty() {
    return Array.from(root.querySelectorAll('input, textarea, select')).some((input) => {
      const form = input.form;
      if (!form || form.method.toLowerCase() !== 'post' || input.disabled) return false;
      if (['hidden', 'submit', 'button', 'reset'].includes(input.type)) return false;
      if (input.type === 'file') return !!(input.files && input.files.length);
      if (input.type === 'checkbox' || input.type === 'radio') return input.checked !== input.defaultChecked;
      if (input.tagName === 'SELECT') {
        const original = Array.from(input.options).find((option) => option.defaultSelected) || input.options[0];
        return original && input.value !== original.value;
      }
      return input.value !== input.defaultValue;
    });
  }
  function allowed() {
    if (root.dataset.navMutation || root.querySelector('dialog[open]') || root.querySelector('[aria-busy="true"]') || root.querySelector('[data-uploading="true"]')) {
      status.hidden = false;
      status.textContent = 'ابتدا عملیات یا به‌روزرسانی فهرست را کامل کنید؛ در صورت نامشخص بودن نتیجه، صفحه را دوباره بارگذاری کنید.';
      return false;
    }
    return !dirty() || window.confirm('تغییرات ذخیره‌نشده دارید. با رفتن به بخش دیگر این تغییرات کنار گذاشته می‌شوند. ادامه می‌دهید؟');
  }
  function stopRequest() {
    sequence++;
    if (request) request.abort();
    request = null;
    busy = false;
    root.inert = false;
    root.removeAttribute('aria-busy');
  }
  function statusFallback(url) {
    status.hidden = false;
    status.replaceChildren(document.createTextNode('دریافت بخش ناموفق بود. '));
    const link = document.createElement('a');
    link.href = url.toString();
    link.textContent = 'باز کردن بخش به روش معمول';
    status.appendChild(link);
  }
  async function load(url, mode) {
    stopRequest();
    const id = ++sequence;
    const controller = new AbortController();
    request = controller;
    busy = true;
    status.hidden = false;
    status.textContent = 'در حال بارگذاری بخش…';
    root.inert = true;
    root.setAttribute('aria-busy', 'true');
    try {
      const response = await window.fetch(url.toString(), {credentials: 'same-origin', cache: 'no-store', signal: controller.signal, headers: {'X-Requested-With': 'XMLHttpRequest'}});
      const responseURL = new URL(response.url || url.toString(), url);
      if (!response.ok || response.redirected || responseURL.origin !== url.origin || responseURL.pathname !== url.pathname || responseURL.search !== url.search) throw new Error('unexpected response');
      const doc = new DOMParser().parseFromString(await response.text(), 'text/html');
      const incoming = doc.querySelector('.participants-page');
      const current = incoming && incoming.querySelector('.participants-nav a[aria-current="page"]');
      if (!incoming || !current || new URL(current.getAttribute('href'), url).pathname !== url.pathname) throw new Error('invalid page');
      if (id !== sequence) return;
      const previous = saved.get(url.pathname);
      const sameContent = previous && previous.url === url.toString() && previous.fingerprint === fingerprint(incoming);
      cleanups.splice(0).forEach((cleanup) => cleanup());
      root.replaceWith(incoming);
      root = incoming;
      activePath = url.pathname;
      if (mode === 'push') window.history.pushState(null, '', url);
      activeURL = window.location.href;
      activeTitle = doc.title || activeTitle;
      document.title = activeTitle;
      busy = false;
      request = null;
      mounts.forEach((mount) => mount());
      if (typeof window.OmegaMountUploads === 'function') window.OmegaMountUploads(root);
      status.hidden = true;
      const selected = root.querySelector('.participants-nav a[aria-current="page"]');
      if (selected) selected.focus({preventScroll: true});
      window.requestAnimationFrame(() => {
        if (id !== sequence) return;
        if (sameContent) window.scrollTo(previous.x, previous.y);
        else window.scrollTo(0, 0);
      });
    } catch (error) {
      if (id !== sequence || error.name === 'AbortError') return;
      stopRequest();
      // A failed history transition must not leave the URL naming another tab.
      if (mode === 'pop' && window.location.pathname !== activePath) window.history.replaceState(null, '', activeURL);
      // The current page remains intact. A real link provides a full reload.
      statusFallback(url);
    }
  }
  document.addEventListener('click', (event) => {
    const link = event.target.closest && event.target.closest('.participants-nav a');
    if (!link || !root.contains(link) || event.defaultPrevented || event.button !== 0 || event.metaKey || event.ctrlKey || event.shiftKey || event.altKey || link.hasAttribute('download') || link.target && link.target !== '_self') return;
    const target = new URL(link.href, window.location.href);
    if (target.origin !== window.location.origin || !paths.includes(target.pathname) || target.pathname === activePath) return;
    event.preventDefault();
    if (busy || !allowed()) return;
    remember(window.location.href);
    const prior = saved.get(target.pathname);
    load(prior ? new URL(prior.url) : target, 'push');
  }, true);
  window.addEventListener('popstate', (event) => {
    const destination = new URL(window.location.href);
    if (destination.pathname === activePath) {
      if (busy) stopRequest();
      activeURL = destination.toString();
      return; // Existing page-specific pagination handles same-page history.
    }
    if (!paths.includes(destination.pathname) || destination.origin !== window.location.origin) return;
    event.stopImmediatePropagation();
    if (busy) stopRequest();
    if (!allowed()) {
      window.history.pushState(null, '', activeURL);
      return;
    }
    remember(activeURL);
    load(destination, 'pop');
  }, true);
})();
