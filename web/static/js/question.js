/* Interactions for creating questions. Kept external to comply with the site's strict CSP. */
(function () {
  "use strict";
  function initQuestion(form) {
  if (!form || form.dataset.questionReady) return;
  form.dataset.questionReady = "true";
  var typeSel = document.getElementById("type");
  var block = document.getElementById("options-block");
  var list = document.getElementById("options");
  var correctHint = document.getElementById("correct-hint");
  var file = document.getElementById("question_image");
  var dropzone = document.getElementById("image-dropzone");
  var changeImage = document.getElementById("change-image");
  var preview = document.getElementById("image-preview");
  var previewImg = document.getElementById("image-preview-img");
  var objectURL = "";
  var imageNote = document.getElementById("image-upload-note");
  var imageAccess = document.getElementById("image-accessibility");
  function syncImageAccess() {
    // Leave a previously submitted value/error visible after server validation.
    if (imageAccess) imageAccess.hidden = !(file.files && file.files.length) &&
      !imageAccess.querySelector('[aria-invalid="true"]') &&
      !imageAccess.querySelector('input[name="image_kind"]:checked');
  }
  syncImageAccess();

  function syncType() {
    var descriptive = typeSel.value === "descriptive";
    var multi = typeSel.value === "multi_choice";
    block.style.display = descriptive ? "none" : "";
    var correctInputs = block.querySelectorAll('input[name="opt_correct"]');
    var hasRadioSelection = false;
    correctInputs.forEach(function (input) {
      input.disabled = descriptive;
      input.type = multi ? "checkbox" : "radio";
      if (!multi && input.checked) {
        if (hasRadioSelection) input.checked = false;
        else hasRadioSelection = true;
      }
    });
    block.querySelectorAll('input[name="opt_text"]').forEach(function (input) {
      input.disabled = descriptive;
    });
    correctHint.textContent = multi
      ? "یک یا چند پاسخ درست را انتخاب کنید."
      : "برای این نوع سؤال فقط یک پاسخ درست انتخاب کنید.";
    document.getElementById("add-opt").disabled = descriptive;
  }

  typeSel.addEventListener("change", syncType);
  syncType();

  previewImg.addEventListener("error", function () {
    if (!previewImg.getAttribute("src")) return;
    file.value = "";
    preview.hidden = true;
    previewImg.removeAttribute("src");
    if (objectURL) { URL.revokeObjectURL(objectURL); objectURL = ""; }
    if (imageNote) imageNote.textContent = "تصویر انتخاب‌شده قابل نمایش نیست؛ لطفاً یک فایل معتبر PNG یا JPEG انتخاب کنید.";
    if (dropzone) dropzone.classList.remove("has-image");
    syncImageAccess();
  });

  function isAllowedImage(f) {
    if (!f) return false;
    if (/^image\/(png|jpeg|jpg)$/i.test(f.type || "")) return true;
    return /\.(png|jpe?g)$/i.test(f.name || "");
  }

  file.addEventListener("change", function () {
    if (objectURL) { URL.revokeObjectURL(objectURL); objectURL = ""; }
    var selectedFile = file.files && file.files[0];
    if (imageNote) imageNote.textContent = "";
    if (dropzone) dropzone.classList.remove("has-image");
    if (!selectedFile) {
      preview.hidden = true;
      previewImg.removeAttribute("src");
      syncImageAccess();
      return;
    }
    if (!isAllowedImage(selectedFile) || selectedFile.size > 40 * 1024 * 1024) {
      file.value = "";
      preview.hidden = true;
      previewImg.removeAttribute("src");
      if (imageNote) imageNote.textContent = "تصویر باید PNG یا JPEG باشد و حجم اولیهٔ آن کمتر از ۴۰ مگابایت باشد.";
      syncImageAccess();
      return;
    }
    if (selectedFile.size > 10 * 1024 * 1024 && imageNote) {
      imageNote.textContent = "این تصویر پیش از ارسال به‌صورت امن بهینه می‌شود؛ خوانایی متن را بیش از حد کاهش نمی‌دهیم.";
    }
    objectURL = URL.createObjectURL(selectedFile);
    previewImg.src = objectURL;
    preview.hidden = false;
    if (dropzone) dropzone.classList.add("has-image");
    syncImageAccess();
  });

  document.getElementById("remove-image").addEventListener("click", function () {
    file.value = "";
    preview.hidden = true;
    previewImg.removeAttribute("src");
    if (objectURL) { URL.revokeObjectURL(objectURL); objectURL = ""; }
    if (imageNote) imageNote.textContent = "";
    if (dropzone) dropzone.classList.remove("has-image");
    syncImageAccess();
    file.focus();
    file.dispatchEvent(new Event("change", { bubbles: true }));
  });

  if (changeImage) changeImage.addEventListener("click", function () { file.click(); });

  function assignFile(selected) {
    if (!isAllowedImage(selected) || selected.size > 40 * 1024 * 1024) {
      if (imageNote) imageNote.textContent = "تصویر باید PNG یا JPEG باشد و حجم اولیهٔ آن کمتر از ۴۰ مگابایت باشد.";
      return false;
    }
    try {
      if (typeof DataTransfer !== "function") throw new Error("unsupported");
      var transfer = new DataTransfer();
      var named = selected.name ? selected : new File([selected], selected.type === "image/png" ? "screenshot.png" : "screenshot.jpg", {type: selected.type});
      transfer.items.add(named);
      file.files = transfer.files;
      if (!file.files || !file.files.length) throw new Error("assignment failed");
      file.dispatchEvent(new Event("change", { bubbles: true }));
      return true;
    } catch (_) {
      if (imageNote) imageNote.textContent = "این مرورگر امکان جای‌گذاری تصویر را ندارد؛ لطفاً فایل را انتخاب کنید.";
      return false;
    }
  }
  if (dropzone) {
    ["dragenter", "dragover"].forEach(function (name) { dropzone.addEventListener(name, function (e) { e.preventDefault(); dropzone.classList.add("is-dragover"); }); });
    ["dragleave", "dragend"].forEach(function (name) { dropzone.addEventListener(name, function () { dropzone.classList.remove("is-dragover"); }); });
    dropzone.addEventListener("drop", function (e) {
      e.preventDefault(); dropzone.classList.remove("is-dragover");
      if (e.dataTransfer && e.dataTransfer.files && e.dataTransfer.files.length) assignFile(e.dataTransfer.files[0]);
    });
  }
  form.addEventListener("paste", function (e) {
    var data = e.clipboardData;
    if (!data) return;
    var image = null;
    if (data.items) for (var i = 0; i < data.items.length; i++) {
      if (data.items[i].kind === "file" && /^image\//i.test(data.items[i].type || "")) { image = data.items[i].getAsFile(); break; }
    }
    if (!image && data.files) for (var j = 0; j < data.files.length; j++) {
      if (/^image\//i.test(data.files[j].type || "")) { image = data.files[j]; break; }
    }
    if (!image) return;
    e.preventDefault();
    if (assignFile(image) && imageNote) imageNote.textContent = "تصویر از کلیپ‌بورد جای‌گذاری شد.";
  });

  document.getElementById("add-opt").addEventListener("click", function () {
    var n = list.querySelectorAll(".p-question-option").length;
    if (n >= 6) { window.alert("حداکثر ۶ گزینه می‌توان افزود."); return; }
    var row = document.createElement("div");
    row.className = "p-question-option";
    var label = document.createElement("label");
    label.className = "p-correct-choice";
    var correct = document.createElement("input");
    correct.type = typeSel.value === "multi_choice" ? "checkbox" : "radio";
    correct.name = "opt_correct";
    correct.value = String(n);
    var caption = document.createElement("span");
    caption.textContent = "درست";
    label.appendChild(correct);
    label.appendChild(caption);
    var text = document.createElement("input");
    text.className = "p-input";
    text.name = "opt_text";
    text.placeholder = "گزینه " + (n + 1);
    text.setAttribute("aria-label", "متن گزینه " + (n + 1));
    row.appendChild(label);
    row.appendChild(text);
    list.appendChild(row);
  });

  function clearClientErrors() {
    form.querySelectorAll('[data-client-error]').forEach(function (el) { el.remove(); });
    form.querySelectorAll('[data-client-invalid]').forEach(function (el) {
      el.removeAttribute('aria-invalid');
      if (el.dataset.clientDescribedby) el.setAttribute('aria-describedby', el.dataset.clientDescribedby);
      else el.removeAttribute('aria-describedby');
      delete el.dataset.clientDescribedby;
      delete el.dataset.clientInvalid;
    });
  }
  form.addEventListener('reset', clearClientErrors);
  function clientError(target, text) {
    var note = document.createElement('p');
    note.className = 'p-field-err'; note.id = 'question-client-error';
    note.dataset.clientError = 'true'; note.setAttribute('role', 'alert'); note.textContent = text;
    target.insertAdjacentElement('afterend', note);
    target.dataset.clientDescribedby = target.getAttribute('aria-describedby') || '';
    target.dataset.clientInvalid = 'true';
    target.setAttribute('aria-invalid', 'true');
    target.setAttribute('aria-describedby', (target.dataset.clientDescribedby + ' ' + note.id).trim());
    target.focus();
  }
  form.addEventListener("submit", function (event) {
    clearClientErrors();
    var hasImage = file.files && file.files.length > 0;
    if (!document.getElementById("body").value.trim() && !hasImage) {
      event.preventDefault();
      clientError(document.getElementById("body"), "متن سؤال را بنویسید یا یک تصویر انتخاب کنید.");
      return;
    }
    if (typeSel.value === "descriptive") return;
    var filled = 0;
    var correctCount = 0;
    list.querySelectorAll(".p-question-option").forEach(function (row) {
      var text = row.querySelector('input[name="opt_text"]');
      var answer = row.querySelector('input[name="opt_correct"]');
      if (text.value.trim()) {
        filled++;
        if (answer.checked) correctCount++;
      }
    });
    if (filled < 2) {
      event.preventDefault();
      clientError(list.querySelector('input[name="opt_text"]'), "حداقل دو گزینهٔ پرشده لازم است.");
      return;
    }
    if (correctCount < 1) {
      event.preventDefault();
      clientError(list.querySelector('input[name="opt_correct"]'), "حداقل یک گزینه را به‌عنوان پاسخ درست علامت بزنید.");
      return;
    }
    if (typeSel.value === "single_choice" && correctCount > 1) {
      event.preventDefault();
      clientError(list.querySelector('input[name="opt_correct"]'), "در سؤال تک‌گزینه‌ای فقط یک پاسخ درست می‌توانید انتخاب کنید.");
    }
  });
  }
  window.OmegaInitQuestion = initQuestion;
  initQuestion(document.getElementById("qform"));
})();
