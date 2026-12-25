// Launcher behaviour: toasts, confirmations, small helpers and
// keyboard/gamepad spatial navigation. No inline scripts are used (CSP).
(function () {
  'use strict';
  var $ = function (s, r) { return (r || document).querySelector(s); };
  var $$ = function (s, r) { return Array.prototype.slice.call((r || document).querySelectorAll(s)); };

  // ---- toasts ----
  function toast(msg, isError) {
    var box = $('#toasts');
    if (!box) return;
    var t = document.createElement('div');
    t.className = 'toast' + (isError ? ' err' : '');
    t.textContent = msg;
    box.appendChild(t);
    setTimeout(function () { t.remove(); }, isError ? 8000 : 4500);
  }
  window.faToast = toast;
  $$('.toast[data-auto]').forEach(function (t) { setTimeout(function () { t.remove(); }, t.classList.contains('err') ? 9000 : 5000); });
  document.body.addEventListener('fa-toast', function (e) { toast(e.detail && e.detail.value || String(e.detail), true); });
  document.body.addEventListener('htmx:responseError', function (e) {
    if (!e.detail.xhr.getResponseHeader('HX-Trigger')) toast('Request failed (' + e.detail.xhr.status + ').', true);
  });
  document.body.addEventListener('htmx:afterRequest', function (e) {
    if (e.detail.successful && e.detail.elt && e.detail.elt.hasAttribute('data-reload')) location.reload();
  });

  // ---- declarative helpers ----
  document.addEventListener('submit', function (e) {
    var f = e.target;
    var q = f.getAttribute('data-confirm');
    if (q && !window.confirm(q)) { e.preventDefault(); return; }
    var busy = f.getAttribute('data-busy');
    if (busy) {
      var b = f.querySelector('button[type=submit]');
      if (b) { b.disabled = true; b.textContent = busy; }
    }
  });
  document.addEventListener('change', function (e) {
    if (e.target.hasAttribute && e.target.hasAttribute('data-autosubmit')) e.target.form.submit();
  });
  document.addEventListener('click', function (e) {
    var c = e.target.closest('[data-copy],[data-copy-text]');
    if (c) {
      var text = c.getAttribute('data-copy-text') || ($(c.getAttribute('data-copy')) || {}).textContent || '';
      copyText(text.trim()).then(function () { toast('Copied.'); }, function () { toast('Copy failed. Select the text and copy it manually.', true); });
    }
    // Close open card menus when clicking elsewhere.
    $$('details.menu[open]').forEach(function (d) { if (!d.contains(e.target)) d.open = false; });
    var r = e.target.closest('[data-restore]');
    if (r) {
      var dlg = $('#restore-dialog');
      $('#restore-name').textContent = r.getAttribute('data-restore');
      $('#restore-form').action = '/settings/backup/' + encodeURIComponent(r.getAttribute('data-restore')) + '/restore';
      $('#restore-confirm').value = '';
      dlg.showModal();
    }
    if (e.target.closest('[data-close]')) e.target.closest('dialog').close();
  });
  // Labels styled as buttons open their file input from the keyboard too.
  document.addEventListener('keydown', function (e) {
    if ((e.key === 'Enter' || e.key === ' ') && e.target.matches && e.target.matches('label[role=button]')) { e.preventDefault(); e.target.click(); }
  });

  function copyText(text) {
    if (navigator.clipboard && window.isSecureContext) return navigator.clipboard.writeText(text);
    return new Promise(function (ok, fail) {
      var ta = document.createElement('textarea');
      ta.value = text; ta.style.position = 'fixed'; ta.style.opacity = '0';
      document.body.appendChild(ta); ta.select();
      try { document.execCommand('copy') ? ok() : fail(); } catch (err) { fail(err); }
      ta.remove();
    });
  }
  window.faCopy = copyText;

  // ---- backup upload ----
  var bfile = $('[data-backup-upload]');
  if (bfile) bfile.addEventListener('change', function () {
    if (!bfile.files[0]) return;
    var status = $('#b-status');
    var fd = new FormData(); fd.append('file', bfile.files[0]);
    status.textContent = 'Uploading…';
    fetch('/api/backup/upload', { method: 'POST', body: fd, headers: { 'X-CSRF-Token': $('meta[name=csrf]').content, Accept: 'application/json' } })
      .then(function (r) { return r.json().then(function (j) { if (!r.ok) throw new Error(j.error || 'Upload failed'); return j; }); })
      .then(function () { location.reload(); })
      .catch(function (err) { status.textContent = ''; toast(err.message, true); });
  });

  // ---- spatial navigation (arrow keys and gamepad) ----
  if (!document.body.hasAttribute('data-gamepad-nav')) return;
  var FOCUSABLE = 'a[href], button:not([disabled]), input:not([disabled]):not([type=hidden]):not(.sr), select:not([disabled]), textarea:not([disabled]), summary, label[role=button]';

  function visible(el) {
    if (el.closest('[hidden]') || el.closest('details:not([open]) > :not(summary)')) return false;
    var r = el.getBoundingClientRect();
    return r.width > 0 && r.height > 0;
  }
  function candidates() {
    var scope = $('dialog[open]') || document;
    return $$(FOCUSABLE, scope).filter(visible);
  }
  function move(dir) {
    var cur = document.activeElement;
    var list = candidates();
    if (!cur || cur === document.body || list.indexOf(cur) < 0) {
      var first = $('.content [autofocus]') || $('.content .card a') || $('.content a.btn, .content button') || list[0];
      if (first) first.focus();
      return;
    }
    var a = cur.getBoundingClientRect();
    var ax = a.left + a.width / 2, ay = a.top + a.height / 2;
    var best = null, bestScore = Infinity;
    list.forEach(function (el) {
      if (el === cur) return;
      var b = el.getBoundingClientRect();
      var dx = (b.left + b.width / 2) - ax, dy = (b.top + b.height / 2) - ay;
      var along, across;
      if (dir === 'left') { along = -dx; across = Math.abs(dy); if (b.right > a.left + 4) return; }
      else if (dir === 'right') { along = dx; across = Math.abs(dy); if (b.left < a.right - 4) return; }
      else if (dir === 'up') { along = -dy; across = Math.abs(dx); if (b.bottom > a.top + 4) return; }
      else { along = dy; across = Math.abs(dx); if (b.top < a.bottom - 4) return; }
      if (along <= 0) return;
      // Elements that overlap on the cross axis are strongly preferred.
      var overlap = (dir === 'left' || dir === 'right')
        ? Math.min(a.bottom, b.bottom) - Math.max(a.top, b.top)
        : Math.min(a.right, b.right) - Math.max(a.left, b.left);
      var score = along + across * (overlap > 0 ? 0.3 : 2.5);
      if (score < bestScore) { bestScore = score; best = el; }
    });
    if (best) { best.focus(); best.scrollIntoView({ block: 'nearest', inline: 'nearest' }); }
  }
  function isTyping(el) {
    if (!el) return false;
    if (el.tagName === 'TEXTAREA' || el.tagName === 'SELECT') return true;
    return el.tagName === 'INPUT' && !/^(checkbox|radio|button|submit|file|range)$/.test(el.type);
  }
  document.addEventListener('keydown', function (e) {
    if (e.altKey || e.ctrlKey || e.metaKey || e.shiftKey) return;
    var map = { ArrowLeft: 'left', ArrowRight: 'right', ArrowUp: 'up', ArrowDown: 'down' };
    if (map[e.key] && !isTyping(e.target) && !(e.target.type === 'range')) { e.preventDefault(); move(map[e.key]); }
    if (e.key === '/' && !isTyping(e.target) && $('#q')) { e.preventDefault(); $('#q').focus(); }
  });

  var held = {}, chip = $('#pad-chip');
  function repeat(key, down, fn) {
    var now = performance.now(), h = held[key];
    if (!down) { held[key] = null; return; }
    if (!h) { held[key] = { next: now + 380 }; fn(); }
    else if (now >= h.next) { h.next = now + 130; fn(); }
  }
  function back() {
    var dlg = $('dialog[open]'), menu = $('details.menu[open]');
    if (dlg) dlg.close(); else if (menu) menu.open = false; else if (location.pathname !== '/') history.back();
  }
  var lastChip = 0;
  function tick(t) {
    requestAnimationFrame(tick);
    if (!window.FAPad) return;
    if (t - lastChip > 1000) { lastChip = t; FAPad.updateChip(chip); }
    var pad = FAPad.pads()[0];
    if (!pad || document.hidden) return;
    var a = FAPad.read(pad, null);
    repeat('l', a.MOVE_X < -0.5, function () { move('left'); });
    repeat('r', a.MOVE_X > 0.5, function () { move('right'); });
    repeat('u', a.MOVE_Y < -0.5, function () { move('up'); });
    repeat('d', a.MOVE_Y > 0.5, function () { move('down'); });
    repeat('ok', !!a.CONFIRM, function () {
      var el = document.activeElement;
      if (el && el !== document.body) { if (isTyping(el)) return; el.click(); }
    });
    repeat('back', !!a.BACK, back);
  }
  requestAnimationFrame(tick);
  window.addEventListener('gamepadconnected', function (e) { toast('Controller connected: ' + (window.FAPad ? FAPad.name(e.gamepad) : 'controller')); });
  window.addEventListener('gamepaddisconnected', function () { toast('Controller disconnected.'); });
})();
