/* Progressive enhancement: the form and native details work without JS. */
(function () {
  "use strict";
  var form = document.querySelector(".p-exam-form");
  if (!form) return;
  var access = form.elements.access_mode;
  var oneAttempt = form.elements.one_attempt_only;
  var back = form.elements.allow_back;
  var negative = form.elements.negative_ratio;
  var show = form.elements.show_result;
  var shuffle = form.elements.shuffle;
  var mode = form.elements.monitor_mode;
  var limit = form.elements.monitor_limit;
  var limitGroup = form.querySelector("[data-monitor-limit]");
  var review = form.querySelector("[data-exam-review]");
  var warning = form.querySelector("[data-review-warning]");
  if (!access || !oneAttempt || !back || !negative || !show || !shuffle || !mode || !limit || !limitGroup || !review || !warning) return;

  function persianDigits(value) {
    return String(value).replace(/[0-9]/g, function (n) { return "۰۱۲۳۴۵۶۷۸۹"[Number(n)]; });
  }
  function update() {
    // Keep a malformed limit visible and correctable even outside terminate mode.
    limitGroup.hidden = mode.value !== "terminate" && limit.validity.valid && limit.getAttribute("aria-invalid") !== "true";
    warning.hidden = mode.value !== "terminate";
    var accessText = (access.value === "password" ? "فهرست مجاز با رمز" : "ورود آزاد") +
      "؛ " + (oneAttempt.checked ? "یک‌بار شرکت" : "امکان شرکت مجدد");
    var negativeText = negative.options[negative.selectedIndex].textContent.trim();
    var questionsText = "بازگشت " + (back.value === "no" ? "غیرفعال" : "مجاز") +
      "؛ ترتیب تصادفی " + (shuffle.checked ? "فعال" : "غیرفعال") +
      "؛ نمایش فوری نتیجه " + (show.checked ? "فعال" : "غیرفعال") +
      "؛ نمره منفی: " + negativeText;
    var monitorText = mode.value === "off" ? "خاموش" : mode.value === "terminate"
      ? "قطع پس از بیش از " + persianDigits(limit.value === "" ? "۳" : limit.value) + " خروج" : "فقط ثبت تعداد";
    [["access", accessText], ["questions", questionsText], ["monitor", monitorText]].forEach(function (item) {
      form.querySelector('[data-summary="' + item[0] + '"]').textContent = item[1];
      form.querySelector('[data-review="' + item[0] + '"]').textContent = item[1];
    });
  }
  form.addEventListener("input", update);
  form.addEventListener("change", update);
  // Native validation can otherwise leave an invalid input inside closed details.
  form.addEventListener("invalid", function (event) {
    var element = event.target;
    if (element === limit) limitGroup.hidden = false;
    for (var parent = element.parentElement; parent && parent !== form; parent = parent.parentElement) {
      if (parent.tagName === "DETAILS") parent.open = true;
    }
  }, true);
  // Without JavaScript, server validation can report errors inside closed sections.
  // Enable native validation only once the invalid handler can open them.
  form.noValidate = false;
  update();
  review.hidden = false;
})();
