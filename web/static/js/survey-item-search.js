/* Optional enhancement: the ordinary list and GET form work without JavaScript. */
(function () {
  'use strict';
  var search = document.getElementById('survey-item-search');
  var controls = document.getElementById('survey-item-search-controls');
  var list = document.getElementById('survey-item-list');
  var status = document.getElementById('survey-item-search-status');
  if (!search || !controls || !list || !status) return;
  controls.hidden = false;
  search.addEventListener('input', function () {
    var term = search.value.trim().toLocaleLowerCase();
    var visible = 0;
    list.querySelectorAll('[data-survey-item]').forEach(function (label) {
      var match = label.textContent.toLocaleLowerCase().includes(term);
      label.hidden = !match;
      if (match) visible++;
    });
    status.textContent = visible + ' مورد نمایش داده می‌شود. موارد انتخاب‌شده حتی در صورت پنهان شدن باقی می‌مانند.';
  });
})();
