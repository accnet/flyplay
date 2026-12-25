// SDK unit tests. Run: node --test sdk/test/sdk.test.cjs
// The SDK is loaded into a fresh VM context per test with a minimal fake
// window, so no browser is needed. Browser behaviour is covered by e2e/run.cjs.
'use strict';
const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');
const { MessageChannel } = require('node:worker_threads');

const SRC = fs.readFileSync(path.join(__dirname, '..', 'flyarcade.js'), 'utf8');
const open = [];
test.afterEach(() => { while (open.length) open.pop().close(); });
const tick = (ms) => new Promise((r) => setTimeout(r, ms || 5));

function makeStorage(broken) {
  const m = new Map();
  if (broken) {
    const fail = () => { throw new Error('SecurityError'); };
    return { getItem: fail, setItem: fail, removeItem: fail };
  }
  return { getItem: (k) => (m.has(k) ? m.get(k) : null), setItem: (k, v) => m.set(k, String(v)), removeItem: (k) => m.delete(k), _m: m };
}

// load returns {FlyArcade, win, host}. host is the fake launcher (or null when standalone).
function load(opts) {
  opts = opts || {};
  const listeners = {};
  const win = {
    addEventListener: (t, fn) => (listeners[t] = listeners[t] || []).push(fn),
    removeEventListener: (t, fn) => { const l = listeners[t] || []; const i = l.indexOf(fn); if (i >= 0) l.splice(i, 1); },
    dispatch: (t, ev) => (listeners[t] || []).slice().forEach((fn) => fn(ev)),
    listenerCount: (t) => (listeners[t] || []).length,
    localStorage: opts.storage || makeStorage(opts.brokenStorage),
    location: { pathname: '/games/test/index.html' },
    navigator: { getGamepads: () => opts.pads || [] },
    performance: { now: () => Number(process.hrtime.bigint() / 1000000n) },
  };
  let host = null;
  if (opts.embedded) {
    host = { hello: [], requests: [], port: null, channels: [] };
    host.welcome = (over, source) => {
      const ch = new MessageChannel();
      host.channels.push(ch);
      ch.port1.unref(); ch.port2.unref();
      host.port = ch.port1;
      ch.port1.on('message', (m) => {
        host.requests.push(m);
        if (host.onRequest) host.onRequest(m, (reply) => ch.port1.postMessage(reply));
      });
      const data = Object.assign({ flyarcade: 'welcome', protocol: 1, platform: opts.platform || {
        host: { name: 'FlyArcade', version: '1.0.0' }, player: { name: 'Ada', guest: true },
        game: { id: 'g1', title: 'T', version: '1.2.0', saveSchemaVersion: 3 }, launch: { mode: 'continue', slot: 'checkpoint' },
        limits: { saveBytes: 64, saveSlots: 4 } } }, over || {});
      win.dispatch('message', { source: source === undefined ? win.parent : source, data, ports: over && over.noPort ? [] : [ch.port2] });
    };
    host.close = () => host.channels.forEach((c) => { c.port1.close(); c.port2.close(); });
    open.push(host);
    win.parent = { postMessage: (m, target) => { host.hello.push({ m, target }); if (opts.autoWelcome !== false) setTimeout(() => host.welcome(), 0); } };
  } else {
    win.parent = win; // top-level document
  }
  const doc = { title: 'Doc Title', hidden: false, addEventListener: (t, fn) => (doc._l = fn) };
  const ctx = vm.createContext({ window: win, document: doc, setTimeout, clearTimeout, setInterval, clearInterval, console: { error() {} }, Promise, JSON, Math, Date, Number, Object, Array, String, Error });
  vm.runInContext(SRC, ctx);
  return { FlyArcade: ctx.FlyArcade, win, host, doc };
}

async function rejects(promise, code) {
  let err = null;
  try { await promise; } catch (e) { err = e; }
  assert.ok(err, 'expected rejection with code ' + code);
  assert.equal(err.code, code);
  assert.equal(err.name, 'FlyArcadeError');
}

