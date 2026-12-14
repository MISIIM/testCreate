(() => {
  'use strict';
  const filters = document.querySelector('[data-results-filters]');
  const list = document.querySelector('[data-results-list]');
  const stats = document.querySelector('[data-results-stats]');
  const live = document.querySelector('[data-results-status]');
  const reload = document.querySelector('[data-results-reload]');
  if (!filters || !list || !stats || !live || !reload) return;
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
  let timer, controller, sequence = 0, busy = false;
  apply.hidden = true;

  function urlFor(page = 1) {
    const url = new URL(filters.action, window.location.href);
    if (search.value.trim()) url.searchParams.set('q', search.value.trim());
    if (sort.value !== 'oldest') url.searchParams.set('sort', sort.value);
    if (status.value) url.searchParams.set('status', status.value);
    if (page > 1) url.searchParams.set('page', String(page));
    return url;
  }
  function invalidate() {
    clearTimeout(timer); sequence++;
    if (controller) controller.abort();
    controller = null;
  }
  function begin() {
    invalidate(); busy = true;
    list.inert = true; list.setAttribute('aria-busy', 'true');
    reload.hidden = true; live.textContent = 'در حال به‌روزرسانی نتایج…';
  }
  async function load(url, mode, focus) {
    const id = ++sequence;
    const request = new AbortController(); controller = request;
    try {
      const response = await window.fetch(url.toString(), {credentials:'same-origin', cache:'no-store', signal:request.signal, headers:{'X-Requested-With':'XMLHttpRequest'}});
      const responseURL = new URL(response.url || url.toString(), window.location.href);
      if (!response.ok || response.redirected || responseURL.origin !== window.location.origin || responseURL.pathname !== path || responseURL.search !== url.search) throw new Error('invalid response');
      const doc = new DOMParser().parseFromString(await response.text(), 'text/html');
      const incoming = doc.querySelector('[data-results-list]');
      const incomingStats = doc.querySelector('[data-results-stats]');
      if (!incoming || incoming.dataset.resultsExam !== exam || !incoming.dataset.resultsUrl || !incomingStats) throw new Error('invalid markup');
      const canonical = new URL(incoming.dataset.resultsUrl, window.location.href);
      if (canonical.origin !== window.location.origin || canonical.pathname !== path) throw new Error('invalid URL');
      if (id !== sequence) return;
      list.replaceChildren(...Array.from(incoming.childNodes));
      stats.replaceChildren(...Array.from(incomingStats.childNodes));
      list.dataset.resultsUrl = canonical.toString();
      search.value = canonical.searchParams.get('q') || '';
      sort.value = canonical.searchParams.get('sort') || 'oldest';
      status.value = canonical.searchParams.get('status') || '';
      clear.hidden = !search.value;
      const clearURL = urlFor(); clearURL.searchParams.delete('q'); clear.href = clearURL.toString();
      list.inert = false; list.removeAttribute('aria-busy'); busy = false;
      if (mode === 'push') window.history.pushState(null, '', canonical);
      else if (mode === 'replace' || (mode === 'none' && window.location.href !== canonical.toString())) window.history.replaceState(null, '', canonical);
      const summary = list.querySelector('[data-results-summary]');
      live.textContent = summary ? summary.textContent.trim() : 'فهرست نتایج به‌روزرسانی شد.';
      if (focus) list.focus();
    } catch (error) {
      if (id !== sequence || error.name === 'AbortError') return;
      // Keep the previous list inert, so it cannot be mistaken for the new filter.
      live.textContent = 'دریافت نتایج ناموفق بود. دوباره تلاش کنید یا صفحه را بارگذاری کنید.';
      reload.href = url.toString(); reload.hidden = false;
    } finally { if (controller === request) controller = null; }
  }
  function change(immediate, mode) {
    begin();
    const url = urlFor();
    clear.hidden = !search.value.trim();
    if (immediate) load(url, mode, false);
    else timer = setTimeout(() => load(url, mode, false), 350);
  }
  search.addEventListener('compositionstart', begin);
  search.addEventListener('input', event => { if (!event.isComposing) change(false, 'replace'); });
  search.addEventListener('compositionend', () => change(false, 'replace'));
  sort.addEventListener('change', () => change(true, 'push'));
  status.addEventListener('change', () => change(true, 'push'));
  filters.addEventListener('submit', event => { event.preventDefault(); change(true, 'push'); });
  clear.addEventListener('click', event => {
    if (event.button !== 0 || event.metaKey || event.ctrlKey || event.shiftKey || event.altKey) return;
    event.preventDefault(); search.value = ''; change(true, 'push');
  });
  list.addEventListener('click', event => {
    if (busy) { event.preventDefault(); event.stopImmediatePropagation(); }
  }, true);
  list.addEventListener('click', event => {
    const link = event.target.closest('.results-pagination a');
    if (!link || busy || event.button !== 0 || event.metaKey || event.ctrlKey || event.shiftKey || event.altKey) return;
    const target = new URL(link.href, window.location.href);
    if (target.origin !== window.location.origin || target.pathname !== path) return;
    event.preventDefault(); begin(); load(target, 'push', true);
  });
  window.addEventListener('popstate', () => {
    const url = new URL(window.location.href);
    if (url.origin !== window.location.origin || url.pathname !== path) { window.location.reload(); return; }
    search.value = url.searchParams.get('q') || '';
    sort.value = ['newest', 'name'].includes(url.searchParams.get('sort')) ? url.searchParams.get('sort') : 'oldest';
    status.value = ['in_progress','pending_manual','graded','submitted','voided'].includes(url.searchParams.get('status')) ? url.searchParams.get('status') : '';
    begin(); load(urlFor(Number(url.searchParams.get('page')) || 1), 'none', false);
  });
  window.addEventListener('pagehide', invalidate);
})();
