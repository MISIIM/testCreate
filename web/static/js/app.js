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

  /* --- Panel drawer: progressively enhanced and modal only on mobile. --- */
  (function () {
    var root = document.documentElement;
    var openers = document.querySelectorAll("[data-nav-toggle]");
    var closers = document.querySelectorAll("[data-nav-close]");
    var side = document.getElementById("p-side");
    var shell = side && side.parentElement;
    if (!openers.length || !side || !shell || !window.matchMedia) return;
    var wide = window.matchMedia("(min-width: 980px)");
    var opener = null, background = [], savedSide = null;
    var wasWide = wide.matches, lastFocused = document.activeElement;

    function connected(el) { return !!el && document.documentElement.contains(el); }
    function focus(el) {
      if (!connected(el) || typeof el.focus !== "function") return false;
      // Focus inside the scrollable drawer must scroll its target into view;
      // restoring focus outside it should not move the underlying page.
      if (side.contains(el)) el.focus();
      else {
        try { el.focus({ preventScroll: true }); } catch (err) { el.focus(); }
      }
      return document.activeElement === el;
    }
    function open() { return root.classList.contains("nav-open"); }
    function expanded(value) {
      Array.prototype.forEach.call(openers, function (button) {
        button.setAttribute("aria-expanded", value ? "true" : "false");
      });
    }
    function attrState(el, name) {
      return { present: el.hasAttribute(name), value: el.getAttribute(name) };
    }
    function restoreAttr(el, name, state) {
      if (state.present) el.setAttribute(name, state.value);
      else el.removeAttribute(name);
    }
    function otherDialogOpen() {
      var dialogs = document.querySelectorAll('dialog[open], [role="dialog"][aria-modal="true"]:not([hidden])');
      return Array.prototype.some.call(dialogs, function (dialog) {
        return dialog !== side && dialog.getClientRects().length > 0;
      });
    }
    function setBackgroundInert() {
      var nodes = [];
      Array.prototype.forEach.call(document.body.children, function (el) {
        if (el !== shell && !/^(SCRIPT|STYLE|LINK)$/.test(el.tagName)) nodes.push(el);
      });
      Array.prototype.forEach.call(shell.children, function (el) {
        if (el !== side && !el.classList.contains("p-scrim")) nodes.push(el);
      });
      background = nodes.map(function (el) {
        var entry = { el: el, inert: attrState(el, "inert"), hidden: attrState(el, "aria-hidden") };
        el.setAttribute("inert", "");
        el.setAttribute("aria-hidden", "true");
        return entry;
      });
    }
    function restoreBackground() {
      background.forEach(function (entry) {
        restoreAttr(entry.el, "inert", entry.inert);
        restoreAttr(entry.el, "aria-hidden", entry.hidden);
      });
      background = [];
    }
    function focusables() {
      var selector = 'a[href], area[href], button, input:not([type="hidden"]), select, textarea, summary, [tabindex], [contenteditable="true"]';
      return Array.prototype.filter.call(side.querySelectorAll(selector), function (el) {
        if (el.disabled || el.tabIndex < 0 || el.closest('[hidden], [inert], [aria-hidden="true"]')) return false;
        var style = window.getComputedStyle(el);
        return style.display !== "none" && style.visibility !== "hidden" && el.getClientRects().length > 0;
      });
    }
    function focusInside() {
      var close = side.querySelector(".p-side-close");
      if (close && focus(close)) return true;
      var items = focusables();
      if (items.length && focus(items[0])) return true;
      return focus(side);
    }
    function show(button) {
      if (wide.matches || open() || otherDialogOpen()) return;
      opener = button;
      savedSide = {
        role: attrState(side, "role"), modal: attrState(side, "aria-modal"),
        label: attrState(side, "aria-label"), tabIndex: attrState(side, "tabindex")
      };
      var nav = side.querySelector("nav[aria-label]");
      side.setAttribute("role", "dialog");
      side.setAttribute("aria-modal", "true");
      side.setAttribute("aria-label", nav ? nav.getAttribute("aria-label") : "منوی پنل");
      side.setAttribute("tabindex", "-1");
      root.classList.add("nav-open");
      expanded(true);
      // Never hide a background element from accessibility while it has focus.
      if (!focusInside()) { hide(false); return; }
      setBackgroundInert();
    }
    function hide(restoreFocus) {
      if (!open()) return;
      restoreBackground();
      root.classList.remove("nav-open");
      expanded(false);
      if (savedSide) {
        restoreAttr(side, "role", savedSide.role);
        restoreAttr(side, "aria-modal", savedSide.modal);
        restoreAttr(side, "aria-label", savedSide.label);
        restoreAttr(side, "tabindex", savedSide.tabIndex);
        savedSide = null;
      }
      if (restoreFocus && !wide.matches && !focus(opener)) focus(document.getElementById("main"));
      opener = null;
    }
    Array.prototype.forEach.call(openers, function (button) {
      button.addEventListener("click", function () { if (open()) hide(true); else show(button); });
    });
    Array.prototype.forEach.call(closers, function (button) {
      button.addEventListener("click", function () { if (open()) hide(true); });
    });
    // Ordinary links keep native navigation (including modified clicks). For a
    // same-document link, close after other handlers have had a chance to cancel.
    side.addEventListener("click", function (event) {
      var link = event.target.closest && event.target.closest("a[href]");
      if (!open() || !link || event.button !== 0 || event.metaKey || event.ctrlKey || event.shiftKey || event.altKey ||
          link.hasAttribute("download") || (link.target && link.target !== "_self")) return;
      var url;
      try { url = new URL(link.href, location.href); } catch (err) { return; }
      if (url.origin === location.origin && url.pathname === location.pathname && url.search === location.search) {
        setTimeout(function () { if (!event.defaultPrevented && open()) hide(true); }, 0);
      }
    });
    document.addEventListener("keydown", function (event) {
      if (!open() || wide.matches || event.defaultPrevented || otherDialogOpen()) return;
      if (event.key === "Escape") {
        event.preventDefault();
        event.stopImmediatePropagation();
        hide(true);
        return;
      }
      if (event.key !== "Tab") return;
      var items = focusables();
      if (!items.length) { event.preventDefault(); focus(side); return; }
      var current = document.activeElement, first = items[0], last = items[items.length - 1];
      if (event.shiftKey && (current === first || !side.contains(current) || current === side)) {
        event.preventDefault(); focus(last);
      } else if (!event.shiftKey && (current === last || !side.contains(current) || current === side)) {
        event.preventDefault(); focus(first);
      }
    });
    // Also contain programmatic focus and screen-reader navigation on browsers
    // without native inert; aria-hidden above covers their accessibility tree.
    document.addEventListener("focusin", function (event) {
      lastFocused = event.target;
      if (open() && !wide.matches && !side.contains(event.target) && !otherDialogOpen()) focusInside();
    });
    function focusWasIn(element) {
      return element && (element.contains(document.activeElement) ||
        (document.activeElement === document.body && connected(lastFocused) && element.contains(lastFocused)));
    }
    function onWidthChange() {
      var nowWide = wide.matches;
      if (nowWide && open()) hide(false);
      if (nowWide && !wasWide && focusWasIn(document.querySelector(".p-bar"))) {
        focus(side.querySelector('[aria-current]') || side.querySelector('a[href]'));
      } else if (!nowWide && wasWide && focusWasIn(side)) {
        focus(openers[0]);
      }
      wasWide = nowWide;
    }
    if (wide.addEventListener) wide.addEventListener("change", onWidthChange);
    else if (wide.addListener) wide.addListener(onWidthChange);
    else window.addEventListener("resize", onWidthChange);
    window.addEventListener("pagehide", function () { if (open()) hide(false); });
    window.addEventListener("pageshow", function () {
      if (!wide.matches && !open() && side.contains(document.activeElement)) focus(openers[0]);
    });

    // If someone already focused the fallback navigation during loading, do not
    // suddenly hide it. Otherwise enhance only after all handlers are installed.
    if (wide.matches || !side.contains(document.activeElement)) root.classList.add("nav-ready");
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
