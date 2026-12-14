(() => {
  'use strict';
  const filters = document.querySelector('[data-results-filters]');
  const list = document.querySelector('[data-results-list]');
  const stats = document.querySelector('[data-results-stats]');
  const live = document.querySelector('[data-results-status]');
  const reload = document.querySelector('[data-results-reload]');
  const refresh = document.querySelector('[data-results-refresh]');
  const refreshStatus = document.querySelector('[data-results-refresh-status]');
  const updated = document.querySelector('[data-results-updated]');
  const autoNote = document.querySelector('[data-results-auto-note]');
  if (!filters || !list || !stats || !live || !reload || !refresh || !refreshStatus || !updated || !autoNote) return;
  const search = filters.querySelector('[name="q"]');
  const sort = filters.querySelector('[name="sort"]');
  const status = filters.querySelector('[name="status"]');
  const apply = filters.querySelector('[data-results-apply]');
  const clear = filters.querySelector('[data-results-clear]');
  if (!search || !sort || !status || !apply || !clear || typeof window.fetch !== 'function' ||
      typeof DOMParser !== 'function' || typeof AbortController !== 'function' ||
      typeof URL !== 'function' || typeof list.replaceChildren !== 'function' ||
      !window.history || typeof window.history.pushState !== 'function' || typeof window.history.replaceState !== 'function') return;
  const path = new URL(filters.action, window.location.href).pathname;
  const exam = list.dataset.resultsExam;
  const interval = 30000, requestTimeout = 15000;
  let timer, controller, controllerKind, sequence = 0, busy = false, pendingURL;
  let pollTimer, failures = 0, retryNotBefore = 0, suspended = false, activity = 0, lastSuccess = Date.now();
  apply.hidden = true;
  autoNote.hidden = false;

  function urlFor(page = 1) {
    const url = new URL(filters.action, window.location.href);
    if (search.value.trim()) url.searchParams.set('q', search.value.trim());
    if (sort.value !== 'oldest') url.searchParams.set('sort', sort.value);
    if (status.value) url.searchParams.set('status', status.value);
    if (page > 1) url.searchParams.set('page', String(page));
    return url;
  }
  function announceRefresh(text) {
    if (refreshStatus.textContent !== text) refreshStatus.textContent = text;
  }
  function invalidate() {
    clearTimeout(timer); sequence++;
    if (controller) controller.abort();
    controller = null; controllerKind = null;
  }
  function begin(url) {
    invalidate(); busy = true; pendingURL = url; refresh.href = url.toString();
    list.inert = true; list.setAttribute('aria-busy', 'true');
    reload.hidden = true; live.textContent = 'در حال به‌روزرسانی نتایج…';
  }
  function userIsWorking() {
    const active = document.activeElement;
    if (active && (filters.contains(active) || list.contains(active) || stats.contains(active))) return true;
    const selected = window.getSelection && window.getSelection();
    if (selected && !selected.isCollapsed && selected.anchorNode &&
        (list.contains(selected.anchorNode) || stats.contains(selected.anchorNode))) return true;
    return false;
  }
  function schedule(delay = interval + Math.floor(Math.random() * 3000)) {
    clearTimeout(pollTimer);
    if (suspended || document.hidden) return;
    pollTimer = setTimeout(poll, delay);
  }
  function retryDelay() { return Math.min(interval * Math.pow(2, failures), 120000); }
  function poll() {
    pollTimer = null;
    if (suspended || document.hidden) return;
    if (busy || controller || userIsWorking()) {
      if (!busy && !controller && !failures && userIsWorking()) announceRefresh('به‌روزرسانی خودکار هنگام کار با نتایج موقتاً متوقف است.');
      schedule(); return;
    }
    const url = new URL(list.dataset.resultsUrl, window.location.href);
    if (url.origin !== window.location.origin || url.pathname !== path) return;
    load(url, 'none', false, 'auto');
  }
  async function load(url, mode, focus, kind = 'filter') {
    const id = ++sequence, startedActivity = activity;
    const request = new AbortController(); controller = request; controllerKind = kind;
    let timedOut = false;
    const timeout = setTimeout(() => { timedOut = true; request.abort(); }, requestTimeout);
    try {
      const response = await window.fetch(url.toString(), {credentials:'same-origin', cache:'no-store', signal:request.signal, headers:{'X-Requested-With':'XMLHttpRequest'}});
      const responseURL = new URL(response.url || url.toString(), window.location.href);
      if (!response.ok || response.redirected || responseURL.origin !== window.location.origin || responseURL.pathname !== path || responseURL.search !== url.search) throw new Error('invalid response');
      const doc = new DOMParser().parseFromString(await response.text(), 'text/html');
      const incoming = doc.querySelector('[data-results-list]');
      const incomingStats = doc.querySelector('[data-results-stats]');
      const incomingTime = doc.querySelector('[data-results-updated]');
      if (!incoming || incoming.dataset.resultsExam !== exam || !incoming.dataset.resultsUrl || !incomingStats ||
          !incomingTime || !incomingTime.dateTime || !Number.isFinite(Date.parse(incomingTime.dateTime)) || !incomingTime.textContent.trim()) throw new Error('invalid markup');
      const canonical = new URL(incoming.dataset.resultsUrl, window.location.href);
      if (canonical.origin !== window.location.origin || canonical.pathname !== path) throw new Error('invalid URL');
      if (id !== sequence || suspended) return;
      if (timedOut) throw new Error('timeout');
      // Never replace controls or rows while a person is using them, or after
      // an interaction that happened during this background request.
      if (kind !== 'filter' && (document.hidden || userIsWorking() || activity !== startedActivity)) {
        if (!failures) announceRefresh('به‌روزرسانی هنگام کار با نتایج موقتاً متوقف است.');
        return;
      }
      const x = window.scrollX, y = window.scrollY;
      list.replaceChildren(...Array.from(incoming.childNodes));
      stats.replaceChildren(...Array.from(incomingStats.childNodes));
      list.dataset.resultsUrl = canonical.toString();
      updated.dateTime = incomingTime.dateTime;
      updated.textContent = incomingTime.textContent;
      refresh.href = canonical.toString();
      search.value = canonical.searchParams.get('q') || '';
      sort.value = canonical.searchParams.get('sort') || 'oldest';
      status.value = canonical.searchParams.get('status') || '';
      clear.hidden = !search.value;
      const clearURL = urlFor(); clearURL.searchParams.delete('q'); clear.href = clearURL.toString();
      list.inert = false; list.removeAttribute('aria-busy'); busy = false;
      pendingURL = null; reload.hidden = true; failures = 0; retryNotBefore = 0; lastSuccess = Date.now();
      if (mode === 'push') window.history.pushState(null, '', canonical);
      else if (mode === 'replace' || (mode === 'none' && window.location.href !== canonical.toString())) window.history.replaceState(null, '', canonical);
      if (kind === 'filter') {
        const summary = list.querySelector('[data-results-summary]');
        live.textContent = summary ? summary.textContent.trim() : 'فهرست نتایج به‌روزرسانی شد.';
      } else if (kind === 'manual') {
        announceRefresh('نتایج به‌روزرسانی شدند.');
      }
      if (kind !== 'manual') announceRefresh('');
      if (focus) list.focus();
      else if (window.scrollX !== x || window.scrollY !== y) window.scrollTo(x, y);
      schedule();
    } catch (error) {
      if (id !== sequence || (error.name === 'AbortError' && !timedOut) || suspended) return;
      failures++;
      retryNotBefore = Date.now() + retryDelay();
      announceRefresh('به‌روزرسانی ناموفق بود؛ اطلاعات مربوط به آخرین زمان موفق نمایش‌داده‌شده است. دوباره تلاش کنید.');
      if (kind === 'filter') {
        // The previous list is not the result of the newly selected filters.
        live.textContent = 'دریافت نتایج ناموفق بود. دوباره تلاش کنید یا صفحه را بارگذاری کنید.';
        reload.href = url.toString(); reload.hidden = false;
      }
    } finally {
      clearTimeout(timeout);
      if (controller === request) {
        controller = null; controllerKind = null;
        if (kind !== 'filter') schedule(failures ? Math.max(0, retryNotBefore - Date.now()) : interval + Math.floor(Math.random() * 3000));
      }
    }
  }
  function change(immediate, mode) {
    const url = urlFor(); begin(url);
    clear.hidden = !search.value.trim();
    if (immediate) load(url, mode, false);
    else timer = setTimeout(() => load(url, mode, false), 350);
  }
  search.addEventListener('compositionstart', () => begin(urlFor()));
  search.addEventListener('input', event => { if (!event.isComposing) change(false, 'replace'); });
  search.addEventListener('compositionend', () => change(false, 'replace'));
  sort.addEventListener('change', () => change(true, 'push'));
  status.addEventListener('change', () => change(true, 'push'));
  filters.addEventListener('submit', event => { event.preventDefault(); change(true, 'push'); });
  clear.addEventListener('click', event => {
    if (event.button !== 0 || event.metaKey || event.ctrlKey || event.shiftKey || event.altKey) return;
    event.preventDefault(); search.value = ''; change(true, 'push');
  });
  refresh.addEventListener('click', event => {
    if (event.button !== 0 || event.metaKey || event.ctrlKey || event.shiftKey || event.altKey || refresh.target && refresh.target !== '_self') return;
    // Keep the real link available even if filtering failed or was interrupted.
    if (busy) return;
    event.preventDefault();
    invalidate();
    announceRefresh('در حال به‌روزرسانی نتایج…');
    load(new URL(list.dataset.resultsUrl, window.location.href), 'none', false, 'manual');
  });
  list.addEventListener('click', event => {
    if (busy) { event.preventDefault(); event.stopImmediatePropagation(); }
  }, true);
  list.addEventListener('click', event => {
    const link = event.target.closest('.results-pagination a');
    if (!link || busy || event.button !== 0 || event.metaKey || event.ctrlKey || event.shiftKey || event.altKey) return;
    const target = new URL(link.href, window.location.href);
    if (target.origin !== window.location.origin || target.pathname !== path) return;
    event.preventDefault(); begin(target); load(target, 'push', true);
  });
  ['pointerdown', 'keydown', 'input', 'focusin'].forEach(type => document.addEventListener(type, event => {
    if (filters.contains(event.target) || list.contains(event.target) || stats.contains(event.target)) activity++;
  }, true));
  window.addEventListener('scroll', () => { activity++; }, {passive:true});
  window.addEventListener('popstate', () => {
    const url = new URL(window.location.href);
    if (url.origin !== window.location.origin || url.pathname !== path) { window.location.reload(); return; }
    search.value = url.searchParams.get('q') || '';
    sort.value = ['newest', 'name'].includes(url.searchParams.get('sort')) ? url.searchParams.get('sort') : 'oldest';
    status.value = ['in_progress','pending_manual','graded','submitted','voided'].includes(url.searchParams.get('status')) ? url.searchParams.get('status') : '';
    const target = urlFor(Number(url.searchParams.get('page')) || 1);
    begin(target); load(target, 'none', false);
  });
  function pauseRequests() {
    clearTimeout(pollTimer);
    if (controllerKind === 'manual') announceRefresh('به‌روزرسانی متوقف شد؛ اطلاعات مربوط به آخرین زمان موفق نمایش‌داده‌شده است.');
    invalidate();
    if (busy && pendingURL) {
      live.textContent = 'به‌روزرسانی فهرست متوقف شد. دوباره تلاش کنید یا صفحه را بارگذاری کنید.';
      reload.href = pendingURL.toString(); reload.hidden = false;
    }
  }
  document.addEventListener('visibilitychange', () => {
    if (document.hidden) {
      pauseRequests();
    } else if (!suspended) {
      schedule(Math.max(0, lastSuccess + interval - Date.now(), retryNotBefore - Date.now()));
    }
  });
  window.addEventListener('pagehide', () => { suspended = true; pauseRequests(); });
  window.addEventListener('pageshow', () => {
    if (!suspended) return;
    suspended = false;
    schedule(Math.max(0, lastSuccess + interval - Date.now(), retryNotBefore - Date.now()));
  });
  schedule();
})();
