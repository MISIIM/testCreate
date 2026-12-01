/* رفتارهای عمومی رابط کاربری — سبک، بدون وابستگی. */
(function () {
  "use strict";

  /* --- تم --- */
  var root = document.documentElement;
  var toggles = document.querySelectorAll("#themeToggle, [data-theme-toggle]");
  Array.prototype.forEach.call(toggles, function (toggle) {
    toggle.addEventListener("click", function () {
      var next = root.getAttribute("data-theme") === "dark" ? "light" : "dark";
      root.setAttribute("data-theme", next);
      root.style.colorScheme = next;
      try { localStorage.setItem("of-theme", next); } catch (e) {}
    });
  });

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
})();