// Default fake launcher behaviour: an in-memory store.
function serve(host) {
  const saves = {};
  let best = null;
  host.onRequest = (m, reply) => {
    const p = m.params || {};
    switch (m.method) {
      case 'score.submit': { const isBest = best === null || p.value > best; if (isBest) best = p.value; return reply({ id: m.id, ok: true, result: { value: p.value, best, isBest } }); }
      case 'save.set': saves[p.slot] = { slot: p.slot, data: p.data, kind: p.kind, schemaVersion: 3, compatible: true, updatedAt: 1 }; return reply({ id: m.id, ok: true, result: { slot: p.slot, updatedAt: 1 } });
      case 'save.get': return reply({ id: m.id, ok: true, result: saves[p.slot] || null });
      case 'save.fail': return reply({ id: m.id, ok: false, error: { code: 'too_large', message: 'nope' } });
      default: return reply({ id: m.id, ok: true, result: null });
    }
  };
}

test('handshake: connects through a transferred port and exposes the platform', async () => {
  const { FlyArcade, host, win } = load({ embedded: true });
  serve(host);
  assert.equal(FlyArcade.mode(), 'none');
  const p = await FlyArcade.init();
  assert.equal(host.hello.length, 1);
  assert.deepEqual(JSON.parse(JSON.stringify(host.hello[0].m)), { flyarcade: 'hello', protocol: 1, sdkVersion: FlyArcade.VERSION });
  assert.equal(FlyArcade.mode(), 'flyarcade');
  assert.equal(FlyArcade.isEmbedded(), true);
  assert.equal(p.player.name, 'Ada');
  assert.equal(p.player.guest, true);
  assert.equal(p.game.saveSchemaVersion, 3);
  assert.equal(p.launch.mode, 'continue');
  assert.equal(p.launch.slot, 'checkpoint');
  assert.equal(FlyArcade.save.schemaVersion(), 3);
  assert.equal(win.listenerCount('message'), 0, 'handshake listener must be removed');
  assert.equal(await FlyArcade.init(), p, 'init is idempotent');
  assert.equal(host.hello.length, 1);
  host.close();
});

test('handshake: ignores welcomes from other windows, wrong protocol or without a port', async () => {
  const { FlyArcade, host } = load({ embedded: true, autoWelcome: false });
  const init = FlyArcade.init({ connectTimeout: 80 });
  await tick();
  host.welcome({}, { some: 'other window' }); // not the parent
  host.welcome({ protocol: 2 });
  host.welcome({ noPort: true });
  host.welcome({ flyarcade: 'welcome', platform: 'nope' });
  const p = await init;
  assert.equal(p.mode, 'standalone', 'none of the forged welcomes may be accepted');
  host.close();
});

test('handshake: falls back to standalone when the parent never answers or rejects', async () => {
  let a = load({ embedded: true, autoWelcome: false });
  const t0 = Date.now();
  assert.equal((await a.FlyArcade.init({ connectTimeout: 40 })).mode, 'standalone');
  assert.ok(Date.now() - t0 < 1000);
  a = load({ embedded: true, autoWelcome: false });
  const init = a.FlyArcade.init({ connectTimeout: 5000 });
  await tick();
  a.win.dispatch('message', { source: a.win.parent, data: { flyarcade: 'reject' }, ports: [] });
  assert.equal((await init).mode, 'standalone');
});

