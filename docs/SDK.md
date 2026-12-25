# FlyArcade SDK

SDK version: `1.0.0` · Protocol version: `1`

`sdk/flyarcade.js` is one plain JavaScript file with no dependencies. A game that
uses it gets scores, saves, achievements, controller input and pause handling
inside FlyArcade, and **keeps working when opened directly in a browser**
(standalone mode), where the same API is backed by the browser's local storage.

The SDK is optional. A game without it still runs in FlyArcade
(Compatibility Mode); it just has no scores, managed saves or achievements.

## Quick start

```html
<script src="sdk/flyarcade.js"></script>
<script>
(async function () {
  const platform = await FlyArcade.init({ gameId: 'my-game', saveSchemaVersion: 1 });

  let state = { level: 1, score: 0 };
  if (platform.launch.mode === 'continue') {
    state = (await FlyArcade.save.get(platform.launch.slot)) || state;
  }

  FlyArcade.lifecycle.onPause(() => stopLoop());
  FlyArcade.lifecycle.onResume(() => startLoop());
  FlyArcade.save.autosave('auto', () => state);

  await FlyArcade.session.ready();   // hides the launcher's loading screen
  startLoop();
})();
</script>
```

Bundle the SDK file inside the game package (for example `sdk/flyarcade.js`)
and load it with a relative path. Never load it from a network address.

## Rules that matter

1. Call `await FlyArcade.init()` once, before any other call.
2. Every asynchronous call returns a Promise and can reject. Handle rejections;
   never let a failed save crash the game.
3. Do not write a save every frame. Use `save.autosave`, or save at checkpoints
   and menus. The launcher rate-limits calls (about 30 per second).
4. Save data must be plain JSON (objects, arrays, strings, numbers, booleans, null).
5. Read input through `FlyArcade.input` so the same code works with keyboard and gamepad.
6. The game must not depend on FlyArcade being present: everything below works standalone.

## API reference

### `FlyArcade.init(options?) → Promise<Platform>`

| Option | Default | Meaning |
|---|---|---|
| `gameId` | derived from the page path | Namespace for standalone storage. Use the manifest `id`. |
| `saveSchemaVersion` | `1` | Standalone only; inside FlyArcade the manifest value is used. Keep both equal. |
| `connectTimeout` | `1200` ms | How long to wait for the launcher before going standalone. |
| `requestTimeout` | `8000` ms | Timeout of each request to the launcher. |

Calling `init` again returns the same Promise. The resolved `Platform`:

```js
{
  mode: 'flyarcade' | 'standalone',
  sdkVersion: '1.0.0', protocol: 1,
  host:   { name, version },
  player: { name, guest },            // display name only, no account data
  game:   { id, title, version, saveSchemaVersion },
  launch: { mode: 'new' | 'continue', slot: string | null },
  limits: { saveBytes, saveSlots },
  capabilities: { score, save, achievements, input, lifecycle, audio }
}
```

`launch.mode === 'continue'` means the player chose *Continue*; load `launch.slot`.

Also available: `FlyArcade.mode()` (`'none'`, `'flyarcade'`, `'standalone'`),
`FlyArcade.isEmbedded()`, `FlyArcade.platform()`, `FlyArcade.VERSION`, `FlyArcade.PROTOCOL`.

### Session

| Call | Purpose |
|---|---|
| `FlyArcade.session.ready()` | The game finished loading. The launcher removes its loading screen. |
| `FlyArcade.session.start()` | A run began (optional marker). |
| `FlyArcade.session.end({ score? })` | A run ended. Submits `score` when given. |

Play time is measured by the launcher, not by the game.

### Score

- `FlyArcade.score.submit(value) → Promise<{ value, best, isBest }>` — `value` must be a finite number; it is rounded to an integer.
- `FlyArcade.score.best() → number | null` — best score known so far in this session.

### Save

Slots are named by the game: 1–64 characters, letters, digits, `_`, `.`, `-`.

| Call | Result |
|---|---|
| `save.set(slot, data, { kind? })` | `{ slot, updatedAt }`. `kind` is `'manual'` (default), `'auto'` or `'checkpoint'`. |
| `save.checkpoint(slot, data)` | Same as `set` with `kind: 'checkpoint'`. |
| `save.get(slot, { meta?, anyVersion? })` | The saved data, or `null` when empty or written by another save schema version. With `meta: true`: `{ slot, data, kind, schemaVersion, gameVersion, compatible, updatedAt }`. With `anyVersion: true` incompatible saves are returned too (for migration; check `compatible`). |
| `save.list()` | Array of `{ slot, kind, size, schemaVersion, gameVersion, compatible, updatedAt, backups }`, newest first. |
| `save.delete(slot)` | `{ deleted }`. The launcher keeps the last state as a backup the owner can restore. |
| `save.autosave(slot, getState, { interval? })` | Calls `getState()` every `interval` ms (default 15000, minimum 2000) and saves when the result changed. Return `null` from `getState` to skip. Returns `stop()`; `stop.flush()` saves immediately. Never runs while paused. |
| `save.schemaVersion()` | The save schema version in effect. |

Limits come from `platform.limits`: by default 1 MiB per save and 20 slots per
player and game. Exceeding them rejects with `too_large` or `invalid`.

