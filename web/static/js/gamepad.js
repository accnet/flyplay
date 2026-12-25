// FAPad: gamepad reading and semantic action mapping shared by the launcher,
// the controller settings page and the game player.
(function () {
  'use strict';
  if (window.FAPad) return;

  var ACTIONS = ['MOVE_X', 'MOVE_Y', 'AIM_X', 'AIM_Y', 'ACTION_PRIMARY', 'ACTION_SECONDARY', 'JUMP', 'PAUSE', 'CONFIRM', 'BACK'];
  var AXIS_ACTIONS = ['MOVE_X', 'MOVE_Y', 'AIM_X', 'AIM_Y'];

  function defaultMapping() {
    return {
      deadzone: 0.15,
      dpad: true,
      axes: { MOVE_X: { axis: 0, invert: false }, MOVE_Y: { axis: 1, invert: false }, AIM_X: { axis: 2, invert: false }, AIM_Y: { axis: 3, invert: false } },
      buttons: { ACTION_PRIMARY: [7, 2], ACTION_SECONDARY: [6, 1], JUMP: [0], PAUSE: [9], CONFIRM: [0], BACK: [1] }
    };
  }

  // sanitize accepts stored/remote data and always returns a usable mapping.
  function sanitize(m) {
    var d = defaultMapping();
    if (!m || typeof m !== 'object') return d;
    if (typeof m.deadzone === 'number' && m.deadzone >= 0 && m.deadzone <= 0.9) d.deadzone = m.deadzone;
    if (typeof m.dpad === 'boolean') d.dpad = m.dpad;
    AXIS_ACTIONS.forEach(function (a) {
      var v = m.axes && m.axes[a];
      if (v && Number.isInteger(v.axis) && v.axis >= 0 && v.axis < 32) d.axes[a] = { axis: v.axis, invert: !!v.invert };
    });
    Object.keys(d.buttons).forEach(function (a) {
      var v = m.buttons && m.buttons[a];
      if (Array.isArray(v)) d.buttons[a] = v.filter(function (i) { return Number.isInteger(i) && i >= 0 && i < 64; }).slice(0, 4);
    });
    return d;
  }

  function pads() {
    if (!navigator.getGamepads) return [];
    var out = [];
    try {
      var list = navigator.getGamepads();
      for (var i = 0; i < list.length; i++) if (list[i] && list[i].connected) out.push(list[i]);
    } catch (e) { /* blocked by permissions policy */ }
    return out;
  }

  function family(pad) {
    var id = (pad && pad.id || '').toLowerCase();
    if (/dualsense|dualshock|playstation|054c/.test(id)) return 'playstation';
    if (/xbox|xinput|045e/.test(id)) return 'xbox';
    return 'generic';
  }

  var LABELS = {
    xbox: ['A', 'B', 'X', 'Y', 'LB', 'RB', 'LT', 'RT', 'View', 'Menu', 'LS', 'RS', 'Up', 'Down', 'Left', 'Right', 'Xbox'],
    playstation: ['Cross', 'Circle', 'Square', 'Triangle', 'L1', 'R1', 'L2', 'R2', 'Create', 'Options', 'L3', 'R3', 'Up', 'Down', 'Left', 'Right', 'PS', 'Touchpad'],
    generic: ['B1', 'B2', 'B3', 'B4', 'L1', 'R1', 'L2', 'R2', 'Select', 'Start', 'L3', 'R3', 'Up', 'Down', 'Left', 'Right', 'Home']
  };
  function buttonLabel(pad, i) {
    var l = LABELS[family(pad)];
    return (pad && pad.mapping === 'standard' && l[i]) || ('Button ' + i);
  }

  function name(pad) {
    return (pad.id || 'Controller').replace(/\s*\((STANDARD GAMEPAD\s*)?Vendor:.*\)\s*$/i, '').trim() || 'Controller';
  }

  function pressed(pad, i) {
    var b = pad.buttons[i];
    return !!b && (b.pressed || b.value > 0.5);
  }

  function round(v) { return Math.round(v * 100) / 100; }

  // read converts raw gamepad state into semantic actions using a mapping.
  function read(pad, mapping) {
    var out = {};
    ACTIONS.forEach(function (a) { out[a] = 0; });
    if (!pad) return out;
    var m = mapping || defaultMapping();
    var raw = {};
    AXIS_ACTIONS.forEach(function (a) {
      var v = pad.axes[m.axes[a].axis] || 0;
      raw[a] = m.axes[a].invert ? -v : v;
    });
    // Radial dead zone per stick, rescaled so movement starts at 0 past the zone.
    [['MOVE_X', 'MOVE_Y'], ['AIM_X', 'AIM_Y']].forEach(function (p) {
      var x = raw[p[0]], y = raw[p[1]], len = Math.hypot(x, y);
      if (len <= m.deadzone) return;
      var k = Math.min(1, (len - m.deadzone) / (1 - m.deadzone)) / len;
      out[p[0]] = round(x * k);
      out[p[1]] = round(y * k);
    });
    if (m.dpad && pad.mapping === 'standard') {
      var dx = (pressed(pad, 15) ? 1 : 0) - (pressed(pad, 14) ? 1 : 0);
      var dy = (pressed(pad, 13) ? 1 : 0) - (pressed(pad, 12) ? 1 : 0);
      if (dx) out.MOVE_X = dx;
      if (dy) out.MOVE_Y = dy;
    }
    Object.keys(m.buttons).forEach(function (a) {
      out[a] = m.buttons[a].some(function (i) { return pressed(pad, i); }) ? 1 : 0;
    });
    return out;
  }

  // ---- stored mappings ({gameId or '': {controllerId: mapping}}) ----
  var store = null;
  function loadMappings() {
    return fetch('/api/controllers', { headers: { Accept: 'application/json' } })
      .then(function (r) { return r.ok ? r.json() : { mappings: {} }; })
      .then(function (j) { store = j.mappings || {}; return store; })
      .catch(function () { store = {}; return store; });
  }
  function resolve(pad, gameId) {
    var s = store || {};
    var m = (gameId && s[gameId] && s[gameId][pad.id]) || (s[''] && s[''][pad.id]);
    return sanitize(m);
  }
  function saveMapping(pad, gameId, mapping) {
    var csrf = document.querySelector('meta[name=csrf]');
    return fetch('/api/controllers', {
      method: 'PUT',
      headers: { 'Content-Type': 'application/json', 'X-CSRF-Token': csrf ? csrf.content : '' },
      body: JSON.stringify({ gameId: gameId || '', controllerId: pad.id, mapping: mapping })
    }).then(function (r) {
      if (!r.ok) throw new Error('Could not save the mapping');
      store = store || {};
      var k = gameId || '';
      store[k] = store[k] || {};
      if (mapping) store[k][pad.id] = mapping; else delete store[k][pad.id];
    });
  }

  function updateChip(el) {
    if (!el) return;
    var p = pads()[0];
    var label = el.querySelector('span');
    el.classList.toggle('on', !!p);
    if (label) label.textContent = p ? name(p) : 'No controller';
    el.title = p ? 'Controller connected: ' + name(p) : 'No controller detected. Press a button on your controller.';
  }

  window.FAPad = {
    ACTIONS: ACTIONS, AXIS_ACTIONS: AXIS_ACTIONS, defaultMapping: defaultMapping, sanitize: sanitize, pads: pads,
    family: family, buttonLabel: buttonLabel, name: name, pressed: pressed, read: read,
    loadMappings: loadMappings, resolve: resolve, saveMapping: saveMapping, updateChip: updateChip
  };
})();