test('standalone: full API works without FlyArcade', async () => {
  const storage = makeStorage();
  let { FlyArcade } = load({ storage });
  const p = await FlyArcade.init({ gameId: 'solo', saveSchemaVersion: 2 });
  assert.equal(p.mode, 'standalone');
  assert.equal(p.launch.mode, 'new');
  assert.equal(FlyArcade.isEmbedded(), false);

  assert.deepEqual(JSON.parse(JSON.stringify(await FlyArcade.score.submit(10.4))), { value: 10, best: 10, isBest: true });
  assert.equal((await FlyArcade.score.submit(4)).isBest, false);
  assert.equal(FlyArcade.score.best(), 10);

  await FlyArcade.save.checkpoint('checkpoint', { wave: 3, items: ['a'] });
  assert.deepEqual(JSON.parse(JSON.stringify(await FlyArcade.save.get('checkpoint'))), { wave: 3, items: ['a'] });
  const meta = await FlyArcade.save.get('checkpoint', { meta: true });
  assert.equal(meta.kind, 'checkpoint');
  assert.equal(meta.schemaVersion, 2);
  assert.equal(meta.compatible, true);
  assert.equal(await FlyArcade.save.get('empty'), null);
  assert.equal((await FlyArcade.save.list()).length, 1);

  assert.equal((await FlyArcade.achievement.unlock('first-win')).new, true);
  assert.equal((await FlyArcade.achievement.unlock('first-win')).new, false);
  assert.equal((await FlyArcade.achievement.list()).length, 1);
  assert.equal(await FlyArcade.session.ready(), null);
  await FlyArcade.session.end({ score: 99 });
  assert.equal(FlyArcade.score.best(), 99);

  // A later visit offers "continue" and sees the same data.
  FlyArcade = load({ storage }).FlyArcade;
  const again = await FlyArcade.init({ gameId: 'solo', saveSchemaVersion: 2 });
  assert.equal(again.launch.mode, 'continue');
  assert.equal(again.launch.slot, 'checkpoint');
  assert.equal(FlyArcade.score.best(), 99);

  // A newer save schema does not receive the old save unless asked.
  FlyArcade = load({ storage }).FlyArcade;
  const v3 = await FlyArcade.init({ gameId: 'solo', saveSchemaVersion: 3 });
  assert.equal(v3.launch.mode, 'new');
  assert.equal(await FlyArcade.save.get('checkpoint'), null);
  const old = await FlyArcade.save.get('checkpoint', { anyVersion: true, meta: true });
  assert.equal(old.compatible, false);
  assert.equal(old.data.wave, 3);

  assert.equal((await FlyArcade.save.delete('checkpoint')).deleted, true);
  assert.equal((await FlyArcade.save.list()).length, 0);
});

test('standalone: survives blocked localStorage (memory fallback)', async () => {
  const { FlyArcade } = load({ brokenStorage: true });
  await FlyArcade.init({ gameId: 'x' });
  await FlyArcade.save.set('a', { n: 1 });
  assert.equal((await FlyArcade.save.get('a')).n, 1);
  assert.equal((await FlyArcade.score.submit(5)).best, 5);
});

test('calls before init fail clearly', async () => {
  const { FlyArcade } = load();
  await rejects(FlyArcade.score.submit(1), 'not_initialized');
  await rejects(FlyArcade.save.get('a'), 'not_initialized');
  assert.throws(() => FlyArcade.save.schemaVersion(), (e) => e.code === 'not_initialized');
});

test('embedded: score, save and load round-trip through the port', async () => {
  const { FlyArcade, host } = load({ embedded: true });
  serve(host);
  await FlyArcade.init();
  const r = await FlyArcade.score.submit(1234.6);
  assert.equal(r.best, 1235);
  assert.equal(FlyArcade.score.best(), 1235);
  await FlyArcade.save.checkpoint('checkpoint', { wave: 2 });
  assert.equal((await FlyArcade.save.get('checkpoint')).wave, 2);
  assert.equal((await FlyArcade.save.get('checkpoint', { meta: true })).kind, 'checkpoint');
  assert.equal(await FlyArcade.save.get('nothing'), null);
  const sent = host.requests.map((m) => m.method);
  assert.deepEqual(sent, ['score.submit', 'save.set', 'save.get', 'save.get', 'save.get']);
  const ids = host.requests.map((m) => m.id);
  assert.equal(new Set(ids).size, ids.length, 'request ids are unique');
  assert.ok(ids.every((i) => typeof i === 'number'));
  assert.deepEqual(JSON.parse(JSON.stringify(host.requests[1].params)), { slot: 'checkpoint', kind: 'checkpoint', data: { wave: 2 } });
  host.close();
});

