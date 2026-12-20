#!/usr/bin/env bash
# Prints the Android versionCode of release version <major>.<minor>.<patch>:
# major*10000 + minor*100 + patch, which rises with every release while each
# part is below 100, and from 1.0.0 on is above the run numbers the
# crook-android-v<n> releases before it used. Exits 1 for any other version.
#
# Usage: .github/apk-version-code.sh <version>
set -euo pipefail

part='(0|[1-9][0-9]?)'
if [[ ! ${1:-} =~ ^$part\.$part\.$part$ ]]; then
  echo "apk-version-code.sh: '${1:-}' is not <major>.<minor>.<patch> with each part below 100" >&2
  exit 1
fi
echo $((BASH_REMATCH[1] * 10000 + BASH_REMATCH[2] * 100 + BASH_REMATCH[3]))
