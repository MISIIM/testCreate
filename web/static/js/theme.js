/* اعمال تم پیش از رندر (جلوگیری از پرش رنگ). غیر defer، در <head> بارگذاری می‌شود. */
(function () {
  "use strict";
  var root = document.documentElement;
  var theme = null;
  try { theme = localStorage.getItem("of-theme"); } catch (e) {}
  if (theme !== "dark" && theme !== "light") {
    theme = window.matchMedia && window.matchMedia("(prefers-color-scheme: dark)").matches ? "dark" : "light";
  }
  root.setAttribute("data-theme", theme);
  root.style.colorScheme = theme;
})();
