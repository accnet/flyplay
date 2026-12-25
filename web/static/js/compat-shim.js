/* FlyArcade compatibility bootstrap. Injected before any game script.
   The game runs in a sandboxed, opaque origin where localStorage,
   sessionStorage and document.cookie throw. Many games use them for high
   scores, so this provides an in-memory replacement. When the game runs
   inside FlyArcade, localStorage contents are persisted per player by the
   launcher (seeded from window.__FLYARCADE_BOOT__ on load). */
(function () {
  'use strict';
  var boot = window.__FLYARCADE_BOOT__ || {};
  try { delete window.__FLYARCADE_BOOT__; } catch (e) { window.__FLYARCADE_BOOT__ = undefined; }
  var embedded = false;
  try { embedded = window.parent !== window; } catch (e) { embedded = true; }

  function works(name) {
    try { var s = window[name]; s.getItem('__fa_probe__'); return true; } catch (e) { return false; }
  }

  function makeStorage(initial, onChange) {
    var data = Object.create(null);
    Object.keys(initial || {}).forEach(function (k) { data[k] = String(initial[k]); });
    var api = {
      getItem: function (k) { k = String(k); return k in data ? data[k] : null; },
      setItem: function (k, v) { data[String(k)] = String(v); onChange(data); },
      removeItem: function (k) { delete data[String(k)]; onChange(data); },
      clear: function () { Object.keys(data).forEach(function (k) { delete data[k]; }); onChange(data); },
      key: function (i) { var ks = Object.keys(data); return i < ks.length ? ks[i] : null; }
    };
    Object.defineProperty(api, 'length', { get: function () { return Object.keys(data).length; } });
    if (typeof Proxy !== 'function') return api;
    // Support property-style access: localStorage.best = 5, localStorage['best'].
    return new Proxy(api, {
      get: function (t, p) { if (p in t || typeof p === 'symbol') return t[p]; return p in data ? data[p] : undefined; },
      set: function (t, p, v) { if (typeof p === 'symbol') { t[p] = v; return true; } data[String(p)] = String(v); onChange(data); return true; },
      deleteProperty: function (t, p) { delete data[String(p)]; onChange(data); return true; },
      has: function (t, p) { return p in t || p in data; },
      ownKeys: function () { return Object.keys(data); },
      getOwnPropertyDescriptor: function (t, p) { return p in data ? { value: data[p], writable: true, enumerable: true, configurable: true } : undefined; }
    });
  }

  var timer = null, latest = null;
  function flush() {
    timer = null;
    if (!embedded || !latest) return;
    var copy = {};
    Object.keys(latest).forEach(function (k) { copy[k] = latest[k]; });
    try { window.parent.postMessage({ flyarcadeCompat: 'storage', data: copy }, '*'); } catch (e) { /* ignore */ }
  }
  function changed(data) {
    latest = data;
    if (!timer) timer = setTimeout(flush, 800);
  }
  function define(name, value) {
    try { Object.defineProperty(window, name, { value: value, configurable: true, enumerable: true, writable: false }); } catch (e) { /* ignore */ }
  }

  if (!works('localStorage')) {
    define('localStorage', makeStorage(boot.storage, changed));
    window.addEventListener('pagehide', function () { if (timer) { clearTimeout(timer); flush(); } });
  }
  if (!works('sessionStorage')) define('sessionStorage', makeStorage({}, function () {}));
  try { void document.cookie; } catch (e) {
    try { Object.defineProperty(document, 'cookie', { get: function () { return ''; }, set: function () {}, configurable: true }); } catch (e2) { /* ignore */ }
  }
})();
