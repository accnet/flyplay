#!/bin/sh
# Runs every automated check: static analysis, backend tests, SDK tests and,
# when Playwright is installed, the browser end-to-end suite.
set -eu
cd "$(dirname "$0")/.."
echo "== go vet";            go vet ./...
echo "== gofmt";             test -z "$(gofmt -l cmd internal *.go)"
echo "== go test";           go test ./...
echo "== sdk tests";         node --test --test-timeout=20000 sdk/test/sdk.test.cjs
echo "== sdk copies in sync"; cmp sdk/flyarcade.js examples/gridline-bastion/sdk/flyarcade.js
if node -e "require('playwright')" 2>/dev/null; then
  echo "== browser e2e"
  sh scripts/build-examples.sh >/dev/null
  go build -o flyarcade ./cmd/flyarcade
  node e2e/run.cjs
else
  echo "== browser e2e skipped (Playwright not installed)"
fi
echo "ALL CHECKS PASSED"
