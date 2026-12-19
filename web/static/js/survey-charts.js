/* The server-rendered charts and tables remain useful without this enhancement. */
(function () {
  'use strict';
  var form = document.getElementById('survey-comparison-form');
  if (form) form.addEventListener('submit', function (event) {
    var count = form.querySelectorAll('input[name="compare_item"]:checked').length;
    var message = form.querySelector('#survey-comparison-error');
    if (count < 1 || count > 10) {
      event.preventDefault();
      message.textContent = 'برای مقایسه بین ۱ تا ۱۰ مورد انتخاب کنید.';
      var details = form.querySelector('details');
      if (details) details.open = true;
      message.tabIndex = -1; message.focus();
    } else message.textContent = '';
  });
  if (!window.URL || !URL.createObjectURL || !HTMLCanvasElement.prototype.toBlob) return;

  // Wrap long labels rather than silently clipping them in exported images.
  function wrap(ctx, text, maxWidth) {
    var result = [], line = '';
    function flush() { result.push(line || ' '); line = ''; }
    Array.from(String(text || '')).forEach(function (character) {
      if (character === '\n') { flush(); return; }
      if (line && ctx.measureText(line + character).width > maxWidth) flush();
      line += character;
    });
    if (line || !result.length) flush();
    return result;
  }
  function getText(root, selector) {
    var node = root.querySelector(selector);
    return node ? node.textContent.trim() : '';
  }
  async function exportChart(chart, button) {
    var status = chart.querySelector('[data-chart-status]');
    var context = chart.closest('[data-chart-context]');
    button.disabled = true; status.textContent = 'در حال ساخت تصویر…';
    try {
      if (document.fonts && document.fonts.ready) await document.fonts.ready;
      var canvas = document.createElement('canvas');
      var ctx = canvas.getContext('2d');
      if (!ctx) throw new Error('canvas unavailable');
      var width = 1200, pad = 55, contentWidth = width - 2 * pad;
      ctx.font = '22px Estedad, Tahoma, sans-serif';
      var heading = [
        'نظرسنجی: ' + (context ? context.getAttribute('data-survey-title') : ''),
        'بخش: ' + (context ? context.getAttribute('data-chart-scope') : ''),
        'فیلتر: ' + (context ? context.getAttribute('data-chart-filter') : ''),
        'نمودار: ' + getText(chart, '[data-chart-title]'),
        getText(chart, '[data-chart-description]'),
        getText(chart, '[data-chart-detail]'),
        getText(chart, '[data-chart-warning]')
      ].filter(Boolean).map(function (s) { return wrap(ctx, s, contentWidth); });
      var rows = Array.from(chart.querySelectorAll('[data-chart-row]')).map(function (row) {
        var bar = row.querySelector('progress');
        return {label: wrap(ctx, getText(row, '[data-chart-label]'), contentWidth),
          value: wrap(ctx, getText(row, '[data-chart-value]'), contentWidth),
          percent: bar ? Math.max(0, Math.min(100, Number(row.getAttribute('data-chart-width')) || 0)) : null};
      });
      var height = 80;
      heading.forEach(function (lines) { height += lines.length * 34 + 8; });
      rows.forEach(function (row) { height += row.label.length * 34 + row.value.length * 34 + (row.percent === null ? 0 : 28) + 18; });
      height += 45;
      if (height > 16000) throw new Error('image too large');
      canvas.width = width; canvas.height = height;
      ctx.fillStyle = '#ffffff'; ctx.fillRect(0, 0, width, height);
      ctx.font = '22px Estedad, Tahoma, sans-serif'; ctx.direction = 'rtl'; ctx.textAlign = 'right'; ctx.textBaseline = 'top';
      var y = 38;
      function writeLines(lines, color) { ctx.fillStyle = color; lines.forEach(function (line) { ctx.fillText(line, width - pad, y); y += 34; }); }
      heading.forEach(function (lines, i) { writeLines(lines, i === 3 ? '#102f70' : '#152338'); y += 8; });
      y += 4;
      rows.forEach(function (row) {
        writeLines(row.label, '#152338');
        if (row.percent !== null) {
          ctx.fillStyle = '#e5eaf1'; ctx.fillRect(pad, y + 3, contentWidth, 18);
          ctx.fillStyle = '#2563eb'; ctx.fillRect(pad, y + 3, contentWidth * row.percent / 100, 18); y += 28;
        }
        writeLines(row.value, '#334155'); y += 18;
      });
      var blob = await new Promise(function (resolve) { canvas.toBlob(resolve, 'image/png'); });
      if (!blob) throw new Error('image unavailable');
      var url = URL.createObjectURL(blob), link = document.createElement('a');
      link.href = url; link.download = 'survey-chart.png'; document.body.appendChild(link); link.click(); link.remove();
      setTimeout(function () { URL.revokeObjectURL(url); }, 60000);
      status.textContent = 'تصویر آماده شد. در نگهداری آن به محرمانگی نتایج توجه کنید.';
    } catch (_) { status.textContent = 'ساخت تصویر ممکن نشد؛ جدول و نمودار همچنان در صفحه قابل مشاهده‌اند.'; }
    finally { button.disabled = false; }
  }
  document.querySelectorAll('[data-survey-chart]').forEach(function (chart) {
    var button = chart.querySelector('[data-chart-download]');
    if (!button) return;
    button.hidden = false;
    button.addEventListener('click', function () { exportChart(chart, button); });
  });
})();
