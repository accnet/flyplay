// Game player host. Creates the sandboxed game frame and bridges the
// FlyArcade SDK protocol to the launcher API. The game is untrusted: every
// message is validated here and again on the server, and the game never
// receives cookies, tokens or internal ids.
(function () {
  'use strict';
  var $ = function (s) { return document.querySelector(s); };
  var body = document.body;
  var GAME = body.dataset.game, EXIT = body.dataset.exit;
  var CSRF = $('meta[name=csrf]').content;
  var PROTOCOL = 1;
  var stage = $('#stage');

  var S = null; // current play state
  var METHODS = { 'score.submit': 1, 'save.set': 1, 'save.get': 1, 'save.list': 1, 'save.delete': 1, 'achievement.unlock': 1, 'achievement.list': 1 };
  var LOCAL = { 'session.ready': 1, 'session.start': 1, 'session.end': 1, 'lifecycle.register': 1 };

  function api(path, payload, keepalive) {
    return fetch(path, {
      method: 'POST', keepalive: !!keepalive, credentials: 'same-origin',
      headers: { 'Content-Type': 'application/json', 'X-CSRF-Token': CSRF, Accept: 'application/json' },
      body: JSON.stringify(payload || {})
    }).then(function (r) {
      return r.json().catch(function () { return {}; }).then(function (j) {
        if (!r.ok) { var e = new Error(j.error || ('Request failed (' + r.status + ')')); e.status = r.status; e.code = j.code || 'error'; throw e; }
        return j;
      });
    });
  }

  function toast(msg, isError) {
    var t = document.createElement('div');
    t.className = 'toast' + (isError ? ' err' : '');
    t.textContent = msg;
    $('#toasts').appendChild(t);
    setTimeout(function () { t.remove(); }, 4000);
  }

  function showError(title, text) {
    $('#veil-loading').hidden = true;
    $('#error-title').textContent = title;
    $('#error-text').textContent = text;
    $('#veil-error').hidden = false;
    $('#btn-retry').focus();
  }

  // ---- lifecycle ----
  function start(mode) {
    $('#veil-error').hidden = true;
    $('#veil-loading').hidden = false;
    $('#btn-pause').hidden = true; $('#btn-mute').hidden = true; $('#save-chip').hidden = true;
    api('/api/play/start', { gameId: GAME, mode: mode }).then(function (res) {
      var frame = document.createElement('iframe');
      frame.setAttribute('sandbox', body.dataset.sandbox);
      frame.setAttribute('allow', 'gamepad; autoplay; fullscreen');
      frame.setAttribute('referrerpolicy', 'no-referrer');
      frame.title = body.dataset.title;
      S = { id: res.sessionId, platform: res.platform, frame: frame, port: null, loaded: false, paused: false, autoPaused: false,
        ended: false, idle: false, muted: false, caps: {}, observed: {}, beat: res.heartbeatSeconds || 10, tokens: 60, last: performance.now(),
        lastInput: '', closed: false, storageTimer: null, storageData: null };
      var mine = S;
      frame.addEventListener('load', function () {
        if (S !== mine) return;
        S.loaded = true;
        $('#veil-loading').hidden = true;
        frame.focus();
      });
      S.loadTimer = setTimeout(function () {
        if (S === mine && !S.loaded) showError('The game is taking too long to load', 'Check that the game files are complete, then try again.');
      }, 30000);
      S.timer = setInterval(heartbeat, S.beat * 1000);
      frame.src = res.url;
      stage.appendChild(frame);
    }).catch(function (e) {
      showError('The game could not start', e.message);
    });
  }

  function isActive() { return !!S && S.loaded && !S.paused && !S.idle && !document.hidden; }

  // heartbeat credits the time since the previous beat. `wasActive` overrides
  // the current state when the state has just changed (pause, tab hidden).
  function heartbeat(wasActive) {
    if (!S || S.closed) return;
    var mine = S;
    api('/api/play/' + S.id + '/heartbeat', { active: typeof wasActive === 'boolean' ? wasActive : isActive() }).catch(function (e) {
      if (S !== mine) return;
      if (e.status === 410 || e.status === 404 || e.status === 401 || e.status === 403) {
        stop(false);
        showError(e.status === 401 || e.status === 403 ? 'Access to this game has ended' : 'This play session has expired',
          e.status === 401 || e.status === 403 ? 'Your invitation is no longer valid.' : 'Progress saved so far is safe. Start the game again to continue.');
      }
    });
  }

  // stop ends the current session; notify=false when the server already closed it.
  function stop(notify, keepalive) {
    if (!S || S.closed) return Promise.resolve();
    var s = S;
    s.closed = true;
    clearInterval(s.timer); clearTimeout(s.loadTimer);
    flushStorage(true);
    if (s.port) { try { s.port.close(); } catch (e) { /* ignore */ } }
    if (s.frame.parentNode) s.frame.remove();
    if (!notify) return Promise.resolve();
    return api('/api/play/' + s.id + '/end', { active: s.loaded && !s.paused && !s.idle && !document.hidden, observed: Object.keys(s.observed) }, keepalive).catch(function () {});
  }

  // ---- SDK bridge ----
  window.addEventListener('message', function (e) {
    if (!S || S.closed || e.source !== S.frame.contentWindow) return; // only the game frame
    var d = e.data;
    if (!d || typeof d !== 'object') return;
    if (d.flyarcade === 'hello') {
      if (d.protocol !== PROTOCOL) {
        S.frame.contentWindow.postMessage({ flyarcade: 'reject', protocol: PROTOCOL, reason: 'unsupported_protocol' }, '*');
        return;
      }
      if (S.port) { try { S.port.close(); } catch (err) { /* ignore */ } }
      var ch = new MessageChannel();
      S.port = ch.port1;
      S.port.onmessage = onRequest;
      S.observed.init = 1;
      S.lastInput = '';
      // The welcome carries no secrets; the transferred port is the channel.
      S.frame.contentWindow.postMessage({ flyarcade: 'welcome', protocol: PROTOCOL, platform: S.platform }, '*', [ch.port2]);
    } else if (d.flyarcadeCompat === 'storage') {
      queueStorage(d.data);
    }
  });

  function reply(id, ok, payload) {
    if (!S || !S.port) return;
    S.port.postMessage(ok ? { id: id, ok: true, result: payload === undefined ? null : payload } : { id: id, ok: false, error: payload });
  }

  function onRequest(e) {
    var m = e.data;
    if (!S || S.closed || !m || typeof m !== 'object') return;
    var id = m.id;
    if (typeof id !== 'number' || !isFinite(id)) return;
    if (typeof m.method !== 'string' || m.method.length > 40) return reply(id, false, { code: 'invalid', message: 'Malformed request.' });
    var params = m.params;
    if (params === undefined || params === null) params = {};
    if (typeof params !== 'object' || Array.isArray(params)) return reply(id, false, { code: 'invalid', message: 'params must be an object.' });
    // Token bucket: 30 requests/second sustained, bursts of 60.
    var now = performance.now();
    S.tokens = Math.min(60, S.tokens + (now - S.last) * 0.03); S.last = now;
    if (S.tokens < 1) return reply(id, false, { code: 'rate_limited', message: 'Too many requests. Save and submit less often.' });
    S.tokens -= 1;

    if (LOCAL[m.method]) {
      if (m.method === 'session.ready') { S.loaded = true; $('#veil-loading').hidden = true; }
            if (m.method === 'session.end') { heartbeat(isActive()); S.idle = true; }
      if (m.method === 'session.start' && S.idle) { heartbeat(false); S.idle = false; }
      if (m.method === 'lifecycle.register') {
        S.caps = { pause: !!params.pause, audio: !!params.audio };
        S.observed.lifecycle = 1;
        $('#btn-pause').hidden = !S.caps.pause;
        $('#btn-mute').hidden = !S.caps.audio;
      }
      return reply(id, true, null);
    }
    if (!METHODS[m.method]) return reply(id, false, { code: 'invalid', message: 'Unknown method.' });
    var text;
    try { text = JSON.stringify(params); } catch (err) { return reply(id, false, { code: 'invalid', message: 'params are not serializable.' }); }
    if (text.length > S.platform.limits.saveBytes + 4096) return reply(id, false, { code: 'too_large', message: 'Payload too large.' });
    S.observed[m.method] = 1;
    var mine = S;
    if (m.method === 'save.set') setSaveChip('Saving…');
    api('/api/play/' + S.id + '/rpc', { method: m.method, params: params }).then(function (res) {
      if (S !== mine) return;
      if (m.method === 'save.set') setSaveChip('Saved');
      if (m.method === 'achievement.unlock' && res.result && res.result.new) toast('Achievement unlocked: ' + res.result.title);
      if (m.method === 'score.submit' && res.result && res.result.isBest) setSaveChip('New high score');
      reply(id, true, res.result);
    }).catch(function (err) {
      if (S !== mine) return;
      if (m.method === 'save.set') setSaveChip('Save failed', true);
      reply(id, false, { code: err.code || 'error', message: err.message });
    });
  }

  var chipTimer = null;
  function setSaveChip(text, isError) {
    var chip = $('#save-chip');
    $('#save-text').textContent = text;
    chip.hidden = false;
    chip.classList.toggle('on', !isError);
    clearTimeout(chipTimer);
    chipTimer = setTimeout(function () { chip.hidden = true; }, 3500);
  }

  function send(event, data) {
    if (S && S.port) S.port.postMessage({ event: event, data: data === undefined ? null : data });
  }

  // Compatibility Mode: persist the emulated localStorage of non-SDK games.
  function queueStorage(data) {
    if (!data || typeof data !== 'object' || Array.isArray(data)) return;
    var clean = {}, n = 0;
    for (var k in data) {
      if (!Object.prototype.hasOwnProperty.call(data, k) || typeof data[k] !== 'string') continue;
      if (++n > 500) return;
      clean[k] = data[k];
    }
    S.storageData = clean;
    if (!S.storageTimer) S.storageTimer = setTimeout(function () { flushStorage(false); }, 2000);
  }
  function flushStorage(keepalive) {
    if (!S || !S.storageData) return;
    clearTimeout(S.storageTimer); S.storageTimer = null;
    var data = S.storageData; S.storageData = null;
    var mine = S;
    api('/api/play/' + S.id + '/rpc', { method: 'storage.sync', params: { data: data } }, keepalive).catch(function (err) {
      // Tell the player once instead of losing progress silently.
      if (S !== mine || mine.storageWarned || err.code !== 'too_large') return;
      mine.storageWarned = true;
      toast('This game stores more data than FlyArcade keeps per game. Progress made from now on may not be kept.', true);
    });
  }

  // ---- pause / audio / fullscreen ----
  function setPaused(p, auto) {
    if (!S || !S.caps.pause || S.paused === p) return;
    // Settle the interval that just ended under its own state.
    heartbeat(p ? isActive() : false);
    S.paused = p; S.autoPaused = p && !!auto;
    $('#btn-pause').setAttribute('aria-pressed', String(p));
    $('#btn-pause').title = p ? 'Resume' : 'Pause';
    send(p ? 'pause' : 'resume');
    if (!p) S.frame.focus();
  }
  $('#btn-pause').addEventListener('click', function () { setPaused(!S.paused, false); });
  $('#btn-mute').addEventListener('click', function () {
    if (!S) return;
    S.muted = !S.muted;
    this.setAttribute('aria-pressed', String(S.muted));
    this.title = S.muted ? 'Unmute' : 'Mute';
    this.querySelector('use').setAttribute('href', '/static/icons.svg#' + (S.muted ? 'mute' : 'volume'));
    send('audio', { muted: S.muted, volume: S.muted ? 0 : 1 });
    S.frame.focus();
  });
  document.addEventListener('visibilitychange', function () {
    if (!S || S.closed) return;
    if (document.hidden) {
      heartbeat(S.loaded && !S.paused && !S.idle); // time until the tab was hidden still counts
      flushStorage(true); // a hidden tab may be discarded without further events
      if (S.caps.pause && !S.paused) setPaused(true, true);
    }
    else if (S.autoPaused) setPaused(false);
    else heartbeat(false); // hidden time is not play time
  });

  $('#btn-fs').addEventListener('click', function () {
    if (document.fullscreenElement) document.exitFullscreen();
    else if (document.documentElement.requestFullscreen) document.documentElement.requestFullscreen().catch(function () { toast('Fullscreen is not available in this browser.', true); });
    else toast('Fullscreen is not available in this browser.', true);
  });
  document.addEventListener('fullscreenchange', function () {
    body.classList.toggle('fs', !!document.fullscreenElement);
    if (S && S.frame) S.frame.focus();
  });
  var barTimer = null;
  function showBar() {
    $('#pbar').classList.add('show');
    clearTimeout(barTimer);
    barTimer = setTimeout(function () { $('#pbar').classList.remove('show'); if (S && S.frame) S.frame.focus(); }, 3500);
  }
  $('#hot').addEventListener('mouseenter', showBar);
  $('#hot').addEventListener('touchstart', showBar, { passive: true });
  $('#pbar').addEventListener('mousemove', showBar);

  $('#btn-restart').addEventListener('click', function () {
    if (!window.confirm('Restart the game? Unsaved progress in this run is lost.')) return;
    stop(true).then(function () { start('new'); });
  });
  $('#btn-retry').addEventListener('click', function () { stop(true).then(function () { start(body.dataset.mode); }); });
  $('#exit').addEventListener('click', function (e) {
    e.preventDefault();
    stop(true).then(function () { location.href = EXIT; });
  });
  window.addEventListener('pagehide', function () { stop(true, true); });

  // ---- controller: read here, send semantic actions to the game ----
  var chip = $('#pad-chip'), lastChip = 0, comboAt = 0;
  function tick(t) {
    requestAnimationFrame(tick);
    if (t - lastChip > 1000) { lastChip = t; FAPad.updateChip(chip); }
    if (!S || S.closed) return;
    var pad = FAPad.pads()[0];
    // View + Menu (Select + Start) together reveals the player bar in fullscreen.
    if (pad && FAPad.pressed(pad, 8) && FAPad.pressed(pad, 9) && t - comboAt > 800) { comboAt = t; showBar(); $('#exit').focus(); }
    if (!S.port) return;
    var actions = FAPad.read(pad, pad ? FAPad.resolve(pad, GAME) : null);
    var payload = { connected: !!pad, id: pad ? FAPad.name(pad) : '', actions: actions };
    var key = JSON.stringify(payload);
    if (key !== S.lastInput) { S.lastInput = key; S.observed.input = 1; send('input', payload); }
  }

  FAPad.loadMappings().then(function () {
    requestAnimationFrame(tick);
    start(body.dataset.mode);
  });
})();
