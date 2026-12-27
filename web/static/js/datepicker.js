/* ==========================================================================
   OmegaForm — انتخابگر تاریخ شمسی و ساعت (درون‌صفحه‌ای)
   روی هر input با data-jdate یا data-jtime کار می‌کند. پنل زیر همان فیلد و
   داخل جریان صفحه باز می‌شود تا با اسکرول جابه‌جا نشود.
   ========================================================================== */
(function () {
  "use strict";

  var FA = ["۰", "۱", "۲", "۳", "۴", "۵", "۶", "۷", "۸", "۹"];
  var MONTHS = ["فروردین", "اردیبهشت", "خرداد", "تیر", "مرداد", "شهریور",
    "مهر", "آبان", "آذر", "دی", "بهمن", "اسفند"];
  var WEEK = ["ش", "ی", "د", "س", "چ", "پ", "ج"];

  function fa(n) {
    return String(n).replace(/[0-9]/g, function (d) { return FA[+d]; });
  }
  function en(s) {
    return String(s)
      .replace(/[۰-۹]/g, function (d) { return String(d.charCodeAt(0) - 0x06f0); })
      .replace(/[٠-٩]/g, function (d) { return String(d.charCodeAt(0) - 0x0660); });
  }

  /* --- تبدیل تاریخ (هم‌الگوریتم با internal/jalali) --- */
  function isLeap(jy) {
    switch (((jy % 33) + 33) % 33) {
      case 1: case 5: case 9: case 13: case 17: case 22: case 26: case 30:
        return true;
    }
    return false;
  }
  function monthDays(jy, jm) {
    if (jm <= 6) return 31;
    if (jm <= 11) return 30;
    return isLeap(jy) ? 30 : 29;
  }
  function jToG(jy, jm, jd) {
    var gy = 621, y = jy;
    if (y > 979) { gy = 1600; y -= 979; }
    var days = 365 * y + Math.floor(y / 33) * 8 + Math.floor(((y % 33) + 3) / 4) + 78 + jd +
      (jm < 7 ? (jm - 1) * 31 : (jm - 7) * 30 + 186);
    gy += 400 * Math.floor(days / 146097);
    days %= 146097;
    if (days > 36524) {
      days--;
      gy += 100 * Math.floor(days / 36524);
      days %= 36524;
      if (days >= 365) days++;
    }
    gy += 4 * Math.floor(days / 1461);
    days %= 1461;
    if (days > 365) {
      gy += Math.floor((days - 1) / 365);
      days = (days - 1) % 365;
    }
    var gd = days + 1;
    var sal = [0, 31, ((gy % 4 === 0 && gy % 100 !== 0) || gy % 400 === 0) ? 29 : 28,
      31, 30, 31, 30, 31, 31, 30, 31, 30, 31];
    var gm = 1;
    while (gm < 12 && gd > sal[gm]) { gd -= sal[gm]; gm++; }
    return { gy: gy, gm: gm, gd: gd };
  }
  function gToJ(gy, gm, gd) {
    var gdm = [0, 31, 59, 90, 120, 151, 181, 212, 243, 273, 304, 334];
    var jy = 0, y = gy;
    if (gy > 1600) { jy = 979; y -= 1600; } else { y -= 621; }
    var y2 = gm > 2 ? y + 1 : y;
    var days = 365 * y + Math.floor((y2 + 3) / 4) - Math.floor((y2 + 99) / 100) +
      Math.floor((y2 + 399) / 400) - 80 + gd + gdm[gm - 1];
    jy += 33 * Math.floor(days / 12053);
    days %= 12053;
    jy += 4 * Math.floor(days / 1461);
    days %= 1461;
    if (days > 365) {
      jy += Math.floor((days - 1) / 365);
      days = (days - 1) % 365;
    }
    if (days < 186) return { jy: jy, jm: 1 + Math.floor(days / 31), jd: 1 + (days % 31) };
    return { jy: jy, jm: 7 + Math.floor((days - 186) / 30), jd: 1 + ((days - 186) % 30) };
  }
  function todayJ() {
    var d = new Date();
    try {
      var parts = new Intl.DateTimeFormat("en-US", {
        timeZone: "Asia/Tehran",
        year: "numeric",
        month: "numeric",
        day: "numeric"
      }).formatToParts(d);
      var y = 0, m = 0, day = 0;
      for (var i = 0; i < parts.length; i++) {
        if (parts[i].type === "year") y = parseInt(parts[i].value, 10);
        else if (parts[i].type === "month") m = parseInt(parts[i].value, 10);
        else if (parts[i].type === "day") day = parseInt(parts[i].value, 10);
      }
      if (y && m && day) return gToJ(y, m, day);
    } catch (_) {}
    return gToJ(d.getFullYear(), d.getMonth() + 1, d.getDate());
  }
  /* روز هفته: 0 = شنبه */
  function weekdayJ(jy, jm, jd) {
    var g = jToG(jy, jm, jd);
    var w = new Date(Date.UTC(g.gy, g.gm - 1, g.gd)).getUTCDay(); // 0=Sunday
    return (w + 1) % 7;
  }
  function parseDate(v) {
    v = en(v).trim().replace(/[-.]/g, "/");
    var p = v.split("/");
    if (p.length !== 3) return null;
    var y = parseInt(p[0], 10), m = parseInt(p[1], 10), d = parseInt(p[2], 10);
    if (y < 100) y += 1400;
    if (!y || !m || !d) return null;
    if (m < 1 || m > 12) return null;
    if (d < 1 || d > monthDays(y, m)) return null;
    return { jy: y, jm: m, jd: d };
  }
  function fmtDate(o) {
    return fa(o.jy) + "/" + fa(String(o.jm).padStart(2, "0")) + "/" + fa(String(o.jd).padStart(2, "0"));
  }

  var CHEV = {
    next: '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><path d="M15 5l-7 7 7 7"/></svg>',
    prev: '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><path d="M9 5l7 7-7 7"/></svg>',
    nextYear: '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><path d="M18 5l-7 7 7 7"/><path d="M11 5l-7 7 7 7"/></svg>',
    prevYear: '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><path d="M6 5l7 7-7 7"/><path d="M13 5l7 7-7 7"/></svg>'
  };

  var open = null; // { input, panel }

  function close() {
    if (!open) return;
    if (open.panel.parentNode) open.panel.parentNode.removeChild(open.panel);
    open.input.setAttribute("aria-expanded", "false");
    open.input.classList.remove("is-picking");
    open = null;
  }

  // پنل شناور است و کنار فیلد می‌نشیند؛ با اسکرول دوباره به همان فیلد می‌چسبد.
  var GAP = 10;

  function isSmall() {
    return (window.innerWidth || 1024) < 560;
  }

  function place(panel, input) {
    var r = input.getBoundingClientRect();
    var pw = panel.offsetWidth || 296;
    var ph = panel.offsetHeight || 300;
    var vw = window.innerWidth || 1024;
    var vh = window.innerHeight || 768;

    if (isSmall()) {
      // موبایل: زیر فیلد و هم‌عرض کادر دید
      var leftM = 8;
      panel.style.left = leftM + "px";
      panel.style.top = Math.min(r.bottom + 8, vh - ph - 8) + "px";
      panel.style.width = (vw - 16) + "px";
      return;
    }

    panel.style.width = "";

    // ترجیح: سمت چپِ فیلد (در RTL جای طبیعی بازشو)
    var left = r.left - pw - GAP;
    if (left < 8) left = r.right + GAP; // جا نبود → سمت راست
    if (left + pw > vw - 8) left = Math.max(8, vw - pw - 8);

    var top = r.top;
    if (top + ph > vh - 8) top = vh - ph - 8;
    if (top < 8) top = 8;

    panel.style.left = left + "px";
    panel.style.top = top + "px";
  }

  function inViewport(input) {
    var r = input.getBoundingClientRect();
    var vh = window.innerHeight || 768;
    return r.bottom > 0 && r.top < vh && r.width >= 0;
  }

  // جا‌گذاری مجدد در اسکرول/تغییر اندازه، با throttle در rAF
  var rafId = 0;
  function reposition() {
    if (!open) return;
    if (rafId) return;
    rafId = requestAnimationFrame(function () {
      rafId = 0;
      if (!open) return;
      // اگر فیلد کامل از کادر دید بیرون رفت، پنل بسته می‌شود.
      if (!inViewport(open.input)) { close(); return; }
      place(open.panel, open.input);
    });
  }
  window.addEventListener("scroll", reposition, { capture: true, passive: true });
  window.addEventListener("resize", reposition);

  function emit(input, value) {
    input.value = value;
    input.dispatchEvent(new Event("input", { bubbles: true }));
    input.dispatchEvent(new Event("change", { bubbles: true }));
  }

  /* --- تقویم --- */
  function buildCalendar(input) {
    var selected = parseDate(input.value);
    var start = selected || todayJ();
    var view = { jy: start.jy, jm: start.jm };

    var panel = document.createElement("div");
    panel.className = "jdp is-float";
    panel.setAttribute("role", "dialog");
    panel.setAttribute("aria-label", "انتخاب تاریخ شمسی");
    // کلیک‌های داخل پنل نباید به شنوندهٔ بستن برسد (حتی وقتی محتوا دوباره ساخته می‌شود).
    panel.addEventListener("click", function (e) { e.stopPropagation(); });

    function render() {
      var first = weekdayJ(view.jy, view.jm, 1);
      var total = monthDays(view.jy, view.jm);
      var t = todayJ();
      var cells = [];
      for (var i = 0; i < first; i++) cells.push(null);
      for (var d = 1; d <= total; d++) cells.push(d);

      var html = "" +
        '<div class="jdp-head">' +
        '<div class="jdp-nav-group">' +
        '<button type="button" class="jdp-nav" data-nav="-12" aria-label="سال قبل" title="سال قبل">' + CHEV.prevYear + "</button>" +
        '<button type="button" class="jdp-nav" data-nav="-1" aria-label="ماه قبل" title="ماه قبل">' + CHEV.prev + "</button>" +
        "</div>" +
        '<div class="jdp-title">' + MONTHS[view.jm - 1] + " " + fa(view.jy) + "</div>" +
        '<div class="jdp-nav-group">' +
        '<button type="button" class="jdp-nav" data-nav="1" aria-label="ماه بعد" title="ماه بعد">' + CHEV.next + "</button>" +
        '<button type="button" class="jdp-nav" data-nav="12" aria-label="سال بعد" title="سال بعد">' + CHEV.nextYear + "</button>" +
        "</div>" +
        "</div>" +
        '<div class="jdp-week">' + WEEK.map(function (w) { return "<span>" + w + "</span>"; }).join("") + "</div>" +
        '<div class="jdp-grid">' + cells.map(function (d) {
          if (!d) return '<span class="jdp-cell is-empty"></span>';
          var cls = "jdp-cell";
          if (t.jy === view.jy && t.jm === view.jm && t.jd === d) cls += " is-today";
          if (selected && selected.jy === view.jy && selected.jm === view.jm && selected.jd === d) cls += " is-selected";
          return '<button type="button" class="' + cls + '" data-day="' + d + '">' + fa(d) + "</button>";
        }).join("") + "</div>" +
        '<div class="jdp-foot">' +
        '<button type="button" class="p-btn sm" data-today>امروز</button>' +
        '<span class="jdp-hint">تاریخ را می‌توانی دستی هم بنویسی</span>' +
        '<button type="button" class="p-btn sm ghost" data-jdp-close>بستن</button>' +
        "</div>";

      panel.innerHTML = html;

      panel.querySelectorAll("[data-nav]").forEach(function (b) {
        b.addEventListener("click", function (e) {
          e.stopPropagation();
          var step = +b.getAttribute("data-nav");
          view.jm += step;
          while (view.jm > 12) { view.jm -= 12; view.jy++; }
          while (view.jm < 1) { view.jm += 12; view.jy--; }
          render();
        });
      });
      panel.querySelectorAll("[data-day]").forEach(function (b) {
        b.addEventListener("click", function (e) {
          e.stopPropagation();
          selected = { jy: view.jy, jm: view.jm, jd: +b.getAttribute("data-day") };
          emit(input, fmtDate(selected));
          close();
        });
      });
      var tb = panel.querySelector("[data-today]");
      if (tb) tb.addEventListener("click", function (e) {
        e.stopPropagation();
        selected = todayJ();
        view.jy = selected.jy;
        view.jm = selected.jm;
        emit(input, fmtDate(selected));
        close();
      });
      var cb = panel.querySelector("[data-jdp-close]");
      if (cb) cb.addEventListener("click", function (e) { e.stopPropagation(); close(); });
    }

    render();
    return panel;
  }

  /* --- لیست ساعت --- */
  function buildTimes(input) {
    var panel = document.createElement("div");
    panel.className = "jdp jdp-time is-float";
    panel.setAttribute("role", "dialog");
    panel.setAttribute("aria-label", "انتخاب ساعت");
    panel.addEventListener("click", function (e) { e.stopPropagation(); });

    var cur = en(input.value).trim();
    var html = '<div class="jdp-head"><div class="jdp-nav-group"></div>' +
      '<div class="jdp-title">انتخاب ساعت</div>' +
      '<div class="jdp-nav-group"></div></div>' +
      '<div class="jdp-times">';
    for (var h = 0; h < 24; h++) {
      for (var mi = 0; mi < 60; mi += 30) {
        var v = String(h).padStart(2, "0") + ":" + String(mi).padStart(2, "0");
        var cls = "jdp-time-btn" + (cur === v ? " is-selected" : "");
        html += '<button type="button" class="' + cls + '" data-time="' + v + '">' + fa(v) + "</button>";
      }
    }
    html += "</div>" +
      '<div class="jdp-foot"><span class="jdp-hint">ساعت را می‌توانی دستی هم بنویسی</span>' +
      '<button type="button" class="p-btn sm ghost" data-jdp-close>بستن</button></div>';
    panel.innerHTML = html;

    panel.querySelectorAll("[data-time]").forEach(function (b) {
      b.addEventListener("click", function (e) {
        e.stopPropagation();
        emit(input, fa(b.getAttribute("data-time")));
        close();
      });
    });
    var cb = panel.querySelector("[data-jdp-close]");
    if (cb) cb.addEventListener("click", function (e) { e.stopPropagation(); close(); });
    return panel;
  }

  function openFor(input) {
    if (open && open.input === input) { close(); return; }
    close();
    var panel = input.hasAttribute("data-jtime") ? buildTimes(input) : buildCalendar(input);
    document.body.appendChild(panel);
    open = { input: input, panel: panel };
    input.setAttribute("aria-expanded", "true");
    input.classList.add("is-picking");
    place(panel, input);
  }

  function attach(input) {
    input.setAttribute("autocomplete", "off");
    input.setAttribute("aria-haspopup", "dialog");
    input.setAttribute("aria-expanded", "false");
    input.classList.add("is-pickable");

    // باز کردن با کلیک یا دکمه‌های صفحه‌کلید؛ focus تنها پنل را باز نمی‌کند تا
    // بعد از انتخاب روز دوباره باز نشود.
    input.addEventListener("click", function (e) { e.stopPropagation(); openFor(input); });
    input.addEventListener("keydown", function (e) {
      if (e.key === "Enter" || e.key === " " || e.key === "ArrowDown") {
        e.preventDefault();
        openFor(input);
      } else if (e.key === "Escape") {
        close();
      }
    });

    var btn = document.querySelector('[data-pick="' + input.id + '"]');
    if (btn) {
      btn.addEventListener("click", function (e) {
        e.preventDefault();
        e.stopPropagation();
        openFor(input);
      });
    }
  }

  // بستن با کلیک بیرون یا Escape
  document.addEventListener("click", function (e) {
    if (!open) return;
    if (open.panel.contains(e.target) || open.input === e.target) return;
    close();
  });
  document.addEventListener("keydown", function (e) {
    if (e.key === "Escape") close();
  });

  function init() {
    document.querySelectorAll("[data-jdate]").forEach(attach);
    document.querySelectorAll("[data-jtime]").forEach(attach);
  }
  if (document.readyState === "loading") {
    document.addEventListener("DOMContentLoaded", init);
  } else {
    init();
  }

  // برای تست/استفادهٔ بیرونی
  if (typeof module !== "undefined" && module.exports) {
    module.exports = { parseDate: parseDate, fmtDate: fmtDate, todayJ: todayJ, jToG: jToG, gToJ: gToJ };
  }
})();
