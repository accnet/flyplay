// End-to-end test of FlyPlay with a real browser (Playwright + Chromium).
// Starts its own server on throwaway ports with a temporary data directory.
//   sh scripts/build-examples.sh && go build -o flyplay ./cmd/flyplay && node e2e/run.cjs
const { chromium } = require('playwright');
const { spawn, execFileSync } = require('node:child_process');
const fs = require('node:fs');
const os = require('node:os');
const path = require('node:path');
const assert = require('node:assert/strict');

const root = path.resolve(__dirname, '..');
const out = path.join(__dirname, '.out');
const ex = path.join(root, 'dist', 'examples');
const PORT = 18484, GPORT = 18485;
const APP = `http://127.0.0.1:${PORT}`, GAME = `http://127.0.0.1:${GPORT}`;
const PASSWORD = 'correct horse battery';
const EMAIL = 'tu@example.com';
const shots = process.argv.includes('--shots');

const results = [];
let server, browser, logs = '';

async function step(name, fn) {
  const t = Date.now();
  try {
    await fn();
    results.push({ name, ok: true });
    console.log(`  ok   ${name} (${Date.now() - t} ms)`);
  } catch (e) {
    results.push({ name, ok: false, error: e });
    console.log(`  FAIL ${name}\n       ${String(e && e.stack || e).split('\n').slice(0, 6).join('\n       ')}`);
    throw e;
  }
}

