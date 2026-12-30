#!/usr/bin/env bash
set -euo pipefail

ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$ROOT_DIR"

echo "==> gofmt check"
unformatted="$(gofmt -l cmd internal)"
if [[ -n "$unformatted" ]]; then
  echo "Unformatted Go files:" >&2
  echo "$unformatted" >&2
  exit 1
fi

echo "==> go vet"
go vet ./...

echo "==> go test"
go test -race ./...

echo "==> plugin JS model tests"
node plugin/tests/model.test.js

echo "==> qmllint"
QMLLINT_BIN="$(command -v qmllint || true)"
if [[ -z "$QMLLINT_BIN" && -x /usr/lib/qt6/bin/qmllint ]]; then
  QMLLINT_BIN="/usr/lib/qt6/bin/qmllint"
fi
if [[ -n "$QMLLINT_BIN" ]]; then
  "$QMLLINT_BIN" --unqualified disable plugin/*.qml
else
  echo "Warning: qmllint not found; skipping QML lint." >&2
fi

echo "==> omarchy plugin validate"
omarchy plugin validate plugin

echo "All checks passed."
