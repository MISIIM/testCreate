(function (mount) {
  if (typeof window !== "undefined" && window.OmegaParticipantsTabs) window.OmegaParticipantsTabs.register(mount);
  else mount();
})(function () {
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

});
