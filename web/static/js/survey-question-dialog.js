/* The ordinary question page remains the fallback when this enhancement fails. */
(function () {
  'use strict';
  var dialog = document.getElementById('survey-question-dialog');
  if (!dialog || !dialog.showModal || !window.fetch) return;
  var content = document.getElementById('survey-question-content');
  var error = document.getElementById('survey-question-error');
  var status = document.getElementById('survey-question-status');
  var listStatus = document.getElementById('survey-question-list-status');
  var form, opener, dirty = false, busy = false, loading = false, uncertain = false;
  error.tabIndex = -1;
  function showError(message) { error.textContent = message; error.hidden = !message; if (message) error.focus(); }
  function syncType() { var type = form.querySelector('#survey-question-type').value; form.querySelector('#survey-options-field').hidden = type === 'short_text' || type === 'long_text'; }
  function reset() { var type = form.querySelector('#survey-question-type').value; form.reset(); form.querySelector('#survey-question-type').value = type; syncType(); dirty = false; }
  function close() {
    if (busy || loading) return;
    if (dirty && !window.confirm('تغییرات ذخیره نشده‌اند. از افزودن سؤال خارج می‌شوید؟')) return;
    if (dirty && form) reset();
    dialog.close();
    var next = opener && opener.isConnected ? opener : document.querySelector('[data-survey-question-open]');
    if (next) next.focus();
  }
  dialog.querySelector('[data-survey-question-close]').addEventListener('click',close);
  dialog.addEventListener('cancel',function(e){e.preventDefault();close();});
  async function refresh() {
    var response = await fetch(location.href,{credentials:'same-origin',cache:'no-store'});
    if (!response.ok || response.redirected) throw Error('refresh');
    var page = new DOMParser().parseFromString(await response.text(),'text/html');
    var next = page.querySelector('#survey-questions'), old = document.querySelector('#survey-questions');
    if (!next || !old) throw Error('refresh'); old.replaceWith(document.importNode(next,true));
  }
  async function submit(event) {
    event.preventDefault(); if (busy || uncertain) return;
    var again=event.submitter && event.submitter.value==='again', buttons=form.querySelectorAll('button[type=submit]');
    busy=true; buttons.forEach(function(b){b.disabled=true;});showError('');status.textContent='در حال ذخیره…';
    try {
      var response=await fetch(form.action,{method:'POST',body:new FormData(form),credentials:'same-origin',headers:{'X-Survey-Dialog':'1'}});
      if (response.redirected || !(response.headers.get('content-type')||'').includes('application/json')) {uncertain=true;showError('نتیجه ذخیره مشخص نیست؛ پیش از تلاش مجدد فهرست سؤال‌ها را بررسی کنید.');return;}
      var result=await response.json();
      if (!response.ok) {showError(result.error || 'ذخیره انجام نشد.');return;}
      if (!result.created) {uncertain=true;showError('نتیجه ذخیره مشخص نیست؛ فهرست سؤال‌ها را بررسی کنید.');return;}
      reset();
      try {await refresh(); listStatus.textContent='سؤال ذخیره شد.';} catch (_) {listStatus.textContent='سؤال ذخیره شد؛ برای دیدن فهرست صفحه را بازخوانی کنید.';}
      status.textContent='سؤال ذخیره شد.';
      if (again) form.querySelector('#survey-question-body').focus();
      else {dialog.close(); var next=document.querySelector('[data-survey-question-open]');if(next)next.focus();}
    } catch (_) {uncertain=true;showError('ارتباط قطع شد و نتیجه ذخیره مشخص نیست؛ پیش از تلاش مجدد فهرست را بررسی کنید.');}
    finally {busy=false;buttons.forEach(function(b){b.disabled=uncertain;});if(uncertain)status.textContent='برای جلوگیری از ثبت تکراری، ابتدا صفحه را بازخوانی کنید.';else if(!error.hidden)status.textContent='';}
  }
  async function open(link) {
    opener=link;showError('');status.textContent='';dialog.showModal();
    if (form) {form.querySelector('#survey-question-type').focus();return;}
    loading=true;status.textContent='در حال دریافت فرم…';
    try {
      var response=await fetch(link.href,{credentials:'same-origin',cache:'no-store'});
      if (!response.ok || response.redirected) throw Error('form');
      var page=new DOMParser().parseFromString(await response.text(),'text/html'), source=page.querySelector('#survey-question-form');
      if(!source)throw Error('form');
      form=document.importNode(source,true);content.replaceChildren(form);
      var back=form.querySelector('.p-actions a');if(back)back.remove();
      var again=document.createElement('button');again.type='submit';again.value='again';again.className='p-btn';again.textContent='ذخیره و افزودن سؤال بعدی';form.querySelector('.p-actions').appendChild(again);
      form.querySelector('#survey-question-type').addEventListener('change',syncType);syncType();
      form.addEventListener('input',function(){dirty=true;});form.addEventListener('change',function(){dirty=true;});form.addEventListener('submit',submit);
      status.textContent='';form.querySelector('#survey-question-type').focus();
    } catch (_) {
      showError('دریافت فرم ناموفق بود؛ می‌توانید از صفحه جداگانه استفاده کنید.');
      var fallback=document.createElement('a');fallback.href=link.href;fallback.className='p-btn';fallback.textContent='بازکردن صفحه افزودن سؤال';content.replaceChildren(fallback);
    } finally {loading=false;}
  }
  document.addEventListener('click',function(e){var link=e.target.closest && e.target.closest('[data-survey-question-open]');if(!link||e.defaultPrevented||e.button!==0||e.ctrlKey||e.metaKey||e.shiftKey||e.altKey)return;e.preventDefault();if(!dialog.open)open(link);});
})();
