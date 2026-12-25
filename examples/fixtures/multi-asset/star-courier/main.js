// Exercises what real multi-file games need inside the FlyArcade sandbox:
// ES modules, fetch of local JSON, images, dynamic import and WebAssembly.
import { report } from './lib/util.js';

report('es-module', true);

try {
  const levels = await (await fetch('data/levels.json')).json();
  report('fetch-json', levels.levels.length === 2);
} catch (e) { report('fetch-json', false, e.message); }

try {
  const mod = await import('./lib/dynamic.js');
  report('dynamic-import', mod.answer === 42);
} catch (e) { report('dynamic-import', false, e.message); }

try {
  const { instance } = await WebAssembly.instantiateStreaming(fetch('wasm/add.wasm'));
  report('wasm', instance.exports.add(2, 3) === 5);
} catch (e) { report('wasm', false, e.message); }

const img = document.getElementById('ship');
const imgOk = () => report('image', img.naturalWidth > 0);
if (img.complete) imgOk(); else { img.onload = imgOk; img.onerror = () => report('image', false); }

try {
  const src = URL.createObjectURL(new Blob(['postMessage(7)'], { type: 'text/javascript' }));
  const w = new Worker(src);
  w.onmessage = (e) => report('blob-worker', e.data === 7);
  w.onerror = () => report('blob-worker', false);
} catch (e) { report('blob-worker', false, e.message); }

window.__done = true;
