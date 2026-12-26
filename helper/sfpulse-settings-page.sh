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
W=
trap '[ -z "$W" ] || rm -rf "$W"' EXIT

# regular files only, never through a link
plain() { [ -f "$1" ] && [ ! -L "$1" ]; }

# prints "<first line> <last line>" of our block; fails unless there is exactly
# one begin line with one end line after it
block_lines() {
  awk -v b="$BEGIN" -v e="$END" '
    { l = $0; sub(/^ +/, "", l) }
    l == b { nb++; first = NR }
    l == e { ne++; last = NR }
    END { if (nb == 1 && ne == 1 && first < last) print first, last; else exit 1 }' "$1"
}

has_block() { grep -qF -e "$BEGIN" "$1" 2>/dev/null; }

# copies page $1 to $2 without our block
strip() {
  if ! has_block "$1"; then cat "$1" > "$2"; return; fi
  at=$(block_lines "$1") || return 1
  { head -n $((${at% *} - 1)) "$1" && tail -n +$((${at#* } + 1)) "$1"; } > "$2"
}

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

# puts file $1 in the place of page $2 in one step: a copy beside it keeps the
# owner, mode and time, then a rename
put() {
  cp -p "$2" "$2.sfpulse-new" && cat "$1" > "$2.sfpulse-new" && cmp -s "$1" "$2.sfpulse-new" &&
    touch -r "$2" "$2.sfpulse-new" && mv -f "$2.sfpulse-new" "$2" || { rm -f "$2.sfpulse-new"; return 1; }
  restorecon "$2" 2>/dev/null
  return 0
}

pages() { for f in "$PAGES"/*.qml "$PAGES"/*/*.qml; do plain "$f" && printf '%s\n' "$f"; done; }

restore() {
  pages | {
    rc=0
    while IFS= read -r f; do
      has_block "$f" || continue
      if strip "$f" "$W/orig" && put "$W/orig" "$f"; then echo "background use taken out of the Settings page"
      else echo "$f: could not take the block out"; rc=1; fi
    done
    exit $rc
  }
}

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
  { head -n "$1" "$W/orig" && block "$2" "$3" && tail -n +$(($1 + 1)) "$W/orig"; } > "$W/new" || return 1
  cmp -s "$W/new" "$found" && return 0
  # only a page that can be put back exactly is changed
  if ! strip "$W/new" "$W/back" || ! cmp -s "$W/back" "$W/orig"; then
    echo "the block could not be taken out again: page left alone"; return 1
  fi
  put "$W/new" "$found" || { echo "could not write the Settings page"; return 1; }
  echo "background use added to the Settings page"
}

case "${1:-}" in
apply|restore) W=$(mktemp -d) && "$1" ;;
check) pages | { while IFS= read -r f; do has_block "$f" && block_lines "$f" >/dev/null && exit 0; done; exit 1; } ;;
*) echo "usage: $0 apply|restore|check" >&2; exit 2 ;;
esac
