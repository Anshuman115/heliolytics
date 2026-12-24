#!/usr/bin/env bash
# Installs a Heliolytics server into ./heliolytics. Running it again is safe:
# it opens the setup of the install that is already there.
set -euo pipefail

VERSION='0.0.0-dev'
RELEASES="${HELIOLYTICS_RELEASES:-https://github.com/Anshuman115/heliolytics/releases}"

main() {
  local dir="${HELIOLYTICS_DIR:-$PWD/heliolytics}" file
  if [ ! -f "$dir/.env" ]; then
    command -v curl >/dev/null || { echo 'setup needs curl. Install it and run this again.' >&2; exit 1; }
    mkdir -p "$dir"
    echo "Downloading Heliolytics $VERSION into $dir"
    for file in compose.yaml heliolytics; do
      # A short connect limit moves on quickly when one of GitHub's addresses is down.
      curl -fsSL --connect-timeout 5 --retry 3 -o "$dir/$file.new" "$RELEASES/download/v$VERSION/$file"
      mv "$dir/$file.new" "$dir/$file"
    done
    chmod +x "$dir/heliolytics"
  fi
  exec "$dir/heliolytics" setup
}

# The whole script must arrive before anything runs.
main
