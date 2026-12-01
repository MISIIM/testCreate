/* اعمال تم پیش از رندر (جلوگیری از پرش رنگ). درون <head> و غیر defer.
   اولویت: کوکی/مقدار سمت سرور → localStorage → تنظیم سیستم. */
(function () {
  "use strict";
  var root = document.documentElement;
  var server = root.getAttribute("data-theme");
  var stored = null;
  try { stored = localStorage.getItem("of-theme"); } catch (e) {}
  var theme = stored || server;
  if (theme !== "dark" && theme !== "light") {
    theme = window.matchMedia && window.matchMedia("(prefers-color-scheme: dark)").matches ? "dark" : "light";
  }
  if (theme !== server) root.setAttribute("data-theme", theme);
  root.style.colorScheme = theme;
})();