**Save schema version.** When a new game version can no longer read old saves,
increase `saveSchemaVersion` in `game.json` (and in `init`). Old saves are kept
by the launcher but `save.get` returns `null` for them unless `anyVersion` is set,
so a game can migrate them:

```js
const old = await FlyArcade.save.get('checkpoint', { anyVersion: true, meta: true });
if (old && !old.compatible) await FlyArcade.save.set('checkpoint', migrate(old.data, old.schemaVersion));
```

### Achievements

- `FlyArcade.achievement.unlock(id) → Promise<{ id, title, new }>` — `id` must be declared in `game.json` (`achievements`). Unlocking twice is harmless (`new: false`).
- `FlyArcade.achievement.list() → Promise<Array<{ id, unlockedAt }>>`

### Input (semantic actions)

Games ask for *actions*, not buttons. The launcher maps the player's controller
(including their custom mapping) to actions; the SDK merges the keyboard.

| Action | Type | Default keyboard | Standard gamepad |
|---|---|---|---|
| `MOVE_X`, `MOVE_Y` | axis −1…1 | arrows, WASD | left stick, D-pad |
| `AIM_X`, `AIM_Y` | axis −1…1 | J/L, I/K | right stick |
| `ACTION_PRIMARY` | button | Space, Z | RT, X |
| `ACTION_SECONDARY` | button | Left Shift, X | LT, B |
| `JUMP` | button | Space, C | A |
| `PAUSE` | button | Escape, P | Start |
| `CONFIRM` | button | Enter | A |
| `BACK` | button | Backspace | B |

Positive `MOVE_Y` / `AIM_Y` is **down** (screen coordinates).

- `input.get(action) → number` — axis value −1…1, or 0/1 for buttons.
- `input.pressed(action) → boolean`
- `input.justPressed(action) → boolean` — true once per press.
- `input.state() → { [action]: number }`
- `input.gamepadConnected() → boolean`, `input.gamepadName() → string`
- `input.setKeyboardMap({ JUMP: ['KeyQ'], MOVE_X: { neg: ['KeyH'], pos: ['KeyL'] } })` — key values are `KeyboardEvent.code` strings.
- `input.captureKeys = false` — stop the SDK from calling `preventDefault` on mapped keys.
- `input.ACTIONS` — the list above.

Read input inside the game loop (`requestAnimationFrame`). Do not call
`navigator.getGamepads()` yourself: inside FlyArcade the launcher owns the gamepad.

### Pause, resume, audio

- `FlyArcade.lifecycle.onPause(fn)`, `FlyArcade.lifecycle.onResume(fn)`, `FlyArcade.lifecycle.isPaused()`
- `FlyArcade.audio.onChange(({ muted, volume }) => …)`, `FlyArcade.audio.muted()`, `FlyArcade.audio.volume()`

The launcher pauses the game when the player opens the overlay menu, the tab is
hidden or the controller disconnects. A game that registers `onPause` is trusted
to stop its own loop and sound; other games are covered by the launcher's overlay.
Both `onPause` and `onChange` return a function that removes the listener.

### Errors

Rejected Promises carry an `Error` with `name === 'FlyArcadeError'` and a `code`:

| Code | Meaning |
|---|---|
| `not_initialized` | `init()` was not awaited first. |
| `invalid` | Bad argument (slot name, non-JSON data, undeclared achievement, …). |
| `too_large` | Save exceeds the size limit. |
| `timeout` | The launcher did not answer in time. Retry later. |
| `rate_limited` | Too many calls per second. |
| `forbidden` | The launcher refused the call. |
| `session_ended` | The play session is over (for example the invitation was revoked). |
| `unavailable` | Not connected to FlyArcade. |
| `error` | Anything else. |

## What a game can and cannot do inside FlyArcade

Games run in a sandboxed frame on a separate origin.

| Works | Does not work |
|---|---|
| Canvas, WebGL, Web Audio, pointer lock, fullscreen via the launcher button | Reading the launcher page, its cookies or its API |
| ES modules, `fetch` of files in the package, dynamic `import()`, WebAssembly | Network requests to other hosts (unless the owner enables it for this game) |
| `localStorage` / `sessionStorage` (emulated; persisted per player by the launcher) | IndexedDB, Cache API, service workers, real cookies |
| Web Workers created from `blob:` URLs | `new Worker('file.js')` from a package file |
| Keyboard, mouse, touch | Pop-ups, top-level navigation, form posts, downloads |

Use relative URLs for every asset. Do not rely on a fixed address: the game is
served from a different URL in every play session.

## Protocol (for reference)

1. The game posts `{ flyarcade: 'hello', protocol: 1, sdkVersion }` to `window.parent`.
2. The launcher answers `{ flyarcade: 'welcome', protocol: 1, platform }` and transfers a `MessagePort`.
   Without an answer within `connectTimeout` the SDK runs standalone.
3. Requests on the port: `{ id, method, params }` → `{ id, ok: true, result }` or `{ id, ok: false, error: { code, message } }`.
4. Launcher events on the port: `{ event: 'pause' | 'resume' | 'audio' | 'input', data }`.

Methods: `session.ready`, `session.start`, `session.end`, `lifecycle.register`,
`score.submit`, `save.set`, `save.get`, `save.list`, `save.delete`,
`achievement.unlock`, `achievement.list`. No message ever contains a credential.
