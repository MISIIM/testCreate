(() => {
  'use strict';
  const form = document.querySelector('[data-group-preview-form]');
  const busy = document.querySelector('[data-group-preview-busy]');
  if (form && busy) form.addEventListener('submit', () => { busy.hidden = false; });
  const filter = document.querySelector('[data-group-filter-errors]');
  const filterWrap = document.querySelector('[data-group-filter-wrap]');
  if (filter && filterWrap) {
    const rows = Array.from(document.querySelectorAll('[data-group-row]'));
    filterWrap.hidden = false;
    filter.addEventListener('change', () => {
      rows.forEach((row) => { row.hidden = filter.checked && row.dataset.groupError !== 'true'; });
    });
  }
  const el = document.querySelector('[data-group-draft-seconds]');
  if (!el) return;
  const seconds = Number(el.dataset.groupDraftSeconds);
  if (!Number.isFinite(seconds)) return;
  const deadline = Date.now() + Math.max(0, seconds) * 1000;
  function update() {
    const remaining = Math.max(0, Math.ceil((deadline - Date.now()) / 1000));
    let message;
    if (!remaining) {
      message = 'زمان پیش‌نمایش تمام شد. پیش از بارگذاری دوباره، اصلاحات خود را یادداشت کنید.';
    } else if (remaining <= 60) {
      message = 'کمتر از یک دقیقه تا انقضای پیش‌نمایش باقی مانده است؛ اصلاحات را بررسی و ثبت کنید.';
    } else {
      const minutes = String(Math.ceil(remaining / 60)).replace(/[0-9]/g, (digit) => '۰۱۲۳۴۵۶۷۸۹'[Number(digit)]);
      message = 'زمان باقی‌مانده پیش‌نمایش: حدود ' + minutes + ' دقیقه.';
    }
    if (el.textContent !== message) el.textContent = message;
  }
  update();
  window.setInterval(update, 10000);
})();
