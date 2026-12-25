#!/bin/sh
# Packages the demo game and test fixtures into importable files under dist/examples.
set -eu
cd "$(dirname "$0")/.."
out="$(pwd)/dist/examples"
rm -rf "$out" && mkdir -p "$out"
cp sdk/flyarcade.js examples/gridline-bastion/sdk/flyarcade.js
(cd examples/gridline-bastion && zip -qr "$out/gridline-bastion-1.0.0.zip" .)
# The multi-asset fixture is zipped with its parent folder on purpose.
(cd examples/fixtures/multi-asset && zip -qr "$out/star-courier.zip" star-courier)
(cd examples/fixtures/hostile && zip -qr "$out/hostile-probe.zip" .)
cp examples/fixtures/single-html/tap-counter.html "$out/tap-counter.html"
ls -1 "$out"
