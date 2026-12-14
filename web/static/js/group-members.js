(function (mount) {
  if (typeof window !== "undefined" && window.OmegaParticipantsTabs) window.OmegaParticipantsTabs.register(mount);
  else mount();
})(function () {
  'use strict';
  const filters = document.querySelector('[data-group-filters]');
  const results = document.querySelector('[data-group-results]');
  if (!filters || !results) return;
  const search = filters.querySelector('[name="q"]');
  const sort = filters.querySelector('[name="sort"]');
  const group = filters.querySelector('[name="group"]');
  const apply = filters.querySelector('[data-group-filter-submit]');
  const clear = filters.querySelector('[data-group-clear]');
  const status = document.querySelector('[data-group-live-status]');
  const reload = document.querySelector('[data-group-reload]');
  const dialog = document.querySelector('[data-group-remove-dialog]');
  if (!search || !sort || !group || !status || !reload) return;

  function selection() {
    const all = results.querySelector('[data-group-select-all]');
    const wrap = results.querySelector('[data-group-select-all-wrap]');
    const members = Array.from(results.querySelectorAll('[data-group-select-person]'));
    const count = results.querySelector('[data-group-selected-count]');
    if (!all || !members.length) return;
    if (wrap) wrap.hidden = false;
    const n = members.filter((member) => member.checked).length;
    all.checked = n === members.length;
    all.indeterminate = n > 0 && n < members.length;
    if (count) count.textContent = n ? `${n.toLocaleString('fa-IR')} نفر انتخاب شده‌اند.` : '';
  }
  function clearSelection() {
    results.querySelectorAll('[data-group-select-person]').forEach((member) => { member.checked = false; });
    selection();
  }
  results.addEventListener('change', (event) => {
    if (event.target.matches('[data-group-select-all]')) {
      results.querySelectorAll('[data-group-select-person]').forEach((member) => { member.checked = event.target.checked; });
    }
    if (event.target.matches('[data-group-select-all], [data-group-select-person]')) selection();
  });
  selection();

  // Preserve the full-page form/link fallback when these browser APIs are missing.
  if (typeof window.fetch !== 'function' || typeof DOMParser !== 'function' ||
      typeof AbortController !== 'function' || typeof URLSearchParams !== 'function' ||
      !window.history || typeof window.history.pushState !== 'function') return;
  if (apply) apply.hidden = true;
  let timer, controller, sequence = 0, busy = false, discardApproved = false, committing = false;
  let reviewRequest;
  const pageRoot = filters.closest('.participants-page');
  let applied = { search: search.value, sort: sort.value, url: window.location.href };

  function listURL(page = 1) {
    const url = new URL(filters.action, window.location.href);
    url.searchParams.set('group', group.value);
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
  function dirtyEdits() {
    return Array.from(results.querySelectorAll('.group-person-edit input:not([type="hidden"])')).some((input) => {
      if (input.type === 'checkbox') return input.checked !== input.defaultChecked;
      return input.value !== input.defaultValue;
    });
  }
  function allowDiscard() {
    if (!discardApproved && dirtyEdits()) {
      if (!window.confirm('تغییرات ذخیره‌نشده این صفحه کنار گذاشته شوند؟')) return false;
      discardApproved = true;
    }
    return true;
  }
  function invalidate() {
    clearTimeout(timer);
    sequence++;
    if (controller) controller.abort();
    controller = null;
  }
  function beginChange() {
    if (!allowDiscard()) {
      search.value = applied.search;
      sort.value = applied.sort;
      return false;
    }
    invalidate();
    clearSelection();
    setBusy(true);
    reload.hidden = true;
    status.textContent = 'در حال به‌روزرسانی فهرست… انتخاب‌های قبلی پاک شدند.';
    return true;
  }
  function parsedPage(response, html) {
    if (!response.ok || response.redirected && new URL(response.url).pathname !== '/app/participants') throw new Error('invalid response');
    const doc = new DOMParser().parseFromString(html, 'text/html');
    const incoming = doc.querySelector('[data-group-results]');
    const incomingGroup = doc.querySelector('[data-group-filters] [name="group"]');
    if (!incoming || !incomingGroup || incomingGroup.value !== group.value) throw new Error('invalid group page');
    return { doc, incoming };
  }
  function groupNameVersion() {
    const option = document.querySelector('[data-participants-exam-select] option:checked');
    return option ? (option.dataset.renameVersion || '0') : '0';
  }
  function replaceList(page, versionAtRequest) {
    results.replaceChildren(...Array.from(page.incoming.childNodes));
    const oldOption = document.querySelector('[data-participants-exam-select] option:checked');
    const newOption = page.doc.querySelector('[data-participants-exam-select] option:checked');
    if (oldOption && newOption && oldOption.value === newOption.value) {
      const currentName = oldOption.dataset.groupName;
      const returnedName = newOption.dataset.groupName;
      if ((oldOption.dataset.renameVersion || '0') !== versionAtRequest && currentName && returnedName && currentName !== returnedName && newOption.textContent.startsWith(returnedName)) {
        // A search begun before a rename can finish afterwards. Keep the newer
        // name while taking fresh counts and updating shared-group labels.
        oldOption.textContent = currentName + newOption.textContent.slice(returnedName.length);
        results.querySelectorAll('[data-group-person-groups]').forEach((list) => {
          const old = Array.from(list.children).find((element) => element.textContent === returnedName);
          if (old) old.textContent = currentName;
        });
      } else {
        oldOption.textContent = newOption.textContent;
        if (returnedName) oldOption.dataset.groupName = returnedName;
      }
    }
    selection();
  }
  async function load(url, mode, focusResults) {
    const id = ++sequence;
    const nameVersion = groupNameVersion();
    controller = new AbortController();
    const request = controller;
    try {
      const response = await window.fetch(url.toString(), { credentials: 'same-origin', signal: request.signal, headers: { 'X-Requested-With': 'XMLHttpRequest' } });
      const page = parsedPage(response, await response.text());
      if (id !== sequence) return;
      replaceList(page, nameVersion);
      setBusy(false);
      discardApproved = false;
      reload.hidden = true;
      applied = { search: search.value, sort: sort.value, url: url.toString() };
      if (mode === 'push') window.history.pushState(null, '', url);
      else if (mode === 'replace') window.history.replaceState(null, '', url);
      if (window.OmegaParticipantsTabs) window.OmegaParticipantsTabs.urlChanged();
      clear.hidden = !search.value;
      const clearURL = listURL();
      clearURL.searchParams.delete('q');
      clear.href = clearURL.toString();
      const summary = results.querySelector('.group-list-summary span');
      status.textContent = summary ? summary.textContent : 'فهرست به‌روزرسانی شد.';
      if (focusResults) results.focus();
    } catch (error) {
      if (id !== sequence || error.name === 'AbortError') return;
      // Keep stale rows inert: their return context no longer matches the filters.
      status.textContent = 'دریافت فهرست ناموفق بود. دوباره تلاش کنید یا صفحه را بارگذاری کنید.';
      reload.href = url.toString();
      reload.hidden = false;
    } finally {
      if (controller === request) controller = null;
    }
  }
  function requestFilters(immediate, mode) {
    if (!beginChange()) return;
    clear.hidden = !search.value;
    const url = listURL();
    if (immediate) load(url, mode, false);
    else timer = setTimeout(() => load(url, mode, false), 350);
  }
  let compositionAllowed = true;
  search.addEventListener('compositionstart', () => { compositionAllowed = beginChange(); });
  search.addEventListener('input', (event) => { if (!event.isComposing) requestFilters(false, 'replace'); });
  search.addEventListener('compositionend', () => {
    if (compositionAllowed) requestFilters(false, 'replace');
    else { search.value = applied.search; sort.value = applied.sort; }
  });
  sort.addEventListener('change', () => requestFilters(true, 'push'));
  filters.addEventListener('submit', (event) => { event.preventDefault(); requestFilters(true, 'push'); });
  if (clear) clear.addEventListener('click', (event) => { event.preventDefault(); search.value = ''; requestFilters(true, 'push'); });
  results.addEventListener('click', (event) => {
    const link = event.target.closest('.group-pagination a');
    if (!link || event.button !== 0 || event.metaKey || event.ctrlKey || event.shiftKey || event.altKey) return;
    event.preventDefault();
    if (!beginChange()) return;
    load(new URL(link.href, window.location.href), 'push', true);
  });
  // Also block keyboard submission in older browsers without inert support.
  results.addEventListener('submit', (event) => { if (busy) event.preventDefault(); }, true);
  results.addEventListener('click', (event) => { if (busy) { event.preventDefault(); event.stopImmediatePropagation(); } }, true);
  const onPopState = () => {
    if (dialog && dialog.open) {
      if (committing) { window.history.pushState(null, '', applied.url); return; }
      dialog.close();
    }
    if (!allowDiscard()) { window.history.pushState(null, '', applied.url); return; }
    const url = new URL(window.location.href);
    if (url.pathname !== '/app/participants' || url.searchParams.get('group') !== group.value) { window.location.reload(); return; }
    search.value = url.searchParams.get('q') || '';
    sort.value = ['newest', 'oldest'].includes(url.searchParams.get('sort')) ? url.searchParams.get('sort') : 'name';
    if (beginChange()) load(url, 'none', false);
  };
  window.addEventListener('popstate', onPopState);
  if (window.OmegaParticipantsTabs) window.OmegaParticipantsTabs.addCleanup(() => {
    invalidate();
    if (reviewRequest) reviewRequest.abort();
    window.removeEventListener('popstate', onPopState);
  });

  // Review on the server first, then commit exactly those reviewed IDs and
  // version tokens. The ordinary review page remains the no-dialog fallback.
  if (!dialog || typeof dialog.showModal !== 'function') return;
  const dialogStatus = dialog.querySelector('[data-group-dialog-status]');
  const names = dialog.querySelector('[data-group-dialog-names]');
  const confirm = dialog.querySelector('[data-group-dialog-confirm]');
  const cancel = dialog.querySelector('[data-group-dialog-cancel]');
  const dialogReload = dialog.querySelector('[data-group-dialog-reload]');
  if (!dialogStatus || !names || !confirm || !cancel || !dialogReload) return;
  let reviewed, opener;
  results.addEventListener('submit', async (event) => {
    const form = event.target;
    if (busy || form.id !== 'group-bulk-select' || !event.submitter || event.submitter.value !== 'remove') return;
    event.preventDefault();
    const selected = results.querySelectorAll('[data-group-select-person]:checked');
    if (!selected.length) { status.textContent = 'ابتدا دست‌کم یک نفر را انتخاب کنید.'; return; }
    if (dirtyEdits() && !window.confirm('تغییرات ذخیره‌نشده این صفحه کنار گذاشته شوند؟')) return;
    opener = event.submitter;
    reviewed = null;
    confirm.disabled = true;
    cancel.disabled = false;
    dialogReload.hidden = true;
    names.replaceChildren();
    dialogStatus.textContent = 'در حال بررسی اعضای انتخاب‌شده…';
    dialog.showModal();
    cancel.focus();
    const body = new URLSearchParams(new FormData(form));
    body.set('operation', 'remove');
    reviewRequest = new AbortController();
    const request = reviewRequest;
    try {
      const response = await window.fetch(form.action, { method: 'POST', body, credentials: 'same-origin', signal: request.signal });
      const html = await response.text();
      if (!dialog.open || reviewRequest !== request) return;
      if (!response.ok || response.redirected) throw new Error('review failed');
      const doc = new DOMParser().parseFromString(html, 'text/html');
      const reviewForm = doc.querySelector('.group-bulk-form');
      if (!reviewForm || reviewForm.querySelector('[name="operation"]').value !== 'remove') throw new Error('invalid review');
      reviewed = new URLSearchParams(new FormData(reviewForm));
      reviewed.set('confirm', 'on');
      const people = Array.from(reviewForm.querySelectorAll('.group-bulk-person > strong'));
      if (!people.length || people.length !== selected.length) throw new Error('invalid selection');
      people.forEach((person) => { const li = document.createElement('li'); li.textContent = person.textContent; names.append(li); });
      dialogStatus.textContent = `${people.length.toLocaleString('fa-IR')} نفر برای حذف انتخاب شده‌اند.`;
      confirm.disabled = false;
    } catch (error) {
      if (error.name !== 'AbortError' && dialog.open) dialogStatus.textContent = 'بررسی اعضا ناموفق بود. پنجره را ببندید و دوباره تلاش کنید.';
    } finally { if (reviewRequest === request) reviewRequest = null; }
  });
  cancel.addEventListener('click', () => { if (!committing) dialog.close(); });
  dialog.addEventListener('cancel', (event) => { if (committing) event.preventDefault(); });
  dialog.addEventListener('close', () => {
    if (reviewRequest) reviewRequest.abort();
    reviewRequest = null;
    reviewed = null;
    if (opener && opener.isConnected) opener.focus(); else results.focus();
  });
  confirm.addEventListener('click', async () => {
    if (!reviewed || committing) return;
    committing = true;
    if (pageRoot) pageRoot.dataset.navMutation = 'pending';
    let unknown = false;
    confirm.disabled = true;
    cancel.disabled = true;
    dialogStatus.textContent = 'در حال حذف…';
    const nameVersion = groupNameVersion();
    try {
      const response = await window.fetch('/app/participants/groups/people/bulk', { method: 'POST', body: reviewed, credentials: 'same-origin' });
      const destination = new URL(response.url, window.location.href);
      if (!response.redirected || destination.pathname !== '/app/participants') throw new Error('unknown outcome');
      if (destination.searchParams.has('err')) {
        dialogStatus.textContent = destination.searchParams.get('err') + ' هیچ تغییری ذخیره نشد.';
        cancel.disabled = false;
        return;
      }
      const page = parsedPage(response, await response.text());
      replaceList(page, nameVersion);
      setBusy(false);
      destination.searchParams.delete('ok');
      window.history.replaceState(null, '', destination);
      if (window.OmegaParticipantsTabs) window.OmegaParticipantsTabs.urlChanged();
      applied.url = destination.toString();
      discardApproved = false;
      status.textContent = 'اعضای انتخاب‌شده از گروه حذف شدند.';
      dialog.close();
    } catch (_) {
      // The server may have committed before the connection was interrupted.
      unknown = true;
      dialogStatus.textContent = 'نتیجه حذف مشخص نیست. پیش از تلاش دوباره صفحه را بارگذاری کنید.';
      dialogReload.href = applied.url;
      dialogReload.hidden = false;
      reload.href = applied.url;
      reload.hidden = false;
      status.textContent = 'نتیجه حذف مشخص نیست؛ ابتدا صفحه را دوباره بارگذاری کنید.';
      cancel.disabled = false;
      reviewed = null;
      setBusy(true);
    } finally { committing = false; if (pageRoot) pageRoot.dataset.navMutation = unknown ? 'uncertain' : ''; }
  });
});
