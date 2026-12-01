/* OmegaForm — رفتارهای کوچک پنل */
(function () {
  "use strict";

  /* کپی کد/لینک آزمون */
  document.addEventListener("click", function (e) {
    var el = e.target.closest("[data-copy]");
    if (!el) return;
    var text = el.getAttribute("data-copy");
    if (!navigator.clipboard) return;
    navigator.clipboard.writeText(text).then(function () {
      var old = el.textContent;
      el.textContent = "کپی شد ✓";
      setTimeout(function () { el.textContent = old; }, 1400);
    });
  });

  /* تأیید عملیات حساس */
  document.addEventListener("submit", function (e) {
    var msg = e.target.getAttribute("data-confirm");
    if (msg && !window.confirm(msg)) e.preventDefault();
  });

  /* جلوگیری از ارسال دوباره فرم‌ها */
  document.addEventListener("submit", function (e) {
    var btn = e.target.querySelector('button[type="submit"]');
    if (!btn || e.defaultPrevented) return;
    setTimeout(function () {
      btn.disabled = true;
      btn.setAttribute("data-busy", "1");
    }, 0);
  });
})();
