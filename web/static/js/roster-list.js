(function (mount) {
  if (typeof window !== "undefined" && window.OmegaParticipantsTabs) window.OmegaParticipantsTabs.register(mount);
  else mount();
})(function () {
  'use strict';
  const filters = document.querySelector('[data-roster-filters]');
  const results = document.querySelector('[data-roster-results]');
  const status = document.querySelector('[data-roster-status]');
  const reload = document.querySelector('[data-roster-reload]');
  if (!filters || !results || !status || !reload) return;
  const search = filters.querySelector('[name="q"]');
  const sort = filters.querySelector('[name="sort"]');
  const exam = filters.querySelector('[name="exam"]');
  const apply = filters.querySelector('[data-roster-apply]');
  const clear = filters.querySelector('[data-roster-clear]');
  if (!search || !sort || !exam || !clear || typeof window.fetch !== 'function' ||
      typeof DOMParser !== 'function' || typeof AbortController !== 'function' ||
      typeof URL !== 'function' || typeof URLSearchParams !== 'function' ||
      typeof results.replaceChildren !== 'function' || !window.history ||
      typeof window.history.pushState !== 'function' || typeof window.history.replaceState !== 'function') return;

  if (apply) apply.hidden = true;
  let timer, controller, sequence = 0, busy = false;
  function invalidate() {
    clearTimeout(timer);
    sequence++;
    if (controller) controller.abort();
    controller = null;
  }
  function urlFor(page = 1) {
    const url = new URL(filters.action, window.location.href);
    url.searchParams.set('exam', exam.value);
    // The two other lists have independent server-side filters and pages.
    ['group_q', 'group_page', 'exam_q', 'exam_page'].forEach((key) => {
      const input = filters.querySelector(`[name="${key}"]`);
      if (input && input.value && !(key.endsWith('_page') && input.value === '1')) url.searchParams.set(key, input.value);
    });
    if (search.value.trim()) url.searchParams.set('q', search.value.trim());
    url.searchParams.set('sort', sort.value);
    if (page > 1) url.searchParams.set('page', String(page));
    return url;
  }
  function setBusy(value) {
    busy = value;
    results.inert = value;
    results.setAttribute('aria-busy', String(value));
  }
  function begin() {
    invalidate();
    setBusy(true);
    reload.hidden = true;
    status.textContent = 'در حال به‌روزرسانی فهرست…';
  }
  function updateContext(url) {
    document.querySelectorAll('[data-roster-context]').forEach((input) => {
      const key = input.dataset.rosterContext;
      input.value = url.searchParams.get(key) || (key === 'page' ? '1' : key === 'sort' ? 'name' : '');
    });
    document.querySelectorAll('a[data-preserve-roster]').forEach((link) => {
      const target = new URL(link.href, window.location.href);
      ['q', 'sort', 'page'].forEach((key) => {
        const value = url.searchParams.get(key);
        if (value) target.searchParams.set(key, value);
        else target.searchParams.delete(key);
      });
      link.href = target.toString();
    });
  }
  async function load(url, mode, focus) {
    const id = ++sequence;
    const request = new AbortController();
    controller = request;
    try {
      const response = await window.fetch(url.toString(), {credentials: 'same-origin', signal: request.signal, headers: {'X-Requested-With': 'XMLHttpRequest'}});
      if (!response.ok || (response.redirected && new URL(response.url).pathname !== '/app/participants/exams')) throw new Error('invalid response');
      const doc = new DOMParser().parseFromString(await response.text(), 'text/html');
      const incoming = doc.querySelector('[data-roster-results]');
      if (!incoming || incoming.dataset.rosterExam !== exam.value || !incoming.dataset.rosterUrl) throw new Error('invalid roster');
      const canonical = new URL(incoming.dataset.rosterUrl, window.location.href);
      if (canonical.origin !== window.location.origin || canonical.pathname !== '/app/participants/exams' || canonical.searchParams.get('exam') !== exam.value) throw new Error('invalid roster URL');
      if (id !== sequence) return;
      results.replaceChildren(...Array.from(incoming.childNodes));
      results.dataset.rosterUrl = canonical.toString();
      search.value = canonical.searchParams.get('q') || '';
      sort.value = canonical.searchParams.get('sort') || 'name';
      clear.hidden = !search.value;
      const clearURL = urlFor(); clearURL.searchParams.delete('q'); clear.href = clearURL.toString();
      updateContext(canonical);
      setBusy(false);
      reload.hidden = true;
      if (mode === 'push') window.history.pushState(null, '', canonical);
      else if (mode === 'replace' || (mode === 'none' && window.location.href !== canonical.toString())) window.history.replaceState(null, '', canonical);
      if (window.OmegaParticipantsTabs) window.OmegaParticipantsTabs.urlChanged();
      const summary = results.querySelector('[data-roster-summary]');
      status.textContent = summary ? summary.textContent.trim() : 'فهرست به‌روزرسانی شد.';
      if (focus) results.focus();
    } catch (error) {
      if (id !== sequence || error.name === 'AbortError') return;
      status.textContent = 'دریافت فهرست ناموفق بود. دوباره تلاش کنید یا صفحه را بارگذاری کنید.';
      reload.href = url.toString();
      reload.hidden = false;
    } finally {
      if (controller === request) controller = null;
    }
  }
  function change(immediate, mode) {
    begin();
    const url = urlFor();
    clear.hidden = !search.value.trim();
    if (immediate) load(url, mode, false);
    else timer = setTimeout(() => load(url, mode, false), 350);
  }
  search.addEventListener('compositionstart', begin);
  search.addEventListener('input', (event) => { if (!event.isComposing) change(false, 'replace'); });
  search.addEventListener('compositionend', () => change(false, 'replace'));
  sort.addEventListener('change', () => change(true, 'push'));
  filters.addEventListener('submit', (event) => { event.preventDefault(); change(true, 'push'); });
  clear.addEventListener('click', (event) => { event.preventDefault(); search.value = ''; change(true, 'push'); });
  results.addEventListener('click', (event) => {
    const link = event.target.closest('.roster-pagination a');
    if (!link || busy || event.button !== 0 || event.metaKey || event.ctrlKey || event.shiftKey || event.altKey) return;
    event.preventDefault(); begin(); load(new URL(link.href, window.location.href), 'push', true);
  });
  results.addEventListener('click', (event) => { if (busy) { event.preventDefault(); event.stopImmediatePropagation(); } }, true);
  const onPopState = () => {
    const url = new URL(window.location.href);
    if (url.pathname !== '/app/participants/exams' || (url.searchParams.get('exam') && url.searchParams.get('exam') !== exam.value) ||
        ['group_q', 'group_page', 'exam_q', 'exam_page'].some((key) => {
          const input = filters.querySelector(`[name="${key}"]`);
          const fallback = key.endsWith('_page') ? '1' : '';
          return (url.searchParams.get(key) || fallback) !== (input && input.value || fallback);
        })) { window.location.reload(); return; }
    search.value = url.searchParams.get('q') || '';
    sort.value = ['newest', 'oldest'].includes(url.searchParams.get('sort')) ? url.searchParams.get('sort') : 'name';
    begin(); load(urlFor(Number(url.searchParams.get('page')) || 1), 'none', false);
  };
  window.addEventListener('popstate', onPopState);
  window.addEventListener('pagehide', invalidate);
  if (window.OmegaParticipantsTabs) window.OmegaParticipantsTabs.addCleanup(() => {
    invalidate();
    window.removeEventListener('popstate', onPopState);
    window.removeEventListener('pagehide', invalidate);
  });
});
