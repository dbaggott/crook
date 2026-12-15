#!/usr/bin/env bash
# Installs or updates dnbg-inbox on this machine from a checkout of this repo:
# builds the core into a folder on the login shell's PATH and, where Herdr is
# installed, links the mod into Herdr's mods folder, docks it and installs
# the banner notifier. Run it again after pulling; every step is safe to
# repeat.
#
# By default it installs from the repo's main checkout, even when run from a
# linked worktree, so that removing a worktree does not leave Herdr's mod link
# pointing at nothing. --here installs from the checkout this script is in,
# for trying a branch.
#
#   install-inbox.sh [--here] [--layout <name>]
#
# DNBG_INBOX_BIN names the folder for the core, ~/.local/bin by default (not
# GOBIN, which version managers set to a folder of their own). --layout is
# the Herdr layout dock.sh docks the inbox in, herdr-inbox by default.
# DNBG_INBOX_HERDR_APP names Herdr's app bundle, /Applications/Herdr.app by
# default, for tests.
# Exits 0 when every step is done, 1 when one is left for you (each says
# what to do), 2 on a usage error.
set -euo pipefail

usage() { echo "usage: install-inbox.sh [--here] [--layout <name>]" >&2; exit 2; }

here=$(cd "$(dirname "$0")" && pwd)
from_main=true
layout=herdr-inbox
while [ $# -gt 0 ]; do
  case $1 in
    --here) from_main=false ;;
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
  if [ -n "$main" ] && [ -d "$main/dnbg-inbox/core" ]; then
    src="$main/dnbg-inbox"
  else
    echo "install-inbox.sh: found no main checkout with dnbg-inbox/core; pull it, or run with --here to install from $here" >&2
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
