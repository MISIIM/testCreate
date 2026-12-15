/* OmegaForm — رفتارهای کوچک پنل */
(function () {
  "use strict";

  /* لینک دعوت بدون جاوااسکریپت هم به‌صورت دستی قابل انتخاب و کپی است. */
  document.querySelectorAll("[data-invite-copy]").forEach(function (button) {
    var row = button.closest(".p-invite");
    var input = row && row.querySelector("[data-invite-copy-source]");
    var status = row && row.querySelector("[data-invite-copy-status]");
    if (!input || !status) return;

    var pending = false;
    function finish(message) {
      pending = false;
      button.removeAttribute("aria-disabled");
      status.textContent = message;
    }
    button.addEventListener("click", function () {
      if (pending) return;
      pending = true;
      button.setAttribute("aria-disabled", "true");
      status.textContent = "در حال کپی لینک دعوت…";
      try {
        if (!navigator.clipboard || typeof navigator.clipboard.writeText !== "function") {
          throw new Error("Clipboard unavailable");
        }
        var result = navigator.clipboard.writeText(input.value);
        if (!result || typeof result.then !== "function") throw new Error("Clipboard result unavailable");
        result.then(function () {
          finish("لینک دعوت کپی شد.");
        }, function () {
          finish("کپی خودکار ممکن نشد؛ لینک را انتخاب و دستی کپی کنید.");
        });
      } catch (_) {
        finish("کپی خودکار ممکن نشد؛ لینک را انتخاب و دستی کپی کنید.");
      }
    });
    button.hidden = false;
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
