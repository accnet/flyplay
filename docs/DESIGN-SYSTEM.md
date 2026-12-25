# Design system

FlyUI was specified as the preferred UI kit but is not present in this
repository, so no FlyUI component is assumed (see
[ADR 0002](decisions/0002-own-design-system.md)). The launcher uses a small
hand-written system in `web/static/css/app.css` (one file, no build step).
The visual language is original: it does not copy any commercial console.

## Tokens

| Token | Value | Use |
|---|---|---|
| `--bg` | `#0c0d10` | Page background |
| `--surface` | `#14161b` | Sidebar, cards |
| `--raised` | `#1b1e25` | Inputs, menus, selected rows |
| `--hover` | `#232731` | Hover and pressed states |
| `--line` | `#2a2e38` | Borders |
| `--text` / `--muted` / `--faint` | `#eceef2` / `#9ba3b0` / `#6b7380` | Text levels |
| `--accent` | `#4cc2ff` (owner-configurable) | Focus ring, primary button, current nav item |
| `--danger` / `--ok` / `--warn` | `#ff6b6b` / `#5bd68a` / `#ffc857` | Status |
| `--r` / `--r-lg` | 6px / 10px | Corner radius |
| `--font` | system UI stack | No web fonts: works offline |

The accent colour is the only themable token (*Settings → Appearance*); the
on-accent text colour is fixed dark, so only light, saturated accents are offered.

## Components

Class names in `app.css`: `btn` (default, `primary`, `danger`, `ghost`),
`field`, `check`, `form-grid`, `panel`, `notice`, `tag`, `chip`, `meter`,
`table-wrap`, `card` and `cover` (game card), `games` (grid/list container),
`rail` (horizontal shelf), `hero` (continue-playing banner), `menu` (a
`<details>` dropdown), `stats`/`stat`, `empty` (empty state), `drop` (upload
zone), `progress`, `issues` (validation report), `subnav` (settings sections),
`swatches`, `code-box`, `pad` (controller test), `toasts`, `prose` (docs).
Confirmation dialogs use the native `<dialog>` element.

Icons are one SVG sprite (`icons.svg`), drawn for this project.

## Layout

- Dark theme only, game-store style: a sticky top navigation bar (brand, pill links, controller chip, Add Game, account avatar), a featured "Continue playing" hero, pill shelves for genres and collections. No sidebar and no thick accent borders ([ADR 0012](decisions/0012-accounts-and-google-sign-in.md)).
- Settings sections are horizontal tabs with an underline on the active one.
- Sign-in, sign-up, setup and join share a two-panel layout (art left, form right; form only on phones).
- ≤ 900 px: the navigation links move to a fixed bottom bar with icons; content is single column and wide tables scroll inside their own container.
- ≥ 1800 px (TV): the base font size grows to 18 px so the UI stays readable from a couch.
- Cover grid: `auto-fill` columns, 3:4 covers (or 16:9 when the owner chooses landscape).
- Player screen: the game fills the viewport; launcher chrome is an overlay opened with Esc / the Start button.

## Interaction rules

- Every interactive element is reachable by Tab and has a visible 3 px focus ring.
- **Spatial navigation:** arrow keys and the D-pad/left stick move focus to the nearest focusable element in that direction; A/Enter activates; B/Escape goes back or closes the open menu.
- Destructive actions ask for confirmation in a dialog; removing a game requires typing `REMOVE`.
- Feedback is a toast for background actions and an inline notice for form errors.
- Motion is limited to short opacity/transform transitions and is disabled under `prefers-reduced-motion`.
- Text contrast is at least 4.5:1 on its background for body text.

## Voice

Plain, short, second person. Buttons say what they do ("Add game", "Revoke").
Errors say what happened and what to do next. No exclamation marks, no jargon
on the player-facing screens.
