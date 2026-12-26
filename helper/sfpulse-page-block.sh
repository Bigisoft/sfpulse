# sfpulse-page-block.sh: what the scripts that put one marked block into a
# system QML file have in common (sfpulse-settings-page, sfpulse-bluetooth-page).
# Read in with "."; the script sets BEGIN and END, its first and last line of
# the block, before. BusyBox tools only.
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

# puts file $1 in the place of page $2 in one step: a copy beside it keeps the
# owner, mode and time, then a rename
put() {
  cp -p "$2" "$2.sfpulse-new" && cat "$1" > "$2.sfpulse-new" && cmp -s "$1" "$2.sfpulse-new" &&
    touch -r "$2" "$2.sfpulse-new" && mv -f "$2.sfpulse-new" "$2" || { rm -f "$2.sfpulse-new"; return 1; }
  restorecon "$2" 2>/dev/null
  return 0
}

# puts block text file $3 into original $1 after line $2 and the result in the
# place of file $4. Only a file that can be put back exactly is changed.
# Status 0: written or nothing to do, 1: left alone.
insert() {
  { head -n "$2" "$1" && cat "$3" && tail -n +$(($2 + 1)) "$1"; } > "$W/new" || return 1
  cmp -s "$W/new" "$4" && return 0
  if ! strip "$W/new" "$W/back" || ! cmp -s "$W/back" "$1"; then
    echo "$4: the block could not be taken out again: left alone"; return 1
  fi
  put "$W/new" "$4" || { echo "$4: could not write"; return 1; }
  echo "$4: block added"
}

# takes the block out of every file named on standard input
restore_all() {
  rc=0
  while IFS= read -r f; do
    has_block "$f" || continue
    if strip "$f" "$W/orig" && put "$W/orig" "$f"; then echo "$f: block taken out"
    else echo "$f: could not take the block out"; rc=1; fi
  done
  return $rc
}

# succeeds when one of the files named on standard input has a whole block
any_block() {
  while IFS= read -r f; do has_block "$f" && block_lines "$f" >/dev/null && return 0; done
  return 1
}
