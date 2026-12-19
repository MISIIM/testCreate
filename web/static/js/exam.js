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
  var timerAlert = document.getElementById("timer-alert");
  var clockStatus = document.getElementById("clock-status");
  var finishedNotice = document.getElementById("finished-notice");
  var answerSaveStatus = document.getElementById("answer-save-status");
  var progressEl = document.getElementById("progress");
  var statusEl = document.getElementById("save-status");
  var modal = document.getElementById("modal");
  var modalTitle = document.getElementById("modal-title");
  var modalText = document.getElementById("modal-text");
  var modalOk = document.getElementById("modal-ok");
  var modalCancel = document.getElementById("modal-cancel");
  var qmap = document.getElementById("qmap");
  var qmapGrid = document.getElementById("qmap-grid");
  var qcount = document.getElementById("qcount");
  var navbar = document.getElementById("navbar");
  var prevBtn = document.getElementById("prev");
  var nextBtn = document.getElementById("next");
  var posEl = document.getElementById("pos");
  var navigationStatus = document.getElementById("navigation-status");
  var monitorAlert = document.getElementById("monitor-alert");
  var allowBack = true, advancePending = null, advancing = false, modalAction = "submit";

  var state = null;
  var seq = 0;
  var timers = {};
  var remaining = 0;
  var tick = null;
  var submitting = false;
  var warnedBeforeSubmit = false;
  var clockAnchor = null, clockTimer = null, clockController = null, clockInFlight = false;
  var clockGeneration = 0, clockFailures = 0, stopping = false, graceStarted = false, finished = false;
  var expirySyncRequested = false;
  // Track confirmation separately from whether a field currently contains an answer.
  var saveStates = {};

  function api(path, body, keepalive) {
    return fetch(base + path, {
      method: body === undefined ? "GET" : "POST",
      credentials: "same-origin",
      keepalive: !!keepalive,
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

  function announceTime(text) {
    if (timerAlert && timerAlert.textContent !== text) timerAlert.textContent = text;
  }

  function setClockStatus(text) {
    if (clockStatus && clockStatus.textContent !== text) clockStatus.textContent = text;
  }

  function monotonicNow() { return window.performance.now(); }

  // A timer tick only redraws; elapsed time comes from a server snapshot and a
  // monotonic clock, never from the number of timer callbacks received.
  function startTimer() {
    if (tick) clearInterval(tick);
    tick = setInterval(paintTimer, 1000);
  }

  function paintTimer() {
    var previous = remaining;
    if (clockAnchor) {
      var elapsed = Math.max(0, monotonicNow() - clockAnchor.mono);
      remaining = Math.max(0, Math.ceil((clockAnchor.remainingMs - elapsed) / 1000));
      // Some platforms pause the monotonic clock during sleep. Treat a large
      // disagreement as uncertainty and ask the server instead of trusting the wall clock.
      var wallElapsed = Date.now() - clockAnchor.wall;
      if (Math.abs(wallElapsed - elapsed) > 5000 && !document.hidden && !stopping) {
        setClockStatus("زمان نمایش‌داده‌شده تخمینی است؛ در حال بررسی با سرور…");
        scheduleClock(0);
        clockAnchor.wall = Date.now() - elapsed;
      }
    }
    timerValue.textContent = fmt(remaining);
    timerEl.classList.toggle("is-warn", remaining <= 300 && remaining > 60);
    timerEl.classList.toggle("is-crit", remaining <= 60);
    if (timerAlert) {
      timerAlert.classList.toggle("is-warn", remaining <= 300 && remaining > 60);
      timerAlert.classList.toggle("is-crit", remaining <= 60 && remaining > 0);
    }
    if (previous > 60 && remaining <= 60 && remaining > 0) announceTime("۱ دقیقه یا کمتر تا پایان آزمون باقی مانده است.");
    else if (previous > 300 && remaining <= 300 && remaining > 60) announceTime("۵ دقیقه یا کمتر تا پایان آزمون باقی مانده است.");
    if (clockAnchor && remaining <= 0 && !expirySyncRequested && !finished) {
      expirySyncRequested = true;
      setClockStatus("زمان تخمینی به پایان رسیده است؛ وضعیت در سرور بررسی می‌شود.");
      flushPending();
      scheduleClock(0);
    }
  }

  function scheduleClock(delay) {
    clearTimeout(clockTimer);
    if (stopping || document.hidden || finished) return;
    clockTimer = setTimeout(syncClock, delay);
  }

  function applyClock(clock, started, received) {
    if (!clock || typeof clock.status !== "string" || !["active", "grace", "finished"].includes(clock.phase)) return false;
    var now = Date.parse(clock.server_now), deadline = Date.parse(clock.deadline), cutoff = Date.parse(clock.accept_until);
    if (!Number.isFinite(now) || !Number.isFinite(deadline) || !Number.isFinite(cutoff) || cutoff < deadline) return false;
    var latency = Math.max(0, received - started) / 2;
    clockAnchor = { mono: received, wall: Date.now(), remainingMs: deadline - now - latency };
    clockFailures = 0;
    setClockStatus("");
    if (clock.phase === "finished" || clock.status !== "in_progress") { finishAttempt(); return true; }
    if (clock.phase === "grace") {
      expirySyncRequested = true;
      remaining = 0; paintTimer();
      setClockStatus("زمان پاسخ‌گویی تمام شده است؛ سرور تا پایان مهلت ۱۰ ثانیه‌ای پاسخ‌ها را می‌پذیرد.");
      if (!graceStarted) {
        graceStarted = true;
        announceTime("زمان آزمون تمام شده است؛ در حال ثبت پاسخ‌های باقی‌مانده.");
        retryUnconfirmed();
        flushPending();
        flushForwardPending();
      }
      scheduleClock(Math.max(500, Math.min(2000, cutoff - now - latency + 100)));
      return true;
    }
    graceStarted = false;
    expirySyncRequested = false;
    var previous = remaining;
    remaining = Math.max(0, Math.ceil(clockAnchor.remainingMs / 1000));
    if (previous > 60 && remaining <= 60 && remaining > 0) announceTime("۱ دقیقه یا کمتر تا پایان آزمون باقی مانده است.");
    else if (previous > 300 && remaining <= 300 && remaining > 60) announceTime("۵ دقیقه یا کمتر تا پایان آزمون باقی مانده است.");
    retryUnconfirmed();
    paintTimer();
    if (remaining > 0) scheduleClock(60000 + Math.floor(Math.random() * 3000));
    return true;
  }

  function syncClock() {
    if (stopping || document.hidden || finished || clockInFlight) return;
    clockInFlight = true;
    var id = ++clockGeneration, started = monotonicNow();
    var controller = typeof AbortController === "function" ? new AbortController() : null;
    clockController = controller;
    var timeout = setTimeout(function () { if (controller) controller.abort(); }, 10000);
    fetch(base + "/clock", {credentials: "same-origin", cache: "no-store", signal: controller ? controller.signal : undefined})
      .then(function (response) { if (!response.ok) throw new Error("http_" + response.status); return response.json(); })
      .then(function (data) {
        if (id !== clockGeneration || stopping || document.hidden) return;
        if (!applyClock(data, started, monotonicNow())) throw new Error("invalid clock");
      })
      .catch(function () {
        if (id !== clockGeneration || stopping || document.hidden) return;
        clockFailures++;
        setClockStatus("ارتباط برای تأیید زمان برقرار نیست؛ زمان نمایش‌داده‌شده تخمینی است. ذخیره پاسخ‌ها تضمین نمی‌شود.");
        scheduleClock(Math.min(60000, 5000 * Math.pow(2, Math.min(clockFailures - 1, 4))));
      })
      .finally(function () { clearTimeout(timeout); if (id === clockGeneration) {clockInFlight = false; clockController = null;} });
  }

  function pauseClock() {
    clearTimeout(clockTimer);
    clockGeneration++;
    if (clockController) clockController.abort();
    clockController = null; clockInFlight = false;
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
    refreshAnswered(card);
  }

  function paintSaveStatus() {
    var states = Object.keys(saveStates).map(function (key) { return saveStates[key].status; });
    var hasUnconfirmed = states.some(function (s) { return s === "error" || s === "draft"; });
    var pending = states.some(function (s) { return s === "pending"; });
    var text = hasUnconfirmed
      ? "برخی پاسخ‌ها هنوز روی سرور تأیید نشده‌اند. اتصال را بررسی و پاسخ‌های مربوط را دوباره ویرایش کنید."
      : pending ? "در حال ذخیره تغییرات پاسخ‌ها روی سرور…"
      : states.length ? "تغییرات پاسخ‌های این صفحه روی سرور تأیید شدند." : "";
    if (answerSaveStatus && answerSaveStatus.textContent !== text) answerSaveStatus.textContent = text;
    if (answerSaveStatus) answerSaveStatus.classList.toggle("is-error", hasUnconfirmed);
    var jumpButtons = qmapGrid.querySelectorAll(".tk-jump-btn");
    cardList.forEach(function (card, i) {
      var item = saveStates[card.dataset.questionId];
      var message = card.querySelector(".tk-question-save-status");
      if (message) {
        var itemText = !item ? "" : item.status === "saved" ? "آخرین تغییر این سؤال روی سرور تأیید شد."
          : item.status === "pending" ? "در حال ذخیره پاسخ این سؤال روی سرور…"
          : item.status === "draft" && item.serverShown ? "پیش‌نویس محلی با پاسخ سرور متفاوت است؛ پاسخ سرور نمایش داده می‌شود. آن را بررسی و در صورت نیاز دوباره وارد کنید."
          : "پاسخ این سؤال روی سرور تأیید نشده است؛ اتصال را بررسی و پاسخ را دوباره ویرایش کنید.";
        if (message.textContent !== itemText) message.textContent = itemText;
        message.classList.toggle("is-error", !!item && (item.status === "error" || item.status === "draft"));
      }
      var button = jumpButtons[i];
      if (button) paintJumpAnswered(button, card, i);
    });
  }

  function hasUnconfirmedSaves() {
    return Object.keys(saveStates).some(function (key) { return saveStates[key].status !== "saved"; });
  }

  function sendAnswer(q, payload) {
    delete timers[q];
    var entry = saveStates[String(q)];
    if (!entry || entry.seq !== payload.seq) return Promise.resolve();
    var promise = api("/answer", payload)
      .then(function (result) {
        var current = saveStates[String(q)];
        if (!current || current.seq !== payload.seq) return;
        current.status = result && result.ok === true && result.stale !== true ? "saved" : "error";
        current.retryable = false;
        paintSaveStatus();
      })
      .catch(function (e) {
        var current = saveStates[String(q)];
        if (!current || current.seq !== payload.seq) return;
        current.status = "error";
        current.retryable = e.message !== "expired" && e.message !== "closed" && e.message !== "navigation_conflict";
        paintSaveStatus();
        if (!current.retryable) scheduleClock(0);
      });
    entry.promise = promise;
    return promise;
  }

  function save(q, payload) {
    payload.q = q;
    payload.seq = ++seq;
    saveStates[String(q)] = { seq: payload.seq, status: "pending", payload: payload };
    paintSaveStatus();
    draftSet(String(q), payload);
    clearTimeout(timers[q]);
    timers[q] = setTimeout(function () { sendAnswer(q, payload); }, 350);
  }

  function retryUnconfirmed() {
    Object.keys(saveStates).forEach(function (qid) {
      var entry = saveStates[qid];
      if (entry.status === "error" && entry.retryable && entry.payload) {
        save(qid, { options: entry.payload.options || [], text: entry.payload.text || "" });
      }
    });
  }

  function flushPending() {
    Object.keys(timers).forEach(function (qid) {
      clearTimeout(timers[qid]);
      var entry = saveStates[qid];
      if (entry && entry.status === "pending" && entry.payload) sendAnswer(qid, entry.payload);
      else delete timers[qid];
    });
    var promises = Object.keys(saveStates).map(function (qid) { return saveStates[qid].promise; }).filter(Boolean);
    return Promise.all(promises);
  }

  /* ---------- پیش‌نویس محلی ----------
     ذخیره روی سرور ۳۵۰ms تأخیر دارد؛ اگر کاربر دقیقاً همان لحظه تب را ببندد
     یا اینترنت قطع شود، آخرین نیت او از دست می‌رفت. این پیش‌نویس فقط در
     همین مرورگر است و در بارگذاری بعدی، برای سوال‌های بی‌پاسخ اعمال می‌شود. */
  var DRAFT_KEY = "of-draft-" + code;

  function draftAll() {
    try { return JSON.parse(localStorage.getItem(DRAFT_KEY) || "{}") || {}; }
    catch (e) { return {}; }
  }

  function draftSet(qid, payload) {
    try {
      var d = draftAll();
      d[qid] = payload;
      localStorage.setItem(DRAFT_KEY, JSON.stringify(d));
    } catch (e) { /* حافظه پر یا حالت ناشناس — بی‌صدا رد شو */ }
  }

  function draftClear() {
    try { localStorage.removeItem(DRAFT_KEY); } catch (e) {}
  }

  /* ---------- ناوبری بین سوال‌ها ---------- */
  var cardList = [];
  var current = 0;
  var observer = null;
  var reduced = window.matchMedia && window.matchMedia("(prefers-reduced-motion: reduce)").matches;

  function paintPosition() {
    if (!cardList.length) return;
    posEl.textContent = toFa(current + 1) + " از " + toFa(cardList.length);
    prevBtn.disabled = !allowBack || current <= 0;
    prevBtn.hidden = !allowBack;
    paintCount();
    nextBtn.disabled = current >= cardList.length - 1;
    var buttons = qmapGrid.querySelectorAll(".tk-jump-btn");
    for (var i = 0; i < buttons.length; i++) {
      buttons[i].classList.toggle("is-current", i === current);
      buttons[i].setAttribute("aria-current", i === current ? "true" : "false");
    }
  }

  function paintCount() {
    var total = cardList.length;
    var answered = 0;
    for (var i = 0; i < cardList.length; i++) {
      if (cardList[i].classList.contains("is-answered")) answered++;
    }
    var text = toFa(answered) + " از " + toFa(total) + " پاسخ داده‌شده؛ " + toFa(total - answered) + " بی‌پاسخ؛ " + toFa(Math.max(0, total - current - 1)) + " سؤال پیش‌رو";
    if (qcount.textContent !== text) qcount.textContent = text;
  }

  function showQuestion(i, focus) {
    if (i < 0 || i >= cardList.length) return;
    current = i;
    cardList.forEach(function (card, index) { card.hidden = index !== i; });
    paintPosition();
    if (focus) {
      var first = cardList[i].querySelector("input, textarea");
      if (first) first.focus({ preventScroll: true });
      else { cardList[i].tabIndex = -1; cardList[i].focus({ preventScroll: true }); }
    }
    if (typeof questionsEl.scrollIntoView === "function") questionsEl.scrollIntoView({behavior: reduced ? "auto" : "smooth", block: "start"});
  }

  function goTo(i, focus) {
    if (!allowBack || advancePending || advancing || finished) return;
    showQuestion(i, focus);
  }

  function buildNav(data) {
    cardList = Array.prototype.slice.call(questionsEl.querySelectorAll(".tk-q"));
    if (!cardList.length) return;
    allowBack = data.allow_back !== false;
    qmap.hidden = false; navbar.hidden = false;
    qmapGrid.hidden = !allowBack;
    var legend = document.getElementById("qmap-legend"), hint = document.getElementById("qmap-hint");
    if (legend) legend.hidden = !allowBack;
    if (hint) { hint.hidden = false; if (!allowBack) hint.textContent = "بازگشت غیرفعال است. پاسخ‌داده به معنی وجود پاسخ در صفحه است؛ وضعیت ذخیره روی سرور جداگانه اعلام می‌شود."; }
    var mapTitle = document.getElementById("qmap-title"); if (mapTitle && !allowBack) mapTitle.textContent = "وضعیت پاسخ‌ها";
    qmapGrid.innerHTML = "";
    if (allowBack) cardList.forEach(function (card, i) {
      var b = document.createElement("button");
      b.type = "button"; b.className = "tk-jump-btn"; b.textContent = toFa(i + 1);
      var mark = document.createElement("span"); mark.className = "tk-jump-mark"; mark.textContent = "✓"; mark.setAttribute("aria-hidden", "true"); b.appendChild(mark);
      var saveMark = document.createElement("span"); saveMark.className = "tk-jump-save-mark"; saveMark.textContent = "!"; saveMark.setAttribute("aria-hidden", "true"); b.appendChild(saveMark);
      paintJumpAnswered(b, card, i);
      b.addEventListener("click", function () { goTo(i, true); });
      qmapGrid.appendChild(b);
    });
    var position = !allowBack && Number.isInteger(data.position) ? data.position : 0;
    if (position < 0 || position >= cardList.length) position = 0;
    showQuestion(position, false); paintCount();
  }

  function freezeCurrent(freeze) {
    cardList[current].querySelectorAll("input, textarea").forEach(function (el) { el.disabled = freeze; });
    document.getElementById("submit").disabled = freeze;
    document.getElementById("submit2").disabled = freeze;
  }

  function forwardOnly() {
    if (advancing || finished || current >= cardList.length - 1) return;
    var card = cardList[current], qid = card.dataset.questionId;
    if (!advancePending) {
      var options = [];
      card.querySelectorAll('input:checked').forEach(function (el) { options.push(el.value); });
      var textarea = card.querySelector('textarea');
      var proposed = {q: Number(qid), options: options, text: textarea ? textarea.value : "", seq: seq + 1, position: current};
      if (new Blob([JSON.stringify(proposed)]).size > 32 * 1024) {
        if (navigationStatus) navigationStatus.textContent = "پاسخ بیش از حد طولانی است؛ برای ثبت و رفتن به سؤال بعد آن را کوتاه کنید.";
        return;
      }
      seq++; advancePending = proposed;
      clearTimeout(timers[qid]); delete timers[qid];
      saveStates[qid] = {seq: advancePending.seq, status: "pending", payload: advancePending};
      draftSet(qid, advancePending);
    }
    var payload = advancePending;
    advancing = true; freezeCurrent(true); nextBtn.disabled = true;
    if (navigationStatus) navigationStatus.textContent = "در حال ثبت پاسخ و رفتن به سؤال بعد…";
    paintSaveStatus();
    var timeoutHandle;
    var timeout = new Promise(function (_, reject) { timeoutHandle = setTimeout(function () { reject(new Error("timeout")); }, 10000); });
    Promise.race([api("/advance", payload), timeout]).then(function (result) {
      clearTimeout(timeoutHandle);
      if (finished) return;
      if (!result || result.ok !== true || result.position !== payload.position + 1) throw new Error("navigation_conflict");
      saveStates[qid] = {seq: payload.seq, status: "saved"};
      advancePending = null; advancing = false;
      freezeCurrent(false);
      if (navigationStatus) navigationStatus.textContent = "پاسخ ثبت شد؛ بازگشت به سؤال قبل ممکن نیست.";
      showQuestion(result.position, true); paintSaveStatus();
    }).catch(function (error) {
      clearTimeout(timeoutHandle);
      if (finished) return;
      advancing = false; nextBtn.disabled = false;
      var prior = saveStates[qid];
      if (!prior || prior.seq !== payload.seq || prior.status !== "saved")
        saveStates[qid] = {seq: payload.seq, status: "error", payload: payload, retryable: false};
      if (navigationStatus) navigationStatus.textContent = error.message === "navigation_conflict"
        ? "وضعیت آزمون تغییر کرده است؛ صفحه را تازه کنید. پیش‌نویس این مرورگر حفظ شده است."
        : "رفتن به سؤال بعد تأیید نشد. اتصال را بررسی و دکمه بعدی را دوباره بزنید؛ پاسخ تا تأیید سرور قابل ویرایش نیست.";
      paintSaveStatus();
      if (error.message === "closed" || error.message === "expired") scheduleClock(0);
    });
  }

  // If the deadline arrives during an uncertain transition, still try to
  // persist the visible answer during the server's normal grace window.
  function flushForwardPending() {
    if (!advancePending) return;
    var payload = advancePending, qid = String(payload.q);
    api("/answer", payload).then(function (result) {
      var entry = saveStates[qid];
      if (entry && entry.seq === payload.seq && result && result.ok && !result.stale) {
        entry.status = "saved"; entry.retryable = false; paintSaveStatus();
      }
    }).catch(function () { /* Cursor may already have advanced; do not claim confirmation. */ });
  }

  function nextQuestion() {
    if (allowBack) { goTo(current + 1, true); return; }
    if (advancePending) { forwardOnly(); return; }
    if (current >= cardList.length - 1 || advancing || finished) return;
    if (!cardList[current].classList.contains("is-answered")) {
      modalAction = "skip"; modalOk.textContent = "بله، سؤال بعدی"; modalTitle.textContent = "عبور از سؤال بی‌پاسخ";
      modalText.textContent = "این سؤال بی‌پاسخ است. با رفتن به سؤال بعد امکان بازگشت و پاسخ دادن وجود ندارد. ادامه می‌دهید؟";
      lastFocus = document.activeElement; modal.hidden = false; modalCancel.focus();
      return;
    }
    forwardOnly();
  }

  function paintJumpAnswered(button, card, index) {
    var answered = card.classList.contains("is-answered");
    button.classList.toggle("is-answered", answered);
    var item = saveStates[card.dataset.questionId];
    var saveLabel = !item ? "" : item.status === "saved" ? "، ذخیره تأیید شده" : item.status === "pending" ? "، در حال ذخیره" : "، ذخیره تأیید نشده";
    button.setAttribute("aria-label", "پرش به سؤال " + toFa(index + 1) + "، " + (answered ? "پاسخ‌داده" : "بی‌پاسخ") + saveLabel);
    var saveMark = button.querySelector(".tk-jump-save-mark");
    if (saveMark) saveMark.hidden = !item || (item.status !== "error" && item.status !== "draft");
    var mark = button.querySelector(".tk-jump-mark");
    if (mark) mark.hidden = !answered;
  }

  function refreshAnswered(card) {
    var idx = cardList.indexOf(card);
    if (idx < 0) return;
    var b = qmapGrid.querySelectorAll(".tk-jump-btn")[idx];
    if (b) paintJumpAnswered(b, card, idx);
    paintCount();
  }

  function render(data) {
    state = data;
    setupMonitoring(data);
    remaining = data.remaining;
    if (Number.isSafeInteger(data.last_seq) && data.last_seq >= 0) seq = Math.max(seq, data.last_seq);
    paintTimer();
    if (remaining <= 0) announceTime("زمان آزمون به پایان رسیده است.");
    else if (remaining <= 60) announceTime("۱ دقیقه یا کمتر تا پایان آزمون باقی مانده است.");
    else if (remaining <= 300) announceTime("۵ دقیقه یا کمتر تا پایان آزمون باقی مانده است.");
    startTimer();

    questionsEl.innerHTML = "";
    if (!data.questions.length) {
      questionsEl.innerHTML = '<div class="tk-loading">این آزمون سوالی ندارد.</div>';
      if (data.clock) applyClock(data.clock, stateRequestStarted, monotonicNow());
      return;
    }

    data.questions.forEach(function (q) {
      var card = document.createElement("section");
      card.className = "tk-q";
      card.id = "q-" + q.id;
      card.dataset.questionId = String(q.id);

      var head = document.createElement("div");
      head.className = "tk-q-head";
      head.innerHTML =
        '<span class="tk-q-num">' + toFa(q.index) + "</span>" +
        '<div class="tk-q-body"></div>' +
        '<span class="tk-q-score">' + toFa(q.score) + " نمره</span>";
      head.querySelector(".tk-q-body").textContent = q.body;
      card.appendChild(head);
      if (q.image_url) {
        var questionImage = document.createElement("img");
        questionImage.className = "tk-q-image";
        questionImage.src = q.image_url;
        questionImage.loading = "lazy";
        if (typeof q.image_description === "string" && q.image_description !== "") {
          questionImage.alt = "تصویر سؤال";
          var description = document.createElement("p");
          description.className = "p-image-description";
          description.id = "image-description-" + q.id;
          description.textContent = q.image_description;
          questionImage.setAttribute("aria-describedby", description.id);
          card.appendChild(questionImage);
          card.appendChild(description);
        } else {
          // Empty means intentionally decorative; null means a legacy image.
          questionImage.alt = q.image_description === "" ? "" : "تصویر سؤال؛ توضیح جایگزین ثبت نشده است";
          card.appendChild(questionImage);
        }
      }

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

      var questionSaveStatus = document.createElement("p");
      questionSaveStatus.className = "tk-question-save-status";
      questionSaveStatus.id = "answer-save-" + q.id;
      card.appendChild(questionSaveStatus);
      card.querySelectorAll("input, textarea").forEach(function (input) {
        input.setAttribute("aria-describedby", questionSaveStatus.id);
      });
      questionsEl.appendChild(card);
      applyDraft(card, q);
      markAnswered(card);
    });

    buildNav(data);
    paintSaveStatus();
    if (data.clock) {
      if (!applyClock(data.clock, stateRequestStarted, monotonicNow())) {
        setClockStatus("تأیید زمان ناموفق بود؛ زمان نمایش‌داده‌شده تخمینی است.");
        scheduleClock(0);
      }
    } else {
      // Compatibility with an older server during a rolling update.
      clockAnchor = {mono: monotonicNow(), wall: Date.now(), remainingMs: Math.max(0, remaining) * 1000};
      setClockStatus("زمان نمایش‌داده‌شده تخمینی است؛ در حال بررسی با سرور…");
      scheduleClock(0);
    }
  }

  /* Preserve the existing server-first policy, but disclose any conflicting local draft. */
  function applyDraft(card, q) {
    var saved = draftAll()[String(q.id)];
    if (!saved) return;
    function flagDraft(serverShown) {
      saveStates[String(q.id)] = { status: "draft", serverShown: serverShown };
      paintSaveStatus();
    }
    if (q.type === "descriptive") {
      var ta = card.querySelector("textarea");
      if (!ta) return;
      var draftText = String(saved.text || "");
      if (ta.value && ta.value !== draftText) flagDraft(true);
      else if (!ta.value && draftText) { ta.value = draftText; flagDraft(false); }
      return;
    }
    var picked = (Array.isArray(saved.options) ? saved.options : []).map(String);
    var serverSelected = (Array.isArray(q.selected) ? q.selected : []).map(String);
    if (serverSelected.length) {
      if (JSON.stringify(picked.slice().sort()) !== JSON.stringify(serverSelected.slice().sort())) flagDraft(true);
      return;
    }
    var restored = false;
    card.querySelectorAll("input").forEach(function (b) {
      if (picked.indexOf(String(b.value)) >= 0) {
        restored = true;
        b.checked = true;
        var l = b.closest(".tk-opt");
        if (l) l.classList.add("is-checked");
      }
    });
    if (restored) flagDraft(false);
  }

  function toFa(v) {
    return String(v).replace(/[0-9]/g, function (d) {
      return "۰۱۲۳۴۵۶۷۸۹"[d];
    });
  }

  function disableAnswers() {
    questionsEl.querySelectorAll("input").forEach(function (input) { input.disabled = true; });
    questionsEl.querySelectorAll("textarea").forEach(function (input) { input.readOnly = true; });
  }

  function finishAttempt() {
    if (finished) return;
    finished = true;
    clearTimeout(clockTimer);
    if (tick) clearInterval(tick);
    disableAnswers();
    if (hasUnconfirmedSaves()) {
      if (finishedNotice) {
        finishedNotice.hidden = false;
        var draftView = document.getElementById("finished-draft");
        if (draftView) draftView.textContent = JSON.stringify(draftAll(), null, 2);
      }
      setClockStatus("آزمون نهایی شده است؛ برخی پاسخ‌های این مرورگر تأیید نشده‌اند.");
    } else {
      draftClear();
      window.location.href = base + "/done";
    }
  }

  function doSubmit(auto) {
    if (submitting || finished || (!auto && exitEventsPending())) return;
    submitting = true;
    toast("در حال بررسی ذخیره پاسخ‌ها…");
    var limit = new Promise(function (resolve) { setTimeout(resolve, 3000); });
    Promise.race([flushPending(), limit]).then(function () {
      if (!auto && exitEventsPending()) { submitting = false; return; }
      if (!auto && hasUnconfirmedSaves() && !warnedBeforeSubmit) {
        submitting = false;
        toast("برخی پاسخ‌ها تأیید نشده‌اند؛ پیش از ارسال دوباره بررسی کنید.");
        return;
      }
      return api("/submit", {}).then(function (result) {
        submitting = false;
        if (result && result.pending) {
          setClockStatus("زمان پاسخ‌گویی پایان یافته؛ تا پایان مهلت ۱۰ ثانیه‌ای ثبت پاسخ‌ها ادامه دارد.");
          if (result.clock) applyClock(result.clock, monotonicNow(), monotonicNow());
          scheduleClock(1000);
          return;
        }
        finishAttempt();
      });
    }).catch(function () {
      submitting = false;
      setClockStatus("ثبت نهایی تأیید نشده است؛ اتصال را بررسی کنید. پاسخ‌های تأییدنشده فقط در این مرورگر هستند.");
      toast("ارسال ناموفق؛ دوباره تلاش کن");
      scheduleClock(5000);
    });
  }

  var lastFocus = null;

  function exitEventsPending() {
    if (!monitorReady || monitorMode === "off" || !pendingExits.length) return false;
    monitorMessage("ابتدا باید ثبت خروج‌های شناسایی‌شده روی سرور تأیید شود؛ اتصال را بررسی کنید. پس از تأیید دوباره ارسال را بزنید.");
    flushExitEvents(); return true;
  }

  function askSubmit() {
    if (exitEventsPending()) return;
    var total = questionsEl.querySelectorAll(".tk-q").length;
    var answered = questionsEl.querySelectorAll(".tk-q.is-answered").length;
    var unanswered = total - answered;
    warnedBeforeSubmit = hasUnconfirmedSaves();
    modalAction = "submit";
    modalOk.textContent = "بله، ارسال کن";
    modalTitle.textContent = "ارسال پاسخ‌ها";
    modalText.textContent =
      "به " + toFa(answered) + " سوال از " + toFa(total) + " سوال پاسخ داده‌ای. " +
      (unanswered > 0 ? toFa(unanswered) + " سوال بی‌پاسخ مانده است. " : "همه سوال‌ها پاسخ داده شده‌اند. ") +
      (hasUnconfirmedSaves() ? "برخی پاسخ‌ها هنوز روی سرور تأیید نشده‌اند و ممکن است ثبت نشوند. " : "") +
      "پس از ارسال امکان تغییر وجود ندارد.";
    lastFocus = document.activeElement;
    modal.hidden = false;
    // فوکوس داخل مودال می‌رود تا صفحه‌خوان و کیبورد اسیر فرم پشت نشوند.
    modalCancel.focus();
  }

  function closeModal() {
    modal.hidden = true;
    if (lastFocus && lastFocus.focus) lastFocus.focus();
  }

  // Escape مودال را می‌بندد (مثل بقیه دیالوگ‌های سایت).
  document.addEventListener("keydown", function (e) {
    if (e.key === "Escape" && modal.hidden === false) {
      e.preventDefault();
      closeModal();
    }
  });

  prevBtn.addEventListener("click", function () { goTo(current - 1, false); });
  nextBtn.addEventListener("click", nextQuestion);

  document.addEventListener("keydown", function (e) {
    if (modal.hidden === false) return;
    var tag = (e.target && e.target.tagName) || "";
    if (tag === "INPUT" || tag === "TEXTAREA" || tag === "SELECT") return;
    if (e.key === "ArrowRight") { goTo(current - 1, false); }
    if (e.key === "ArrowLeft") { nextQuestion(); }
  });

  document.getElementById("submit").addEventListener("click", askSubmit);
  document.getElementById("submit2").addEventListener("click", askSubmit);
  modalCancel.addEventListener("click", closeModal);
  modalOk.addEventListener("click", function () {
    modal.hidden = true;
    if (modalAction === "skip") forwardOnly(); else doSubmit(false);
  });

  // Tab داخل مودال می‌ماند (focus trap ساده؛ دو دکمه دارد).
  modal.addEventListener("keydown", function (e) {
    if (e.key !== "Tab") return;
    var items = [modalOk, modalCancel];
    var i = items.indexOf(document.activeElement);
    e.preventDefault();
    if (e.shiftKey) {
      items[(i <= 0 ? items.length : i) - 1].focus();
    } else {
      items[(i + 1) % items.length].focus();
    }
  });

  /* Visibility is a best-effort signal, not proof of cheating. Each observed
     exit has a retryable id; the server is authoritative for deduplication. */
  var monitorReady = false, monitorMode = "count", monitorLimit = 3, exitCount = 0;
  var pendingExits = [], monitorBusy = false, monitorTimer = null, monitorPrefix = "", lastWasHidden = false;
  function monitorMessage(text) {
    if (!monitorAlert) return;
    monitorAlert.hidden = !text;
    if (monitorAlert.textContent !== text) monitorAlert.textContent = text;
  }
  function eventId() {
    if (window.crypto && typeof window.crypto.randomUUID === "function") return window.crypto.randomUUID();
    return Date.now().toString(36) + "-" + Math.random().toString(36).slice(2) + "-" + Math.random().toString(36).slice(2);
  }
  function persistExit(id) {
    if (!monitorPrefix) return;
    try { localStorage.setItem(monitorPrefix + id, "1"); } catch (_) { /* only in-memory retry available */ }
  }
  function removeExit(id) {
    try { if (monitorPrefix) localStorage.removeItem(monitorPrefix + id); } catch (_) {}
  }
  function describeExit(pending) {
    var text = "هشدار: خروج از صفحه آزمون شناسایی شد. ";
    if (pending) text += "ثبت آخرین خروج روی سرور هنوز تأیید نشده است. ";
    text += "تعداد ثبت‌شده در سرور: " + toFa(exitCount) + ". ";
    if (monitorMode === "terminate") text += "حد مجاز: " + toFa(monitorLimit) + "؛ پس از عبور از آن آزمون قطع می‌شود.";
    else text += "این آزمون در حالت ثبت تعداد است.";
    monitorMessage(text);
  }
  function setupMonitoring(data) {
    monitorMode = data.monitor_mode || "count";
    monitorLimit = Number.isInteger(data.monitor_limit) ? data.monitor_limit : 3;
    exitCount = Number.isInteger(data.exit_count) ? data.exit_count : 0;
    monitorReady = true;
    if (Number.isSafeInteger(data.attempt_id) && data.attempt_id > 0) {
      monitorPrefix = "of-exit-" + code + "-" + data.attempt_id + "-";
      try {
        for (var i = 0; i < localStorage.length; i++) {
          var key = localStorage.key(i);
          if (key && key.indexOf(monitorPrefix) === 0) {
            var id = key.slice(monitorPrefix.length);
            if (/^[a-zA-Z0-9_-]{1,80}$/.test(id) && pendingExits.indexOf(id) < 0) pendingExits.push(id);
          }
        }
      } catch (_) {}
    }
    if (monitorMode === "off") { pendingExits = []; return; }
    pendingExits.forEach(persistExit);
    if (pendingExits.length) { describeExit(true); flushExitEvents(); }
  }
  function flushExitEvents() {
    if (!monitorReady || monitorMode === "off" || monitorBusy || !pendingExits.length || finished) return;
    var id = pendingExits[0]; monitorBusy = true;
    var timeoutId;
    var timeout = new Promise(function (_, reject) { timeoutId = setTimeout(function () { reject(new Error("timeout")); }, 8000); });
    Promise.race([api("/event", {type:"tab_hidden", id:id}, true), timeout]).then(function (result) {
      clearTimeout(timeoutId); monitorBusy = false;
      if (!result || result.ok !== true) throw new Error("invalid response");
      var idx = pendingExits.indexOf(id); if (idx >= 0) pendingExits.splice(idx, 1);
      removeExit(id);
      if (Number.isInteger(result.count)) exitCount = result.count;
      if (typeof result.mode === "string") monitorMode = result.mode;
      if (Number.isInteger(result.limit)) monitorLimit = result.limit;
      describeExit(pendingExits.length > 0);
      if (result.terminated) {
        monitorMessage("آزمون به علت عبور از حد مجاز خروج قطع شد. فقط پاسخ‌های تأییدشده ثبت شده‌اند.");
        finishAttempt(); return;
      }
      flushExitEvents();
    }).catch(function () {
      clearTimeout(timeoutId); monitorBusy = false;
      describeExit(true);
      clearTimeout(monitorTimer);
      if (!finished && !stopping && !document.hidden) monitorTimer = setTimeout(flushExitEvents, 10000);
    });
  }
  document.addEventListener("visibilitychange", function () {
    if (document.hidden) {
      pauseClock();
      if (finished || (monitorReady && monitorMode === "off")) return;
      var id = eventId(); pendingExits.push(id); persistExit(id); lastWasHidden = true;
      flushPending(); flushForwardPending(); flushExitEvents();
    } else {
      if (!stopping && !finished) { setClockStatus("در حال بررسی زمان با سرور…"); scheduleClock(0); }
      if (lastWasHidden && (!monitorReady || monitorMode !== "off")) { describeExit(pendingExits.length > 0); lastWasHidden = false; }
      flushExitEvents();
    }
  });

  window.addEventListener("pagehide", function () { stopping = true; pauseClock(); });
  window.addEventListener("pageshow", function () {
    if (!stopping) return;
    stopping = false;
    if (!finished) { setClockStatus("در حال بررسی زمان با سرور…"); scheduleClock(0); flushExitEvents(); }
  });
  window.addEventListener("online", function () {
    if (!stopping && !finished) { setClockStatus("اتصال برقرار شد؛ در حال بررسی زمان…"); scheduleClock(0); flushExitEvents(); }
  });
  window.addEventListener("offline", function () {
    if (!finished) setClockStatus("ارتباط قطع است؛ زمان نمایش‌داده‌شده تخمینی است و ذخیره پاسخ‌ها تضمین نمی‌شود.");
  });

  window.addEventListener("beforeunload", function (e) {
    if (submitting || (finished && !hasUnconfirmedSaves())) return;
    e.preventDefault();
    e.returnValue = "";
    return "";
  });

  /* بارگذاری اولیه */
  var stateRequestStarted = monotonicNow();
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
