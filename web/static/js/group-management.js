(function (mount) {
  if (typeof window !== "undefined" && window.OmegaParticipantsTabs) window.OmegaParticipantsTabs.register(mount);
  else mount();
})(function () {
  'use strict';
  const root = document.querySelector('[data-group-management]');
  if (!root) return;
  const nav = root.querySelector('[data-group-management-tabs]');
  const buttons = Array.from(root.querySelectorAll('[data-group-tab]'));
  const details = Array.from(root.querySelectorAll('details[data-group-action]'));
  const form = root.querySelector('[data-group-rename]');
  const name = form && form.querySelector('[name="name"]');
  const status = root.querySelector('[data-group-management-status]');
  const reload = root.querySelector('[data-group-management-reload]');
  if (!nav || buttons.length !== 2 || details.length !== 2 || !name || !status || !reload) return;

  // Native details/forms remain usable without JS. Enhance them into two
  // disclosure-style tabs (both may be closed), retaining the original forms.
  const panels = new Map();
  for (const detail of details) {
    const key = detail.dataset.groupAction;
    const content = detail.querySelector('[data-group-action-content]');
    const button = buttons.find((item) => item.dataset.groupTab === key);
    if (!content || !button) return;
    panels.set(key, { detail, content, button });
  }
  for (const [key, item] of panels) {
    const panel = document.createElement('section');
    panel.id = 'group-panel-' + key;
    panel.className = 'group-management-panel';
    panel.setAttribute('aria-label', item.button.textContent.trim());
    panel.hidden = true;
    panel.append(item.content);
    item.detail.replaceWith(panel);
    item.panel = panel;
  }
  nav.hidden = false;
  let active = '', pending = false, uncertain = false;
  const pageRoot = root.closest('.participants-page');
  for (const [key, item] of panels) {
    item.button.addEventListener('click', () => {
      if (pending) return;
      const next = active === key ? '' : key;
      if (active === 'rename' && next !== 'rename' && name.value !== name.defaultValue &&
          !window.confirm('نام گروه هنوز ذخیره نشده است. بخش دیگری باز شود؟ تغییر واردشده حفظ می‌شود.')) return;
      active = next;
      for (const [id, other] of panels) {
        const open = id === active;
        other.panel.hidden = !open;
        other.button.setAttribute('aria-expanded', String(open));
      }
    });
  }

  // Keep the ordinary POST/redirect flow when fetch is unavailable.
  if (typeof window.fetch !== 'function' || typeof DOMParser !== 'function' ||
      typeof URLSearchParams !== 'function' || typeof FormData !== 'function') return;
  const submit = form.querySelector('button[type="submit"]');
  const select = document.querySelector('[data-participants-exam-select]');
  if (!submit) return;
  form.addEventListener('submit', async (event) => {
    event.preventDefault();
    if (pending || uncertain) return;
    const body = new URLSearchParams(new FormData(form));
    const groupID = body.get('group');
    const url = new URL(window.location.href);
    for (const [key, input] of [['q', 'return_q'], ['sort', 'return_sort'], ['page', 'return_page']]) {
      if (url.searchParams.has(key)) body.set(input, url.searchParams.get(key));
      else body.delete(input);
    }
    const wasSelectDisabled = select && select.disabled;
    pending = true;
    if (pageRoot) pageRoot.dataset.navMutation = 'pending';
    submit.disabled = true;
    name.readOnly = true;
    buttons.forEach((button) => { button.disabled = true; });
    if (select) select.disabled = true;
    status.textContent = 'در حال ذخیره نام گروه…';
    reload.hidden = true;
    try {
      const response = await window.fetch(form.action, { method: 'POST', body, credentials: 'same-origin' });
      const dest = new URL(response.url, window.location.href);
      if (!response.redirected || dest.origin !== window.location.origin || dest.pathname !== '/app/participants') throw new Error('unknown outcome');
      if (dest.searchParams.has('err')) {
        status.textContent = dest.searchParams.get('err');
        return;
      }
      if (!response.ok || !dest.searchParams.has('ok') || dest.searchParams.get('group') !== groupID) throw new Error('unknown outcome');
      const doc = new DOMParser().parseFromString(await response.text(), 'text/html');
      const serverName = doc.querySelector('#rename-group');
      const serverOption = doc.querySelector('[data-participants-exam-select] option:checked');
      const currentOption = select && select.selectedOptions[0];
      if (!serverName || !serverOption || serverOption.value !== groupID || !currentOption || currentOption.value !== groupID) throw new Error('unknown outcome');
      const oldName = name.defaultValue;
      const newName = serverName.value;
      document.querySelectorAll('[data-group-current-name]').forEach((element) => { element.textContent = newName; });
      document.querySelectorAll('[data-group-person-groups]').forEach((list) => {
        const old = Array.from(list.children).find((element) => element.textContent === oldName);
        if (old) old.textContent = newName;
      });
      currentOption.textContent = serverOption.textContent;
      currentOption.dataset.groupName = newName;
      currentOption.dataset.renameVersion = String((Number(currentOption.dataset.renameVersion) || 0) + 1);
      name.value = newName;
      name.defaultValue = newName;
      status.textContent = 'نام گروه ذخیره شد.';
    } catch (_) {
      // The mutation might have completed before the response was lost.
      uncertain = true;
      status.textContent = 'نتیجه ذخیره مشخص نیست؛ پیش از تلاش دوباره صفحه را بارگذاری کنید.';
      reload.href = window.location.href;
      reload.hidden = false;
    } finally {
      pending = false;
      if (pageRoot) pageRoot.dataset.navMutation = uncertain ? 'uncertain' : '';
      submit.disabled = uncertain;
      name.readOnly = false;
      buttons.forEach((button) => { button.disabled = false; });
      if (select) select.disabled = wasSelectDisabled;
    }
  });
});