test('embedded: request timeout rejects and a late reply is ignored', async () => {
  const { FlyArcade, host } = load({ embedded: true });
  let late = null;
  host.onRequest = (m, reply) => { late = () => reply({ id: m.id, ok: true, result: { best: 1 } }); };
  await FlyArcade.init({ requestTimeout: 40 });
  await rejects(FlyArcade.score.submit(1), 'timeout');
  late();
  await tick(20);
  // The connection still works afterwards.
  serve(host);
  assert.equal((await FlyArcade.score.submit(7)).best, 7);
  host.close();
});

test('embedded: host errors become FlyArcadeError with the host code', async () => {
  const { FlyArcade, host } = load({ embedded: true });
  host.onRequest = (m, reply) => {
    if (m.method === 'save.get') return reply({ id: m.id, ok: false, error: { code: 'forbidden', message: 'no' } });
    if (m.method === 'save.delete') return reply({ id: m.id, ok: false, error: 'garbage' });
    reply({ id: m.id, ok: 'yes' }); // not strictly true: must not count as success
  };
  await FlyArcade.init();
  await rejects(FlyArcade.save.get('a'), 'forbidden');
  await rejects(FlyArcade.save.delete('a'), 'error');
  await rejects(FlyArcade.score.submit(1), 'error');
  host.close();
});

test('embedded: malformed host messages are ignored', async () => {
  const { FlyArcade, host } = load({ embedded: true });
  await FlyArcade.init({ requestTimeout: 60 });
  let paused = 0;
  FlyArcade.lifecycle.onPause(() => paused++);
  for (const junk of [null, 42, 'pause', [], { event: 7 }, { id: 9999, ok: true }, { id: 'x', ok: true }, { event: 'unknown' }, { event: 'audio', data: 'loud' }, { event: 'input', data: { actions: 'x' } }]) {
    host.port.postMessage(junk);
  }
  await tick(20);
  assert.equal(paused, 0);
  assert.equal(FlyArcade.audio.volume(), 1);
  // Out-of-range values are clamped rather than trusted.
  host.port.postMessage({ event: 'input', data: { connected: true, id: 'Pad', actions: { MOVE_X: 99, MOVE_Y: 'up', JUMP: NaN, EVIL: 1 } } });
  host.port.postMessage({ event: 'audio', data: { muted: false, volume: 7 } });
  await tick(20);
  assert.equal(FlyArcade.input.get('MOVE_X'), 1);
  assert.equal(FlyArcade.input.get('MOVE_Y'), 0);
  assert.equal(FlyArcade.input.get('JUMP'), 0);
  assert.equal(Object.keys(FlyArcade.input.state()).length, 10);
  assert.equal(FlyArcade.audio.volume(), 1);
  host.close();
});

test('validation happens before anything is sent', async () => {
  const { FlyArcade, host } = load({ embedded: true });
  serve(host);
  await FlyArcade.init();
  const before = host.requests.length;
  await rejects(FlyArcade.score.submit('12'), 'invalid');
  await rejects(FlyArcade.score.submit(Infinity), 'invalid');
  await rejects(FlyArcade.save.set('bad slot!', {}), 'invalid');
  await rejects(FlyArcade.save.set('../x', {}), 'invalid');
  await rejects(FlyArcade.save.set('ok', {}, { kind: 'legacy' }), 'invalid');
  await rejects(FlyArcade.save.set('ok', undefined), 'invalid');
  const loop = {}; loop.self = loop;
  await rejects(FlyArcade.save.set('ok', loop), 'invalid');
  await rejects(FlyArcade.save.set('ok', { blob: 'x'.repeat(100) }), 'too_large'); // limit is 64 bytes in this fake platform
  await rejects(FlyArcade.achievement.unlock('Not Valid'), 'invalid');
  assert.throws(() => FlyArcade.input.get('FLY'), (e) => e.code === 'invalid');
  assert.throws(() => FlyArcade.input.setKeyboardMap({ JUMP: 'Space' }), (e) => e.code === 'invalid');
  assert.throws(() => FlyArcade.save.autosave('slot', 'not a function'), (e) => e.code === 'invalid');
  await tick(20);
  assert.equal(host.requests.length, before, 'invalid calls must not reach the launcher');
  host.close();
});

