# FlyArcade game package format

Format version: `1`

A FlyArcade game is a folder of static web files, usually delivered as a ZIP.
Nothing in a package is ever executed on the server: no install step, no
scripts, no build. The entry HTML file is simply opened in a sandboxed frame.

## Accepted uploads

| Upload | Result |
|---|---|
| A single `.html` / `.htm` file | Stored as `index.html`. Compatibility Mode. |
| A `.zip` with files at the top level | Imported as is. |
| A `.zip` with everything inside one folder | The folder is unwrapped. |

## Recommended layout

```
my-game.zip
├── game.json          manifest (optional but recommended)
├── index.html         entry point
├── game.js, style.css
├── sdk/flyarcade.js   the FlyArcade SDK (optional)
└── assets/
    ├── cover.png      3:4 portrait, e.g. 600×800
    └── screenshot-1.png
```

## `game.json`

```json
{
  "schemaVersion": 1,
  "id": "gridline-bastion",
  "title": "Gridline Bastion",
  "description": "Hold the grid against endless waves.",
  "version": "1.0.0",
  "author": "You",
  "entry": "index.html",
  "cover": "assets/cover.png",
  "screenshots": ["assets/screenshot-1.png"],
  "genres": ["arcade", "shooter"],
  "tags": ["retro"],
  "orientation": "landscape",
  "sdkVersion": "1.0.0",
  "saveSchemaVersion": 1,
  "features": { "keyboard": true, "gamepad": true, "score": true, "save": true, "achievements": true },
  "achievements": [
    { "id": "first-wave", "title": "First Wave", "description": "Clear wave 1." }
  ]
}
```

| Field | Required | Rules |
|---|---|---|
| `schemaVersion` | yes | Must be `1`. |
| `id` | yes | 3–64 characters: lowercase letters, digits, hyphens. Stable identity of the game; an upload with a known `id` is offered as an update. |
| `title` | yes | 1–100 characters. |
| `version` | yes | Up to 32 characters, e.g. `1.2.0`. |
| `entry` | yes | Relative path of an existing `.html` file. No leading `/`, no `..`, no backslashes. |
| `description` | no | Up to 4000 characters. |
| `author` | no | Up to 80 characters. |
| `cover` | no | Relative path of a PNG, JPEG, WebP or GIF (not SVG). |
| `screenshots` | no | Up to 12 relative image paths. |
| `genres`, `tags` | no | Up to 12 each, 32 characters each. |
| `orientation` | no | `landscape`, `portrait` or `any`. |
| `sdkVersion` | no | `x.y.z` version of the bundled SDK. |
| `saveSchemaVersion` | no | Integer ≥ 1 (default 1). Increase when old saves cannot be loaded any more. |
| `features` | no | Booleans: `keyboard`, `mouse`, `touch`, `gamepad`, `score`, `save`, `achievements`, `multiplayer` (same-screen only). Declared capabilities, shown on the game page. |
| `achievements` | no | Up to 200 `{ id, title, description? }`. Ids: lowercase letters, digits, `_`, `-`. Only declared ids can be unlocked. |

The machine-readable schema is `game.schema.json` (JSON Schema 2020-12), available
under *Settings → Developer & SDK*. Unknown fields are ignored. A manifest with
errors does not block the import: the game is imported in Compatibility Mode and
the problems are listed in the validation report.

## Without a manifest (Compatibility Mode)

FlyArcade picks the entry file in this order: `index.html` at the top level, a
single HTML file at the top level, a single HTML file anywhere. When several
candidates remain you choose one on the import screen. Title, description and
genres are editable before the game is added.

Integration levels shown in the library:

| Level | Meaning |
|---|---|
| Basic | No SDK detected. Runs; play time is tracked; `localStorage` is preserved per player. |
| SDK | SDK detected, no valid manifest. |
| Full | Valid manifest and SDK. |

## Limits (defaults, configurable by the owner)

| Limit | Default | Setting |
|---|---|---|
| Upload size | 256 MiB | `FLYARCADE_MAX_UPLOAD_MB` |
| Unpacked size per game | 512 MiB | `FLYARCADE_MAX_GAME_MB` |
| Files per game | 5000 | `FLYARCADE_MAX_FILES` |
| Whole library | 20 GiB | `FLYARCADE_MAX_LIBRARY_MB` |
| Save size | 1 MiB | `FLYARCADE_MAX_SAVE_KB` |

## What is rejected

- Paths that leave the package (`../`, absolute paths, drive letters), symbolic links, duplicate names that differ only by case.
- Archives that unpack to more than the size or file-count limits.
- Encrypted or damaged archives; uploads that are neither HTML nor ZIP.
- Packages without any HTML file.

`__MACOSX`, `.DS_Store`, `Thumbs.db` and similar leftovers are skipped silently.
Executables and server-side scripts inside a package (`.exe`, `.sh`, `.bat`,
`.php`, `.py`, …) are stored as inert files and listed in the report; nothing
in a package is ever run on the server, and `npm install` is never invoked.

## External resources

Games are offline by default: requests to other hosts are blocked by the
game frame's Content-Security-Policy. The import report lists the hosts a
package references. Either bundle those files into the package (recommended),
or enable *Allow external network* for that game on its page, which permits
HTTPS requests to any host for that game only.

## Updates

Uploading a package whose `id` (or content) matches an installed game offers
*Update*. The previous version stays on disk and can be reactivated from the
game page. Saves are kept; saves written with a different `saveSchemaVersion`
are kept too but are not offered for *Continue* until that version is active again.
