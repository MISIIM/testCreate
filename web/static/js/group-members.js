(() => {
  'use strict';
  const wrap = document.querySelector('[data-group-select-all-wrap]');
  const all = document.querySelector('[data-group-select-all]');
  const members = Array.from(document.querySelectorAll('[data-group-select-person]'));
  const count = document.querySelector('[data-group-selected-count]');
  if (!all || !members.length) return;
  if (wrap) wrap.hidden = false;
  const refresh = () => {
    const n = members.filter((member) => member.checked).length;
    all.checked = n === members.length;
    all.indeterminate = n > 0 && n < members.length;
    if (count) count.textContent = n ? `${n.toLocaleString('fa-IR')} نفر انتخاب شده‌اند.` : '';
  };
  all.addEventListener('change', () => { members.forEach((member) => { member.checked = all.checked; }); refresh(); });
  members.forEach((member) => member.addEventListener('change', refresh));
  refresh();
})();
