#!/bin/sh
# sfpulse-settings-page: shows "Battery use in background" on the system Settings page of
# an Android app (Settings > Apps > app), or takes it out again.
#   apply    put our block into the page (safe to run again; the package runs
#            it after its own install and after every package that brings files
#            under the Settings pages, so an OS update is covered)
#   restore  take the block out again: the page is then the original, byte for byte
#   check    exit 0 if the page has the block
#
# The Settings page has no way to add something from outside: the app list
# opens this one file by its path. So one marked block goes in, a Loader that
# shows /usr/share/sfpulse/qml/BackgroundUse.qml. When that file is missing or
# broken the Loader stays empty and the page works as before.
#
# The page is recognised by what it does, not by its name: the one file whose
# page has a packageName and exactly one switch that calls
# setAppStartOnBootup, inside a Column. Our block goes right under that switch.
# Anything else means a changed page: it is left alone, and Background use is
# then only in Pulse. Nothing is restarted here.
# Run as root. BusyBox tools only.
set -u
PAGES=${SFPULSE_PAGES:-/usr/share/jolla-settings/pages}
QML=/usr/share/sfpulse/qml/BackgroundUse.qml
# do not change this text: installed pages are cleaned up by it
BEGIN="// sfpulse begin: Background use (taken out when Pulse is removed)"
END="// sfpulse end"
. "$(dirname "$0")/sfpulse-page-block.sh" || exit 1

# prints "<line the block goes after> <its indentation> <id of the page>";
# fails when the page is not laid out as described above
find_place() {
  awk '
    function indent(s) { match(s, /^ */); return RLENGTH }
    { line[NR] = $0 }
    /^    id: [a-z_][A-Za-z0-9_]*$/ { ids++; id = $2 }
    /^    property string packageName$/ { names++ }
    /"setAppStartOnBootup"/ { calls++; call = NR }
    END {
      if (ids != 1 || names != 1 || calls != 1) exit 1
      for (open = call; open > 0; open--) if (line[open] ~ /^ *TextSwitch \{$/) break
      if (open < 2) exit 1
      in_switch = indent(line[open])
      # the switch ends at the first line indented no deeper than its start
      for (close_at = open + 1; close_at <= NR; close_at++)
        if (line[close_at] != "" && indent(line[close_at]) <= in_switch) break
      if (close_at <= call || close_at > NR || line[close_at] !~ /^ *\}$/ || indent(line[close_at]) != in_switch) exit 1
      # and it stands directly in a Column
      for (up = open - 1; up > 0; up--)
        if (line[up] != "" && indent(line[up]) < in_switch) break
      if (up < 1 || line[up] !~ /^ *Column \{$/) exit 1
      print close_at, in_switch, id
    }' "$1"
}

block() { # indentation, id of the page
  p=$(printf "%${1}s" "")
  cat <<EOF
$p$BEGIN
${p}Loader {
$p    width: parent.width
$p    source: "file://$QML"
$p    onLoaded: item.packageName = Qt.binding(function () { return $2.packageName })
$p}
$p$END
EOF
}

pages() { for f in "$PAGES"/*.qml "$PAGES"/*/*.qml; do plain "$f" && printf '%s\n' "$f"; done; }

apply() {
  found=
  n=0
  for f in $(pages | grep -v '[[:space:]]'); do
    grep -qF '"setAppStartOnBootup"' "$f" || continue
    n=$((n + 1)); found=$f
  done
  if [ $n != 1 ]; then echo "no Settings page for Android apps found that fits: left alone"; return 1; fi
  strip "$found" "$W/orig" || { echo "the Settings page has a damaged block: left alone"; return 1; }
  place=$(find_place "$W/orig") || { echo "this version of the Settings page is not known: left alone"; return 1; }
  set -- $place
  block "$2" "$3" > "$W/block"
  insert "$W/orig" "$1" "$W/block" "$found"
}

case "${1:-}" in
apply) W=$(mktemp -d) && apply ;;
restore) W=$(mktemp -d) && pages | restore_all ;;
check) pages | any_block ;;
*) echo "usage: $0 apply|restore|check" >&2; exit 2 ;;
esac
