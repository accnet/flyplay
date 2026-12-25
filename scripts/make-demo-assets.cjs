// Renders the demo game's cover and screenshot with the pre-installed Chromium.
// Usage: node scripts/make-demo-assets.cjs
const { chromium } = require('playwright');
const path = require('node:path');

const root = path.resolve(__dirname, '..');
const game = path.join(root, 'examples', 'gridline-bastion');
(async () => {
const browser = await chromium.launch();

const cover = await browser.newPage({ viewport: { width: 600, height: 800 } });
await cover.setContent(`<body style="margin:0;background:#05070d">
<svg xmlns="http://www.w3.org/2000/svg" width="600" height="800" viewBox="0 0 600 800">
  <defs><linearGradient id="g" x1="0" y1="0" x2="0" y2="1"><stop offset="0" stop-color="#0b1430"/><stop offset="1" stop-color="#05070d"/></linearGradient></defs>
  <rect width="600" height="800" fill="url(#g)"/>
  <g stroke="#14224a" stroke-width="2">${Array.from({ length: 16 }, (_, i) => `<path d="M${i * 40} 0V800M0 ${i * 55}H600"/>`).join('')}</g>
  <g fill="#7b5bd0">${[[180, 330], [300, 330], [420, 330], [180, 570], [300, 570], [420, 570], [180, 450], [420, 450]].map(([x, y]) => `<rect x="${x - 26}" y="${y - 26}" width="52" height="52" rx="4"/>`).join('')}</g>
  <circle cx="300" cy="450" r="44" fill="#19e0c8"/><circle cx="300" cy="450" r="62" fill="none" stroke="#0c6e63" stroke-width="8"/>
  <g fill="#ff8a4c"><rect x="60" y="250" width="34" height="34"/><rect x="500" y="300" width="34" height="34"/><rect x="90" y="620" width="34" height="34"/></g>
  <rect x="470" y="600" width="46" height="46" fill="#ff4c7a"/>
  <path d="M300 640 340 700 300 686 260 700z" fill="#e8f0ff"/>
  <text x="300" y="120" text-anchor="middle" font-family="system-ui,sans-serif" font-weight="800" font-size="62" fill="#e8f0ff" letter-spacing="2">GRIDLINE</text>
  <text x="300" y="186" text-anchor="middle" font-family="system-ui,sans-serif" font-weight="800" font-size="62" fill="#19e0c8" letter-spacing="2">BASTION</text>
</svg></body>`);
await cover.screenshot({ path: path.join(game, 'assets', 'cover.png') });

const shot = await browser.newPage({ viewport: { width: 1280, height: 720 } });
await shot.goto('file://' + path.join(game, 'index.html'));
await shot.waitForFunction(() => window.GridlineBastion);
await shot.evaluate(() => window.GridlineBastion.start());
await shot.waitForTimeout(4000);
await shot.screenshot({ path: path.join(game, 'assets', 'screenshot-1.png') });
await browser.close();
console.log('demo assets written');
})().catch((e) => { console.error(e); process.exit(1); });
