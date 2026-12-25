#!/usr/bin/env bash
# Puts a development build of the Android app on a connected phone: checks
# that a JDK, the Android SDK, adb and one ready device are there, naming the
# fix for whichever is missing, then builds and installs the debug app beside
# a released one and opens it.
#
#   scripts/android-dev.sh [<serial>]
#
# <serial> picks the device, as `adb devices` lists it, when more than one is
# connected. Exits 0 once the app is open, 1 when something is missing (the
# message says what to do).
set -euo pipefail

app=app.dnbg.crook.debug

fail() { echo "android-dev.sh: $*" >&2; exit 1; }

[ $# -le 1 ] || fail "usage: android-dev.sh [<serial>]"
serial=${1:-}

root=$(cd "$(dirname "$0")/.." && pwd)
android=$root/surfaces/android

if [ -z "${JAVA_HOME:-}" ] && ! java -version >/dev/null 2>&1; then
  fail "no JDK: run mise install in this checkout, or install one and put its java on PATH or set JAVA_HOME to it"
fi

# The SDK Gradle builds with: local.properties' sdk.dir, else ANDROID_HOME.
sdk=
if [ -f "$android/local.properties" ]; then
  sdk=$(sed -n 's/^sdk\.dir[[:space:]]*=[[:space:]]*//p' "$android/local.properties" | tail -n 1)
fi
sdk=${sdk:-${ANDROID_HOME:-}}
if [ -z "$sdk" ]; then
  fail "no Android SDK: run mise install in this checkout, which installs one and sets ANDROID_HOME, then android sdk install platform-tools; or set ANDROID_HOME to an SDK you have, or put sdk.dir=<folder> in $android/local.properties"
fi
[ -d "$sdk" ] || fail "the Android SDK folder $sdk does not exist: point ANDROID_HOME, or sdk.dir in $android/local.properties, at an installed SDK"

# Gradle's installDebug uses the SDK's adb, so the checks use it too.
adb=$sdk/platform-tools/adb
[ -x "$adb" ] || fail "no adb in the Android SDK at $sdk: install its platform-tools with android sdk install platform-tools (mise puts android on PATH), or with Android Studio's SDK Manager"

# `adb devices` prints a header, then one "<serial><tab><state>" line each.
devices=$("$adb" devices | awk -F'\t' 'NF == 2')
if [ -z "$serial" ]; then
  case $(printf '%s' "$devices" | grep -c .) in
    0) fail "no device: connect a phone over USB, or over wireless debugging (Settings > Developer options > Wireless debugging, then adb pair and adb connect), with USB debugging on" ;;
    1) serial=$(cut -f 1 <<<"$devices") ;;
    *) fail "several devices are connected; name one: android-dev.sh <serial>
$devices" ;;
  esac
fi
state=$(awk -F'\t' -v s="$serial" '$1 == s { print $2 }' <<<"$devices")
case $state in
  device) ;;
  unauthorized) fail "$serial is unauthorized: unlock it and accept the USB debugging prompt for this computer, then run this again" ;;
  offline) fail "$serial is offline: reconnect it (replug the cable, or adb connect again over wireless debugging), then run this again" ;;
  '') fail "no device $serial is connected; adb devices lists:
${devices:-(none)}" ;;
  *) fail "$serial is in state $state, not ready: wait for it to finish, or reconnect it" ;;
esac

ANDROID_SERIAL=$serial "$android/gradlew" -p "$android" installDebug
# monkey can report a launch it could not make in its output alone. Unless told
# to press no system keys, it refuses to run on a device without physical ones.
if ! launched=$("$adb" -s "$serial" shell monkey -p "$app" -c android.intent.category.LAUNCHER --pct-syskeys 0 1 2>&1) ||
  [[ $launched == *aborted* ]]; then
  fail "installed $app on $serial but could not open it:
$launched"
fi
echo "android-dev.sh: $app is open on $serial"
