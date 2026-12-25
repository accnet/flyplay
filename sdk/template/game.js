// FlyArcade starter game. Replace the game logic, keep the SDK calls.
(async function () {
  'use strict';
  const canvas = document.getElementById('game');
  const ctx = canvas.getContext('2d');
  const W = 800, H = 450;

  // The state you want to survive closing the browser. Keep it plain JSON.
  let state = { level: 1, score: 0, x: W / 2, stars: [] };
  let paused = false;

  // 1. Connect. Inside FlyArcade this talks to the launcher; anywhere else
  //    it silently falls back to local storage.
  const platform = await FlyArcade.init({ gameId: 'my-first-game', saveSchemaVersion: 1 });

  // 2. Pause when the launcher (or a hidden tab) asks.
  FlyArcade.lifecycle.onPause(() => { paused = true; });
  FlyArcade.lifecycle.onResume(() => { paused = false; });

  // 3. Continue from the last save when the player chose "Continue".
  if (platform.launch.mode === 'continue' && platform.launch.slot) {
    const saved = await FlyArcade.save.get(platform.launch.slot).catch(() => null);
    if (saved && typeof saved.score === 'number') state = saved;
  }

  // 4. Autosave: the SDK calls this at most every 10 s and only stores changes.
  FlyArcade.save.autosave('autosave', () => state, { interval: 10000 });

  function levelUp() {
    state.level++;
    FlyArcade.score.submit(state.score).catch(() => {});
    FlyArcade.save.checkpoint('checkpoint', state).catch(() => {});
  }

  function update(dt) {
    // 5. Semantic input: works with keyboard (A/D, arrows) and any mapped controller.
    state.x = Math.max(30, Math.min(W - 30, state.x + FlyArcade.input.get('MOVE_X') * 380 * dt));
    if (Math.random() < dt * (0.8 + state.level * 0.2)) state.stars.push({ x: 20 + Math.random() * (W - 40), y: -10 });
    for (const s of state.stars) s.y += (120 + state.level * 20) * dt;
    state.stars = state.stars.filter((s) => {
      if (s.y > H - 40 && Math.abs(s.x - state.x) < 36) {
        state.score += 10;
        if (state.score % 100 === 0) levelUp();
        return false;
      }
      return s.y < H + 10;
    });
  }

  function draw() {
    canvas.width = window.innerWidth; canvas.height = window.innerHeight;
    const k = Math.min(canvas.width / W, canvas.height / H);
    ctx.setTransform(k, 0, 0, k, (canvas.width - W * k) / 2, (canvas.height - H * k) / 2);
    ctx.fillStyle = '#111624'; ctx.fillRect(0, 0, W, H);
    ctx.fillStyle = '#ffd24c'; for (const s of state.stars) ctx.fillRect(s.x - 5, s.y - 5, 10, 10);
    ctx.fillStyle = '#4cc2ff'; ctx.fillRect(state.x - 30, H - 34, 60, 12);
    ctx.fillStyle = '#e8f0ff'; ctx.font = '18px system-ui, sans-serif';
    ctx.fillText('Score ' + state.score + '   Level ' + state.level + (paused ? '   PAUSED' : ''), 16, 28);
  }

  let last = performance.now();
  function frame(t) {
    const dt = Math.min(0.05, (t - last) / 1000); last = t;
    if (FlyArcade.input.justPressed('PAUSE')) paused = !paused;
    if (!paused) update(dt);
    draw();
    requestAnimationFrame(frame);
  }

  // 6. Tell the launcher the game is playable.
  FlyArcade.session.ready().catch(() => {});
  requestAnimationFrame(frame);
})();
