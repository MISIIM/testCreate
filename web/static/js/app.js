/* رفتارهای عمومی رابط کاربری — سبک، بدون وابستگی. */
(function () {
  "use strict";

  /* --- تم ---
     تم در سه جا ذخیره می‌شود تا با جابه‌جایی بین صفحه‌ها برنگردد:
     کوکی (سرور همان را در HTML می‌نویسد)، localStorage، و خود DOM.
     شنونده روی document است تا اگر چند دکمه در صفحه باشد، هیچ‌کدام
     دو بار ثبت نشود. */
  var root = document.documentElement;

  function syncThemeButtons(theme) {
    var list = document.querySelectorAll("[data-theme-toggle], #themeToggle");
    Array.prototype.forEach.call(list, function (b) {
      b.setAttribute("aria-pressed", theme === "dark" ? "true" : "false");
      b.setAttribute("title", theme === "dark" ? "حالت روشن" : "حالت تاریک");
    });
  }

  function applyTheme(next) {
    root.setAttribute("data-theme", next);
    root.style.colorScheme = next;
    try { localStorage.setItem("of-theme", next); } catch (e) {}
    try {
      document.cookie = "of_theme=" + next + "; path=/; max-age=31536000; samesite=lax" +
        (location.protocol === "https:" ? "; secure" : "");
    } catch (e) {}
    syncThemeButtons(next);
  }

  document.addEventListener("click", function (e) {
    var btn = e.target.closest ? e.target.closest("[data-theme-toggle], #themeToggle") : null;
    if (!btn) return;
    e.preventDefault();
    applyTheme(root.getAttribute("data-theme") === "dark" ? "light" : "dark");
  });

  syncThemeButtons(root.getAttribute("data-theme") || "light");

  /* --- سایه هدر در اسکرول --- */
  var header = document.getElementById("siteHeader");
  if (header) {
    var onScroll = function () {
      header.classList.toggle("is-stuck", window.scrollY > 8);
    };
    onScroll();
    window.addEventListener("scroll", onScroll, { passive: true });
  }


  /* --- منوی موبایل --- */
  var navToggle = document.getElementById("navToggle");
  var mobileMenu = document.getElementById("mobileMenu");
  if (navToggle && mobileMenu) {
    var setMenu = function (open) {
      navToggle.setAttribute("aria-expanded", open ? "true" : "false");
      mobileMenu.setAttribute("data-open", open ? "true" : "false");
    };
    navToggle.addEventListener("click", function () {
      setMenu(mobileMenu.getAttribute("data-open") !== "true");
    });
    mobileMenu.addEventListener("click", function (e) {
      if (e.target.closest("a")) setMenu(false);
    });
    document.addEventListener("keydown", function (e) {
      if (e.key === "Escape") setMenu(false);
    });
    window.matchMedia("(min-width: 900px)").addEventListener("change", function (e) {
      if (e.matches) setMenu(false);
    });
  }

  /* --- منوی همبرگری پنل (موبایل) --- */
  (function () {
    var root = document.documentElement;
    var openers = document.querySelectorAll("[data-nav-toggle]");
    var closers = document.querySelectorAll("[data-nav-close]");
    var side = document.getElementById("p-side");
    if (!openers.length || !side) return;

    function setNav(open) {
      root.classList.toggle("nav-open", open);
      Array.prototype.forEach.call(openers, function (b) {
        b.setAttribute("aria-expanded", open ? "true" : "false");
      });
    }
    Array.prototype.forEach.call(openers, function (b) {
      b.addEventListener("click", function () { setNav(!root.classList.contains("nav-open")); });
    });
    Array.prototype.forEach.call(closers, function (c) {
      c.addEventListener("click", function () { setNav(false); });
    });
    side.addEventListener("click", function (e) {
      if (e.target.closest("a")) setNav(false);
    });
    document.addEventListener("keydown", function (e) {
      if (e.key === "Escape") setNav(false);
    });
    var wide = window.matchMedia("(min-width: 980px)");
    (wide.addEventListener ? wide.addEventListener.bind(wide) : wide.addListener.bind(wide))("change", function (e) {
      if (e.matches) setNav(false);
    });
  })();

  /* --- بازخورد فوری جابه‌جایی + پیش‌بارگذاری لینک‌ها --- */
  (function () {
    var bar = document.createElement("div");
    bar.className = "p-progress";
    document.body.appendChild(bar);

    function start() {
      bar.classList.add("is-on");
      bar.style.width = "32%";
      setTimeout(function () { bar.style.width = "72%"; }, 220);
    }
    function done() {
      bar.style.width = "100%";
      setTimeout(function () {
        bar.classList.remove("is-on");
        setTimeout(function () { bar.style.width = "0"; }, 180);
      }, 120);
    }
    document.addEventListener("click", function (e) {
      var a = e.target.closest("a[href]");
      if (e.defaultPrevented || !a || a.target || a.hasAttribute("download") || e.button !== 0) return;
      if (e.metaKey || e.ctrlKey || e.shiftKey || e.altKey) return;
      var url;
      try { url = new URL(a.href, location.href); } catch (err) { return; }
      if (url.origin !== location.origin) return;
      if (url.pathname === location.pathname && url.search === location.search) return;
      start();
    });
    window.addEventListener("pageshow", done);

    /* پیش‌بارگذاری سبک: اولین بار که نشانگر روی لینک می‌رود */
    var seen = {};
    document.addEventListener("mouseover", function (e) {
      var a = e.target.closest("a[href]");
      if (!a || a.closest(".participants-page")) return;
      var url;
      try { url = new URL(a.href, location.href); } catch (err) { return; }
      if (url.origin !== location.origin || seen[url.href]) return;
      seen[url.href] = 1;
      var l = document.createElement("link");
      l.rel = "prefetch";
      l.href = url.href;
      document.head.appendChild(l);
    });
  })();

  /* --- نمایش تدریجی بخش‌ها --- */
  var items = document.querySelectorAll(".reveal");
  if (items.length) {
    if (!("IntersectionObserver" in window)) {
      items.forEach(function (el) { el.classList.add("is-in"); });
    } else {
      var io = new IntersectionObserver(function (entries) {
        entries.forEach(function (entry) {
          if (entry.isIntersecting) {
            entry.target.classList.add("is-in");
            io.unobserve(entry.target);
          }
        });
      }, { rootMargin: "0px 0px -8% 0px", threshold: 0.08 });
      items.forEach(function (el) { io.observe(el); });
    }
  }

  /* --- نمایش/پنهان‌کردن رمز عبور (صفحهٔ ورود و پنل) --- */
  document.addEventListener("click", function (e) {
    var btn = e.target.closest("[data-eye]");
    if (!btn) return;
    var input = document.getElementById(btn.getAttribute("data-eye"));
    if (!input) return;
    var show = input.type === "password";
    input.type = show ? "text" : "password";
    btn.setAttribute("aria-pressed", show ? "true" : "false");
    btn.classList.toggle("is-on", show);
    input.focus();
  });
})();
