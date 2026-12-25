// Settings > Developer & SDK: AI prompt generator and package validator.
(function () {
  'use strict';
  var $ = function (id) { return document.getElementById(id); };
  var csrf = document.querySelector('meta[name=csrf]').content;

  // ---- prompt generator ----
  var cache = {};
  function getText(url) {
    if (cache[url]) return Promise.resolve(cache[url]);
    return fetch(url).then(function (r) { if (!r.ok) throw new Error('Could not load ' + url); return r.text(); }).then(function (t) { cache[url] = t; return t; });
  }

  function buildPrompt() {
    var feats = {};
    document.querySelectorAll('#prompt-gen [data-feat]').forEach(function (c) { feats[c.dataset.feat] = c.checked; });
    var idea = $('p-idea').value.trim() || '(describe the game here)';
    var orient = $('p-orient').value, embed = $('p-sdk').value === 'embed';
    return Promise.all([getText('/dev/docs/sdk/raw'), getText('/dev/docs/format/raw'), embed ? getText('/dev/sdk/flyarcade.js') : Promise.resolve('')]).then(function (r) {
      var sdkDoc = r[0], fmtDoc = r[1], sdkSrc = r[2];
      var ver = (sdkDoc.match(/SDK version:\s*`?(\d+\.\d+\.\d+)/) || [])[1] || '1.0.0';
      var req = [];
      if (feats.save) req.push('Save and restore progress with `FlyArcade.save`. Write a checkpoint at natural points (level or wave start) and use `FlyArcade.save.autosave` for periodic saves. On start, when `platform.launch.mode === "continue"`, load the slot named in `platform.launch.slot` and restore the full game state from it. The game must implement real serialize() and restore() functions for its state; do not claim save support without them.');
      if (feats.score) req.push('Submit the score with `FlyArcade.score.submit(n)` (an integer) when a run ends and at meaningful milestones, not every frame.');
      if (feats.achievements) req.push('Declare achievements in `game.json` (`achievements` array) and unlock them with `FlyArcade.achievement.unlock(id)`.');
      if (feats.gamepad) req.push('Read controller input only through `FlyArcade.input` semantic actions (MOVE_X, MOVE_Y, AIM_X, AIM_Y, ACTION_PRIMARY, ACTION_SECONDARY, JUMP, PAUSE, CONFIRM, BACK). Do not call `navigator.getGamepads()` directly.');
      if (feats.keyboard) req.push('Support keyboard. `FlyArcade.input` already maps WASD/arrow keys and Space to the same semantic actions, so use it for keyboard too.');
      if (feats.mouse) req.push('Support mouse input (pointer events on the canvas) where it suits the game.');
      if (feats.touch) req.push('Support touch: on-screen controls or direct touch on the canvas using pointer events, with touch-action: none on the canvas.');
      req.push('Register pause and resume handlers with `FlyArcade.lifecycle.onPause` / `onResume` so the game loop and audio stop while paused. If the game has sound, honour `FlyArcade.audio.onChange`.');
      req.push('Call `FlyArcade.session.ready()` once the game is loaded and playable.');
      var flags = ['keyboard', 'mouse', 'touch', 'gamepad', 'score', 'save', 'achievements'].map(function (k) { return '    "' + k + '": ' + !!feats[k]; }).join(',\n');

      var out = [];
      out.push('You are building an original HTML5 game that will be imported into FlyArcade, a self-hosted personal game console.');
      out.push('');
      out.push('## Game idea');
      out.push(idea);
      out.push('');
      out.push('## Hard requirements');
      out.push('1. Use FlyArcade SDK version ' + ver + ' exactly as documented in the "SDK reference" section below. Do not invent SDK functions that are not in that reference.');
      out.push('2. ' + (embed
        ? 'The complete SDK source is in the "SDK source" section below. Write it unchanged to `sdk/flyarcade.js`. Do not rewrite, shorten or re-implement it.'
        : 'I am attaching `flyarcade.js`. Put it unchanged at `sdk/flyarcade.js`. If the file is not attached, stop and ask me for it; do not write your own version.'));
      out.push('3. Plain HTML, CSS and JavaScript only. No build step, no npm, no server code. All files must be local to the package: no CDN links, no external fonts, no network requests. If you need a library, include its file in the package.');
      out.push('4. Load the SDK with `<script src="sdk/flyarcade.js"></script>` before the game script and start with `const platform = await FlyArcade.init();`.');
      out.push('5. Standalone mode: the game must also run when `index.html` is opened directly or served by any static web server, without FlyArcade. The SDK handles this by falling back to local storage; never assume the launcher is present and never let a failed SDK call crash the game (wrap calls in try/catch or handle rejected promises).');
      out.push('6. Do not use `localStorage`, `sessionStorage`, `indexedDB` or cookies directly. Use `FlyArcade.save` for anything that must persist.');
      out.push('7. Do not use `alert`, `confirm`, `prompt`, pop-up windows or links that navigate away: the game runs in a sandboxed frame where they are blocked. Web Workers must be created from a Blob URL, not a file URL.');
      out.push('8. The canvas must resize to fill the window and keep working when the window is resized. Target orientation: ' + orient + '.');
      req.forEach(function (line, i) { out.push((9 + i) + '. ' + line); });
      out.push('');
      out.push('## Package layout');
      out.push('```');
      out.push('game.json\nindex.html\ngame.js\nstyle.css\nsdk/flyarcade.js\nassets/        (optional: cover.png or cover.webp, images, audio)');
      out.push('```');
      out.push('Create `game.json` following the "Package format" section below, with these feature flags:');
      out.push('```json');
      out.push('"sdkVersion": "' + ver + '",\n"saveSchemaVersion": 1,\n"orientation": "' + orient + '",\n"features": {\n' + flags + ',\n    "multiplayer": false\n}');
      out.push('```');
      out.push('Increase `saveSchemaVersion` only when a later version of the game can no longer read old saves.');
      out.push('');
      out.push('## Before you answer, validate');
      out.push('- `game.json` is valid JSON, `id` is lowercase letters, digits and hyphens, `entry` points to an existing HTML file.');
      out.push('- Every file referenced by the HTML, CSS and JS exists in the package with the same letter case.');
      out.push('- No `http://` or `https://` URLs are loaded anywhere.');
      out.push('- Every feature set to true in `game.json` is really implemented with the SDK call listed above.');
      out.push('- The game starts and is playable in standalone mode.');
      out.push('');
      out.push('## Deliverable');
      out.push('A single ZIP file with the files at the top level of the archive (not inside an extra folder), ready to upload on FlyArcade\'s "Add Game" page. If you cannot create a ZIP, output every file in full with its path so I can save them.');
      out.push('');
      out.push('---');
      out.push('# SDK reference');
      out.push('');
      out.push(sdkDoc.trim());
      out.push('');
      out.push('---');
      out.push('# Package format');
      out.push('');
      out.push(fmtDoc.trim());
      if (embed) {
        out.push('');
        out.push('---');
        out.push('# SDK source (write unchanged to sdk/flyarcade.js)');
        out.push('');
        out.push('```javascript');
        out.push(sdkSrc.trim());
        out.push('```');
      }
      return out.join('\n');
    });
  }

  if ($('p-copy')) {
    $('p-copy').addEventListener('click', function () {
      buildPrompt().then(function (p) { return window.faCopy(p).then(function () { $('p-status').textContent = 'Prompt copied (' + Math.round(p.length / 1000) + 'k characters). Paste it into your AI tool.'; }); })
        .catch(function (e) { $('p-status').textContent = 'Could not copy: ' + (e && e.message || 'use Preview and copy manually') + '.'; });
    });
    $('p-show').addEventListener('click', function () {
      buildPrompt().then(function (p) { $('p-out').textContent = p; $('p-out').hidden = false; }).catch(function (e) { $('p-status').textContent = e.message; });
    });
  }

  // ---- validator ----
  var vf = $('v-file');
  function line(list, cls, icon, msg) {
    var li = document.createElement('li'); li.className = cls;
    li.innerHTML = '<svg class="icon" aria-hidden="true"><use href="/static/icons.svg#' + icon + '"/></svg>';
    var s = document.createElement('span'); s.style.color = 'var(--text)'; s.textContent = msg; li.appendChild(s); list.appendChild(li);
  }
  if (vf) vf.addEventListener('change', function () {
    var f = vf.files[0];
    if (!f) return;
    var status = $('v-status'), out = $('v-out');
    status.textContent = 'Checking ' + f.name + '…'; out.hidden = true;
    var fd = new FormData(); fd.append('file', f);
    fetch('/api/dev/validate', { method: 'POST', body: fd, headers: { 'X-CSRF-Token': csrf, Accept: 'application/json' } })
      .then(function (r) { return r.json().then(function (j) { if (!r.ok) throw new Error(j.error || 'Validation failed'); return j; }); })
      .then(function (j) {
        status.textContent = f.name;
        out.textContent = ''; out.hidden = false;
        var ul = document.createElement('ul'); ul.className = 'issues';
        if (j.rejected) { line(ul, 'e', 'warn', 'Rejected: ' + j.rejected); out.appendChild(ul); return; }
        var s = j.stage, level = { basic: 'Basic', sdk: 'SDK-compatible', full: 'Full integration' }[s.integration];
        (s.report.errors || []).forEach(function (i) { line(ul, 'e', 'warn', i.message); });
        (s.report.warnings || []).forEach(function (i) { line(ul, 'w', 'warn', i.message); });
        if (!s.report.errors.length && !s.report.warnings.length) line(ul, 'k', 'check', 'Package is valid. No problems found.');
        line(ul, 'k', 'check', 'Integration level: ' + level + (s.sdkVersion ? ' (SDK ' + s.sdkVersion + ')' : '') + (s.hasManifest ? (s.manifestValid ? ' · manifest valid' : ' · manifest has problems') : ' · no manifest (Compatibility Mode)'));
        line(ul, 'k', 'check', s.files + ' files, ' + (s.size / 1048576).toFixed(2) + ' MB, entry point: ' + (s.entry || 'not determined'));
        var on = Object.keys(s.features || {}).filter(function (k) { return s.features[k]; });
        if (on.length) line(ul, 'k', 'check', 'Declared features: ' + on.join(', '));
        out.appendChild(ul);
      })
      .catch(function (e) { status.textContent = e.message; })
      .then(function () { vf.value = ''; });
  });
})();
