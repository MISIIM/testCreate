/* Shared multipart form UX: safe image reduction and upload progress. */
(function () {
  "use strict";

  var MiB = 1024 * 1024;
  var MAX_INPUT_BYTES = 40 * MiB;
  var LIMITS = {
    question_image: { bytes: 10 * MiB, maxSide: 1200, inspectDimensions: true, maxPixels: 36000000 },
    logo: { bytes: 10 * MiB, maxSide: 1800, inspectDimensions: true, maxPixels: 36000000 },
    favicon: { bytes: 10 * MiB, maxSide: 512, inspectDimensions: true, maxPixels: 36000000 },
    media_file: { bytes: 10 * MiB, maxSide: 1800 }
  };

  function faNumber(value) {
    return String(value).replace(/[0-9]/g, function (d) { return "۰۱۲۳۴۵۶۷۸۹"[Number(d)]; }).replace(/\./g, "٫");
  }

  function formatBytes(n) {
    if (n >= MiB) return faNumber((n / MiB).toFixed(2)) + " مگابایت";
    if (n >= 1024) return faNumber((n / 1024).toFixed(1)) + " کیلوبایت";
    return faNumber(String(n)) + " بایت";
  }

  function blobFromCanvas(canvas, type, quality) {
    return new Promise(function (resolve) {
      canvas.toBlob(function (blob) { resolve(blob); }, type, quality);
    });
  }

  function loadImageElement(file) {
    return new Promise(function (resolve, reject) {
      var image = new Image();
      var url = URL.createObjectURL(file);
      image.onload = function () { URL.revokeObjectURL(url); resolve(image); };
      image.onerror = function () { URL.revokeObjectURL(url); reject(new Error("این تصویر قابل بازکردن نیست.")); };
      image.src = url;
    });
  }

  function loadBitmap(file) {
    if (window.createImageBitmap) {
      return createImageBitmap(file).catch(function () { return loadImageElement(file); });
    }
    return loadImageElement(file);
  }

  async function safeCompress(file, config) {
    if (file.size > MAX_INPUT_BYTES) throw new Error("فایل بسیار حجیم است (بیش از ۴۰ مگابایت). لطفاً نسخهٔ کوچک‌تری انتخاب کنید.");
    var rawType = (file.type || "").toLowerCase();
    var type = rawType === "image/png" ? "image/png" : (rawType === "image/jpeg" || rawType === "image/jpg" ? "image/jpeg" : (/\.png$/i.test(file.name) ? "image/png" : (/\.jpe?g$/i.test(file.name) ? "image/jpeg" : "")));
    if (!type) return file;
    if (file.size <= config.bytes && !config.inspectDimensions) return file;
    var bitmap;
    try { bitmap = await loadBitmap(file); }
    catch (_) { throw new Error("تصویر قابل فشرده‌سازی نیست؛ لطفاً فایل تصویر دیگری انتخاب کنید."); }

    var width = bitmap.width || bitmap.naturalWidth;
    var height = bitmap.height || bitmap.naturalHeight;
    if (!width || !height) throw new Error("ابعاد تصویر خوانده نشد.");
    if (file.size <= config.bytes && Math.max(width, height) <= config.maxSide) {
      if (bitmap.close) bitmap.close();
      return file;
    }
    if (config.maxPixels && width * height > config.maxPixels) {
      if (bitmap.close) bitmap.close();
      throw new Error("ابعاد تصویر برای آماده‌سازی امن خیلی بزرگ است؛ لطفاً نسخه‌ای با ابعاد کمتر انتخاب کنید.");
    }
    var scale = Math.min(1, config.maxSide / Math.max(width, height));
    var canvas = document.createElement("canvas");
    canvas.width = Math.max(1, Math.round(width * scale));
    canvas.height = Math.max(1, Math.round(height * scale));
    var context = canvas.getContext("2d", { alpha: type === "image/png" });
    if (!context) throw new Error("مرورگر امکان آماده‌سازی تصویر را ندارد.");
    context.imageSmoothingEnabled = true;
    context.imageSmoothingQuality = "high";
    context.drawImage(bitmap, 0, 0, canvas.width, canvas.height);
    if (bitmap.close) bitmap.close();

    var outputType = type;
    var qualities = outputType === "image/jpeg" ? [0.94, 0.90, 0.86] : [undefined];
    var result = null;
    for (var i = 0; i < qualities.length; i++) {
      result = await blobFromCanvas(canvas, outputType, qualities[i]);
      if (!result) throw new Error("فشرده‌سازی تصویر انجام نشد.");
      if (result.size <= config.bytes) break;
    }
    if (!result) throw new Error("فشرده‌سازی تصویر انجام نشد.");
    if (result.size > config.bytes) {
      if (file.size <= config.bytes && (!config.maxPixels || width * height <= config.maxPixels)) return file;
      throw new Error("برای حفظ خوانایی، کیفیت تصویر را بیشتر کم نکردیم. تصویر را دستی کوچک‌تر کنید و دوباره بفرستید.");
    }
    var ext = outputType === "image/png" ? ".png" : ".jpg";
    return new File([result], file.name.replace(/\.(png|jpe?g)$/i, "") + ext, { type: outputType, lastModified: Date.now() });
  }

  function responseMessage(xhr) {
    var text = xhr.responseText || "";
    if (text.indexOf("<") >= 0) {
      try {
        var doc = new DOMParser().parseFromString(text, "text/html");
        text = (doc.querySelector("main") || doc.body).innerText || doc.body.textContent || "";
      } catch (_) { text = ""; }
    }
    text = text.replace(/\s+/g, " ").trim();
    if (text.length > 260) text = text.slice(0, 260) + "…";
    return text || (xhr.status === 413
      ? "ارسال به پایان رسید، اما سرور کل درخواست را نپذیرفت. اگر چند فایل انتخاب کرده‌اید، هر فایل را جداگانه بفرستید یا حجم فایل‌ها را کمتر کنید."
      : "ارسال فایل ناموفق بود. اتصال را بررسی کنید و دوباره تلاش کنید.");
  }

  function addProgressUI(form) {
    var box = document.createElement("div");
    box.className = "upload-progress";
    box.hidden = true;
    box.setAttribute("role", "group");
    box.setAttribute("aria-label", "پیشرفت بارگذاری فایل");
    box.innerHTML = '<div class="upload-progress-top"><span class="upload-progress-label">آماده‌سازی فایل…</span><span class="upload-progress-percent">۰٪</span></div><div class="upload-progress-track" role="progressbar" aria-label="درصد بارگذاری" aria-valuemin="0" aria-valuemax="100" aria-valuenow="0"><span class="upload-progress-fill"></span></div><p class="upload-progress-caption">مجموع بدنهٔ درخواست ارسالی، شامل فایل‌ها و اطلاعات فرم</p><p class="upload-progress-message" aria-live="polite"></p>';
    var actions = form.querySelector(".p-actions, .p-form-submit, [type=submit]");
    if (actions && actions.matches("[type=submit]")) actions.insertAdjacentElement("beforebegin", box);
    else if (actions) actions.insertAdjacentElement("beforebegin", box);
    else form.appendChild(box);
    return {
      box: box,
      label: box.querySelector(".upload-progress-label"),
      percent: box.querySelector(".upload-progress-percent"),
      fill: box.querySelector(".upload-progress-fill"),
      track: box.querySelector(".upload-progress-track"),
      message: box.querySelector(".upload-progress-message")
    };
  }

  function faPercent(value) {
    return faNumber(value) + "٪";
  }

  var mountedForms = new WeakSet();
  function mountUploads(root) {
    root.querySelectorAll('form[enctype="multipart/form-data"]').forEach(function (form) {
    if (mountedForms.has(form)) return;
    mountedForms.add(form);
    var progress = addProgressUI(form);
    var submitters = Array.prototype.slice.call(form.querySelectorAll('button[type="submit"], input[type="submit"]'));
    if (!submitters.length) return;
    form.addEventListener("submit", async function (event) {
      if (event.defaultPrevented) return;
      if (form.dataset.uploading === "true") { event.preventDefault(); return; }
      event.preventDefault();
      form.dataset.uploading = "true";
      progress.box.hidden = false;
      progress.box.classList.remove("is-error", "is-done");
      progress.message.textContent = "";
      progress.label.textContent = "آماده‌سازی فایل…";
      progress.percent.textContent = faPercent(0);
      progress.fill.style.width = "0%";
      progress.track.setAttribute("aria-valuenow", "0");
      submitters.forEach(function (button) { button.disabled = true; });

      try {
        var files = Array.prototype.slice.call(form.querySelectorAll('input[type="file"]'));
        for (var i = 0; i < files.length; i++) {
          var input = files[i];
          if (!input.files || !input.files.length) continue;
          var cfg = LIMITS[input.name];
          if (!cfg) continue;
          var original = input.files[0];
          var optimized = await safeCompress(original, cfg);
          if (optimized !== original) {
            progress.label.textContent = "بهینه‌سازی تصویر؛ خوانایی متن حفظ می‌شود…";
            var transfer = new DataTransfer();
            transfer.items.add(optimized);
            input.files = transfer.files;
            progress.message.textContent = "حجم تصویر از " + formatBytes(original.size) + " به " + formatBytes(optimized.size) + " کاهش یافت.";
          }
        }

        var requestTotal = 0;
        var xhr = new XMLHttpRequest();
        xhr.open((form.method || "POST").toUpperCase(), form.action || window.location.href, true);
        xhr.setRequestHeader("X-Requested-With", "XMLHttpRequest");
        var csrfInput = form.querySelector('input[name="_csrf"]');
        if (csrfInput && csrfInput.value) xhr.setRequestHeader("X-CSRF-Token", csrfInput.value);
        xhr.upload.addEventListener("load", function () {
          // 100٪ فقط تأیید می‌کند که مرورگر همهٔ بایت‌ها را فرستاده؛ سرور هنوز
          // ممکن است فایل را اعتبارسنجی یا ذخیره کند.
          progress.message.textContent = "ارسال بایت‌ها کامل شد؛ در انتظار پاسخ سرور برای نتیجهٔ ذخیره‌سازی…";
        });
        xhr.upload.addEventListener("progress", function (e) {
          if (!e.lengthComputable || !e.total) {
            progress.label.textContent = "در حال بارگذاری فایل…";
            return;
          }
          requestTotal = e.total;
          var loaded = Math.min(e.loaded, e.total);
          var remaining = Math.max(0, e.total - loaded);
          var p = Math.max(0, Math.min(100, Math.round(loaded * 1000 / e.total) / 10));
          progress.label.textContent = "ارسال‌شده: " + formatBytes(loaded) + " · باقی‌مانده: " + formatBytes(remaining) + " · کل: " + formatBytes(e.total);
          progress.percent.textContent = faPercent(p);
          progress.fill.style.width = p + "%";
          progress.track.setAttribute("aria-valuenow", String(p));
        });
        xhr.addEventListener("load", function () {
          form.dataset.uploading = "false";
          submitters.forEach(function (button) { button.disabled = false; });
          if (xhr.status >= 200 && xhr.status < 300) {
            var finalURL = new URL(xhr.responseURL || form.action, window.location.href);
            var actionURL = new URL(form.action, window.location.href);
            if (finalURL.origin !== window.location.origin) {
              progress.box.classList.add("is-error");
              progress.label.textContent = "پاسخ نامعتبر از سرور";
              progress.message.textContent = "برای امنیت، انتقال به نشانی خارج از سایت انجام نشد.";
              return;
            }
            if (finalURL.pathname !== actionURL.pathname || finalURL.search !== actionURL.search) {
              progress.label.textContent = requestTotal ? "ارسال‌شده: " + formatBytes(requestTotal) + " · باقی‌مانده: ۰ بایت · کل: " + formatBytes(requestTotal) : "بارگذاری کامل شد؛ در حال نمایش نتیجه…";
              progress.percent.textContent = faPercent(100);
              progress.fill.style.width = "100%";
              progress.track.setAttribute("aria-valuenow", "100");
              progress.box.classList.add("is-done");
              window.location.assign(finalURL.href);
              return;
            }
            if ((xhr.getResponseHeader("content-type") || "").indexOf("text/html") >= 0) {
              document.open();
              document.write(xhr.responseText);
              document.close();
              return;
            }
            progress.label.textContent = requestTotal ? "ارسال‌شده: " + formatBytes(requestTotal) + " · باقی‌مانده: ۰ بایت · کل: " + formatBytes(requestTotal) : "بارگذاری کامل شد.";
            progress.percent.textContent = faPercent(100);
            progress.fill.style.width = "100%";
            progress.track.setAttribute("aria-valuenow", "100");
            progress.box.classList.add("is-done");
          } else {
            progress.box.classList.add("is-error");
            progress.label.textContent = "بارگذاری انجام نشد";
            progress.message.textContent = responseMessage(xhr);
          }
        });
        xhr.addEventListener("error", function () {
          form.dataset.uploading = "false";
          submitters.forEach(function (button) { button.disabled = false; });
          progress.box.classList.add("is-error");
          progress.label.textContent = "ارتباط قطع شد";
          progress.message.textContent = "صفحه و اطلاعات فرم باقی مانده‌اند؛ اتصال را بررسی کنید و دوباره تلاش کنید.";
        });
        xhr.addEventListener("abort", function () {
          form.dataset.uploading = "false";
          submitters.forEach(function (button) { button.disabled = false; });
          progress.box.classList.add("is-error");
          progress.label.textContent = "بارگذاری متوقف شد";
          progress.message.textContent = "می‌توانید دوباره تلاش کنید.";
        });
        xhr.send(new FormData(form));
      } catch (err) {
        form.dataset.uploading = "false";
        submitters.forEach(function (button) { button.disabled = false; });
        progress.box.classList.add("is-error");
        progress.label.textContent = "فایل آمادهٔ ارسال نشد";
        progress.message.textContent = err && err.message ? err.message : "فشرده‌سازی تصویر ناموفق بود.";
      }
    });
    });
  }
  // Allows progressively loaded participant pages to initialize new forms
  // without registering duplicate submit handlers on existing forms.
  window.OmegaPrepareQuestionImage = function (file) {
    return safeCompress(file, LIMITS.question_image);
  };
  window.OmegaMountUploads = mountUploads;
  mountUploads(document);
})();
