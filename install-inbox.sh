#!/usr/bin/env bash
# Installs or updates dnbg-inbox on this machine from a checkout of this repo:
# builds the core into a folder on the login shell's PATH and, where Herdr is
# installed, links the mod into Herdr's mods folder, docks it and installs
# the banner notifier. Run it again after pulling; every step is safe to
# repeat.
#
# --serve also sets up the server for a phone, on macOS: it records this
# machine's Tailscale login as the operator's, runs `dnbg-inbox serve` as a
# launchd agent and publishes it on the tailnet. Once it is set up, every run
# restarts it with the new core.
#
# By default it installs from the repo's main checkout, even when run from a
# linked worktree, so that removing a worktree does not leave Herdr's mod link
# pointing at nothing. --here installs from the checkout this script is in,
# for trying a branch.
#
#   install-inbox.sh [--here] [--serve] [--layout <name>]
#
# DNBG_INBOX_BIN names the folder for the core, ~/.local/bin by default (not
# GOBIN, which version managers set to a folder of their own). --layout is
# the Herdr layout dock.sh docks the inbox in, herdr-inbox by default.
# DNBG_INBOX_HERDR_APP names Herdr's app bundle, /Applications/Herdr.app by
# default, and DNBG_INBOX_TAILSCALE_APP the Tailscale app's own command, for
# tests.
# Exits 0 when every step is done, 1 when one is left for you (each says
# what to do), 2 on a usage error.
set -euo pipefail

usage() { echo "usage: install-inbox.sh [--here] [--serve] [--layout <name>]" >&2; exit 2; }

here=$(cd "$(dirname "$0")" && pwd)
from_main=true
serve=false
layout=herdr-inbox
while [ $# -gt 0 ]; do
  case $1 in
    --here) from_main=false ;;
    --serve) serve=true ;;
    --layout) [ $# -ge 2 ] || usage; layout=$2; shift ;;
    *) usage ;;
  esac
  shift
done

src=$here
if $from_main; then
  # The first entry of git worktree list is the main checkout, or the bare
  # repository when there is none.
  main=$(git -C "$here" worktree list --porcelain 2>/dev/null | sed -n '1s/^worktree //p')
  if [ -n "$main" ] && [ -d "$main/core" ]; then
    src=$main
  else
    echo "install-inbox.sh: found no main checkout with core/; pull it, or run with --here to install from $here" >&2
    exit 1
  fi
fi

left=0
say() { echo "install-inbox.sh: $*"; }
todo() { echo "install-inbox.sh: TODO: $*" >&2; left=1; }

# The core. Herdr, started from the Dock or Finder, runs programs with the
# login shell's PATH, so the core and hc must be on that one.
bin=${DNBG_INBOX_BIN:-$HOME/.local/bin}
command -v go >/dev/null || { echo "install-inbox.sh: go is not on PATH" >&2; exit 1; }
mkdir -p "$bin"
(cd "$src/core" && GOBIN="$bin" go install ./cmd/dnbg-inbox)
say "installed $bin/dnbg-inbox from $src"
# Between markers, so that what the login shell's startup files print is not
# taken for part of the PATH.
# shellcheck disable=SC2016 # expanded by the login shell
login_path=$("${SHELL:-/bin/zsh}" -lc 'printf "\n<path>%s</path>\n" "$PATH"' | sed -n 's|^<path>\(.*\)</path>$|\1|p')
case ":$login_path:" in
  *":$bin:"*) ;;
  *) todo "$bin is not on your login shell's PATH; add it, or rerun with DNBG_INBOX_BIN set to a folder that is" ;;
esac
PATH=$login_path command -v hc >/dev/null || todo "Herdr's hc is not on your login shell's PATH"
PATH=$login_path command -v gh >/dev/null || todo "gh is not on your login shell's PATH; cards about pull requests need it"

# The server. The core listens on serve_port on localhost (Port, in
# core/serve), and Tailscale publishes it on the tailnet at serve_https_port.
serve_port=8737
serve_https_port=8738
serve_label=dev.dnbg.inbox-server
serve_plist="$HOME/Library/LaunchAgents/$serve_label.plist"
# Seconds launchd gives the server to finish a running press before it kills
# it: far longer than a merge takes.
serve_exit_timeout=300

