#!/usr/bin/env bash
# Installs the notifier the inbox posts its macOS banners through:
# ~/Applications/Herdr Inbox.app, a copy of Homebrew's terminal-notifier.app
# carrying its own bundle id, name and Herdr's icon, so its banners show
# Herdr's icon and get their own "Herdr Inbox" entry in System Settings →
# Notifications. One copy per Mac, outside any checkout: every copy shares the
# bundle id, and macOS resolves a banner's click, and `tccutil`, by that id.
# Run it again to rebuild the copy, after a terminal-notifier or Herdr update.
# Its last step posts a test banner, which makes macOS ask for permission.
#
#   notifier.sh
set -euo pipefail

app="$HOME/Applications/Herdr Inbox.app"
id=local.dnbg-inbox.notifier
icon=/Applications/Herdr.app/Contents/Resources/Herdr.icns

if ! prefix=$(brew --prefix terminal-notifier 2>/dev/null) || [ ! -d "$prefix/terminal-notifier.app" ]; then
  echo "notifier.sh: terminal-notifier is not installed; run: brew install terminal-notifier" >&2
  exit 1
fi
if [ ! -f "$icon" ]; then
  echo "notifier.sh: no $icon; install Herdr in /Applications first" >&2
  exit 1
fi

mkdir -p "$HOME/Applications"
rm -rf "$app"
cp -R "$prefix/terminal-notifier.app" "$app"
plist="$app/Contents/Info.plist"
chmod u+w "$plist" "$app/Contents/Resources"
plutil -replace CFBundleIdentifier -string "$id" "$plist"
plutil -replace CFBundleName -string "Herdr Inbox" "$plist"
cp "$icon" "$app/Contents/Resources/Herdr.icns"
plutil -replace CFBundleIconFile -string Herdr "$plist"
codesign --force --sign - "$app"
echo "notifier.sh: installed $app"

set +e
"$app/Contents/MacOS/terminal-notifier" -title "Herdr Inbox" \
  -message "Banners for new inbox cards will look like this." -group dnbg-inbox-notifier-test
code=$?
set -e
case $code in
  0) echo "notifier.sh: posted a test banner" ;;
  3)
    echo "notifier.sh: notifications are not allowed for Herdr Inbox. Allow them in System Settings → Notifications → Herdr Inbox, then run this again." >&2
    exit 3
    ;;
  *)
    echo "notifier.sh: the test banner failed (exit $code)" >&2
    exit "$code"
    ;;
esac
