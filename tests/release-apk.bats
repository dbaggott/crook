#!/usr/bin/env bats
#
# Tests for .github/release-apk.sh. Each test copies the script into a
# throwaway repo whose surfaces/android/gradlew is a stub that fails as many
# times as $D/failures says, then writes an APK, and records each call in
# $D/calls. The SDK in $T/sdk has a stub apksigner.

bats_require_minimum_version 1.5.0

setup() {
  T=$BATS_TEST_TMPDIR
  export D="$T/data"; mkdir -p "$D"; : > "$D/calls"; echo 0 > "$D/failures"
  R="$T/repo"; mkdir -p "$R/.github" "$R/surfaces/android" "$T/sdk/build-tools/1.0.0"
  git init -q "$R"
  cp "${BATS_TEST_DIRNAME}"/../.github/{release-apk,apk-version-code}.sh "$R/.github/"

  cat > "$R/surfaces/android/gradlew" <<'SH'
#!/usr/bin/env bash
echo "$CROOK_VERSION_NAME $CROOK_VERSION_CODE $*" >> "$D/calls"
if (($(wc -l < "$D/calls") <= $(cat "$D/failures"))); then
  echo "Plugin was not found" >&2
  exit 1
fi
mkdir -p surfaces/android/build/outputs/apk/release
echo apk > surfaces/android/build/outputs/apk/release/crook-android-release.apk
SH
  printf '#!/usr/bin/env bash\n' > "$T/sdk/build-tools/1.0.0/apksigner"
  chmod +x "$R/surfaces/android/gradlew" "$T/sdk/build-tools/1.0.0/apksigner"

  export ANDROID_HOME="$T/sdk" CROOK_KEYSTORE=key CROOK_KEYSTORE_PASSWORD=password
  export RELEASE_APK_RETRY_SECONDS=0
  cd "$R"
}

calls() { wc -l < "$D/calls" | tr -d ' '; }

@test "a build that works runs once and prints only the APK's path" {
  run --separate-stderr .github/release-apk.sh 1.2.3
  [ "$status" -eq 0 ]
  [ "$output" = dist/crook.apk ]
  [ -f dist/crook.apk ]
  [ "$(cat "$D/calls")" = "1.2.3 10203 -p surfaces/android assembleRelease" ]
}

@test "a build that fails once is tried again" {
  echo 1 > "$D/failures"
  run --separate-stderr .github/release-apk.sh 1.2.3
  [ "$status" -eq 0 ]
  [ "$output" = dist/crook.apk ]
  [ "$(calls)" -eq 2 ]
}

@test "a build that keeps failing fails the script, with the build's error and no path" {
  echo 9 > "$D/failures"
  run --separate-stderr .github/release-apk.sh 1.2.3
  [ "$status" -eq 1 ]
  [ -z "$output" ]
  [[ "$stderr" == *"Plugin was not found"* ]]
  [[ "$stderr" == *"::error::the Android app did not build in 3 tries"* ]]
  [ "$(calls)" -eq 3 ]
}