test('lifecycle: pause, resume and audio events', async () => {
  const { FlyArcade, host } = load({ embedded: true });
  serve(host);
  const log = [];
  FlyArcade.lifecycle.onPause(() => log.push('pause'));
  const off = FlyArcade.lifecycle.onResume(() => log.push('resume'));
  FlyArcade.audio.onChange((a) => log.push('audio:' + a.muted + ':' + a.volume));
  await FlyArcade.init();
  await tick(20);
  const reg = host.requests.filter((m) => m.method === 'lifecycle.register');
  assert.ok(reg.length >= 1, 'the game tells the launcher it handles pause');
  assert.equal(reg[reg.length - 1].params.pause, true);
  host.port.postMessage({ event: 'pause' });
  host.port.postMessage({ event: 'pause' }); // duplicate
  host.port.postMessage({ event: 'audio', data: { muted: true, volume: 0.5 } });
  await tick(20);
  assert.equal(FlyArcade.lifecycle.isPaused(), true);
  assert.equal(FlyArcade.audio.muted(), true);
  assert.equal(FlyArcade.audio.volume(), 0);
  off();
  host.port.postMessage({ event: 'resume' });
  await tick(20);
  assert.deepEqual(log, ['pause', 'audio:true:0.5']);
  assert.equal(FlyArcade.lifecycle.isPaused(), false);
  host.close();
});

test('standalone: page visibility pauses the game', async () => {
  const { FlyArcade, doc } = load();
  let n = 0;
  FlyArcade.lifecycle.onPause(() => n++);
  await FlyArcade.init();
  doc.hidden = true; doc._l();
  assert.equal(n, 1);
  assert.equal(FlyArcade.lifecycle.isPaused(), true);
  doc.hidden = false; doc._l();
  assert.equal(FlyArcade.lifecycle.isPaused(), false);
});

test('input: keyboard fallback maps keys to semantic actions', async () => {
  const { FlyArcade, win } = load();
  await FlyArcade.init();
  const key = (type, code, extra) => { const e = Object.assign({ code, target: { tagName: 'CANVAS' }, prevented: false, preventDefault() { this.prevented = true; } }, extra || {}); win.dispatch(type, e); return e; };
  assert.equal(FlyArcade.input.get('MOVE_X'), 0);
  assert.equal(key('keydown', 'ArrowLeft').prevented, true, 'mapped keys do not scroll the page');
  assert.equal(FlyArcade.input.get('MOVE_X'), -1);
  key('keydown', 'KeyD');
  assert.equal(FlyArcade.input.get('MOVE_X'), 0, 'opposite keys cancel');
  key('keyup', 'ArrowLeft');
  assert.equal(FlyArcade.input.get('MOVE_X'), 1);
  key('keydown', 'Space');
  assert.equal(FlyArcade.input.pressed('JUMP'), true);
  assert.equal(FlyArcade.input.justPressed('JUMP'), true);
  assert.equal(FlyArcade.input.justPressed('JUMP'), false, 'one edge per press');
  key('keyup', 'Space'); key('keydown', 'Space');
  assert.equal(FlyArcade.input.justPressed('JUMP'), true);
  // Typing in a form field is not game input; unmapped keys are left alone.
  key('keydown', 'Enter', { target: { tagName: 'INPUT' } });
  assert.equal(FlyArcade.input.get('CONFIRM'), 0);
  assert.equal(key('keydown', 'KeyQ').prevented, false);
  // Losing focus releases everything (no stuck keys).
  win.dispatch('blur', {});
  assert.equal(FlyArcade.input.get('MOVE_X'), 0);
  // Remapping.
  FlyArcade.input.setKeyboardMap({ JUMP: ['KeyQ'], MOVE_X: { neg: ['KeyH'], pos: ['KeyL'] } });
  key('keydown', 'KeyQ'); key('keydown', 'KeyL');
  assert.equal(FlyArcade.input.get('JUMP'), 1);
  assert.equal(FlyArcade.input.get('MOVE_X'), 1);
  assert.equal(FlyArcade.input.ACTIONS.length, 10);
});

