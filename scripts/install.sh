#!/usr/bin/env bash
set -euo pipefail

export OMARCHY_PATH="${OMARCHY_PATH:-/usr/share/omarchy}"
ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
PLUGIN_ID="hamsti.calendar-alerts"
PLUGIN_DEST="${XDG_CONFIG_HOME:-$HOME/.config}/omarchy/plugins/$PLUGIN_ID"
PLUGIN_PARENT="$(dirname "$PLUGIN_DEST")"
BIN_DIR="$HOME/.local/bin"
RESTART_SHELL=0

for arg in "$@"; do
  case "$arg" in
    --restart)
      RESTART_SHELL=1
      ;;
    -h|--help)
      echo "Usage: $0 [--restart]"
      exit 0
      ;;
    *)
      echo "Unknown option: $arg" >&2
      echo "Usage: $0 [--restart]" >&2
      exit 2
      ;;
  esac
done

echo "Building omarchy-calendar-alerts..."
mkdir -p "$ROOT_DIR/build"
(cd "$ROOT_DIR" && go build -trimpath -ldflags="-s -w" -o "$ROOT_DIR/build/omarchy-calendar-alerts" ./cmd/omarchy-calendar-alerts)

echo "Installing CLI binary to $BIN_DIR/omarchy-calendar-alerts..."
mkdir -p "$BIN_DIR"
install -m 0755 "$ROOT_DIR/build/omarchy-calendar-alerts" "$BIN_DIR/omarchy-calendar-alerts"

echo "Staging Omarchy plugin..."
mkdir -p "$PLUGIN_PARENT"
STAGE_DIR="$(mktemp -d "$PLUGIN_PARENT/.${PLUGIN_ID}.stage.XXXXXX")"
BACKUP_DIR=""
cleanup() {
  if [[ -n "$STAGE_DIR" && -d "$STAGE_DIR" ]]; then
    rm -rf "$STAGE_DIR"
  fi
}
trap cleanup EXIT

mkdir -p "$STAGE_DIR/bin" "$STAGE_DIR/i18n"
cp "$ROOT_DIR/plugin/manifest.json" "$STAGE_DIR/"
cp "$ROOT_DIR/plugin/Model.js" "$STAGE_DIR/"
cp "$ROOT_DIR/plugin/PlainText.qml" "$STAGE_DIR/"
cp "$ROOT_DIR/plugin/Service.qml" "$STAGE_DIR/"
cp "$ROOT_DIR/plugin/BarWidget.qml" "$STAGE_DIR/"
cp "$ROOT_DIR/plugin/Panel.qml" "$STAGE_DIR/"
cp "$ROOT_DIR/plugin/i18n/"*.json "$STAGE_DIR/i18n/"
install -m 0755 "$ROOT_DIR/build/omarchy-calendar-alerts" "$STAGE_DIR/bin/omarchy-calendar-alerts"

echo "Validating staged plugin..."
omarchy plugin validate "$STAGE_DIR"

echo "Installing Omarchy plugin to $PLUGIN_DEST..."
if [[ -e "$PLUGIN_DEST" || -L "$PLUGIN_DEST" ]]; then
  BACKUP_DIR="$(mktemp -d "$PLUGIN_PARENT/.${PLUGIN_ID}.backup.XXXXXX")"
  rmdir "$BACKUP_DIR"
  mv "$PLUGIN_DEST" "$BACKUP_DIR"
fi

if ! mv "$STAGE_DIR" "$PLUGIN_DEST"; then
  echo "Error: failed to install staged plugin into $PLUGIN_DEST; restoring previous installation." >&2
  if [[ -n "$BACKUP_DIR" && -e "$BACKUP_DIR" ]]; then
    mv "$BACKUP_DIR" "$PLUGIN_DEST" || true
  fi
  exit 1
fi
STAGE_DIR=""

if [[ -n "$BACKUP_DIR" && -e "$BACKUP_DIR" ]]; then
  rm -rf "$BACKUP_DIR"
fi

if [[ "$RESTART_SHELL" -eq 1 ]]; then
  echo "Restarting Omarchy shell..."
  omarchy restart shell
elif command -v omarchy-shell >/dev/null 2>&1; then
  if ! omarchy-shell shell reloadPlugins; then
    echo "Warning: omarchy-shell shell reloadPlugins failed. Run 'omarchy restart shell' or re-run with --restart." >&2
  fi
fi

echo "Installed $PLUGIN_ID successfully."
echo "Next steps:"
echo "  1. Inspect discovered browser accounts: omarchy-calendar-alerts accounts"
echo "  2. Add a calendar (ICS or Google OAuth): see README.md"
echo "  3. Add widget to bar: omarchy bar put $PLUGIN_ID --section centerEnd"
echo "  4. Preview a live alert toast: omarchy-calendar-alerts test-alert"