# record_access <login> <host>: records who may use the server and the name it
# answers to, keeping the config file's other keys, its mode and a symlink to
# it. A file that is not a JSON object is replaced, as
# https://github.com/dbaggott/dnbg-plugins/blob/main/dnbg-workflow/scripts/record-merge-performer.sh
# does.
record_access() {
  local file current new
  file="${XDG_CONFIG_HOME:-$HOME/.config}/dnbg-inbox/config.json"
  current=$(jq -c objects "$file" 2>/dev/null) || true
  [ -n "$current" ] || current='{}'
  mkdir -p "$(dirname "$file")" &&
    new=$(jq -n --argjson current "$current" --arg login "$1" --arg host "$2" \
      '$current + {server: {login: $login, host: $host}}') &&
    printf '%s\n' "$new" > "$file"
}

xml() { printf '%s' "$1" | sed 's/&/\&amp;/g; s/</\&lt;/g; s/>/\&gt;/g'; }

# A launchd agent gets a minimal environment, so the plist carries what the
# server needs: the login shell's PATH, for hc and gh, where the config and its
# own state are, and the merge performer named in place of the recorded one, if any.
write_plist() {
  mkdir -p "$(dirname "$serve_plist")" "$HOME/Library/Logs" && cat > "$serve_plist" <<XML
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
  <key>Label</key><string>$serve_label</string>
  <key>ProgramArguments</key>
  <array><string>$(xml "$bin/dnbg-inbox")</string><string>serve</string></array>
  <key>EnvironmentVariables</key>
  <dict>
    <key>PATH</key><string>$(xml "$login_path")</string>
    <key>XDG_CONFIG_HOME</key><string>$(xml "${XDG_CONFIG_HOME:-$HOME/.config}")</string>
    <key>XDG_STATE_HOME</key><string>$(xml "${XDG_STATE_HOME:-$HOME/.local/state}")</string>
    <key>DNBG_INBOX_WORKFLOW_SCRIPTS</key><string>$(xml "${DNBG_INBOX_WORKFLOW_SCRIPTS:-}")</string>
  </dict>
  <key>RunAtLoad</key><true/>
  <key>KeepAlive</key><true/>
  <key>ExitTimeOut</key><integer>$serve_exit_timeout</integer>
  <key>StandardErrorPath</key><string>$(xml "$HOME/Library/Logs/dnbg-inbox-server.log")</string>
</dict>
</plist>
XML
}

# Starts the server, or restarts it with the new core and plist. bootout stops
# it with SIGTERM, which lets a running press finish.
start_server() {
  local domain deadline
  domain="gui/$(id -u)"
  launchctl bootout "$domain/$serve_label" >/dev/null 2>&1 || true
  deadline=$((SECONDS + serve_exit_timeout + 10))
  while launchctl print "$domain/$serve_label" >/dev/null 2>&1; do
    [ "$SECONDS" -lt "$deadline" ] || return 1
    sleep 1
  done
  launchctl bootstrap "$domain" "$serve_plist" || return 1
  # It refuses this request, having no login, and in refusing shows it is up.
  deadline=$((SECONDS + 10))
  until [[ $(curl -s --noproxy '*' --max-time 2 "http://127.0.0.1:$serve_port/v2/cards") == *'"result":"error"'* ]]; do
    [ "$SECONDS" -lt "$deadline" ] || return 1
    sleep 1
  done
}

# publish_server <tailscale> <status JSON> <host>: adds the server's own entry
# to this machine's `tailscale serve`, unless another entry has the port. An
# entry left under an earlier name of this machine is the server's own too.
publish_server() {
  local ts=$1 target="http://127.0.0.1:$serve_port" held
  # Without certificates, `tailscale serve` would wait for someone to enable
  # them.
  if ! jq -e '(.CertDomains // []) | length > 0' <<<"$2" >/dev/null; then
    todo "HTTPS certificates are not enabled for your tailnet; enable them at https://login.tailscale.com/admin/dns and run this again with --serve"
    return
  fi
  if ! held=$("$ts" serve status --json | jq -r --arg port "$serve_https_port" --arg web "$3:$serve_https_port" --arg target "$target" '
      [.Web // {} | to_entries[] | select(.key | endswith(":" + $port))] as $on
      | if any(.Foreground // {} | .[]; .TCP[$port] != null) then "other"
        elif .TCP[$port] == null then "free"
        elif $on == [] or any($on[]; .value.Handlers != {"/": {Proxy: $target}}) then "other"
        elif any($on[]; .key == $web) then "ours"
        else "free" end'); then
    todo "could not read this machine's tailscale serve entries; run this again with --serve"
    return
  fi
  case $held in
    ours) ;;
    other) todo "another tailscale serve entry has port $serve_https_port; remove it and run this again with --serve"; return ;;
    *) "$ts" serve --bg --https="$serve_https_port" "$target" </dev/null >/dev/null ||
         { todo "tailscale serve failed; see above, then run this again with --serve"; return; } ;;
  esac
  say "the server is published at https://$3:$serve_https_port"
}