test('input: launcher gamepad actions merge with the keyboard', async () => {
  const { FlyArcade, host, win } = load({ embedded: true });
  serve(host);
  await FlyArcade.init();
  assert.equal(FlyArcade.input.gamepadConnected(), false);
  host.port.postMessage({ event: 'input', data: { connected: true, id: 'Test Pad', actions: { MOVE_X: 0.6, AIM_Y: -0.25, ACTION_PRIMARY: 1 } } });
  await tick(20);
  assert.equal(FlyArcade.input.gamepadConnected(), true);
  assert.equal(FlyArcade.input.gamepadName(), 'Test Pad');
  assert.equal(FlyArcade.input.get('MOVE_X'), 0.6);
  assert.equal(FlyArcade.input.get('AIM_Y'), -0.25);
  assert.equal(FlyArcade.input.justPressed('ACTION_PRIMARY'), true);
  assert.equal(FlyArcade.input.justPressed('ACTION_PRIMARY'), false);
  win.dispatch('keydown', { code: 'ArrowLeft', target: {}, preventDefault() {} });
  assert.equal(FlyArcade.input.get('MOVE_X'), -1, 'the stronger input wins');
  host.port.postMessage({ event: 'input', data: { connected: false, actions: {} } });
  await tick(20);
  assert.equal(FlyArcade.input.gamepadConnected(), false);
  assert.equal(FlyArcade.input.get('ACTION_PRIMARY'), 0);
  host.close();
});

test('input: standalone reads a standard-layout gamepad with a dead zone', async () => {
  const btn = (p) => ({ pressed: !!p, value: p ? 1 : 0 });
  const pad = { connected: true, id: 'Std Pad', axes: [0.1, 0, 0, -1], buttons: Array.from({ length: 17 }, () => btn(false)) };
  const { FlyArcade } = load({ pads: [null, pad] });
  await FlyArcade.init();
  assert.equal(FlyArcade.input.gamepadConnected(), true);
  assert.equal(FlyArcade.input.get('MOVE_X'), 0, 'stick drift inside the dead zone is ignored');
  assert.equal(FlyArcade.input.get('AIM_Y'), -1);
  pad.buttons[0] = btn(true); pad.buttons[14] = btn(true);
  await tick(20);
  assert.equal(FlyArcade.input.get('JUMP'), 1);
  assert.equal(FlyArcade.input.get('MOVE_X'), -1, 'd-pad overrides the stick');
});

test('autosave: writes only when state changed, never while paused, and can be stopped', async () => {
  const { FlyArcade, host } = load({ embedded: true, platform: { game: { saveSchemaVersion: 1 }, limits: { saveBytes: 4096, saveSlots: 4 } } });
  serve(host);
  await FlyArcade.init();
  let state = { n: 1 };
  const stop = FlyArcade.save.autosave('auto', () => state);
  const sets = () => host.requests.filter((m) => m.method === 'save.set');
  stop.flush(); await tick(20);
  stop.flush(); await tick(20);
  assert.equal(sets().length, 1, 'unchanged state is not written again');
  assert.equal(sets()[0].params.kind, 'auto');
  state = { n: 2 };
  host.port.postMessage({ event: 'pause' }); await tick(20);
  stop.flush(); await tick(20);
  assert.equal(sets().length, 1, 'nothing is written while paused');
  host.port.postMessage({ event: 'resume' }); await tick(20);
  stop.flush(); await tick(20);
  assert.equal(sets().length, 2);
  state = null;
  stop.flush(); await tick(20);
  assert.equal(sets().length, 2, 'null state skips the save');
  stop();
  host.close();
});
