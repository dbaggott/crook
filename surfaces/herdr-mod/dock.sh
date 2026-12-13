#!/usr/bin/env bash
# Docks the dnbg-inbox mod at the right edge of the Herdr window, where it
# shows whichever space or tab is shown. Herdr's own layouts are read-only,
# and the mod's place is none, so Herdr docks it nowhere itself; this works
# on a personal layout: <name> (default herdr-inbox), cloned
# from Herdr's main layout when it does not exist yet. It adds the mod as a
# block at the end of the layout's root row, once, and switches to the
# layout. Needs a running Herdr window and jq.
#
#   dock.sh [<layout name>]
set -euo pipefail

name=${1:-herdr-inbox}
file="${HERDR_APP_HOME:-$HOME/.config/herdr-app}/layouts/$name.json"

if [ ! -f "$file" ]; then
  herdr-app "do" layout.clone "$(jq -cn --arg as "$name" '{name: "main", as: $as}')" >/dev/null
  for _ in $(seq 1 50); do
    [ -f "$file" ] && break
    sleep 0.1
  done
  if [ ! -f "$file" ]; then
    echo "dock.sh: Herdr did not write $file" >&2
    exit 1
  fi
fi

if jq -e '[.. | objects | select(.content.mod? == "dnbg-inbox")] | length > 0' "$file" >/dev/null; then
  echo "dock.sh: $name already shows dnbg-inbox"
else
  if ! jq -e '.type == "row"' "$file" >/dev/null; then
    echo "dock.sh: $name's root is not a row; add a block with \"content\": {\"mod\": \"dnbg-inbox\"} where you want it" >&2
    exit 1
  fi
  tmp=$(mktemp "$file.XXXXXX")
  jq '.children += [{
        id: "dnbg-inbox",
        type: "block",
        size: {px: 340},
        min: 260,
        content: {mod: "dnbg-inbox"}
      }]' "$file" >"$tmp"
  mv "$tmp" "$file"
  echo "dock.sh: added dnbg-inbox to $name"
fi

herdr-app "do" layout.switch "$(jq -cn --arg n "$name" '{name: $n}')" >/dev/null
