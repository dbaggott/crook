#!/usr/bin/env bash
# Builds the Android app's release APK of <version>, signed with the key in
# CROOK_KEYSTORE, a PKCS12 keystore whose one key is `crook` and whose
# password is CROOK_KEYSTORE_PASSWORD, checks its signature, and writes it to
# dist/crook.apk, whose name every release publishes it under, so that
# Obtainium can follow the releases. Prints its path.
#
# Android refuses to install an APK signed with another key over the app, so a
# release's key is never replaced.
#
# Usage: .github/release-apk.sh <version>
set -euo pipefail

cd "$(git rev-parse --show-toplevel)"
version=$1
code=$(.github/apk-version-code.sh "$version")
: "${CROOK_KEYSTORE:?the release APK is signed with the keystore CROOK_KEYSTORE names}"
: "${CROOK_KEYSTORE_PASSWORD:?the release APK is signed with the keystore password in CROOK_KEYSTORE_PASSWORD}"
: "${ANDROID_HOME:?ANDROID_HOME names the Android SDK, whose apksigner checks the signature}"

CROOK_VERSION_NAME=$version CROOK_VERSION_CODE=$code \
  surfaces/android/gradlew -p surfaces/android assembleRelease >&2
mkdir -p dist
mv surfaces/android/build/outputs/apk/release/*-release.apk dist/crook.apk
apksigner=$(find "$ANDROID_HOME/build-tools" -name apksigner | sort -V | tail -n 1)
"$apksigner" verify --verbose --print-certs dist/crook.apk >&2
echo dist/crook.apk
