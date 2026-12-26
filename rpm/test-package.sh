#!/bin/sh
# Installs, updates and removes the built package on a throwaway machine (CI
# only, as root) next to stand-ins for the packages that own the Settings page
# and the lists of Bluetooth devices, and checks that the files get the block
# and are the originals again at the end. Usage: rpm/test-package.sh <sfpulse rpm> <the same with a higher version>
set -eu
RPM=$1
NEWER=$2
HERE=$(cd "$(dirname "$0")" && pwd)
PAGE=/usr/share/jolla-settings/pages/some-app/page.qml
# both places a list of Bluetooth devices can come from
LIST1=/usr/share/jolla-settings/pages/some-bluetooth/List.qml
LIST2=/usr/lib64/qt5/qml/Sailfish/Bluetooth/View.qml
W=$(mktemp -d)
trap 'rm -rf "$W"' EXIT
[ ! -e /usr/share/jolla-settings ] || { echo "this looks like a phone: not run"; exit 1; }

list_package() { # version
  { cat "$HERE/../helper/testdata/bluetooth-list.qml"; echo "// version $1"; } > "$W/list-$1.qml"
  for n in 1 2; do
    eval "to=\$LIST$n"
    cat > "$W/list$n.spec" <<EOF
Name: fakelist$n
Version: $1
Release: 1
Summary: stand-in
License: MIT
BuildArch: noarch
%description
stand-in
%install
install -D -m 644 $W/list-$1.qml %{buildroot}$to
%files
$to
EOF
    rpmbuild -bb --quiet --define "_topdir $W/build" "$W/list$n.spec"
  done
}
page_package() { # version
  { cat "$HERE/../helper/testdata/settings-page.qml"; echo "// version $1"; } > "$W/page-$1.qml"
  cat > "$W/page.spec" <<EOF
Name: fakepage
Version: $1
Release: 1
Summary: stand-in
License: MIT
BuildArch: noarch
%description
stand-in
%install
install -D -m 644 $W/page-$1.qml %{buildroot}$PAGE
%files
$PAGE
EOF
  rpmbuild -bb --quiet --define "_topdir $W/build" "$W/page.spec"
}
has_block() {
  for f in $PAGE $LIST1 $LIST2; do
    grep -q "sfpulse begin" $f || { echo "FAILED: $1: no block in $f"; exit 1; }
  done
  echo "ok: $1"
}
original_lists() {
  for f in $LIST1 $LIST2; do cmp "$W/list-$2.qml" $f || { echo "FAILED: $1: $f is not the original"; exit 1; }; done
  rpm -V fakelist1 fakelist2 || { echo "FAILED: $1: rpm sees a change"; exit 1; }
}
original() {
  cmp "$W/page-$2.qml" $PAGE || { echo "FAILED: $1: not the original"; exit 1; }
  rpm -V fakepage || { echo "FAILED: $1: rpm sees a change"; exit 1; }
  original_lists "$1" "$2"
  echo "ok: $1"
}
# what the service has recorded, the last night for example, survives updates
DATA=/var/lib/sfpulse
recorded() {
  for f in battery nights bluetooth; do echo "{\"$f\":1}" > $DATA/$f.json; done
}
still_recorded() {
  for f in battery nights bluetooth; do
    [ "$(cat $DATA/$f.json)" = "{\"$f\":1}" ] || { echo "FAILED: $1: $f.json is lost"; exit 1; }
  done
  echo "ok: $1: the recorded data is there"
}
sfpulse() { rpm "$@" --nodeps --ignorearch "$RPM"; }
old_sfpulse() { # stands in for a version that knows nothing of the page
  cat > "$W/old.spec" <<EOF
Name: sfpulse
Version: 0.0.0.0
Release: 1
Summary: stand-in
License: MIT
BuildArch: noarch
%description
stand-in
%files
EOF
  rpmbuild -bb --quiet --define "_topdir $W/build" "$W/old.spec"
}

old_sfpulse_17() { # stands in for 1.7, which brings its own script for the page only
  cat > "$W/old17.spec" <<EOF
Name: sfpulse
Version: 0.0.0.1
Release: 1
Summary: stand-in
License: MIT
BuildArch: noarch
%description
stand-in
%install
mkdir -p %{buildroot}/usr/libexec/sfpulse
printf '#!/bin/sh\nexit 0\n' > %{buildroot}/usr/libexec/sfpulse/sfpulse-settings-page
%files
%attr(755,root,root) /usr/libexec/sfpulse/sfpulse-settings-page
EOF
  rpmbuild -bb --quiet --define "_topdir $W/build" "$W/old17.spec"
}

page_package 1
page_package 2
list_package 1
list_package 2
old_sfpulse
old_sfpulse_17
OLD=$(echo "$W"/build/RPMS/noarch/sfpulse-0.0.0.0-*.rpm)
OLD17=$(echo "$W"/build/RPMS/noarch/sfpulse-0.0.0.1-*.rpm)
rpm -i --nodeps "$W"/build/RPMS/noarch/fake*-1-*.rpm
original "before" 1
sfpulse -i
has_block "after the install"
recorded
rpm -U --nodeps "$W"/build/RPMS/noarch/fakepage-2-*.rpm
rpm -U --nodeps "$W"/build/RPMS/noarch/fakelist1-2-*.rpm
rpm -U --nodeps "$W"/build/RPMS/noarch/fakelist2-2-*.rpm
has_block "after an update of the page and the lists"
sfpulse -U --replacepkgs
has_block "after installing the package again"
rpm -U --nodeps --ignorearch "$NEWER"
has_block "after an update of Pulse"
still_recorded "after an update of Pulse"
sfpulse -U --oldpackage
has_block "after going back one version"
still_recorded "after going back one version"
rpm -U --nodeps --oldpackage "$OLD"
original "after going back to a version without it" 2
sfpulse -U
has_block "after the update from a version without it"
rpm -U --nodeps --oldpackage "$OLD17"
original_lists "after going back to 1.7" 2
echo "ok: after going back to 1.7"
sfpulse -U
has_block "after the update from 1.7"
rpm -e --nodeps sfpulse
original "after the removal" 2
[ ! -e $DATA ] || { echo "FAILED: after the removal: $DATA is still there"; exit 1; }
sfpulse -i
rpm -e --nodeps sfpulse
original "after another round" 2
rpm -e fakepage fakelist1 fakelist2
