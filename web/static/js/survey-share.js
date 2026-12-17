(function () {
  'use strict';
  var button=document.getElementById('survey-copy'), input=document.getElementById('survey-link'), status=document.getElementById('survey-copy-status');
  if(!button||!input||!status)return;
  button.hidden=false;
  button.addEventListener('click',async function(){
    if(button.disabled)return;
    button.disabled=true;status.textContent='در حال کپی…';
    try { if(!navigator.clipboard || !navigator.clipboard.writeText)throw Error('clipboard'); await navigator.clipboard.writeText(input.value); status.textContent='لینک نظرسنجی کپی شد.'; }
    catch (_) {status.textContent='کپی خودکار ممکن نشد؛ لینک را انتخاب و دستی کپی کنید.';}
    finally {button.disabled=false;}
  });
})();
