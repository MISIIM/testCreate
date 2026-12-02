/* ==========================================================================
   OmegaForm — انتخابگر تاریخ شمسی و ساعت
   بدون کتابخانه؛ روی هر input با data-jdate یا data-jtime کار می‌کند.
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
    return gToJ(d.getFullYear(), d.getMonth() + 1, d.getDate());
  }
  /* روز هفته: 0 = شنبه */
  function weekdayJ(jy, jm, jd) {
    var g = jToG(jy, jm, jd);
    var w = new Date(g.gy, g.gm - 1, g.gd).getDay(); // 0=Sunday
    return (w + 1) % 7; // شنبه=0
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

  /* --- ساخت پنل --- */
  var open = null;

  function close() {
    if (!open) return;
    open.panel.remove();
    open.input.removeAttribute("aria-expanded");
    open.input.classList.remove("is-picking");
    open = null;
  }

  function position(panel, input) {
    var r = input.getBoundingClientRect();
    panel.style.position = "fixed";
    var width = panel.offsetWidth;
    var left = r.left;
    if (left + width > window.innerWidth - 8) left = window.innerWidth - width - 8;
    if (left < 8) left = 8;
    var top = r.bottom + 6;
    if (top + panel.offsetHeight > window.innerHeight - 8) {
      top = Math.max(8, r.top - panel.offsetHeight - 6);
    }
    panel.style.left = left + "px";
    panel.style.top = top + "px";
  }

  /* --- تقویم --- */
  function buildCalendar(input) {
    var cur = parseDate(input.value) || todayJ();
    var view = { jy: cur.jy, jm: cur.jm };
    var selected = parseDate(input.value);

    var panel = document.createElement("div");
    panel.className = "jdp";
    panel.setAttribute("role", "dialog");
    panel.setAttribute("aria-label", "انتخاب تاریخ");

    function render() {
      var first = weekdayJ(view.jy, view.jm, 1);
      var total = monthDays(view.jy, view.jm);
      var t = todayJ();
      var cells = [];
      for (var i = 0; i < first; i++) cells.push(null);
      for (var d = 1; d <= total; d++) cells.push(d);

      var html = "" +
        '<div class="jdp-head">' +
        '<button type="button" class="jdp-nav" data-nav="-1" aria-label="ماه قبل">›</button>' +
        '<div class="jdp-title">' + MONTHS[view.jm - 1] + " " + fa(view.jy) + "</div>" +
        '<button type="button" class="jdp-nav" data-nav="1" aria-label="ماه بعد">‹</button>' +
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
        '<span class="jdp-hint">می‌توانی تاریخ را دستی هم بنویسی</span>' +
        "</div>";

      panel.innerHTML = html;

      panel.querySelectorAll("[data-nav]").forEach(function (b) {
        b.addEventListener("click", function () {
          var dir = +b.getAttribute("data-nav");
          view.jm += dir;
          if (view.jm > 12) { view.jm = 1; view.jy++; }
          if (view.jm < 1) { view.jm = 12; view.jy--; }
          render();
        });
      });
      panel.querySelectorAll("[data-day]").forEach(function (b) {
        b.addEventListener("click", function () {
          var d = +b.getAttribute("data-day");
          selected = { jy: view.jy, jm: view.jm, jd: d };
          input.value = fmtDate(selected);
          input.dispatchEvent(new Event("input", { bubbles: true }));
          input.dispatchEvent(new Event("change", { bubbles: true }));
          close();
          input.focus();
        });
      });
      var tb = panel.querySelector("[data-today]");
      if (tb) tb.addEventListener("click", function () {
        input.value = fmtDate(t);
        input.dispatchEvent(new Event("input", { bubbles: true }));
        input.dispatchEvent(new Event("change", { bubbles: true }));
        close();
        input.focus();
      });
      if (open) position(panel, input);
    }

    render();
    return panel;
  }

  /* --- لیست ساعت --- */
  function buildTimes(input) {
    var panel = document.createElement("div");
    panel.className = "jdp jdp-time";
    panel.setAttribute("role", "dialog");
    panel.setAttribute("aria-label", "انتخاب ساعت");
    var cur = en(input.value).trim();
    var html = '<div class="jdp-head"><div class="jdp-title">انتخاب ساعت</div></div><div class="jdp-times">';
    for (var h = 0; h < 24; h++) {
      for (var mi = 0; mi < 60; mi += 30) {
        var v = String(h).padStart(2, "0") + ":" + String(mi).padStart(2, "0");
        var cls = "jdp-time-btn" + (cur === v ? " is-selected" : "");
        html += '<button type="button" class="' + cls + '" data-time="' + v + '">' + fa(v) + "</button>";
      }
    }
    html += "</div>";
    panel.innerHTML = html;
    panel.querySelectorAll("[data-time]").forEach(function (b) {
      b.addEventListener("click", function () {
        input.value = fa(b.getAttribute("data-time"));
        input.dispatchEvent(new Event("input", { bubbles: true }));
        input.dispatchEvent(new Event("change", { bubbles: true }));
        close();
        input.focus();
      });
    });
    return panel;
  }

  function attach(input) {
    input.setAttribute("autocomplete", "off");
    input.setAttribute("aria-haspopup", "dialog");
    input.setAttribute("aria-expanded", "false");
    input.classList.add("is-pickable");

    input.addEventListener("focus", function () { openFor(input); });
    input.addEventListener("click", function () { openFor(input); });
    input.addEventListener("keydown", function (e) {
      if (e.key === "Escape") close();
      if (e.key === "ArrowDown" && !open) { e.preventDefault(); openFor(input); }
    });

    /* دکمهٔ کنار فیلد */
    var btn = document.querySelector('[data-pick="' + input.id + '"]');
    if (btn) {
      btn.addEventListener("click", function (e) {
        e.preventDefault();
        if (open && open.input === input) { close(); return; }
        openFor(input);
      });
    }
  }

  function openFor(input) {
    if (open && open.input === input) return;
    close();
    var isTime = input.hasAttribute("data-jtime");
    var panel = isTime ? buildTimes(input) : buildCalendar(input);
    document.body.appendChild(panel);
    open = { input: input, panel: panel };
    input.setAttribute("aria-expanded", "true");
    input.classList.add("is-picking");
    position(panel, input);
  }

  document.addEventListener("click", function (e) {
    if (!open) return;
    if (open.panel.contains(e.target) || e.target === open.input) return;
    if (e.target.closest && e.target.closest("[data-pick]")) return;
    close();
  });
  document.addEventListener("keydown", function (e) {
    if (e.key === "Escape") close();
  });
  window.addEventListener("resize", close);

  function init() {
    document.querySelectorAll("[data-jdate]").forEach(attach);
    document.querySelectorAll("[data-jtime]").forEach(attach);
  }
  if (document.readyState === "loading") {
    document.addEventListener("DOMContentLoaded", init);
  } else {
    init();
  }
})();
