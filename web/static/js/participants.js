(() => {
  const tabs = Array.from(document.querySelectorAll('[data-participants-tab]'));
  const panels = Array.from(document.querySelectorAll('[data-participants-panel]'));
  if (!tabs.length || !panels.length) return;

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
})();
