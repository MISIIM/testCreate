/* Per-exam sharing controls. QR generation is local: the link is never sent to a QR API. */
(function () {
  "use strict";
  var urlInput = document.getElementById("exam-share-url");
  if (!urlInput) return;
  var feedback = document.getElementById("share-feedback");
  var qrPanel = document.getElementById("exam-qr-panel");
  var qrContainer = document.getElementById("exam-qr");
  var qrReady = false;

  function message(text) {
    if (feedback) feedback.textContent = text;
  }

  function fallbackCopy() {
    urlInput.focus();
    urlInput.select();
    urlInput.setSelectionRange(0, urlInput.value.length);
    try { return document.execCommand("copy"); } catch (_) { return false; }
  }

  document.querySelector("[data-share-copy]").addEventListener("click", function () {
    var value = urlInput.value;
    if (navigator.clipboard && window.isSecureContext) {
      navigator.clipboard.writeText(value).then(function () { message("لینک کپی شد."); })
        .catch(function () { message(fallbackCopy() ? "لینک کپی شد." : "لینک را انتخاب و کپی کنید."); });
    } else {
      message(fallbackCopy() ? "لینک کپی شد." : "لینک را انتخاب و کپی کنید.");
    }
  });

  var shareButton = document.querySelector("[data-native-share]");
  shareButton.addEventListener("click", function () {
    if (navigator.share) {
      navigator.share({ title: document.title, text: "لینک شرکت در آزمون", url: urlInput.value })
        .then(function () { message("لینک با موفقیت به اشتراک گذاشته شد."); })
        .catch(function (err) { if (err && err.name !== "AbortError") message("اشتراک‌گذاری انجام نشد؛ لینک را کپی کنید."); });
    } else {
      if (navigator.clipboard && window.isSecureContext) {
        navigator.clipboard.writeText(urlInput.value).then(function () { message("اشتراک‌گذاری مستقیم پشتیبانی نمی‌شود؛ لینک کپی شد."); })
          .catch(function () { message(fallbackCopy() ? "لینک کپی شد." : "لینک را انتخاب و کپی کنید."); });
      } else message(fallbackCopy() ? "اشتراک‌گذاری مستقیم پشتیبانی نمی‌شود؛ لینک کپی شد." : "لینک را انتخاب و کپی کنید.");
    }
  });

  document.querySelector("[data-toggle-qr]").addEventListener("click", function (event) {
    var button = event.currentTarget;
    var opening = qrPanel.hidden;
    qrPanel.hidden = !opening;
    button.setAttribute("aria-expanded", opening ? "true" : "false");
    button.textContent = opening ? "بستن QR" : "نمایش QR";
    if (!opening || qrReady) return;
    try {
      if (typeof window.qrcode !== "function") throw new Error("QR library not loaded");
      var qr = window.qrcode(0, "M");
      qr.addData(urlInput.value);
      qr.make();
      qrContainer.innerHTML = qr.createSvgTag(5, 4, "کد QR لینک آزمون", "لینک شرکت در آزمون");
      qrReady = true;
    } catch (_) {
      qrContainer.textContent = "ساخت کد QR ممکن نشد. لینک را کپی کنید.";
      message("کد QR ساخته نشد.");
    }
  });
})();
