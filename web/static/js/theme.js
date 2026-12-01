/* انتخاب تم، پیش از رنگ‌آمیزی صفحه اجرا می‌شود تا پرش رنگ نداشته باشیم.
   بیرون از HTML است تا با CSP سخت‌گیرانه (بدون inline-script) سازگار باشد. */
(function () {
  try {
    var saved = null;
    try { saved = localStorage.getItem("of-theme"); } catch (e) {}
    var prefersDark = window.matchMedia && window.matchMedia("(prefers-color-scheme: dark)").matches;
    var theme = saved || (prefersDark ? "dark" : "light");
    document.documentElement.setAttribute("data-theme", theme);
    document.documentElement.style.colorScheme = theme;
  } catch (e) {
    document.documentElement.setAttribute("data-theme", "light");
  }
})();
