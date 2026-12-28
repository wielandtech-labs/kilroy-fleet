#!/bin/sh
# SPDX-License-Identifier: AGPL-3.0-or-later
# Starts an Android emulator without a window, for `make test-android` in CI. Needs /dev/kvm.
set -eu

PATH="$ANDROID_HOME/cmdline-tools/latest/bin:$ANDROID_HOME/emulator:$ANDROID_HOME/platform-tools:$PATH"
image='system-images;android-33;google_apis;x86_64'
yes | sdkmanager "$image" emulator platform-tools >/dev/null
echo no | avdmanager create avd --force --name kilroy --package "$image" --device pixel_4
nohup emulator -avd kilroy -no-window -no-audio -no-boot-anim -no-snapshot -gpu swiftshader_indirect >/tmp/emulator.log 2>&1 &
timeout 600 adb wait-for-device shell 'while [ "$(getprop sys.boot_completed)" != 1 ]; do sleep 2; done' || {
	cat /tmp/emulator.log >&2
	exit 1
}
