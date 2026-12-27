/* Progressive enhancement of the existing question form. */
(function () {
  "use strict";
  var dialog = document.getElementById("question-dialog");
  if (!dialog || typeof dialog.showModal !== "function" || !window.fetch || !window.OmegaInitQuestion) return;
  var content = document.getElementById("question-dialog-content");
  var error = document.getElementById("question-dialog-error");
  var status = document.getElementById("question-dialog-status");
  var listStatus = document.getElementById("question-list-status");
  var form = null, opener = null, dirty = false, busy = false, uncertain = false, loading = false;
  var toastTimer = null;
  function message(text) { error.textContent = text; error.hidden = !text; }
  function showToast(text) {
    if (toastTimer) clearTimeout(toastTimer);
    status.textContent = text || "";
    status.classList.toggle("is-toast", !!text);
    if (text) toastTimer = setTimeout(function () {
      status.textContent = "";
      status.classList.remove("is-toast");
      toastTimer = null;
    }, 2600);
  }
  function close() {
    if (busy || loading) return;
    if (dirty && !window.confirm("تغییرات ذخیره نشده‌اند. از افزودن سؤال خارج می‌شوید؟")) return;
    if (dirty && form) resetForm();
    dialog.close();
    if (opener && opener.isConnected) opener.focus();
    else { var btn = document.querySelector('[data-question-open]'); if (btn) btn.focus(); }
  }
  dialog.querySelector('[data-question-close]').addEventListener('click', close);
  dialog.addEventListener('cancel', function (event) { event.preventDefault(); close(); });
  async function refreshList() {
    var response = await fetch(location.href, {credentials:'same-origin', cache:'no-store'});
    if (!response.ok || response.redirected) throw new Error('list');
    var html = new DOMParser().parseFromString(await response.text(), 'text/html');
    var next = html.querySelector('#questions'), current = document.querySelector('#questions');
    if (!next || !current) throw new Error('list');
    current.replaceWith(document.importNode(next, true));
  }
  function resetForm() {
    var selectedType = form.querySelector('#type').value;
    var selectedScore = form.querySelector('#score').value;
    form.reset();
    form.querySelector('#type').value = selectedType;
    form.querySelector('#score').value = selectedScore;
    var rows = form.querySelectorAll('.p-question-option');
    for (var i = 4; i < rows.length; i++) rows[i].remove();
    form.querySelector('#type').dispatchEvent(new Event('change', {bubbles:true}));
    form.querySelector('#question_image').dispatchEvent(new Event('change', {bubbles:true}));
    dirty = false;
    clearErrors();
  }
  function clearErrors() {
    form.querySelectorAll('[data-dialog-error]').forEach(function (el) { el.remove(); });
    form.querySelectorAll('[data-dialog-invalid]').forEach(function (el) {
      el.removeAttribute('aria-invalid'); if (el.dataset.dialogDescribedby) el.setAttribute('aria-describedby', el.dataset.dialogDescribedby); else el.removeAttribute('aria-describedby'); delete el.dataset.dialogDescribedby; el.removeAttribute('data-dialog-invalid');
    });
  }
  function showErrors(data) {
    clearErrors();
    message(data.message || 'ذخیره سؤال انجام نشد. اطلاعات را بررسی کنید.');
    (data.errors || []).forEach(function (entry) {
      var targets = {body:'#body', score:'#score', options:'#options-block', image:'#question_image', image_description:'#image_description', form:null};
      var target = targets[entry.Field] && form.querySelector(targets[entry.Field]);
      if (!target) return;
      var text = document.createElement('p'); text.className = 'p-field-err';
      text.id = 'dialog-error-' + entry.Field; text.dataset.dialogError = 'true'; text.textContent = entry.Msg;
      if (entry.Field === 'options') target.prepend(text); else target.insertAdjacentElement('afterend', text);
      if (target.matches('input,textarea,select')) {
        target.dataset.dialogDescribedby = target.getAttribute('aria-describedby') || ''; target.setAttribute('aria-invalid','true'); target.setAttribute('aria-describedby', (target.dataset.dialogDescribedby + ' ' + text.id).trim()); target.dataset.dialogInvalid = 'true';
      }
    });
    error.focus();
  }
  async function submit(event) {
    if (event.defaultPrevented) return;
    event.preventDefault();
    if (busy || uncertain) return;
    var again = event.submitter && event.submitter.value === 'again';
    busy = true; message(''); showToast(''); status.textContent = 'در حال آماده‌سازی و ذخیره سؤال…';
    var buttons = form.querySelectorAll('[type="submit"]');
    buttons.forEach(function (b) { b.disabled = true; });
    var sent = false;
    try {
      var data = new FormData(form), file = form.querySelector('#question_image').files[0];
      if (file && window.OmegaPrepareQuestionImage) {
        var prepared = await window.OmegaPrepareQuestionImage(file);
        data.set('question_image', prepared, prepared.name || file.name);
      }
      var reqHeaders = {'X-Question-Dialog':'1'};
      var csrfInput = form.querySelector('input[name="_csrf"]');
      if (csrfInput && csrfInput.value) reqHeaders['X-CSRF-Token'] = csrfInput.value;
      sent = true;
      var response = await fetch(form.action, {method:'POST', body:data, credentials:'same-origin', headers:reqHeaders});
      var kind = response.headers.get('content-type') || '';
      if (!kind.includes('application/json') || response.redirected) {
        uncertain = true;
        message('نتیجه ذخیره مشخص نیست. پیش از تلاش مجدد، فهرست سؤال‌ها را بررسی کنید.'); return;
      }
      var result = await response.json();
      if (!response.ok) { showErrors(result); return; }
      if (!result.created) { uncertain = true; message('نتیجه ذخیره مشخص نیست؛ فهرست سؤال‌ها را بررسی کنید.'); return; }
      resetForm();
      try { await refreshList(); listStatus.textContent = 'سؤال ذخیره شد و به فهرست اضافه شد.'; }
      catch (_) { listStatus.textContent = 'سؤال ذخیره شد؛ برای دیدن فهرست تازه صفحه را بازخوانی کنید.'; }
      if (again) { showToast('سؤال ذخیره شد.'); form.querySelector('#body').focus(); }
      else { status.textContent = ''; dialog.close(); var button = document.querySelector('[data-question-open]'); if (button) button.focus(); }
    } catch (err) {
      if (sent) { uncertain = true; message('ارتباط قطع شد و نتیجه ذخیره مشخص نیست. پیش از تلاش مجدد فهرست سؤال‌ها را بررسی کنید.'); }
      else message((err && err.message) ? err.message : 'آماده‌سازی تصویر ناموفق بود؛ فایل را بررسی کنید.');
    } finally {
      busy = false;
      buttons.forEach(function (b) { b.disabled = uncertain; });
      if (uncertain) status.textContent = 'برای جلوگیری از ثبت تکراری، ابتدا صفحه را بازخوانی و فهرست را بررسی کنید.';
      else if (!error.hidden) status.textContent = '';
    }
  }
  async function open(link) {
    opener = link; message(''); showToast('');
    dialog.showModal();
    if (form) { form.querySelector('#type').focus(); return; }
    loading = true; status.textContent = 'در حال دریافت فرم…';
    try {
      var response = await fetch(link.href, {credentials:'same-origin', cache:'no-store'});
      if (!response.ok || response.redirected) throw new Error('form');
      var parsed = new DOMParser().parseFromString(await response.text(), 'text/html');
      var source = parsed.querySelector('#qform');
      if (!source) throw new Error('form');
      form = document.importNode(source, true); content.replaceChildren(form);
      var back = form.querySelector('a[href]'); if (back) back.remove();
      var again = document.createElement('button'); again.type = 'submit'; again.value = 'again';
      again.className = 'p-btn'; again.textContent = 'ذخیره و افزودن سؤال بعدی';
      form.querySelector('.p-actions').appendChild(again);
      var cancel = document.createElement('button'); cancel.type = 'button'; cancel.className = 'p-btn ghost'; cancel.textContent = 'انصراف'; cancel.addEventListener('click', close);
      form.querySelector('.p-actions').appendChild(cancel);
      window.OmegaInitQuestion(form);
      form.addEventListener('input', function () { dirty = true; });
      form.addEventListener('change', function () { dirty = true; });
      form.addEventListener('submit', submit);
      status.textContent = ''; form.querySelector('#type').focus();
    } catch (_) {
      message('دریافت فرم ناموفق بود. می‌توانید از صفحهٔ جداگانه استفاده کنید.');
      var fallback = document.createElement('a'); fallback.href = link.href; fallback.className = 'p-btn'; fallback.textContent = 'بازکردن صفحه افزودن سؤال';
      content.replaceChildren(fallback);
    } finally { loading = false; }
  }
  error.tabIndex = -1;
  document.addEventListener('click', function (event) {
    var link = event.target.closest && event.target.closest('[data-question-open]');
    if (!link || event.defaultPrevented || event.button !== 0 || event.ctrlKey || event.metaKey || event.shiftKey || event.altKey) return;
    event.preventDefault(); if (!dialog.open) open(link);
  });
})();
