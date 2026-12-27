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
    syncImageAccess();
  });

  document.getElementById("remove-image").addEventListener("click", function () {
    file.value = "";
    preview.hidden = true;
    previewImg.removeAttribute("src");
    if (objectURL) { URL.revokeObjectURL(objectURL); objectURL = ""; }
    if (imageNote) imageNote.textContent = "";
    syncImageAccess();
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
