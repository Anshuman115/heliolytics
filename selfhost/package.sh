#!/usr/bin/env bash
# Writes the files of one release: package.sh VERSION OUTPUT_FOLDER
set -euo pipefail

version=${1:?version} out=${2:?output folder}
here=$(cd "$(dirname "$0")" && pwd)

mkdir -p "$out"
for file in setup.sh compose.yaml heliolytics; do
  grep -q '0\.0\.0-dev' "$here/$file" || { echo "$file has no version mark" >&2; exit 1; }
  sed "s/0\.0\.0-dev/$version/g" "$here/$file" >"$out/$file"
done
chmod +x "$out/setup.sh" "$out/heliolytics"