function gameFrame(page) {
  return page.frames().find((f) => f.url().startsWith(GAME + '/g/'));
}
async function waitGameFrame(page) {
  await page.waitForFunction(() => document.querySelector('#stage iframe') && document.querySelector('#veil-loading').hidden, null, { timeout: 20000 });
  const f = gameFrame(page);
  assert.ok(f, 'game frame on the game origin');
  return f;
}
async function importFile(page, file, update) {
  await page.goto(APP + '/add' + (update ? '?update=' + update : ''));
  await page.setInputFiles('#file', file);
  await page.waitForURL(/\/import\//);
}
async function exitGame(page) {
  await page.click('#exit');
  await page.waitForURL((u) => !u.pathname.startsWith('/play/'));
}
const idFromURL = (page) => page.url().match(/\/games\/([a-z2-7]+)/)[1];

async function main() {
  fs.rmSync(out, { recursive: true, force: true });
  fs.mkdirSync(out, { recursive: true });
  const data = fs.mkdtempSync(path.join(os.tmpdir(), 'flyplay-e2e-'));
  server = spawn(path.join(root, 'flyplay'), [], {
    env: { ...process.env, FLYPLAY_DATA_DIR: data, FLYPLAY_PORT: String(PORT), FLYPLAY_GAME_PORT: String(GPORT) },
  });
  server.stderr.on('data', (d) => { logs += d; });
  for (let i = 0; i < 50; i++) {
    try { if ((await fetch(APP + '/healthz')).ok) break; } catch { /* not up yet */ }
    await new Promise((r) => setTimeout(r, 100));
  }

  browser = await chromium.launch();
  const ctx = await browser.newContext({ viewport: { width: 1440, height: 900 }, deviceScaleFactor: shots ? 2 : 1 });
  const page = await ctx.newPage();
  const consoleErrors = [];
  page.on('pageerror', (e) => consoleErrors.push(String(e)));
  const shot = async (name, p = page) => { if (shots) await p.screenshot({ path: path.join(out, name + '.png') }); };
  const ids = {};

  await step('1. first-run setup creates the owner', async () => {
    await page.goto(APP + '/');
    await page.waitForURL(/\/setup$/);
    await shot('01-setup');
    await page.fill('#name', 'Tu');
    await page.fill('#email', EMAIL);
    await page.fill('#password', PASSWORD);
    await page.fill('#password2', PASSWORD);
    await page.click('button[type=submit]');
    await page.waitForURL(APP + '/');
    assert.match(await page.textContent('.empty h2'), /library is empty/);
    await shot('02-empty-library');
    // Setup cannot be repeated.
    const again = await page.request.post(APP + '/setup', { form: { name: 'x', email: 'x@example.com', password: 'another-pass-1', password2: 'another-pass-1' }, maxRedirects: 0 });
    assert.equal(again.status(), 403);
  });

  await step('2. import games: SDK package, single HTML, multi-asset ZIP', async () => {
    await importFile(page, path.join(ex, 'gridline-bastion-1.0.0.zip'));
    assert.match(await page.textContent('body'), /Full integration/);
    assert.match(await page.textContent('.issues'), /Package is valid/);
    await shot('03-import-preview');
    await page.click('#import-form button[type=submit]');
    await page.waitForURL(/\/games\//);
    ids.bastion = idFromURL(page);
    assert.match(await page.textContent('h1'), /Gridline Bastion/);
    assert.ok(await page.locator('.detail .cover img').count(), 'manifest cover installed');

    await importFile(page, path.join(ex, 'tap-counter.html'));
    assert.match(await page.textContent('body'), /Compatibility Mode/);
    await page.click('#import-form button[type=submit]');
    await page.waitForURL(/\/games\//);
    ids.tap = idFromURL(page);

    await importFile(page, path.join(ex, 'star-courier.zip'));
    assert.equal(await page.inputValue('#entry'), 'index.html', 'single parent folder is flattened');
    await page.click('#import-form button[type=submit]');
    await page.waitForURL(/\/games\//);
    ids.courier = idFromURL(page);

    // Importing the identical package again is detected.
    await importFile(page, path.join(ex, 'gridline-bastion-1.0.0.zip'));
    assert.match(await page.textContent('.notice.warn'), /identical copy/);
    await page.click('button[form=discard]');
    await page.waitForURL(APP + '/');
    assert.equal(await page.locator('#grid .card').count(), 3);
    await shot('04-library');
  });

  await step('3. play in an isolated frame, submit a score, save a checkpoint', async () => {
    await page.goto(APP + '/play/' + ids.bastion);
    const frame = await waitGameFrame(page);
    assert.equal(await page.getAttribute('#stage iframe', 'sandbox'), 'allow-scripts allow-pointer-lock');
    assert.equal(await frame.evaluate(() => window.origin), 'null', 'game runs in an opaque origin');
    await frame.waitForFunction(() => window.FlyPlay && FlyPlay.mode() === 'flyplay');
    await frame.evaluate(() => GridlineBastion.start());
    await frame.waitForFunction(() => GridlineBastion.state().wave === 1);
    await frame.evaluate(() => GridlineBastion.clearWave());
    await frame.waitForFunction(() => GridlineBastion.state().wave === 2);
    await frame.evaluate(() => GridlineBastion.clearWave());
    await frame.waitForFunction(() => GridlineBastion.state().wave === 3);
    ids.score = await frame.evaluate(() => GridlineBastion.state().score);
    assert.ok(ids.score >= 150);
    // Pause button appears because the game registered lifecycle handlers.
    assert.equal(await page.isHidden('#btn-pause'), false);
    await page.waitForFunction(() => document.querySelector('#toasts').textContent.includes('Achievement unlocked'));
    await shot('05-player');
    await page.waitForTimeout(1200); // let the wave-3 checkpoint land
    await exitGame(page);
    assert.match(page.url(), new RegExp('/games/' + ids.bastion));
    const stats = await page.textContent('.stats');
    assert.ok(stats.includes(String(ids.score)), 'high score shown: ' + stats);
    assert.match(await page.textContent('body'), /Continue Playing/);
    assert.match(await page.textContent('body'), /Holding the Line/);
    await shot('06-game-details');
  });

  await step('4. continue after closing the browser', async () => {
    const state = await ctx.storageState();
    const ctx2 = await browser.newContext({ storageState: state, viewport: { width: 1280, height: 720 } });
    const p2 = await ctx2.newPage();
    await p2.goto(APP + '/');
    assert.match(await p2.textContent('.hero'), /Continue Playing/);
    await p2.click('.hero a.btn.primary');
    const frame = await waitGameFrame(p2);
    await frame.waitForFunction(() => window.GridlineBastion && GridlineBastion.screen() === 'play', null, { timeout: 10000 });
    const s = await frame.evaluate(() => GridlineBastion.state());
    assert.equal(s.wave, 3, 'wave restored');
    assert.equal(s.score, ids.score, 'score restored');
    assert.equal(s.walls.length, 12, 'terrain restored');
    await exitGame(p2);
    await ctx2.close();
  });

  await step('5. Compatibility Mode keeps a plain game\'s localStorage per player', async () => {
    await page.goto(APP + '/play/' + ids.tap);
    let frame = await waitGameFrame(page);
    for (let i = 0; i < 3; i++) await frame.click('#tap');
    assert.equal(await frame.textContent('#best'), '3');
    await page.waitForTimeout(3500); // debounce in shim (0.8 s) + host (2 s)
    await exitGame(page);
    await page.goto(APP + '/play/' + ids.tap);
    frame = await waitGameFrame(page);
    assert.equal(await frame.textContent('#best'), '3', 'best score survived a new session');
    await exitGame(page);
  });

  await step('6. sandbox compatibility: ES modules, fetch, dynamic import, WebAssembly, blob worker', async () => {
    await page.goto(APP + '/play/' + ids.courier);
    const frame = await waitGameFrame(page);
    await frame.waitForFunction(() => document.querySelectorAll('#checks li').length >= 6, null, { timeout: 10000 });
    const checks = await frame.$$eval('#checks li', (els) => els.map((e) => [e.dataset.check, e.dataset.ok]));
    for (const [name, ok] of checks) assert.equal(ok, 'true', name + ' works in the sandbox');
    await exitGame(page);
  });

  await step('7. hostile package cannot reach the launcher, other games or the network', async () => {
    await importFile(page, path.join(ex, 'hostile-probe.zip'));
    await page.click('#import-form button[type=submit]');
    await page.waitForURL(/\/games\//);
    ids.hostile = idFromURL(page);
    await page.goto(APP + '/play/' + ids.hostile);
    const frame = await waitGameFrame(page);
    await frame.waitForFunction(() => window.__results, null, { timeout: 20000 });
    const r = await frame.evaluate(() => window.__results);
    fs.writeFileSync(path.join(out, 'hostile-results.json'), JSON.stringify(r, null, 2));
    assert.equal(r.appOriginKnown, true, 'probe knew where the launcher is');
    for (const [k, v] of Object.entries(r)) assert.notEqual(v, 'LEAK', 'probe ' + k);
    for (const k of ['parentDom', 'parentStorage', 'cookie', 'popup', 'apiRead', 'libraryRead', 'apiWrite', 'externalFetch', 'externalImage', 'otherGame', 'traversal', 'rpcAdminMethod', 'rpcBadSlot', 'rpcUnknownMethod', 'platformLeak'])
      assert.equal(r[k], 'blocked', 'probe ' + k + ' = ' + r[k]);
    assert.equal(r.rpcForeignIds, 'scoped');
    assert.match(page.url(), /\/play\//, 'top navigation was blocked');
    await exitGame(page);
    // The spoofed ids were ignored: the probe save exists only under the hostile game.
    await page.goto(APP + '/games/' + ids.bastion);
    assert.ok(!(await page.textContent('body')).includes('probe'));
    // Still signed in: the no-cors POST /logout from the game frame did nothing.
    assert.match(await page.textContent('h1'), /Gridline Bastion/);
  });

  await step('8. update keeps saves and reports save compatibility', async () => {
    const work = fs.mkdtempSync(path.join(os.tmpdir(), 'flyplay-v2-'));
    fs.cpSync(path.join(root, 'examples', 'gridline-bastion'), work, { recursive: true });
    const mf = JSON.parse(fs.readFileSync(path.join(work, 'game.json'), 'utf8'));
    mf.version = '1.1.0'; mf.saveSchemaVersion = 2;
    fs.writeFileSync(path.join(work, 'game.json'), JSON.stringify(mf, null, 2));
    const zip = path.join(out, 'gridline-bastion-1.1.0.zip');
    execFileSync('zip', ['-qr', zip, '.'], { cwd: work });
    await importFile(page, zip, ids.bastion);
    const notice = await page.textContent('.notice.warn');
    assert.match(notice, /kept, not deleted/);
    await shot('07-update-preview');
    await page.click('#import-form button[type=submit]');
    await page.waitForURL(/\/games\//);
    assert.equal(idFromURL(page), ids.bastion, 'same game, new version');
    let body = await page.textContent('body');
    assert.match(body, /v1\.1\.0/);
    assert.match(body, /Older format/);
    assert.ok(!body.includes('Continue Playing'), 'incompatible saves are not offered');
    assert.ok(body.includes(String(ids.score)), 'high score kept');
    // Roll back: saves become loadable again.
    await page.locator('details.fold', { hasText: 'Update or export' }).locator('summary').click();
    await page.click('text=Switch to this');
    await page.waitForLoadState();
    body = await page.textContent('body');
    assert.match(body, /Continue Playing/);
    assert.match(body, /Loadable/);
  });

  let guestCtx, guest, code;
  await step('9. invitation: guest redeems a code and sees only that game', async () => {
    await page.goto(APP + '/invitations?game=' + ids.bastion);
    await page.fill('#label', 'e2e friend');
    await page.click('form[action="/invitations"] button[type=submit]');
    code = (await page.textContent('#new-code')).trim();
    assert.match(code, /^[2-9A-Z]{4}-[2-9A-Z]{4}-[2-9A-Z]{4}$/);
    await shot('08-invitation');
    assert.ok(!logs.includes(code), 'invitation code is not written to the server log');

    guestCtx = await browser.newContext({ viewport: { width: 1280, height: 720 } });
    guest = await guestCtx.newPage();
    await guest.goto(APP + '/join');
    await guest.fill('#code', 'AAAA-BBBB-CCCC');
    await guest.fill('#name', 'Minh');
    await guest.click('button[type=submit]');
    assert.match(await guest.textContent('.notice.err'), /not valid/);
    await guest.fill('#code', code.toLowerCase().replace(/-/g, ' '));
    await guest.fill('#name', 'Minh');
    await guest.click('button[type=submit]');
    await guest.waitForURL(/\/guest$/);
    assert.match(await guest.textContent('h1'), /Gridline Bastion/);
    await shot('09-guest', guest);
  });

  await step('10. guest cannot reach the library, admin pages or other games', async () => {
    const csrf = await (async () => { await guest.goto(APP + '/play/' + ids.bastion); const v = await guest.getAttribute('meta[name=csrf]', 'content'); await exitGame(guest); return v; })();
    const get = (u) => guest.request.get(APP + u, { maxRedirects: 0 });
    const post = (u, data) => guest.request.post(APP + u, { data, headers: { 'X-CSRF-Token': csrf }, maxRedirects: 0 });
    assert.equal((await get('/')).status(), 303);
    for (const u of ['/games/' + ids.bastion, '/games/' + ids.tap, '/library/grid', '/history', '/invitations', '/settings/general', '/settings/backup', '/add',
      '/games/' + ids.bastion + '/export', '/dev/template.zip', '/import/aaaaaaaa'])
      assert.equal((await get(u)).status(), 403, 'GET ' + u);
    assert.equal((await get('/play/' + ids.tap)).status(), 404, 'other game is not playable');
    assert.equal((await get('/media/cover/' + ids.tap)).status(), 404);
    assert.equal((await get('/media/cover/' + ids.bastion)).status(), 200);
    for (const [u, d] of [['/games/' + ids.bastion + '/delete', { confirm: 'REMOVE' }], ['/invitations', { game: ids.tap }], ['/settings/backup/create', {}],
      ['/api/import/stage', {}], ['/settings/profiles', { name: 'x' }], ['/games/' + ids.bastion + '/meta', { title: 'pwned' }]])
      assert.equal((await post(u, d)).status(), 403, 'POST ' + u);
    assert.equal((await post('/api/play/start', { gameId: ids.tap, mode: 'new' })).status(), 404, 'cannot start another game');
    assert.equal((await post('/api/controllers', {})).status(), 404); // POST not routed; PUT is
    const put = await guest.request.put(APP + '/api/controllers', { data: { gameId: ids.tap, controllerId: 'x', mapping: {} }, headers: { 'X-CSRF-Token': csrf } });
    assert.equal(put.status(), 404, 'cannot attach data to another game');
  });

  let guestGameURL;
  await step('11. guest progress is separate from the owner\'s', async () => {
    await guest.goto(APP + '/guest');
    assert.ok(!(await guest.textContent('body')).includes('Continue Playing'), 'guest does not inherit owner saves');
    await guest.click('a.btn.primary');
    const frame = await waitGameFrame(guest);
    guestGameURL = frame.url();
    await frame.waitForFunction(() => window.FlyPlay && FlyPlay.mode() === 'flyplay');
    assert.equal(await frame.evaluate(() => FlyPlay.platform().player.guest), true);
    assert.equal(await frame.evaluate(() => FlyPlay.platform().player.name), 'Minh');
    assert.deepEqual(await frame.evaluate(() => FlyPlay.save.list()), [], 'guest starts with no saves');
    await frame.evaluate(() => GridlineBastion.start());
    await frame.waitForFunction(() => GridlineBastion.state().wave === 1);
    await frame.evaluate(() => GridlineBastion.clearWave());
    await frame.waitForFunction(() => GridlineBastion.state().wave === 2);
    await guest.waitForTimeout(800);
    // Owner still has their own score and checkpoint.
    await page.goto(APP + '/games/' + ids.bastion);
    assert.ok((await page.textContent('.stats')).includes(String(ids.score)));
    await page.goto(APP + '/history?who=all');
    assert.match(await page.textContent('table'), /Minh/);
    await shot('10-history');
  });

  await step('12. revoking the invitation ends guest access immediately', async () => {
    await page.goto(APP + '/invitations');
    page.once('dialog', (d) => d.accept());
    await page.click('text=Revoke');
    await page.waitForFunction(() => document.body.textContent.includes('revoked'));
    assert.equal((await guest.request.get(guestGameURL)).status(), 403, 'game files are no longer served');
    assert.equal((await guest.request.get(APP + '/guest', { maxRedirects: 0 })).status(), 303);
    assert.equal((await guest.request.get(APP + '/play/' + ids.bastion, { maxRedirects: 0 })).status(), 303);
    await guest.goto(APP + '/guest');
    await guest.waitForURL(/\/login$/);
    // The code cannot be redeemed again.
    await guest.goto(APP + '/join');
    await guest.fill('#code', code); await guest.fill('#name', 'Minh');
    await guest.click('button[type=submit]');
    assert.match(await guest.textContent('.notice.err'), /not valid/);
    await guestCtx.close();
  });

  await step('13. backup, destructive change, restore', async () => {
    await page.goto(APP + '/settings/backup');
    await page.click('form[action="/settings/backup/create"] button');
    await page.waitForFunction(() => document.querySelectorAll('[data-restore]').length === 1);
    // Remove a game, then restore the backup.
    await page.goto(APP + '/games/' + ids.tap);
    await page.locator('details.fold', { hasText: 'Remove game' }).locator('summary').click();
    await page.fill('#confirm', 'REMOVE');
    await page.click('text=Remove game >> nth=-1');
    await page.waitForURL(APP + '/');
    assert.equal(await page.locator('#grid .card').count(), 3);
    await page.goto(APP + '/settings/backup');
    await shot('11-backup');
    await page.click('[data-restore]');
    await page.fill('#restore-confirm', 'RESTORE');
    await page.click('#restore-form button[type=submit]');
    await page.waitForURL(/\/login$/, { timeout: 30000 });
    await page.fill('#email', EMAIL);
    await page.fill('#password', PASSWORD);
    await page.click('button[type=submit]');
    await page.waitForURL(APP + '/');
    assert.equal(await page.locator('#grid .card').count(), 4, 'removed game is back');
    await page.goto(APP + '/games/' + ids.bastion);
    assert.ok((await page.textContent('.stats')).includes(String(ids.score)), 'scores restored');
    await page.goto(APP + '/play/' + ids.tap);
    const frame = await waitGameFrame(page);
    assert.equal(await frame.textContent('#best'), '3', 'compatibility storage restored');
    await exitGame(page);
  });

  await step('14. controller input reaches the game as semantic actions', async () => {
    const padCtx = await browser.newContext({ storageState: await ctx.storageState(), viewport: { width: 1280, height: 720 } });
    // Simulated standard gamepad (no physical device in this environment).
    await padCtx.addInitScript(() => {
      if (window.top !== window) return;
      const pad = { id: 'Simulated Pad (STANDARD GAMEPAD Vendor: 0000 Product: 0000)', index: 0, connected: true, mapping: 'standard', timestamp: 0,
        axes: [0, 0, 0, 0], buttons: Array.from({ length: 17 }, () => ({ pressed: false, touched: false, value: 0 })) };
      window.__pad = pad;
      navigator.getGamepads = () => [pad, null, null, null];
    });
    const p = await padCtx.newPage();
    await p.goto(APP + '/play/' + ids.bastion);
    const frame = await waitGameFrame(p);
    await frame.waitForFunction(() => window.FlyPlay && FlyPlay.mode() === 'flyplay');
    await p.evaluate(() => { window.__pad.axes[0] = 1; window.__pad.buttons[7] = { pressed: true, touched: true, value: 1 }; });
    await frame.waitForFunction(() => FlyPlay.input.get('MOVE_X') === 1 && FlyPlay.input.pressed('ACTION_PRIMARY'), null, { timeout: 5000 });
    assert.equal(await frame.evaluate(() => FlyPlay.input.gamepadConnected()), true);
    await p.evaluate(() => { window.__pad.axes[0] = 0.1; });
    await frame.waitForFunction(() => FlyPlay.input.get('MOVE_X') === 0, null, { timeout: 5000 });
    await p.waitForFunction(() => /Simulated Pad/.test(document.querySelector('#pad-chip').textContent), null, { timeout: 5000 });
    await exitGame(p);
    // Launcher navigation with the same pad: right moves focus, A activates.
    await p.goto(APP + '/');
    await p.evaluate(() => { document.querySelector('#grid .card a').focus(); });
    const first = await p.evaluate(() => document.activeElement.getAttribute('href'));
    await p.evaluate(() => { window.__pad.buttons[15] = { pressed: true, value: 1 }; });
    await p.waitForFunction((h) => document.activeElement.getAttribute('href') !== h, first);
    await p.evaluate(() => { window.__pad.buttons[15] = { pressed: false, value: 0 }; window.__pad.buttons[0] = { pressed: true, value: 1 }; });
    await p.waitForURL(/\/games\//);
    await padCtx.close();
  });

  await step('15. keyboard navigation and search', async () => {
    await page.goto(APP + '/');
    await page.keyboard.press('/');
    assert.equal(await page.evaluate(() => document.activeElement.id), 'q');
    await page.keyboard.type('tap');
    await page.waitForFunction(() => document.querySelectorAll('#grid .card').length === 1);
    await page.fill('#q', 'zzzz');
    await page.waitForFunction(() => document.querySelector('#grid').textContent.includes('No games match'));
    await page.fill('#q', '');
    await page.waitForFunction(() => document.querySelectorAll('#grid .card').length === 4);
    await page.evaluate(() => document.querySelector('#grid .card a').focus());
    const a = await page.evaluate(() => document.activeElement.getAttribute('href'));
    await page.keyboard.press('ArrowRight');
    const b = await page.evaluate(() => document.activeElement.getAttribute('href'));
    assert.notEqual(a, b, 'arrow key moved focus to the next card');
    await page.keyboard.press('Enter');
    await page.waitForURL(APP + b);
  });

  await step('16. developer tools: prompt, validator, downloads', async () => {
    await page.goto(APP + '/settings/developer');
    await page.fill('#p-idea', 'A lighthouse keeper puzzle');
    await page.click('#p-show');
    await page.waitForFunction(() => !document.querySelector('#p-out').hidden);
    const prompt = await page.textContent('#p-out');
    for (const needle of ['A lighthouse keeper puzzle', 'FlyPlay.init', 'sdk/flyplay.js', 'game.json', 'standalone', 'FlyPlay.save.autosave', 'var VERSION = "1.0.0"'])
      assert.ok(prompt.includes(needle), 'prompt mentions ' + needle);
    await page.setInputFiles('#v-file', path.join(ex, 'tap-counter.html'));
    await page.waitForFunction(() => document.querySelector('#v-out').textContent.includes('Integration level'));
    assert.match(await page.textContent('#v-out'), /Basic/);
    await shot('12-developer');
    const tpl = await page.request.get(APP + '/dev/template.zip');
    assert.equal(tpl.status(), 200);
    const tplFile = path.join(out, 'starter.zip');
    fs.writeFileSync(tplFile, await tpl.body());
    // The starter template must itself import cleanly as a full SDK game.
    await importFile(page, tplFile);
    assert.match(await page.textContent('.issues'), /Package is valid/);
    await page.click('button[form=discard]');
    assert.equal((await page.request.get(APP + '/dev/docs/sdk')).status(), 200);
    assert.equal((await page.request.get(APP + '/dev/game.schema.json')).status(), 200);
  });

  await step('17. responsive layouts do not overflow', async () => {
    for (const [name, w, h] of [['mobile', 390, 844], ['tablet', 820, 1180]]) {
      await page.setViewportSize({ width: w, height: h });
      for (const u of ['/', '/games/' + ids.bastion, '/invitations', '/settings/storage', '/settings/accounts', '/account', '/history', '/add']) {
        await page.goto(APP + u);
        const over = await page.evaluate(() => document.documentElement.scrollWidth - window.innerWidth);
        assert.ok(over <= 1, `${name} ${u} overflows by ${over}px`);
      }
      await page.goto(APP + '/');
      await shot('13-library-' + name);
    }
    await page.setViewportSize({ width: 1440, height: 900 });
    await page.goto(APP + '/');
    await shot('14-library-full');
    await page.goto(APP + '/settings/controllers');
    await shot('15-controllers');
  });

  await step('18. accounts: sign up, member view, account page, owner management', async () => {
    const mctx = await browser.newContext({ viewport: { width: 1440, height: 900 }, deviceScaleFactor: shots ? 2 : 1 });
    const m = await mctx.newPage();
    m.on('pageerror', (e) => consoleErrors.push(String(e)));
    // Closed until the owner opens registration.
    await m.goto(APP + '/signup');
    assert.match(await m.textContent('.notice'), /turned off/);
    assert.equal(await m.locator('form[action="/signup"]').count(), 0);
    await page.goto(APP + '/settings/accounts');
    await page.check('input[name=registration][value=open]');
    await page.click('form[action="/settings/accounts/registration"] button[type=submit]');
    await page.waitForURL(/\/settings\/accounts$/);
    // A new person creates an account.
    await m.goto(APP + '/login');
    await shot('16-login', m);
    await m.click('a[href="/signup"]');
    await m.fill('#name', 'Mai');
    await m.fill('#email', 'mai@example.com');
    await m.fill('#password', 'member password 1');
    await m.fill('#password2', 'member password 1');
    await shot('17-signup', m);
    await m.click('form[action="/signup"] button[type=submit]');
    await m.waitForURL(APP + '/');
    // Member sees the library but no management controls.
    assert.equal(await m.locator('#grid .card').count(), 4);
    for (const sel of ['a[href="/add"]', 'a[href="/settings"]', 'a[href="/invitations"]'])
      assert.equal(await m.locator('.topnav ' + sel).count(), 0, 'member must not see ' + sel);
    await shot('18-member-library', m);
    for (const u of ['/settings/general', '/add', '/invitations', '/games/' + ids.bastion + '/export'])
      assert.equal((await m.request.get(APP + u, { maxRedirects: 0 })).status(), 403, 'member GET ' + u);
    await m.goto(APP + '/games/' + ids.bastion);
    assert.equal(await m.locator('text=Remove game').count(), 0);
    // The member's progress is their own: the owner's score is not theirs.
    assert.ok(!(await m.textContent('.stats')).includes(String(ids.score)), 'member starts with empty stats');
    await m.goto(APP + '/play/' + ids.tap);
    const frame = await waitGameFrame(m);
    assert.equal(await frame.textContent('#best'), '0', 'member has separate compatibility storage');
    await exitGame(m);
    // Account page: rename, change password, sessions.
    await m.click('.topnav .avatar');
    await m.waitForURL(/\/account$/);
    await m.fill('#name', 'Mai N');
    await m.click('form[action="/account/profile"] button[type=submit]');
    await m.waitForURL(/\/account$/);
    assert.match(await m.textContent('.idcard .who'), /Mai N/);
    assert.match(await m.textContent('.table-wrap'), /This device/);
    await shot('19-account', m);
    await m.fill('#current', 'member password 1');
    await m.fill('#new', 'member password 2');
    await m.fill('#new2', 'member password 2');
    await m.click('form[action="/account/password"] button[type=submit]');
    await m.waitForURL(/\/account$/);
    // Sign out and back in with the new password.
    await m.click('form[action="/logout"] button');
    await m.waitForURL(/\/login$/);
    await m.fill('#email', 'mai@example.com');
    await m.fill('#password', 'member password 1');
    await m.click('form[action="/login"] button[type=submit]');
    await m.waitForURL(/\/login$/);
    assert.match(await m.textContent('.notice.err'), /Wrong email or password/);
    await m.fill('#email', 'mai@example.com');
    await m.fill('#password', 'member password 2');
    await m.click('form[action="/login"] button[type=submit]');
    await m.waitForURL(APP + '/');
    // The owner sees the member and can remove the account; the member is signed out at once.
    await page.goto(APP + '/settings/accounts');
    assert.match(await page.textContent('.tabpanel'), /mai@example\.com/);
    await shot('20-settings-accounts');
    page.once('dialog', (d) => d.accept());
    await page.click('form[action$="/delete"] button');
    await page.waitForFunction(() => !document.querySelector('.tabpanel').textContent.includes('mai@example.com'));
    await m.goto(APP + '/');
    await m.waitForURL(/\/login$/);
    await mctx.close();
  });

  await step('19. no uncaught script errors in the launcher', async () => {
    assert.deepEqual(consoleErrors, []);
  });
}

main().catch(() => {}).finally(async () => {
  if (browser) await browser.close();
  if (server) server.kill('SIGTERM');
  const failed = results.filter((r) => !r.ok);
  console.log(`\n${results.length - failed.length} passed, ${failed.length} failed`);
  if (failed.length) { fs.writeFileSync(path.join(out, 'server.log'), logs); process.exitCode = 1; }
});
