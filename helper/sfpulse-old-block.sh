#!/bin/sh
# sfpulse-old-block: takes out what test builds of 1.8.0 put into the system's
# lists of Bluetooth devices, a marked block that showed the battery level. No
# later version puts it there. The lists are then the originals, byte for byte;
# a list without the block is not touched. The package runs it after each
# install and before its removal. Run as root. BusyBox tools only.
set -u
DIRS=${SFPULSE_OLD_DIRS:-/usr/share/jolla-settings/pages /usr/lib64/qt5/qml/Sailfish/Bluetooth /usr/lib/qt5/qml/Sailfish/Bluetooth}
# do not change this text: the block is found by it
BEGIN="// sfpulse begin: Bluetooth battery (taken out when Pulse is removed)"
END="// sfpulse end"
. "$(dirname "$0")/sfpulse-page-block.sh" || exit 1

W=$(mktemp -d) || exit 1
for d in $DIRS; do
  for f in "$d"/*.qml "$d"/*/*.qml; do plain "$f" && printf '%s\n' "$f"; done
done | restore_all
