// Gridline Bastion: an original demo game showing a full FlyArcade SDK
// integration (score, session, checkpoints, autosave, achievements,
// lifecycle and semantic controller input). It also runs standalone.
(function () {
  'use strict';
  var W = 960, H = 540, CELL = 30;
  var canvas = document.getElementById('game'), ctx = canvas.getContext('2d');
  var FA = window.FlyArcade;
  var scale = 1, ox = 0, oy = 0;
  var mouse = { x: W / 2, y: 0, active: false, down: false };

  var S = null;             // serializable game state
  var bullets = [];         // transient
  var screen = 'title';     // title | play | over
  var paused = false, muted = false, hasSave = false, bestScore = null, note = '', noteUntil = 0;
  var stopAutosave = null, audioCtx = null;

  function newState() {
    var walls = [];
    // Ring of breakable barricades around the core.
    for (var i = -3; i <= 3; i++) for (var j = -3; j <= 3; j++) {
      if (Math.max(Math.abs(i), Math.abs(j)) === 3 && (i + j) % 2 === 0) walls.push({ x: W / 2 + i * CELL, y: H / 2 + j * CELL, hp: 3 });
    }
    return { v: 1, wave: 0, score: 0, toSpawn: 0, spawnIn: 0, coreHitThisWave: false,
      player: { x: W / 2, y: H / 2 + 120, hp: 100, angle: -Math.PI / 2, cd: 0, rapid: 0, shield: 0 },
      core: { hp: 100 }, enemies: [], walls: walls, powerups: [] };
  }

  // ---- save / restore: the whole run, including enemies and broken walls ----
  function serialize() { return S && screen === 'play' ? JSON.parse(JSON.stringify(S)) : null; }
  function restore(data) {
    if (!data || data.v !== 1 || !data.player || !data.core || !Array.isArray(data.enemies) || !Array.isArray(data.walls)) return false;
    S = JSON.parse(JSON.stringify(data));
    S.powerups = Array.isArray(S.powerups) ? S.powerups : [];
    bullets = [];
    screen = 'play';
    return true;
  }
  function checkpoint() {
    FA.save.checkpoint('checkpoint', serialize()).then(function () { hasSave = true; flash('Checkpoint saved'); }, function () { flash('Checkpoint could not be saved'); });
  }

  function flash(text) { note = text; noteUntil = performance.now() + 2200; }

  function beep(freq, len) {
    if (muted) return;
    try {
      audioCtx = audioCtx || new (window.AudioContext || window.webkitAudioContext)();
      var o = audioCtx.createOscillator(), g = audioCtx.createGain();
      o.frequency.value = freq; o.type = 'square'; g.gain.value = 0.03;
      o.connect(g); g.connect(audioCtx.destination); o.start(); o.stop(audioCtx.currentTime + len);
    } catch (e) { /* audio unavailable */ }
  }

  function startWave() {
    S.wave++;
    S.toSpawn = 4 + S.wave * 2;
    S.spawnIn = 0.5;
    S.coreHitThisWave = false;
    if (S.wave % 2 === 0) S.powerups.push({ x: 120 + Math.random() * (W - 240), y: 80 + Math.random() * (H - 160), type: Math.random() < 0.5 ? 'rapid' : 'shield' });
    checkpoint();
  }

  function spawnEnemy() {
    var side = Math.floor(Math.random() * 4), x, y;
    if (side === 0) { x = Math.random() * W; y = -20; } else if (side === 1) { x = W + 20; y = Math.random() * H; }
    else if (side === 2) { x = Math.random() * W; y = H + 20; } else { x = -20; y = Math.random() * H; }
    var tough = S.wave > 2 && Math.random() < 0.25;
    S.enemies.push({ x: x, y: y, hp: tough ? 3 : 1, tough: tough, speed: (tough ? 38 : 55) + S.wave * 3 });
  }

  function newGame() {
    S = newState(); bullets = []; screen = 'play';
    FA.session.start().catch(function () {});
    startWave();
  }

  function gameOver() {
    screen = 'over';
    beep(110, 0.4);
    var final = S.score;
    FA.session.end({ score: final }).then(function () { bestScore = FA.score.best(); }, function () {});
    // The finished run is no longer resumable.
    FA.save.delete('autosave').catch(function () {});
    FA.save.delete('checkpoint').then(function () { hasSave = false; }, function () {});
  }

  function update(dt) {
    var p = S.player;
    var mx = FA.input.get('MOVE_X'), my = FA.input.get('MOVE_Y');
    var len = Math.hypot(mx, my);
    if (len > 1) { mx /= len; my /= len; }
    p.x = Math.max(14, Math.min(W - 14, p.x + mx * 210 * dt));
    p.y = Math.max(14, Math.min(H - 14, p.y + my * 210 * dt));
    var ax = FA.input.get('AIM_X'), ay = FA.input.get('AIM_Y');
    if (Math.hypot(ax, ay) > 0.3) { p.angle = Math.atan2(ay, ax); mouse.active = false; }
    else if (mouse.active) p.angle = Math.atan2(mouse.y - p.y, mouse.x - p.x);
    else if (len > 0.3) p.angle = Math.atan2(my, mx);

    p.cd -= dt; p.rapid = Math.max(0, p.rapid - dt); p.shield = Math.max(0, p.shield - dt);
    if ((FA.input.pressed('ACTION_PRIMARY') || mouse.down) && p.cd <= 0) {
      p.cd = p.rapid > 0 ? 0.09 : 0.22;
      bullets.push({ x: p.x + Math.cos(p.angle) * 16, y: p.y + Math.sin(p.angle) * 16, vx: Math.cos(p.angle) * 520, vy: Math.sin(p.angle) * 520, life: 1.2 });
      beep(660, 0.04);
    }

    if (S.toSpawn > 0) {
      S.spawnIn -= dt;
      if (S.spawnIn <= 0) { spawnEnemy(); S.toSpawn--; S.spawnIn = Math.max(0.25, 1.1 - S.wave * 0.06); }
    }

    bullets.forEach(function (b) { b.x += b.vx * dt; b.y += b.vy * dt; b.life -= dt; });
    S.enemies.forEach(function (e) {
      var tx = W / 2, ty = H / 2;
      if (Math.hypot(p.x - e.x, p.y - e.y) < 140) { tx = p.x; ty = p.y; }
      var d = Math.hypot(tx - e.x, ty - e.y) || 1;
      var nx = e.x + (tx - e.x) / d * e.speed * dt, ny = e.y + (ty - e.y) / d * e.speed * dt;
      var blocked = null;
      for (var i = 0; i < S.walls.length; i++) {
        var w = S.walls[i];
        if (w.hp > 0 && Math.abs(nx - w.x) < CELL / 2 + 8 && Math.abs(ny - w.y) < CELL / 2 + 8) { blocked = w; break; }
      }
      if (blocked) { e.chew = (e.chew || 0) + dt; if (e.chew > 0.6) { e.chew = 0; blocked.hp--; } }
      else { e.x = nx; e.y = ny; }
      if (Math.hypot(e.x - W / 2, e.y - H / 2) < 30) { S.core.hp -= e.tough ? 14 : 8; S.coreHitThisWave = true; e.hp = 0; beep(180, 0.1); }
      else if (Math.hypot(e.x - p.x, e.y - p.y) < 20) { if (p.shield <= 0) p.hp -= e.tough ? 16 : 10; e.hp = 0; beep(220, 0.08); }
    });
    bullets.forEach(function (b) {
      if (b.life <= 0) return;
      for (var i = 0; i < S.enemies.length; i++) {
        var e = S.enemies[i];
        if (e.hp > 0 && Math.hypot(e.x - b.x, e.y - b.y) < (e.tough ? 16 : 12)) {
          e.hp--; b.life = 0;
          if (e.hp <= 0) { S.score += e.tough ? 30 : 10; beep(440, 0.05); }
          return;
        }
      }
      for (var j = 0; j < S.walls.length; j++) {
        var w = S.walls[j];
        if (w.hp > 0 && Math.abs(b.x - w.x) < CELL / 2 && Math.abs(b.y - w.y) < CELL / 2) { b.life = 0; return; }
      }
    });
    S.enemies = S.enemies.filter(function (e) { return e.hp > 0; });
    bullets = bullets.filter(function (b) { return b.life > 0 && b.x > -20 && b.x < W + 20 && b.y > -20 && b.y < H + 20; });
    S.powerups = S.powerups.filter(function (u) {
      if (Math.hypot(u.x - p.x, u.y - p.y) > 22) return true;
      if (u.type === 'rapid') p.rapid = 8; else p.shield = 8;
      flash(u.type === 'rapid' ? 'Rapid fire' : 'Shield up'); beep(880, 0.1);
      return false;
    });

    if (S.core.hp <= 0 || p.hp <= 0) { S.core.hp = Math.max(0, S.core.hp); p.hp = Math.max(0, p.hp); gameOver(); return; }
    if (S.toSpawn === 0 && S.enemies.length === 0) {
      S.score += 50 * S.wave;
      FA.score.submit(S.score).catch(function () {});
      if (S.wave === 1) unlock('first_wave');
      if (S.wave + 1 >= 5) unlock('wave_5');
      if (!S.coreHitThisWave) unlock('untouched');
      startWave();
    }
  }
  function unlock(id) { FA.achievement.unlock(id).catch(function () {}); }

  // ---- rendering ----
  function resize() {
    var dpr = Math.min(window.devicePixelRatio || 1, 2);
    canvas.width = Math.floor(window.innerWidth * dpr); canvas.height = Math.floor(window.innerHeight * dpr);
    scale = Math.min(canvas.width / W, canvas.height / H);
    ox = (canvas.width - W * scale) / 2; oy = (canvas.height - H * scale) / 2;
  }
  function bar(x, y, w, v, color, label) {
    ctx.fillStyle = '#131a2a'; ctx.fillRect(x, y, w, 10);
    ctx.fillStyle = color; ctx.fillRect(x, y, w * Math.max(0, v) / 100, 10);
    ctx.fillStyle = '#9fb3d9'; ctx.font = '12px system-ui, sans-serif'; ctx.textAlign = 'left'; ctx.fillText(label, x, y - 4);
  }
  function text(t, x, y, size, color, align) {
    ctx.font = '600 ' + size + 'px system-ui, sans-serif'; ctx.fillStyle = color || '#e8f0ff'; ctx.textAlign = align || 'center'; ctx.fillText(t, x, y);
  }
  function draw() {
    ctx.setTransform(1, 0, 0, 1, 0, 0);
    ctx.fillStyle = '#05070d'; ctx.fillRect(0, 0, canvas.width, canvas.height);
    ctx.setTransform(scale, 0, 0, scale, ox, oy);
    ctx.fillStyle = '#080c16'; ctx.fillRect(0, 0, W, H);
    ctx.strokeStyle = '#111a2e'; ctx.lineWidth = 1; ctx.beginPath();
    for (var gx = 0; gx <= W; gx += CELL) { ctx.moveTo(gx, 0); ctx.lineTo(gx, H); }
    for (var gy = 0; gy <= H; gy += CELL) { ctx.moveTo(0, gy); ctx.lineTo(W, gy); }
    ctx.stroke();
    if (S) {
      S.walls.forEach(function (w) {
        if (w.hp <= 0) return;
        ctx.fillStyle = ['', '#3b2a52', '#5a3f86', '#7b5bd0'][w.hp]; ctx.fillRect(w.x - CELL / 2 + 2, w.y - CELL / 2 + 2, CELL - 4, CELL - 4);
      });
      ctx.fillStyle = '#19e0c8'; ctx.beginPath(); ctx.arc(W / 2, H / 2, 20, 0, Math.PI * 2); ctx.fill();
      ctx.strokeStyle = '#0c6e63'; ctx.lineWidth = 4; ctx.beginPath(); ctx.arc(W / 2, H / 2, 27, 0, Math.PI * 2 * S.core.hp / 100); ctx.stroke();
      S.powerups.forEach(function (u) { ctx.fillStyle = u.type === 'rapid' ? '#ffd24c' : '#4cc2ff'; ctx.beginPath(); ctx.arc(u.x, u.y, 9, 0, Math.PI * 2); ctx.fill(); });
      S.enemies.forEach(function (e) { ctx.fillStyle = e.tough ? '#ff4c7a' : '#ff8a4c'; var r = e.tough ? 14 : 10; ctx.fillRect(e.x - r, e.y - r, r * 2, r * 2); });
      ctx.fillStyle = '#fff6a8'; bullets.forEach(function (b) { ctx.fillRect(b.x - 2, b.y - 2, 4, 4); });
      var p = S.player;
      ctx.save(); ctx.translate(p.x, p.y); ctx.rotate(p.angle);
      if (p.shield > 0) { ctx.strokeStyle = '#4cc2ff'; ctx.lineWidth = 2; ctx.beginPath(); ctx.arc(0, 0, 20, 0, Math.PI * 2); ctx.stroke(); }
      ctx.fillStyle = '#e8f0ff'; ctx.beginPath(); ctx.moveTo(16, 0); ctx.lineTo(-11, -10); ctx.lineTo(-6, 0); ctx.lineTo(-11, 10); ctx.closePath(); ctx.fill();
      ctx.restore();
      bar(16, 26, 150, p.hp, '#5bd68a', 'Hull'); bar(184, 26, 150, S.core.hp, '#19e0c8', 'Core');
      text('Wave ' + S.wave, W / 2, 30, 18); text(String(S.score), W - 16, 30, 20, '#ffd24c', 'right');
    }
    if (screen === 'title') {
      text('GRIDLINE BASTION', W / 2, H / 2 - 60, 44);
      text(hasSave ? 'Enter / A: continue    N / B: new game' : 'Press Enter or A to start', W / 2, H / 2 + 60, 20, '#9fb3d9');
      text('Move: WASD or left stick   Aim: mouse or right stick   Fire: Space, click or RT', W / 2, H - 40, 14, '#63759c');
      if (bestScore !== null) text('Best ' + bestScore, W / 2, H / 2 + 96, 16, '#ffd24c');
    } else if (screen === 'over') {
      ctx.fillStyle = 'rgba(5,7,13,0.78)'; ctx.fillRect(0, 0, W, H);
      text('THE GRID FELL', W / 2, H / 2 - 30, 40, '#ff4c7a');
      text('Score ' + S.score + '   Wave ' + S.wave, W / 2, H / 2 + 14, 22);
      text('Press Enter or A to play again', W / 2, H / 2 + 58, 18, '#9fb3d9');
    } else if (paused) {
      ctx.fillStyle = 'rgba(5,7,13,0.7)'; ctx.fillRect(0, 0, W, H);
      text('PAUSED', W / 2, H / 2, 36);
    }
    if (performance.now() < noteUntil) text(note, W / 2, H - 22, 15, '#9fb3d9');
  }

  var last = 0;
  function frame(t) {
    requestAnimationFrame(frame);
    var dt = Math.min(0.05, (t - last) / 1000 || 0); last = t;
    if (screen === 'play') {
      if (FA.input.justPressed('PAUSE')) setPaused(!paused);
      if (!paused) update(dt);
    } else if (screen === 'title') {
      if (FA.input.justPressed('CONFIRM')) { if (hasSave) continueGame(); else newGame(); }
      else if (hasSave && FA.input.justPressed('BACK')) newGame();
    } else if (FA.input.justPressed('CONFIRM')) newGame();
    draw();
  }
  function setPaused(p) { paused = p; }

  function continueGame() {
    FA.save.list().then(function (list) {
      var ok = list.filter(function (s) { return s.compatible; })[0];
      if (!ok) return newGame();
      return FA.save.get(ok.slot).then(function (data) { if (restore(data)) { flash('Progress restored'); FA.session.start().catch(function () {}); } else newGame(); });
    }).catch(newGame);
  }

  canvas.addEventListener('pointermove', function (e) {
    var dpr = canvas.width / canvas.clientWidth;
    mouse.x = (e.offsetX * dpr - ox) / scale; mouse.y = (e.offsetY * dpr - oy) / scale; mouse.active = true;
  });
  canvas.addEventListener('pointerdown', function () { mouse.down = true; });
  window.addEventListener('pointerup', function () { mouse.down = false; });
  window.addEventListener('keydown', function (e) { if (e.code === 'KeyN' && screen === 'title') newGame(); });
  window.addEventListener('resize', resize);
  resize();

  FA.init({ gameId: 'gridline-bastion', saveSchemaVersion: 1 }).then(function (platform) {
    FA.lifecycle.onPause(function () { setPaused(true); if (audioCtx) audioCtx.suspend(); });
    FA.lifecycle.onResume(function () { setPaused(false); if (audioCtx) audioCtx.resume(); });
    FA.audio.onChange(function (a) { muted = a.muted; });
    // Autosave the full run every 10 seconds while playing.
    stopAutosave = FA.save.autosave('autosave', serialize, { interval: 10000 });
    window.addEventListener('pagehide', function () { if (stopAutosave) stopAutosave.flush(); });

    return FA.save.list().then(function (list) {
      hasSave = list.some(function (s) { return s.compatible; });
      if (platform.launch.mode === 'continue' && platform.launch.slot && platform.mode === 'flyarcade') {
        return FA.save.get(platform.launch.slot).then(function (data) { if (restore(data)) { flash('Progress restored'); return FA.session.start(); } });
      }
    });
  }).catch(function (err) {
    console.warn('FlyArcade SDK unavailable, playing without saves:', err);
  }).then(function () {
    FA.session.ready().catch(function () {});
    requestAnimationFrame(frame);
  });

  // Small hooks used by automated tests; they do not affect normal play.
  window.GridlineBastion = {
    state: function () { return S; }, screen: function () { return screen; },
    start: newGame, clearWave: function () { if (S) { S.enemies = []; S.toSpawn = 0; } },
    damageCore: function (n) { if (S) S.core.hp -= n; }
  };
})();
