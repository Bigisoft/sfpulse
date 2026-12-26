#!/bin/sh
# sfpulse-bluetooth-page: shows the battery level of a connected Bluetooth
# device in the device lists of the system ("Connected - 80%"), or takes it
# out again.
#   apply    put our block into the lists that fit (safe to run again; the
#            package runs it after its own install and after every package that
#            brings files into the folders below, so an OS update is covered)
#   restore  take the block out again: the files are then the originals, byte
#            for byte
#   check    exit 0 if at least one list has the block
#
# Settings > Bluetooth has two versions: with Android App Support installed the
# page and its device list come from App Support's Bluetooth package, without it
# from the Sailfish.Bluetooth component, which the Bluetooth share page uses
# too. Both lists have the same shape, so both get the same block: a Loader
# beside the small "Connected" line that shows
# /usr/share/sfpulse/qml/BluetoothLevel.qml after that text, for connected
# devices only. Nothing of the original is changed. When that file is missing
# or broken the Loader stays empty and the list works as before.
#
# A list is recognised by what it does, not by its name: the one Label with
# the text "Connected", with an id, directly in the ListItem that is the only
# delegate of the file. Anything else means a changed file: it is left alone.
#
# A script of its own, not a part of sfpulse-settings-page: going back to a
# version without it replaces that one before our removal script runs, and the
# block would stay in the lists for good.
# Nothing is restarted here. Run as root. BusyBox tools only.
set -u
DIRS=${SFPULSE_BT_DIRS:-/usr/share/jolla-settings/pages /usr/lib64/qt5/qml/Sailfish/Bluetooth /usr/lib/qt5/qml/Sailfish/Bluetooth}
QML=/usr/share/sfpulse/qml/BluetoothLevel.qml
# do not change this text: installed lists are cleaned up by it
BEGIN="// sfpulse begin: Bluetooth battery (taken out when Pulse is removed)"
END="// sfpulse end"
CONNECTED='"components_bluetooth-la-connected"'
. "$(dirname "$0")/sfpulse-page-block.sh" || exit 1

# prints "<line the block goes after> <its indentation> <id of the label>";
# fails when the file is not laid out as described above
find_place() {
  awk -v text="$CONNECTED" '
    function indent(s) { match(s, /^ */); return RLENGTH }
    { line[NR] = $0 }
    index($0, text) { calls++; call = NR }
    /^ *delegate:/ { delegates++ }
    END {
      if (calls != 1 || delegates != 1) exit 1
      for (open = call; open > 0; open--) if (line[open] ~ /^ *Label \{$/) break
      if (open < 2) exit 1
      in_label = indent(line[open])
      # the label ends at the first line indented no deeper than its start
      for (close_at = open + 1; close_at <= NR; close_at++) {
        if (line[close_at] != "" && indent(line[close_at]) <= in_label) break
        if (line[close_at] ~ /^ *id: [a-z_][A-Za-z0-9_]*$/ && indent(line[close_at]) == in_label + 4) {
          ids++; id = line[close_at]; sub(/^ *id: /, "", id)
        }
        if (line[close_at] ~ /model\.Connected/) states++
      }
      if (close_at <= call || close_at > NR || line[close_at] !~ /^ *\}$/ || indent(line[close_at]) != in_label) exit 1
      if (ids != 1 || !states) exit 1
      # and it stands directly in the row
      for (up = open - 1; up > 0; up--)
        if (line[up] != "" && indent(line[up]) < in_label) break
      if (up < 1 || line[up] !~ /^ *delegate: ListItem \{$/) exit 1
      print close_at, in_label, id
    }' "$1"
}

block() { # indentation, id of the label
  p=$(printf "%${1}s" "")
  cat <<EOT
$p$BEGIN
${p}Loader {
$p    anchors { left: $2.left; leftMargin: $2.contentWidth; right: $2.right; top: $2.top }
$p    active: !!model.Connected
$p    source: "file://$QML"
$p    onLoaded: {
$p        item.address = Qt.binding(function () { return model.Address })
$p        item.color = Qt.binding(function () { return $2.color })
$p    }
$p}
$p$END
EOT
}

lists() {
  for d in $DIRS; do
    for f in "$d"/*.qml "$d"/*/*.qml; do plain "$f" && printf '%s\n' "$f"; done
  done
}

apply() {
  lists | {
    done_=0
    while IFS= read -r f; do
      grep -qF -e "$CONNECTED" "$f" || continue
      strip "$f" "$W/orig" || { echo "$f: damaged block: left alone"; continue; }
      place=$(find_place "$W/orig") || { echo "$f: this version is not known: left alone"; continue; }
      set -- $place
      block "$2" "$3" > "$W/block"
      insert "$W/orig" "$1" "$W/block" "$f" && done_=$((done_ + 1))
    done
    [ $done_ -gt 0 ] || { echo "no Bluetooth device list that fits"; exit 1; }
  }
}

case "${1:-}" in
apply) W=$(mktemp -d) && apply ;;
restore) W=$(mktemp -d) && lists | restore_all ;;
check) lists | any_block ;;
*) echo "usage: $0 apply|restore|check" >&2; exit 2 ;;
esac
