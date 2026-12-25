/*!
 * FlyArcade Game SDK
 * Framework-free, dependency-free. Works inside FlyArcade (scores, saves,
 * achievements and controller input go to the launcher) and standalone
 * (the same API backed by local storage, so the game never needs FlyArcade).
 *
 * Usage:
 *   <script src="sdk/flyarcade.js"></script>
 *   const platform = await FlyArcade.init();
 */
(function (root) {
  'use strict';

  var VERSION = "1.0.0";
  var PROTOCOL = 1;

  var ACTIONS = ['MOVE_X', 'MOVE_Y', 'AIM_X', 'AIM_Y', 'ACTION_PRIMARY', 'ACTION_SECONDARY', 'JUMP', 'PAUSE', 'CONFIRM', 'BACK'];
  var AXES = { MOVE_X: 1, MOVE_Y: 1, AIM_X: 1, AIM_Y: 1 };
  var SLOT_RE = /^[A-Za-z0-9][A-Za-z0-9_.-]{0,63}$/;
  var ACH_RE = /^[a-z0-9][a-z0-9_-]{0,63}$/;
  var KINDS = { manual: 1, auto: 1, checkpoint: 1 };

  var win = typeof window !== 'undefined' ? window : null;
  var doc = typeof document !== 'undefined' ? document : null;

  function FlyArcadeError(code, message) {
    var e = new Error(message || code);
    e.name = 'FlyArcadeError';
    e.code = code;
    return e;
  }

  // ---------------------------------------------------------------- state
  var st = {
    mode: 'none',            // none | flyarcade | standalone
    initPromise: null,
    platform: null,
    port: null,
    nextId: 1,
    pending: {},             // id -> {resolve, reject, timer}
    timeout: 8000,
    listeners: {},           // event -> [fn]
    paused: false,
    audio: { muted: false, volume: 1 },
    padActions: null,        // last actions sent by the launcher
    padConnected: false,
    padName: '',
    keys: {},                // code -> true
    keyMap: null,
    edges: {},               // action -> true (pressed since last justPressed read)
    prev: {},                // action -> last digital state
    gameId: 'game',
    saveSchemaVersion: 1,
    best: null,
    memory: {}               // storage fallback when localStorage is unavailable
  };

  function emit(event, data) {
    (st.listeners[event] || []).slice().forEach(function (fn) {
      try { fn(data); } catch (err) { if (root.console) root.console.error('[FlyArcade] listener error', err); }
    });
  }
  function on(event, fn) {
    if (typeof fn !== 'function') throw FlyArcadeError('invalid', 'listener must be a function');
    (st.listeners[event] = st.listeners[event] || []).push(fn);
    return function off() {
      var l = st.listeners[event] || [], i = l.indexOf(fn);
      if (i >= 0) l.splice(i, 1);
    };
  }

  // ------------------------------------------------------------- transport
  function isObject(v) { return !!v && typeof v === 'object' && !Array.isArray(v); }

  function onPortMessage(ev) {
    var m = ev.data;
    if (!isObject(m)) return;
    if (typeof m.id === 'number') {
      var p = st.pending[m.id];
      if (!p) return; // unknown or already timed out
      delete st.pending[m.id];
      clearTimeout(p.timer);
      if (m.ok === true) p.resolve(m.result === undefined ? null : m.result);
      else {
        var err = isObject(m.error) ? m.error : {};
        p.reject(FlyArcadeError(typeof err.code === 'string' ? err.code : 'error', typeof err.message === 'string' ? err.message : 'Request failed'));
      }
      return;
    }
    if (typeof m.event !== 'string') return;
    var d = m.data;
    switch (m.event) {
      case 'pause': setPaused(true); break;
      case 'resume': setPaused(false); break;
      case 'audio':
        if (isObject(d)) {
          st.audio = { muted: !!d.muted, volume: typeof d.volume === 'number' ? Math.max(0, Math.min(1, d.volume)) : 1 };
          emit('audio', { muted: st.audio.muted, volume: st.audio.volume });
        }
        break;
      case 'input':
        if (isObject(d) && isObject(d.actions)) {
          var clean = {};
          ACTIONS.forEach(function (a) {
            var v = d.actions[a];
            clean[a] = typeof v === 'number' && isFinite(v) ? Math.max(-1, Math.min(1, v)) : 0;
          });
          st.padActions = clean;
          st.padConnected = !!d.connected;
          st.padName = typeof d.id === 'string' ? d.id.slice(0, 120) : '';
          trackEdges();
        }
        break;
    }
  }

  function request(method, params, timeout) {
    if (st.mode !== 'flyarcade' || !st.port) return Promise.reject(FlyArcadeError('unavailable', 'Not connected to FlyArcade'));
    return new Promise(function (resolve, reject) {
      var id = st.nextId++;
      var timer = setTimeout(function () {
        delete st.pending[id];
        reject(FlyArcadeError('timeout', method + ' timed out'));
      }, timeout || st.timeout);
      st.pending[id] = { resolve: resolve, reject: reject, timer: timer };
      try {
        st.port.postMessage({ id: id, method: method, params: params || {} });
      } catch (err) {
        delete st.pending[id];
        clearTimeout(timer);
        reject(FlyArcadeError('invalid', 'Data is not serializable: ' + (err && err.message)));
      }
    });
  }

  function handshake(timeout) {
    return new Promise(function (resolve) {
      var parent = null;
      try { parent = win && win.parent !== win ? win.parent : null; } catch (e) { parent = null; }
      if (!parent) return resolve(null);
      var done = false;
      function finish(v) {
        if (done) return;
        done = true;
        win.removeEventListener('message', onMessage);
        clearTimeout(timer);
        resolve(v);
      }
      function onMessage(ev) {
        // Only the embedding page may answer, and it must hand over a port.
        if (ev.source !== parent || !isObject(ev.data)) return;
        var d = ev.data;
        if (d.flyarcade === 'reject') return finish(null);
        if (d.flyarcade !== 'welcome' || d.protocol !== PROTOCOL || !ev.ports || !ev.ports[0] || !isObject(d.platform)) return;
        finish({ port: ev.ports[0], platform: d.platform });
      }
      var timer = setTimeout(function () { finish(null); }, timeout);
      win.addEventListener('message', onMessage);
      // No secrets are sent; the parent's origin is unknown to a sandboxed game.
      try { parent.postMessage({ flyarcade: 'hello', protocol: PROTOCOL, sdkVersion: VERSION }, '*'); } catch (e) { finish(null); }
    });
  }

  // ----------------------------------------------------- standalone storage
  function storageKey(k) { return 'flyarcade:' + st.gameId + ':' + k; }
  function lsGet(k) {
    try {
      var v = win.localStorage.getItem(storageKey(k));
      return v === null ? undefined : JSON.parse(v);
    } catch (e) { return st.memory[k]; }
  }
  function lsSet(k, v) {
    st.memory[k] = v;
    try { win.localStorage.setItem(storageKey(k), JSON.stringify(v)); } catch (e) { /* memory only */ }
  }
  function lsDel(k) {
    delete st.memory[k];
    try { win.localStorage.removeItem(storageKey(k)); } catch (e) { /* memory only */ }
  }
  function saveIndex() { var i = lsGet('saves'); return Array.isArray(i) ? i : []; }

  // ------------------------------------------------------------------ init
  function init(options) {
    if (st.initPromise) return st.initPromise;
    options = isObject(options) ? options : {};
    if (typeof options.requestTimeout === 'number' && options.requestTimeout > 0) st.timeout = options.requestTimeout;
    if (typeof options.gameId === 'string' && options.gameId) st.gameId = options.gameId.slice(0, 64);
    else if (win && win.location) st.gameId = (win.location.pathname || 'game').replace(/[^a-zA-Z0-9]+/g, '-').slice(-48) || 'game';
    if (Number.isInteger(options.saveSchemaVersion) && options.saveSchemaVersion > 0) st.saveSchemaVersion = options.saveSchemaVersion;
    var wait = typeof options.connectTimeout === 'number' ? options.connectTimeout : 1200;

    attachInput();
    st.initPromise = handshake(wait).then(function (conn) {
      if (conn) {
        st.mode = 'flyarcade';
        st.port = conn.port;
        st.port.onmessage = onPortMessage;
        var p = conn.platform;
        st.platform = {
          mode: 'flyarcade',
          sdkVersion: VERSION,
          protocol: PROTOCOL,
          host: isObject(p.host) ? { name: String(p.host.name || 'FlyArcade'), version: String(p.host.version || '') } : { name: 'FlyArcade', version: '' },
          player: isObject(p.player) ? { name: String(p.player.name || 'Player'), guest: !!p.player.guest } : { name: 'Player', guest: false },
          game: isObject(p.game) ? { id: String(p.game.id || ''), title: String(p.game.title || ''), version: String(p.game.version || ''), saveSchemaVersion: Number(p.game.saveSchemaVersion) || 1 } : { id: '', title: '', version: '', saveSchemaVersion: 1 },
          launch: isObject(p.launch) ? { mode: p.launch.mode === 'continue' ? 'continue' : 'new', slot: typeof p.launch.slot === 'string' ? p.launch.slot : null } : { mode: 'new', slot: null },
          limits: isObject(p.limits) ? { saveBytes: Number(p.limits.saveBytes) || 1048576, saveSlots: Number(p.limits.saveSlots) || 20 } : { saveBytes: 1048576, saveSlots: 20 },
          capabilities: { score: true, save: true, achievements: true, input: true, lifecycle: true, audio: true }
        };
        if (isObject(p.capabilities)) Object.keys(st.platform.capabilities).forEach(function (k) { st.platform.capabilities[k] = p.capabilities[k] !== false; });
      } else {
        st.mode = 'standalone';
        st.platform = {
          mode: 'standalone', sdkVersion: VERSION, protocol: PROTOCOL,
          host: { name: 'standalone', version: '' },
          player: { name: 'Player', guest: false },
          game: { id: st.gameId, title: (doc && doc.title) || '', version: '', saveSchemaVersion: st.saveSchemaVersion },
          launch: { mode: 'new', slot: null },
          limits: { saveBytes: 1048576, saveSlots: 20 },
          capabilities: { score: true, save: true, achievements: true, input: true, lifecycle: true, audio: false }
        };
        // Offer "continue" when a local save exists, mirroring the launcher.
        var idx = saveIndex();
        if (idx.length) {
          var latest = null;
          idx.forEach(function (slot) {
            var s = lsGet('save:' + slot);
            if (s && s.schemaVersion === st.saveSchemaVersion && (!latest || s.updatedAt > latest.updatedAt)) latest = { slot: slot, updatedAt: s.updatedAt };
          });
          if (latest) st.platform.launch = { mode: 'continue', slot: latest.slot };
        }
        if (doc) doc.addEventListener('visibilitychange', function () { setPaused(doc.hidden); });
      }
      return st.platform;
    });
    return st.initPromise;
  }

  function need() {
    if (st.mode === 'none') throw FlyArcadeError('not_initialized', 'Call await FlyArcade.init() first');
  }
  // guard turns synchronous validation errors into rejected promises.
  function guard(fn) {
    return function () {
      try { need(); return Promise.resolve(fn.apply(null, arguments)); } catch (e) { return Promise.reject(e); }
    };
  }

  // --------------------------------------------------------------- session
  var session = {
    ready: guard(function () { return st.mode === 'flyarcade' ? request('session.ready') : null; }),
    start: guard(function () { return st.mode === 'flyarcade' ? request('session.start') : null; }),
    end: guard(function (info) {
      var p = Promise.resolve();
      if (isObject(info) && typeof info.score === 'number') p = score.submit(info.score);
      return p.then(function () { return st.mode === 'flyarcade' ? request('session.end') : null; });
    })
  };

  // ----------------------------------------------------------------- score
  var score = {
    submit: guard(function (value) {
      if (typeof value !== 'number' || !isFinite(value)) throw FlyArcadeError('invalid', 'score must be a finite number');
      value = Math.round(value);
      if (st.mode === 'flyarcade') return request('score.submit', { value: value }).then(function (r) { st.best = r.best; return r; });
      var best = lsGet('best');
      var isBest = typeof best !== 'number' || value > best;
      if (isBest) lsSet('best', value);
      st.best = isBest ? value : best;
      return { value: value, best: st.best, isBest: isBest };
    }),
    best: function () { if (st.best === null && st.mode === 'standalone') { var b = lsGet('best'); st.best = typeof b === 'number' ? b : null; } return st.best; }
  };

  // ------------------------------------------------------------------ save
  function checkSlot(slot) {
    if (typeof slot !== 'string' || !SLOT_RE.test(slot)) throw FlyArcadeError('invalid', 'slot must be 1-64 characters: letters, digits, "_", ".", "-"');
  }
  function schemaNow() { return st.mode === 'flyarcade' ? st.platform.game.saveSchemaVersion : st.saveSchemaVersion; }

  var save = {
    set: guard(function (slot, data, options) {
      checkSlot(slot);
      var kind = (isObject(options) && options.kind) || 'manual';
      if (!KINDS[kind]) throw FlyArcadeError('invalid', 'kind must be manual, auto or checkpoint');
      var text;
      try { text = JSON.stringify(data); } catch (e) { throw FlyArcadeError('invalid', 'save data must be JSON-serializable'); }
      if (text === undefined) throw FlyArcadeError('invalid', 'save data must be JSON-serializable');
      if (text.length > st.platform.limits.saveBytes) throw FlyArcadeError('too_large', 'save data exceeds ' + st.platform.limits.saveBytes + ' bytes');
      if (st.mode === 'flyarcade') return request('save.set', { slot: slot, kind: kind, data: JSON.parse(text) });
      var idx = saveIndex();
      if (idx.indexOf(slot) < 0) {
        if (idx.length >= st.platform.limits.saveSlots) throw FlyArcadeError('invalid', 'save slot limit reached');
        idx.push(slot); lsSet('saves', idx);
      }
      var now = Date.now();
      lsSet('save:' + slot, { data: JSON.parse(text), kind: kind, schemaVersion: st.saveSchemaVersion, updatedAt: now });
      return { slot: slot, updatedAt: now };
    }),
    checkpoint: function (slot, data) { return save.set(slot, data, { kind: 'checkpoint' }); },
    // get resolves to the saved data, or null when the slot is empty or was
    // written by an incompatible save schema. Pass {meta: true} for details,
    // {anyVersion: true} to also receive incompatible saves for migration.
    get: guard(function (slot, options) {
      checkSlot(slot);
      options = isObject(options) ? options : {};
      var unwrap = function (r) { return r ? (options.meta ? r : r.data) : null; };
      if (st.mode === 'flyarcade') return request('save.get', { slot: slot, anyVersion: !!options.anyVersion }).then(unwrap);
      var s = lsGet('save:' + slot);
      if (!s) return null;
      var compatible = s.schemaVersion === st.saveSchemaVersion;
      if (!compatible && !options.anyVersion) return null;
      return unwrap({ slot: slot, data: s.data, kind: s.kind, schemaVersion: s.schemaVersion, gameVersion: '', compatible: compatible, updatedAt: s.updatedAt });
    }),
    list: guard(function () {
      if (st.mode === 'flyarcade') return request('save.list');
      return saveIndex().map(function (slot) {
        var s = lsGet('save:' + slot) || {};
        return { slot: slot, kind: s.kind || 'manual', size: JSON.stringify(s.data === undefined ? null : s.data).length, schemaVersion: s.schemaVersion || 1,
          gameVersion: '', compatible: s.schemaVersion === st.saveSchemaVersion, updatedAt: s.updatedAt || 0, backups: 0 };
      }).sort(function (a, b) { return b.updatedAt - a.updatedAt; });
    }),
    delete: guard(function (slot) {
      checkSlot(slot);
      if (st.mode === 'flyarcade') return request('save.delete', { slot: slot });
      var idx = saveIndex(), i = idx.indexOf(slot);
      if (i >= 0) { idx.splice(i, 1); lsSet('saves', idx); }
      lsDel('save:' + slot);
      return { deleted: i >= 0 };
    }),
    // autosave calls getState() at most once per interval and stores the
    // result when it changed. Returns a function that stops it. Returning
    // null/undefined from getState skips that save (e.g. on a menu screen).
    autosave: function (slot, getState, options) {
      checkSlot(slot);
      if (typeof getState !== 'function') throw FlyArcadeError('invalid', 'getState must be a function');
      var interval = Math.max(2000, (isObject(options) && options.interval) || 15000);
      var last = null, busy = false;
      function run() {
        if (busy || st.paused || st.mode === 'none') return;
        var state;
        try { state = getState(); } catch (e) { return; }
        if (state === null || state === undefined) return;
        var text;
        try { text = JSON.stringify(state); } catch (e) { return; }
        if (text === last) return;
        busy = true;
        save.set(slot, state, { kind: 'auto' }).then(function () { last = text; }, function (err) { emit('error', err); }).then(function () { busy = false; });
      }
      var timer = setInterval(run, interval);
      var stop = function () { clearInterval(timer); };
      stop.flush = run;
      return stop;
    },
    schemaVersion: function () { need(); return schemaNow(); }
  };

  // ----------------------------------------------------------- achievements
  var achievement = {
    unlock: guard(function (id) {
      if (typeof id !== 'string' || !ACH_RE.test(id)) throw FlyArcadeError('invalid', 'achievement id must be lowercase letters, digits, "_" or "-"');
      if (st.mode === 'flyarcade') return request('achievement.unlock', { id: id });
      var list = lsGet('achievements');
      if (!Array.isArray(list)) list = [];
      var has = list.some(function (a) { return a.id === id; });
      if (!has) { list.push({ id: id, unlockedAt: Date.now() }); lsSet('achievements', list); }
      return { id: id, title: id, new: !has };
    }),
    list: guard(function () {
      if (st.mode === 'flyarcade') return request('achievement.list');
      var list = lsGet('achievements');
      return Array.isArray(list) ? list : [];
    })
  };

  // ----------------------------------------------------------------- input
  function defaultKeyMap() {
    return {
      MOVE_X: { neg: ['ArrowLeft', 'KeyA'], pos: ['ArrowRight', 'KeyD'] },
      MOVE_Y: { neg: ['ArrowUp', 'KeyW'], pos: ['ArrowDown', 'KeyS'] },
      AIM_X: { neg: ['KeyJ'], pos: ['KeyL'] },
      AIM_Y: { neg: ['KeyI'], pos: ['KeyK'] },
      ACTION_PRIMARY: ['Space', 'KeyZ'],
      ACTION_SECONDARY: ['ShiftLeft', 'KeyX'],
      JUMP: ['Space', 'KeyC'],
      PAUSE: ['Escape', 'KeyP'],
      CONFIRM: ['Enter'],
      BACK: ['Backspace']
    };
  }

  function keyValue(action) {
    var m = st.keyMap[action];
    if (!m) return 0;
    var any = function (codes) { return (codes || []).some(function (c) { return st.keys[c]; }); };
    if (AXES[action]) return (any(m.pos) ? 1 : 0) - (any(m.neg) ? 1 : 0);
    return any(m) ? 1 : 0;
  }

  // Standalone only: read the first connected gamepad with the standard layout.
  var padStamp = 0;
  function pollPad() {
    if (st.mode !== 'standalone' || !win || !win.navigator || !win.navigator.getGamepads) return;
    var now = (win.performance && win.performance.now()) || Date.now();
    if (now - padStamp < 8) return;
    padStamp = now;
    var pad = null;
    try {
      var list = win.navigator.getGamepads();
      for (var i = 0; i < list.length; i++) if (list[i] && list[i].connected) { pad = list[i]; break; }
    } catch (e) { pad = null; }
    st.padConnected = !!pad;
    if (!pad) { st.padActions = null; return; }
    st.padName = pad.id;
    var b = function (i) { return pad.buttons[i] && (pad.buttons[i].pressed || pad.buttons[i].value > 0.5) ? 1 : 0; };
    var stick = function (x, y) {
      x = x || 0; y = y || 0;
      var len = Math.sqrt(x * x + y * y), dz = 0.15;
      if (len <= dz) return [0, 0];
      var k = Math.min(1, (len - dz) / (1 - dz)) / len;
      return [x * k, y * k];
    };
    var l = stick(pad.axes[0], pad.axes[1]), r = stick(pad.axes[2], pad.axes[3]);
    var dx = b(15) - b(14), dy = b(13) - b(12);
    st.padActions = {
      MOVE_X: dx || l[0], MOVE_Y: dy || l[1], AIM_X: r[0], AIM_Y: r[1],
      ACTION_PRIMARY: b(7) || b(2), ACTION_SECONDARY: b(6) || b(1), JUMP: b(0), PAUSE: b(9), CONFIRM: b(0), BACK: b(1)
    };
    trackEdges();
  }

  function value(action) {
    var k = keyValue(action);
    var p = st.padActions ? (st.padActions[action] || 0) : 0;
    return Math.abs(p) > Math.abs(k) ? p : k;
  }

  function trackEdges() {
    ACTIONS.forEach(function (a) {
      var down = Math.abs(value(a)) > 0.5;
      if (down && !st.prev[a]) st.edges[a] = true;
      st.prev[a] = down;
    });
  }

  var inputAttached = false;
  function attachInput() {
    if (inputAttached || !win) return;
    inputAttached = true;
    st.keyMap = defaultKeyMap();
    var typing = function (t) { return t && (t.tagName === 'INPUT' || t.tagName === 'TEXTAREA' || t.tagName === 'SELECT' || t.isContentEditable); };
    var mapped = function (code) {
      return ACTIONS.some(function (a) {
        var m = st.keyMap[a];
        if (!m) return false;
        return AXES[a] ? (m.neg || []).indexOf(code) >= 0 || (m.pos || []).indexOf(code) >= 0 : m.indexOf(code) >= 0;
      });
    };
    win.addEventListener('keydown', function (e) {
      if (typing(e.target)) return;
      st.keys[e.code] = true;
      trackEdges();
      // Stop arrows and space from scrolling the page while playing.
      if (input.captureKeys && mapped(e.code) && !e.ctrlKey && !e.metaKey && !e.altKey) e.preventDefault();
    });
    win.addEventListener('keyup', function (e) { delete st.keys[e.code]; trackEdges(); });
    win.addEventListener('blur', function () { st.keys = {}; trackEdges(); });
  }

  var input = {
    ACTIONS: ACTIONS.slice(),
    captureKeys: true,
    // get returns -1..1 for axis actions and 0 or 1 for button actions.
    get: function (action) {
      if (ACTIONS.indexOf(action) < 0) throw FlyArcadeError('invalid', 'unknown action ' + action);
      pollPad();
      return value(action);
    },
    pressed: function (action) { return Math.abs(input.get(action)) > 0.5; },
    // justPressed is true once per press, however often the game loop runs.
    justPressed: function (action) {
      input.get(action);
      if (st.edges[action]) { st.edges[action] = false; return true; }
      return false;
    },
    state: function () {
      pollPad();
      var out = {};
      ACTIONS.forEach(function (a) { out[a] = value(a); });
      return out;
    },
    gamepadConnected: function () { pollPad(); return st.padConnected; },
    gamepadName: function () { return st.padConnected ? st.padName : ''; },
    setKeyboardMap: function (map) {
      if (!isObject(map)) throw FlyArcadeError('invalid', 'map must be an object');
      attachInput();
      Object.keys(map).forEach(function (a) {
        if (ACTIONS.indexOf(a) < 0) throw FlyArcadeError('invalid', 'unknown action ' + a);
        var m = map[a];
        if (AXES[a]) {
          if (!isObject(m) || !Array.isArray(m.neg) || !Array.isArray(m.pos)) throw FlyArcadeError('invalid', a + ' needs {neg: [...codes], pos: [...codes]}');
          st.keyMap[a] = { neg: m.neg.slice(), pos: m.pos.slice() };
        } else {
          if (!Array.isArray(m)) throw FlyArcadeError('invalid', a + ' needs an array of key codes');
          st.keyMap[a] = m.slice();
        }
      });
    }
  };

  // ------------------------------------------------------------- lifecycle
  var registered = { pause: false, audio: false };
  function register() {
    if (st.mode === 'flyarcade') request('lifecycle.register', registered).catch(function () {});
  }
  function setPaused(p) {
    if (st.paused === p) return;
    st.paused = p;
    emit(p ? 'pause' : 'resume');
  }
  var lifecycle = {
    onPause: function (fn) { var off = on('pause', fn); if (!registered.pause) { registered.pause = true; afterInit(register); } return off; },
    onResume: function (fn) { return on('resume', fn); },
    isPaused: function () { return st.paused; }
  };
  var audio = {
    onChange: function (fn) { var off = on('audio', fn); if (!registered.audio) { registered.audio = true; afterInit(register); } return off; },
    muted: function () { return st.audio.muted; },
    volume: function () { return st.audio.muted ? 0 : st.audio.volume; }
  };
  function afterInit(fn) {
    if (st.mode !== 'none') fn();
    else if (st.initPromise) st.initPromise.then(fn);
    else { var t = setInterval(function () { if (st.initPromise) { clearInterval(t); st.initPromise.then(fn); } }, 50); }
  }

  var FlyArcade = {
    VERSION: VERSION,
    PROTOCOL: PROTOCOL,
    init: init,
    // 'none' before init, then 'flyarcade' or 'standalone'.
    mode: function () { return st.mode; },
    isEmbedded: function () { return st.mode === 'flyarcade'; },
    platform: function () { return st.platform; },
    session: session,
    score: score,
    save: save,
    achievement: achievement,
    input: input,
    lifecycle: lifecycle,
    audio: audio,
    on: on,
    Error: FlyArcadeError
  };

  if (typeof module === 'object' && module.exports) module.exports = FlyArcade;
  root.FlyArcade = FlyArcade;
})(typeof globalThis !== 'undefined' ? globalThis : this);
