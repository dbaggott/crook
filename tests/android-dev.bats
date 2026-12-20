#!/usr/bin/env bats
#
# Tests for scripts/android-dev.sh. Each test copies the script into a
# throwaway checkout whose surfaces/android/gradlew is a stub, with an SDK in
# $T/sdk whose platform-tools/adb is a stub too. java is a stub on PATH that
# fails when $D/no-java exists. adb lists the devices in $D/devices, one
# "<serial><tab><state>" line each, and both stubs record every other call,
# in order, in $D/calls; monkey aborts when $D/no-launch exists.

bats_require_minimum_version 1.5.0

setup() {
  T=$BATS_TEST_TMPDIR
  export D="$T/data"; mkdir -p "$D"; : > "$D/devices"
  R="$T/repo"; mkdir -p "$R/scripts" "$R/surfaces/android"
  cp "${BATS_TEST_DIRNAME}/../scripts/android-dev.sh" "$R/scripts/"

  cat > "$R/surfaces/android/gradlew" <<'SH'
#!/usr/bin/env bash
echo "gradlew ANDROID_SERIAL=$ANDROID_SERIAL $*" >> "$D/calls"
[ ! -e "$D/gradle-fails" ]
SH
  ADB="$T/adb"
  cat > "$ADB" <<'SH'
#!/usr/bin/env bash
if [ "$1" = devices ]; then
  echo "List of devices attached"
  cat "$D/devices"
  echo
else
  echo "adb $*" >> "$D/calls"
  [ ! -e "$D/no-launch" ] || echo "** No activities found to run, monkey aborted."
fi
SH
  STUB="$T/stub"; mkdir -p "$STUB"
  printf '#!/usr/bin/env bash\n[ ! -e "$D/no-java" ]\n' > "$STUB/java"
  chmod +x "$R/surfaces/android/gradlew" "$ADB" "$STUB/java"

  mkdir -p "$T/sdk/platform-tools"; ln -s "$ADB" "$T/sdk/platform-tools/adb"
  export ANDROID_HOME="$T/sdk"
  unset JAVA_HOME ANDROID_SDK_ROOT ANDROID_SERIAL
  export PATH="$STUB:/usr/bin:/bin"
}

device() { printf '%s\t%s\n' "$1" "$2" >> "$D/devices"; }

run_dev() { run "$R/scripts/android-dev.sh" "$@"; }

installed_on() {
  [ "$(cat "$D/calls")" = "gradlew ANDROID_SERIAL=$1 -p $R/surfaces/android installDebug
adb -s $1 shell monkey -p app.dnbg.crook.debug -c android.intent.category.LAUNCHER 1" ]
}

@test "a ready device gets installDebug with its serial, then the launch" {
  device phone1 device
  run_dev
  [ "$status" -eq 0 ]
  installed_on phone1
  [[ "$output" == *"app.dnbg.crook.debug is open on phone1"* ]]
}

@test "no JDK says to install one" {
  touch "$D/no-java"
  device phone1 device
  run_dev
  [ "$status" -eq 1 ]
  [[ "$output" == *"no JDK"*"JAVA_HOME"* ]]
  [ ! -e "$D/calls" ]
}

@test "JAVA_HOME counts as a JDK when java does not run" {
  touch "$D/no-java"
  export JAVA_HOME="$T/jdk"
  device phone1 device
  run_dev
  [ "$status" -eq 0 ]
  installed_on phone1
}

@test "no SDK says to set ANDROID_HOME or sdk.dir" {
  unset ANDROID_HOME
  ln -s "$ADB" "$STUB/adb"
  device phone1 device
  run_dev
  [ "$status" -eq 1 ]
  [[ "$output" == *"no Android SDK"*"ANDROID_HOME"*"sdk.dir"* ]]
  [ ! -e "$D/calls" ]
}

@test "an SDK folder that does not exist says so" {
  export ANDROID_HOME="$T/nowhere"
  run_dev
  [ "$status" -eq 1 ]
  [[ "$output" == *"$T/nowhere does not exist"* ]]
}

@test "sdk.dir in local.properties names the SDK" {
  unset ANDROID_HOME
  echo "sdk.dir=$T/sdk" > "$R/surfaces/android/local.properties"
  device phone1 device
  run_dev
  [ "$status" -eq 0 ]
  installed_on phone1
}

@test "no adb in the SDK or on PATH says to install platform-tools" {
  rm "$T/sdk/platform-tools/adb"
  run_dev
  [ "$status" -eq 1 ]
  [[ "$output" == *"no adb"*"platform-tools"* ]]
}

@test "adb on PATH serves when the SDK has none" {
  rm "$T/sdk/platform-tools/adb"
  ln -s "$ADB" "$STUB/adb"
  device phone1 device
  run_dev
  [ "$status" -eq 0 ]
  installed_on phone1
}

@test "no device says to connect one over USB or wireless debugging" {
  run_dev
  [ "$status" -eq 1 ]
  [[ "$output" == *"no device"*"USB"*"wireless debugging"* ]]
  [ ! -e "$D/calls" ]
}

@test "an unauthorized device says to accept the prompt on the phone" {
  device phone1 unauthorized
  run_dev
  [ "$status" -eq 1 ]
  [[ "$output" == *"phone1 is unauthorized"*"accept"* ]]
  [ ! -e "$D/calls" ]
}

@test "an offline device says to reconnect it" {
  device phone1 offline
  run_dev
  [ "$status" -eq 1 ]
  [[ "$output" == *"phone1 is offline"*"reconnect"* ]]
  [ ! -e "$D/calls" ]
}

@test "several devices without a serial lists them and asks for one" {
  device phone1 device
  device 192.168.1.5:5555 device
  run_dev
  [ "$status" -eq 1 ]
  [[ "$output" == *"name one"* ]]
  [[ "$output" == *"phone1"* && "$output" == *"192.168.1.5:5555"* ]]
  [ ! -e "$D/calls" ]
}

@test "a serial given picks that device" {
  device phone1 device
  device 192.168.1.5:5555 device
  run_dev 192.168.1.5:5555
  [ "$status" -eq 0 ]
  installed_on 192.168.1.5:5555
}

@test "a serial given that is not connected lists what is" {
  device phone1 device
  run_dev phone2
  [ "$status" -eq 1 ]
  [[ "$output" == *"no device phone2"*"phone1"* ]]
}

@test "a serial given is checked for its state too" {
  device phone1 device
  device phone2 unauthorized
  run_dev phone2
  [ "$status" -eq 1 ]
  [[ "$output" == *"phone2 is unauthorized"* ]]
}

@test "a failed build does not launch" {
  touch "$D/gradle-fails"
  device phone1 device
  run_dev
  [ "$status" -ne 0 ]
  [ "$(cat "$D/calls")" = "gradlew ANDROID_SERIAL=phone1 -p $R/surfaces/android installDebug" ]
}

@test "a launch monkey aborts says the app did not open" {
  touch "$D/no-launch"
  device phone1 device
  run_dev
  [ "$status" -eq 1 ]
  [[ "$output" == *"could not open it"*"monkey aborted"* ]]
}
