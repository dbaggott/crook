#!/usr/bin/env bash
# Runs a command with this checkout's crook in place of the installed one, and
# with cards and a Herdr of its own, so that the cards and agents of the crook
# in use stay as they are. "Trying a branch" in docs/development.md says how to
# use it, and what it does not cover.
#
#   scripts/try.sh <command> [<argument>...]
#   scripts/try.sh --herdr <command> [<argument>...]
#   scripts/try.sh --stop
#
# --herdr starts the command in a terminal of the trial's Herdr and comes back
# at once. --stop ends that Herdr with all that runs in it, and removes the
# trial's files. Each checkout has one trial, which lasts from call to call.
# Exits as the command does, 2 on a usage error, and 3 when the build failed.
set -euo pipefail

usage() { echo "usage: try.sh [--herdr] <command> [<argument>...] | try.sh --stop" >&2; exit 2; }

mode=run
case ${1-} in
  --herdr) mode=herdr; shift ;;
  --stop) [ $# -eq 1 ] || usage; mode=stop ;;
  -*) usage ;;
esac
[ $mode = stop ] || [ $# -gt 0 ] || usage

here=$(cd "$(dirname "$0")/.." && pwd -P)
# Herdr puts its socket under XDG_STATE_HOME, and a socket's path may be no
# longer than about 100 characters.
trial=$HOME/.cache/crook-try/$(printf %s "$here" | cksum | cut -d' ' -f1)

# hc finds its Herdr by XDG_STATE_HOME. The HC_ variables are of the terminal
# this runs in.
for v in $(compgen -e HC_ || true); do unset "$v"; done
export XDG_STATE_HOME=$trial

if [ $mode = stop ]; then
  if [ -d "$trial/herdr-core" ]; then hc server stop; fi
  rm -rf "$trial"
  exit
fi

mkdir -p "$trial/bin"
(cd "$here" && go build -o "$trial/build/crook" ./core/cmd/crook) || exit 3
cat > "$trial/bin/crook" <<'SHIM'
#!/bin/sh
case ${1-} in
  setup | self-upgrade | serve)
    echo "crook $1 changes or stands in for the crook in use, so a trial does not run it" >&2
    exit 2 ;;
esac
exec "$(dirname "$0")/../build/crook" "$@"
SHIM
chmod +x "$trial/bin/crook"
export PATH=$trial/bin:$PATH

# Herdr gives a program the login shell's environment, not this one.
[ $mode = run ] || set -- hc run --bg env "PATH=$PATH" "XDG_STATE_HOME=$XDG_STATE_HOME" "$@"
exec "$@"
