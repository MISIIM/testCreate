/* OmegaForm — موتور برگه آزمون
   - بارگذاری برگه از سرور (بدون کلید پاسخ)
   - ذخیره خودکار هر تغییر (idempotent با seq)
   - زمان‌سنج و ارسال خودکار در پایان
   - ثبت رویداد تغییر تب برای پایش */
(function () {
  "use strict";

  var root = document.querySelector(".tk");
  if (!root) return;

  var code = root.getAttribute("data-exam");
  var base = "/e/" + code;
  var csrf = (document.cookie.match(/(?:^|;\s*)of_csrf=([^;]+)/) || [])[1] || "";

  var questionsEl = document.getElementById("questions");
  var timerEl = document.getElementById("timer");
  var timerValue = document.getElementById("timer-value");
  var progressEl = document.getElementById("progress");
  var statusEl = document.getElementById("save-status");
  var modal = document.getElementById("modal");
  var modalTitle = document.getElementById("modal-title");
  var modalText = document.getElementById("modal-text");
  var modalOk = document.getElementById("modal-ok");
  var modalCancel = document.getElementById("modal-cancel");

  var state = null;
  var seq = 0;
  var timers = {};
  var remaining = 0;
  var tick = null;
  var submitting = false;
  var dirty = false;

  function api(path, body) {
    return fetch(base + path, {
      method: body === undefined ? "GET" : "POST",
      credentials: "same-origin",
      headers: { "Content-Type": "application/json", "X-CSRF-Token": csrf },
      body: body === undefined ? undefined : JSON.stringify(body)
    }).then(function (r) {
      if (r.status === 401 || r.status === 409) {
        return r.json().catch(function () { return {}; }).then(function (j) {
          throw new Error(j.error || "expired");
        });
      }
      if (!r.ok) throw new Error("http_" + r.status);
      return r.json();
    });
  }

  function toast(msg) {
    if (!statusEl) return;
    statusEl.textContent = msg;
    statusEl.classList.add("show");
    clearTimeout(statusEl._t);
    statusEl._t = setTimeout(function () {
      statusEl.classList.remove("show");
    }, 1800);
  }

  function fmt(sec) {
    if (sec < 0) sec = 0;
    var m = Math.floor(sec / 60);
    var s = sec % 60;
    return (m < 10 ? "0" : "") + m + ":" + (s < 10 ? "0" : "") + s;
  }

  function startTimer() {
    if (tick) clearInterval(tick);
    tick = setInterval(function () {
      remaining--;
      paintTimer();
      if (remaining === 60) toast("یک دقیقه باقی مانده است");
      if (remaining <= 0) {
        clearInterval(tick);
        toast("زمان آزمون تمام شد؛ پاسخ‌ها ارسال می‌شود");
        doSubmit(true);
      }
    }, 1000);
  }

  function paintTimer() {
    timerValue.textContent = fmt(remaining);
    timerEl.classList.toggle("is-warn", remaining <= 300 && remaining > 60);
    timerEl.classList.toggle("is-crit", remaining <= 60);
  }

  function updateProgress() {
    var total = questionsEl.querySelectorAll(".tk-q").length;
    var answered = questionsEl.querySelectorAll(".tk-q.is-answered").length;
    progressEl.style.width = total ? (answered / total * 100) + "%" : "0%";
  }

  function markAnswered(card) {
    var answered = false;
    var boxes = card.querySelectorAll('input[type="checkbox"], input[type="radio"]');
    if (boxes.length) {
      for (var i = 0; i < boxes.length; i++) {
        if (boxes[i].checked) { answered = true; break; }
      }
    } else {
      var ta = card.querySelector("textarea");
      if (ta && ta.value.trim()) answered = true;
    }
    card.classList.toggle("is-answered", answered);
    updateProgress();
  }

  function save(q, payload) {
    payload.q = q;
    payload.seq = ++seq;
    clearTimeout(timers[q]);
    timers[q] = setTimeout(function () {
      api("/answer", payload)
        .then(function () { dirty = false; toast("ذخیره شد"); })
        .catch(function (e) {
          if (e.message === "expired" || e.message === "closed") {
            toast("آزمون بسته شده است");
            doSubmit(true);
          } else {
            toast("ذخیره ناموفق؛ اتصال را بررسی کن");
          }
        });
    }, 350);
  }

  function render(data) {
    state = data;
    remaining = data.remaining;
    paintTimer();
    if (data.status !== "in_progress") {
      window.location.href = base + "/done";
      return;
    }
    startTimer();

    questionsEl.innerHTML = "";
    if (!data.questions.length) {
      questionsEl.innerHTML = '<div class="tk-loading">این آزمون سوالی ندارد.</div>';
      return;
    }

    data.questions.forEach(function (q) {
      var card = document.createElement("section");
      card.className = "tk-q";
      card.id = "q-" + q.id;

      var head = document.createElement("div");
      head.className = "tk-q-head";
      head.innerHTML =
        '<span class="tk-q-num">' + toFa(q.index) + "</span>" +
        '<div class="tk-q-body"></div>' +
        '<span class="tk-q-score">' + toFa(q.score) + " نمره</span>";
      head.querySelector(".tk-q-body").textContent = q.body;
      card.appendChild(head);

      if (q.type === "descriptive") {
        var ta = document.createElement("textarea");
        ta.className = "tk-textarea";
        ta.placeholder = "پاسخ خود را بنویس...";
        ta.value = q.text || "";
        ta.addEventListener("input", function () {
          markAnswered(card);
          save(q.id, { options: [], text: ta.value });
        });
        card.appendChild(ta);
      } else {
        var wrap = document.createElement("div");
        wrap.className = "tk-opts";
        var multi = q.type === "multi_choice";
        q.options.forEach(function (o) {
          var label = document.createElement("label");
          label.className = "tk-opt";
          var input = document.createElement("input");
          input.type = multi ? "checkbox" : "radio";
          input.name = "q" + q.id;
          input.value = o.id;
          input.checked = (q.selected || []).indexOf(o.id) >= 0;
          if (input.checked) label.classList.add("is-checked");
          input.addEventListener("change", function () {
            if (!multi) {
              wrap.querySelectorAll(".tk-opt").forEach(function (l) {
                l.classList.remove("is-checked");
              });
            }
            label.classList.toggle("is-checked", input.checked);
            markAnswered(card);
            var picked = [];
            wrap.querySelectorAll("input:checked").forEach(function (b) {
              picked.push(b.value);
            });
            save(q.id, { options: picked });
          });
          var span = document.createElement("span");
          span.textContent = o.text;
          label.appendChild(input);
          label.appendChild(span);
          wrap.appendChild(label);
        });
        card.appendChild(wrap);
      }

      questionsEl.appendChild(card);
      markAnswered(card);
    });
  }

  function toFa(v) {
    return String(v).replace(/[0-9]/g, function (d) {
      return "۰۱۲۳۴۵۶۷۸۹"[d];
    });
  }

  function doSubmit(auto) {
    if (submitting) return;
    submitting = true;
    toast("در حال ارسال…");
    api("/submit", {})
      .then(function (r) {
        window.location.href = (r && r.redirect) || base + "/done";
      })
      .catch(function () {
        submitting = false;
        toast("ارسال ناموفق؛ دوباره تلاش کن");
      });
  }

  function askSubmit() {
    var total = questionsEl.querySelectorAll(".tk-q").length;
    var answered = questionsEl.querySelectorAll(".tk-q.is-answered").length;
    modalTitle.textContent = "ارسال پاسخ‌ها";
    modalText.textContent =
      "به " + toFa(answered) + " سوال از " + toFa(total) + " سوال پاسخ داده‌ای. " +
      "پس از ارسال امکان تغییر وجود ندارد.";
    modal.hidden = false;
  }

  document.getElementById("submit").addEventListener("click", askSubmit);
  document.getElementById("submit2").addEventListener("click", askSubmit);
  modalCancel.addEventListener("click", function () { modal.hidden = true; });
  modalOk.addEventListener("click", function () {
    modal.hidden = true;
    doSubmit(false);
  });

  /* رویداد تغییر تب — فقط برای پایش، بدون جریمه خودکار */
  var hiddenAt = 0;
  document.addEventListener("visibilitychange", function () {
    if (document.hidden) {
      hiddenAt = Date.now();
      api("/event", { type: "tab_hidden" }).catch(function () {});
    } else {
      if (hiddenAt && Date.now() - hiddenAt > 1500) {
        api("/event", { type: "tab_visible" }).catch(function () {});
      }
    }
  });

  window.addEventListener("beforeunload", function (e) {
    if (submitting) return;
    e.preventDefault();
    e.returnValue = "";
    return "";
  });

  /* بارگذاری اولیه */
  api("/state")
    .then(render)
    .catch(function (e) {
      if (e.message === "expired") {
        window.location.href = base + "/done";
        return;
      }
      questionsEl.innerHTML =
        '<div class="tk-loading">بارگذاری آزمون ناموفق بود. صفحه را دوباره باز کن.</div>';
    });
})();
