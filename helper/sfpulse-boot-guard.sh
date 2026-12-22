#!/bin/sh
# Pulse (sfpulse): App Support start hook.
#
# App Support runs the scripts in /etc/appsupport.conf.d/init/prepare-post-hook.d
# at every start, as root, once the Android container is up and before Android
# has booted. This one turns off again the boot receivers of the Android apps
# whose "Allow to start at boot" switch is off in Pulse, before Android sends
# its boot broadcasts (see helper/bootguard.go).
#
# It runs detached in the background with no inherited input or output and
# always succeeds, so it can neither delay nor fail App Support's start.
# Results: /var/lib/sfpulse/android-boot-guard.json and the journal
# (journalctl -t sfpulse).

[ -x /usr/bin/sfpulse ] || exit 0
if command -v setsid >/dev/null 2>&1; then
    setsid /usr/bin/sfpulse boot-guard "$INSTANCE_NAME" </dev/null >/dev/null 2>&1 &
else
    /usr/bin/sfpulse boot-guard "$INSTANCE_NAME" </dev/null >/dev/null 2>&1 &
fi
exit 0
