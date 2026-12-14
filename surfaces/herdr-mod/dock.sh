#!/usr/bin/env bash
# Docks the dnbg-inbox mod as a panel beside Herdr's Files and Changes, with
# an Inbox button after theirs in the tab row that opens and closes it.
# Herdr's own layouts are read-only, and the mod's place is none, so Herdr
# docks it nowhere itself; this works on a personal layout: <name> (default
# herdr-inbox), cloned from Herdr's main layout when it does not exist yet.
# It adds the inbox to the layout's `panel-body` stack and puts the button
# beside the `tabs` block, once each, removes the separate inbox column an
# earlier dock.sh added, and switches to the layout. Needs a running Herdr
# window and jq.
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

for id in panel panel-body tabs; do
  if ! jq -e --arg id "$id" '[.. | objects | select(.id? == $id)] | length == 1' "$file" >/dev/null; then
    echo "dock.sh: $name has no \"$id\" node, as Herdr's main layout does; clone main, or add a block with \"content\": {\"mod\": \"dnbg-inbox\", \"props\": {\"bare\": true}} where you want it" >&2
    exit 1
  fi
done

# A copy, so the rewrite keeps the layout's mode; removed on any exit.
tmp=$(mktemp "$file.XXXXXX")
trap 'rm -f "$tmp"' EXIT
cp -p "$file" "$tmp"
jq '
  def docked: (.id? == "dnbg-inbox" and .content.mod? == "dnbg-inbox");
  def panel: {id: "inbox", type: "block", content: {mod: "dnbg-inbox", props: {bare: true, part: "panel"}}};
  # Fits the button with a count of 9+ and the 12 px margin of the tab row.
  def width: {px: 116};
  def button: {id: "inbox-button", type: "block", size: width, window_drag: true,
               content: {mod: "dnbg-inbox", props: {part: "button"}}};
  walk(if type == "object" and has("children") then .children |= map(select(docked | not)) else . end)
  | walk(if type == "object" and .id? == "panel-body"
         then if any(.children[]?; .id == "inbox")
              then .children |= map(if .id == "inbox" then .content = panel.content else . end)
              else .children += [panel] end
         else . end)
  | ([.. | objects | select(.id? == "inbox-button")] | length > 0) as $buttoned
  | walk(if type == "object" and .id? == "tabs" and .type == "block" and ($buttoned | not)
         then {id: "tabs-row", type: "row", resizable: false, children: [del(.size), button]}
              + (if has("size") then {size: .size} else {} end)
         else . end)
  | walk(if type == "object" and .id? == "inbox-button" then .size = width else . end)
' "$file" >"$tmp"
if cmp -s "$tmp" <(jq . "$file"); then
  echo "dock.sh: $name already shows dnbg-inbox"
else
  mv "$tmp" "$file"
  echo "dock.sh: docked dnbg-inbox in $name"
fi

herdr-app "do" layout.switch "$(jq -cn --arg n "$name" '{name: $n}')" >/dev/null
