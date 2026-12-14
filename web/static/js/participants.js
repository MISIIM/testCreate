(() => {
  'use strict';

  // Keep the submit button as a fallback when JavaScript is unavailable.
  const examForm = document.querySelector('[data-participants-exam-form]');
  const examSelect = document.querySelector('[data-participants-exam-select]');
  if (examForm && examSelect && !examSelect.disabled) {
    const submitButton = examForm.querySelector('button[type="submit"]');
    examSelect.addEventListener('change', () => {
      if (typeof examForm.requestSubmit === 'function') examForm.requestSubmit();
      else examForm.submit();
    });
    if (submitButton) submitButton.hidden = true;
    examForm.classList.add('is-auto-submit');
  }

  const uploadForm = document.querySelector('[data-group-upload-form]');
  const uploadBusy = document.querySelector('[data-group-upload-busy]');
  if (uploadForm && uploadBusy) uploadForm.addEventListener('submit', () => { uploadBusy.hidden = false; });

  const actions = document.querySelector('[data-participants-actions]');
  const tabs = Array.from(document.querySelectorAll('[data-participants-tab]'));
  const panels = Array.from(document.querySelectorAll('[data-participants-panel]'));
  const tabList = document.querySelector('[data-participants-tabs]');

  function activate(name, focus = false) {
    tabs.forEach((tab) => {
      const selected = tab.dataset.participantsTab === name;
      tab.setAttribute('aria-selected', String(selected));
      tab.tabIndex = selected ? 0 : -1;
      if (selected && focus) tab.focus();
    });
    panels.forEach((panel) => {
      panel.hidden = panel.dataset.participantsPanel !== name;
    });
  }

  if (tabList && tabs.length && panels.length) {
    panels.forEach((panel) => {
      panel.setAttribute('role', 'tabpanel');
      panel.setAttribute('aria-labelledby', 'participants-tab-' + panel.dataset.participantsPanel);
    });
    tabList.hidden = false;
    const selected = tabs.find((tab) => tab.getAttribute('aria-selected') === 'true') || tabs[0];
    activate(selected.dataset.participantsTab);
    tabs.forEach((tab, index) => {
      tab.addEventListener('click', () => activate(tab.dataset.participantsTab));
      tab.addEventListener('keydown', (event) => {
        let next = index;
        if (event.key === 'ArrowLeft' || event.key === 'ArrowDown') next = (index + 1) % tabs.length;
        else if (event.key === 'ArrowRight' || event.key === 'ArrowUp') next = (index + tabs.length - 1) % tabs.length;
        else if (event.key === 'Home') next = 0;
        else if (event.key === 'End') next = tabs.length - 1;
        else return;
        event.preventDefault();
        activate(tabs[next].dataset.participantsTab, true);
      });
    });
  }

  // Progressive enhancement: without native dialog support the existing forms
  // remain visible in the page, including validation errors.
  if (actions) {
    const dialog = document.createElement('dialog');
    if (typeof dialog.showModal === 'function') {
      dialog.className = 'participants-dialog';
      dialog.id = 'participants-dialog';
      dialog.setAttribute('aria-labelledby', 'participants-actions-title');
      actions.before(dialog);
      dialog.append(actions);

      const openers = Array.from(document.querySelectorAll('[data-participants-open]'));
      const close = actions.querySelector('[data-participants-close]');
      let opener = null;
      openers.forEach((button) => {
        button.hidden = false;
        button.setAttribute('aria-haspopup', 'dialog');
        button.setAttribute('aria-controls', dialog.id);
        button.addEventListener('click', () => {
          opener = button;
          dialog.showModal();
          if (close) close.focus();
        });
      });
      if (close) {
        close.hidden = false;
        close.addEventListener('click', () => dialog.close());
      }
      dialog.addEventListener('close', () => {
        if (opener && opener.isConnected) opener.focus();
      });
      if (actions.dataset.autoOpen === 'true') {
        opener = openers[0] || null;
        dialog.showModal();
        const alert = actions.querySelector('[role="alert"]');
        if (alert) {
          alert.tabIndex = -1;
          alert.focus();
        }
      }
    }
  }

  // Search the group rows already present; without JS the complete list and
  // every connection form remain available.
  const groupSearch = document.querySelector('[data-exam-group-search]');
  const groupSearchWrap = document.querySelector('[data-exam-group-search-wrap]');
  const groupSearchStatus = document.querySelector('[data-exam-group-search-status]');
  const groupNoResults = document.querySelector('[data-exam-group-no-results]');
  const groupRows = Array.from(document.querySelectorAll('[data-exam-group-row]'));
  if (groupSearch && groupSearchWrap && groupSearchStatus && groupNoResults && groupRows.length) {
    const normalizeGroup = (value) => value.toLowerCase()
      .replace(/[۰-۹]/g, (digit) => String('۰۱۲۳۴۵۶۷۸۹'.indexOf(digit)))
      .replace(/[٠-٩]/g, (digit) => String('٠١٢٣٤٥٦٧٨٩'.indexOf(digit)))
      .replace(/ي/g, 'ی').replace(/ك/g, 'ک').replace(/\s+/g, ' ').trim();
    const groupNames = groupRows.map((row) => normalizeGroup(row.querySelector('[data-exam-group-name]').textContent));
    groupSearchWrap.hidden = false;
    groupSearch.addEventListener('input', () => {
      const query = normalizeGroup(groupSearch.value);
      let count = 0;
      groupRows.forEach((row, index) => {
        row.hidden = !groupNames[index].includes(query);
        if (!row.hidden) count++;
      });
      groupNoResults.hidden = count !== 0;
      const faCount = String(count).replace(/[0-9]/g, (digit) => '۰۱۲۳۴۵۶۷۸۹'[Number(digit)]);
      groupSearchStatus.textContent = query ? `${faCount} گروه پیدا شد.` : '';
    });
  }

  // The roster currently contains at most 500 rows, so search the rows already
  // returned for the selected exam; no extra request or hidden personal data.
  const search = document.querySelector('[data-participants-search]');
  const searchWrap = document.querySelector('[data-participants-search-wrap]');
  const searchStatus = document.querySelector('[data-participants-search-status]');
  const noResults = document.querySelector('[data-participants-no-results]');
  const rows = Array.from(document.querySelectorAll('[data-participant-row]'));
  if (search && searchWrap && searchStatus && noResults && rows.length) {
    const normalize = (value) => value.toLowerCase()
      .replace(/[۰-۹]/g, (digit) => String('۰۱۲۳۴۵۶۷۸۹'.indexOf(digit)))
      .replace(/[٠-٩]/g, (digit) => String('٠١٢٣٤٥٦٧٨٩'.indexOf(digit)))
      .replace(/ي/g, 'ی').replace(/ك/g, 'ک').replace(/\s+/g, ' ').trim();
    const fa = (value) => String(value).replace(/[0-9]/g, (digit) => '۰۱۲۳۴۵۶۷۸۹'[Number(digit)]);
    const searchable = rows.map((row) => normalize(Array.from(row.cells).slice(0, 3).map((cell) => cell.textContent).join(' ')));
    searchWrap.hidden = false;
    search.addEventListener('input', () => {
      const query = normalize(search.value);
      let count = 0;
      rows.forEach((row, index) => {
        const visible = searchable[index].includes(query);
        row.hidden = !visible;
        if (visible) count++;
      });
      noResults.hidden = count !== 0;
      searchStatus.textContent = query ? `${fa(count)} نفر پیدا شد.` : '';
    });
  }
})();