set_up_server() {
  local ts status="" access="" login host
  if $serve; then
    command -v jq >/dev/null || { todo "the server's setup needs jq"; return; }
    ts=$(PATH=$login_path command -v tailscale) || ts=${DNBG_INBOX_TAILSCALE_APP:-/Applications/Tailscale.app/Contents/MacOS/Tailscale}
    [ -x "$ts" ] || { todo "the server needs Tailscale; install it and run this again with --serve"; return; }
    # A tagged machine has no user, so its login is nobody's.
    if ! status=$("$ts" status --json) || ! access=$(jq -er '
      select((.Self.Tags // []) == []) | [.User[.Self.UserID | tostring].LoginName, (.Self.DNSName | rtrimstr("."))]
      | select(all(. != null and . != "")) | @tsv' <<<"$status"); then
      todo "Tailscale gave no login and machine name; sign in to it and run this again with --serve"
      return
    fi
    IFS=$'\t' read -r login host <<<"$access"
    record_access "$login" "$host" || { todo "could not record the server's access in config.json"; return; }
  fi
  if ! write_plist || ! start_server; then
    todo "the server did not start; see ~/Library/Logs/dnbg-inbox-server.log, then run this again"
    return
  fi
  say "the server runs $bin/dnbg-inbox"
  if $serve; then publish_server "$ts" "$status" "$host"; fi
}

if $serve && ! command -v launchctl >/dev/null; then
  todo "the server can be set up on macOS only"
elif $serve || [ -f "$serve_plist" ]; then
  set_up_server
fi

if [ ! -d "${DNBG_INBOX_HERDR_APP:-/Applications/Herdr.app}" ]; then
  say "Herdr is not installed here, so the core is all this machine needs"
  exit "$left"
fi
# The mod runs herdr-app to show an agent from a banner's click.
PATH=$login_path command -v herdr-app >/dev/null || { todo "herdr-app is not on your login shell's PATH"; exit "$left"; }

# The mod.
mods="${HERDR_APP_HOME:-$HOME/.config/herdr-app}/mods"
link="$mods/dnbg-inbox"
target="$src/surfaces/herdr-mod"
if [ -e "$link" ] && [ ! -L "$link" ]; then
  echo "install-inbox.sh: $link is not a symlink; move it away and run this again" >&2
  exit 1
fi
old=$(readlink "$link" 2>/dev/null || true)
mkdir -p "$mods"
ln -sfn "$target" "$link"
touch -h "$link"
say "linked $link -> $target"

# Herdr reports a mod whose link moved as missing until the layout is
# switched away and back; dock.sh switches back.
if [ -n "$old" ] && [ "$old" != "$target" ]; then
  herdr-app "do" layout.switch '{"name":"main"}' >/dev/null 2>&1 || true
fi
if ! "$target/dock.sh" "$layout"; then
  todo "docking failed; it needs jq and an open Herdr window; then run: $target/dock.sh $layout"
fi

# The banner notifier, once per Mac.
if [ -d "$HOME/Applications/Herdr Inbox.app" ]; then
  say "the banner notifier is installed; after updating terminal-notifier or Herdr, run $target/notifier.sh"
elif ! command -v terminal-notifier >/dev/null; then
  todo "for banners, run: brew install terminal-notifier && $target/notifier.sh"
elif ! "$target/notifier.sh"; then
  todo "the banner notifier is not working; see above, then run $target/notifier.sh"
fi

exit "$left"
