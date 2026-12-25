FlyPlay starter game
======================

Files
  game.json          manifest read by FlyPlay (title, version, features)
  index.html         entry point
  game.js, style.css the game
  sdk/flyplay.js   the FlyPlay SDK (do not edit)

Try it
  Open index.html in a browser, or run any static web server in this folder.
  The game works without FlyPlay: saves go to the browser's local storage.

Import into FlyPlay
  Zip the CONTENTS of this folder (game.json at the top level of the archive)
  and upload the ZIP on the "Add Game" page.

When you change how saves look so that old saves no longer load,
increase "saveSchemaVersion" in game.json and in FlyPlay.init().
