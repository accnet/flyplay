// Settings > Controllers: live test view and action mapping editor.
(function () {
  'use strict';
  var root = document.getElementById('controllers');
  if (!root || !window.FAPad) return;
  var $ = function (id) { return document.getElementById(id); };
  var games = [];
  try { games = JSON.parse(root.dataset.games) || []; } catch (e) { /* none */ }
  var sel = $('pad-select'), scope = $('map-scope'), rows = $('map-rows'), dz = $('deadzone');
  var current = null, mapping = FAPad.defaultMapping(), listening = null, known = '';

  games.forEach(function (g) {
    var o = document.createElement('option'); o.value = g.ID; o.textContent = 'Only ' + g.Title; scope.appendChild(o);
  });

  var NAMES = { MOVE_X: 'Move left / right', MOVE_Y: 'Move up / down', AIM_X: 'Aim left / right', AIM_Y: 'Aim up / down',
    ACTION_PRIMARY: 'Primary action', ACTION_SECONDARY: 'Secondary action', JUMP: 'Jump', PAUSE: 'Pause', CONFIRM: 'Confirm', BACK: 'Back' };

  function describe(action) {
    if (FAPad.AXIS_ACTIONS.indexOf(action) >= 0) {
      var a = mapping.axes[action];
      return 'Axis ' + a.axis + (a.invert ? ' (inverted)' : '');
    }
    var b = mapping.buttons[action];
    return b.length ? b.map(function (i) { return FAPad.buttonLabel(current, i); }).join(' or ') : 'Not assigned';
  }

  function renderRows() {
    rows.textContent = '';
    FAPad.ACTIONS.forEach(function (action) {
      var tr = document.createElement('tr');
      var isAxis = FAPad.AXIS_ACTIONS.indexOf(action) >= 0;
      var td1 = document.createElement('td'); td1.textContent = NAMES[action] + ' '; var code = document.createElement('code'); code.textContent = action; td1.appendChild(code);
      var td2 = document.createElement('td'); td2.textContent = listening === action ? (isAxis ? 'Move a stick…' : 'Press a button…') : describe(action);
      var td3 = document.createElement('td'); td3.className = 'actions';
      var b = document.createElement('button'); b.type = 'button'; b.className = 'btn ghost';
      b.textContent = listening === action ? 'Cancel' : 'Change';
      b.addEventListener('click', function () { listening = listening === action ? null : action; baseline = null; renderRows(); });
      td3.appendChild(b);
      if (isAxis) {
        var inv = document.createElement('button'); inv.type = 'button'; inv.className = 'btn ghost'; inv.textContent = 'Invert';
        inv.setAttribute('aria-pressed', String(mapping.axes[action].invert));
        inv.addEventListener('click', function () { mapping.axes[action].invert = !mapping.axes[action].invert; renderRows(); });
        td3.appendChild(inv);
      }
      tr.appendChild(td1); tr.appendChild(td2); tr.appendChild(td3); rows.appendChild(tr);
    });
  }

  function loadMapping() {
    if (!current) return;
    mapping = FAPad.resolve(current, scope.value);
    dz.value = mapping.deadzone; $('deadzone-val').textContent = Number(mapping.deadzone).toFixed(2);
    listening = null;
    renderRows();
  }

  function refreshPads() {
    var list = FAPad.pads();
    var sig = list.map(function (p) { return p.index + ':' + p.id; }).join('|');
    if (sig === known) return list;
    known = sig;
    var keep = sel.value;
    sel.textContent = '';
    list.forEach(function (p) {
      var o = document.createElement('option'); o.value = String(p.index);
      o.textContent = FAPad.name(p) + (p.mapping === 'standard' ? '' : ' (non-standard layout)');
      sel.appendChild(o);
    });
    if (keep && list.some(function (p) { return String(p.index) === keep; })) sel.value = keep;
    $('pad-none').hidden = list.length > 0;
    $('pad-ui').hidden = list.length === 0;
    $('mapping-panel').hidden = list.length === 0;
    current = null;
    return list;
  }

  var baseline = null;
  function setStick(id, x, y, zone) {
    var el = $(id);
    el.querySelector('i').style.translate = 'calc(-50% + ' + (x * 3) + 'rem) calc(-50% + ' + (y * 3) + 'rem)';
    var u = el.querySelector('u'); u.style.width = u.style.height = (zone * 6) + 'rem';
  }

  function tick() {
    requestAnimationFrame(tick);
    var list = refreshPads();
    if (!list.length) return;
    var pad = list.filter(function (p) { return String(p.index) === sel.value; })[0] || list[0];
    if (!current || current.id !== pad.id) { current = pad; loadMapping(); }
    current = pad;
    var box = $('pad-buttons');
    if (box.children.length !== pad.buttons.length) {
      box.textContent = '';
      pad.buttons.forEach(function (_, i) { var s = document.createElement('span'); s.textContent = FAPad.buttonLabel(pad, i); box.appendChild(s); });
    }
    pad.buttons.forEach(function (_, i) { box.children[i].classList.toggle('on', FAPad.pressed(pad, i)); });
    setStick('stick-l', pad.axes[mapping.axes.MOVE_X.axis] || 0, pad.axes[mapping.axes.MOVE_Y.axis] || 0, mapping.deadzone);
    setStick('stick-r', pad.axes[mapping.axes.AIM_X.axis] || 0, pad.axes[mapping.axes.AIM_Y.axis] || 0, mapping.deadzone);
    var act = FAPad.read(pad, mapping);
    var on = FAPad.ACTIONS.filter(function (a) { return Math.abs(act[a]) > 0.01; }).map(function (a) { return a + (FAPad.AXIS_ACTIONS.indexOf(a) >= 0 ? ' ' + act[a].toFixed(2) : ''); });
    $('pad-actions').textContent = 'Actions: ' + (on.length ? on.join(', ') : '—');

    if (!listening) return;
    if (!baseline) { baseline = { axes: pad.axes.slice(), buttons: pad.buttons.map(function (_, i) { return FAPad.pressed(pad, i); }) }; return; }
    if (FAPad.AXIS_ACTIONS.indexOf(listening) >= 0) {
      for (var i = 0; i < pad.axes.length; i++) {
        if (Math.abs(pad.axes[i] - baseline.axes[i]) > 0.6) { mapping.axes[listening] = { axis: i, invert: false }; listening = null; renderRows(); return; }
      }
    } else {
      for (var j = 0; j < pad.buttons.length; j++) {
        if (FAPad.pressed(pad, j) && !baseline.buttons[j]) { mapping.buttons[listening] = [j]; listening = null; renderRows(); return; }
        if (!FAPad.pressed(pad, j)) baseline.buttons[j] = false;
      }
    }
  }

  sel.addEventListener('change', function () { current = null; });
  scope.addEventListener('change', loadMapping);
  dz.addEventListener('input', function () { mapping.deadzone = Number(dz.value); $('deadzone-val').textContent = Number(dz.value).toFixed(2); });
  $('map-save').addEventListener('click', function () {
    if (!current) return;
    FAPad.saveMapping(current, scope.value, mapping).then(function () { $('map-status').textContent = 'Saved.'; }, function (e) { $('map-status').textContent = e.message; });
  });
  $('map-reset').addEventListener('click', function () {
    if (!current) return;
    FAPad.saveMapping(current, scope.value, null).then(function () { loadMapping(); $('map-status').textContent = 'Reset to default.'; }, function (e) { $('map-status').textContent = e.message; });
  });

  FAPad.loadMappings().then(function () { requestAnimationFrame(tick); });
})();
