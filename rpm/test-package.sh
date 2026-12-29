#!/bin/sh
# Installs, updates and removes the built package on a throwaway machine (CI
# only, as root) next to stand-ins for the packages that own the Settings page
# and the lists of Bluetooth devices. The page has to get the block and to be
# the original again at the end. The lists, which test builds of 1.8.0 changed,
# have to be the originals all the time. Usage: rpm/test-package.sh <sfpulse rpm> <the same with a higher version>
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
  { cat "$HERE/../helper/testdata/old-list.qml"; echo "// version $1"; } > "$W/list-$1.qml"
  { cat "$HERE/../helper/testdata/old-list-block.qml"; echo "// version $1"; } > "$W/list-block-$1.qml"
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
has_block() { # what, version of the lists
  grep -q "sfpulse begin" $PAGE || { echo "FAILED: $1: no block in $PAGE"; exit 1; }
  original_lists "$1" "$2"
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
  for f in battery nights drain android-sleep; do echo "{\"$f\":1}" > $DATA/$f.json; done
}
still_recorded() {
  for f in battery nights drain android-sleep; do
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

old_sfpulse_bt() { # stands in for a test build of 1.8.0 whose own clean-up fails
  cat > "$W/oldbt.spec" <<EOF
Name: sfpulse
Version: 0.0.0.2
Release: 1
Summary: stand-in
License: MIT
BuildArch: noarch
%description
stand-in
%install
mkdir -p %{buildroot}/usr/libexec/sfpulse
printf '#!/bin/sh\nexit 0\n' > %{buildroot}/usr/libexec/sfpulse/sfpulse-bluetooth-page
%preun
/usr/libexec/sfpulse/sfpulse-bluetooth-page || :
%postun
# the service saves once more when it is stopped
echo '{"noticesOff":true}' > $DATA/bluetooth.json
%files
%attr(755,root,root) /usr/libexec/sfpulse/sfpulse-bluetooth-page
EOF
  rpmbuild -bb --quiet --define "_topdir $W/build" "$W/oldbt.spec"
}
block_in_lists() { # version of the lists; the time stays, as rpm looks at it
  for f in $LIST1 $LIST2; do
    touch -r $f "$W/time"
    cat "$W/list-block-$1.qml" > $f
    touch -r "$W/time" $f
  done
}
# what a test build has put into the lists and into its folder
like_a_test_build() { # version of the lists
  block_in_lists $1
  mkdir -p $DATA
  echo '{"noticesOff":true}' > $DATA/bluetooth.json
  echo x > $DATA/bluetooth.json.tmp
  recorded
}
no_bluetooth() {
  for f in $DATA/bluetooth.json $DATA/bluetooth.json.tmp /usr/libexec/sfpulse/sfpulse-bluetooth-page \
      /usr/share/sfpulse/qml/BluetoothLevel.qml /usr/share/sfpulse/qml/BluetoothPage.qml; do
    [ ! -e $f ] || { echo "FAILED: $1: $f is still there"; exit 1; }
  done
}

page_package 1
page_package 2
list_package 1
list_package 2
old_sfpulse
old_sfpulse_17
old_sfpulse_bt
OLDBT=$(echo "$W"/build/RPMS/noarch/sfpulse-0.0.0.2-*.rpm)
OLD=$(echo "$W"/build/RPMS/noarch/sfpulse-0.0.0.0-*.rpm)
OLD17=$(echo "$W"/build/RPMS/noarch/sfpulse-0.0.0.1-*.rpm)
rpm -i --nodeps "$W"/build/RPMS/noarch/fake*-1-*.rpm
original "before" 1
sfpulse -i
has_block "after the install" 1
recorded
rpm -U --nodeps "$W"/build/RPMS/noarch/fakepage-2-*.rpm
rpm -U --nodeps "$W"/build/RPMS/noarch/fakelist1-2-*.rpm
rpm -U --nodeps "$W"/build/RPMS/noarch/fakelist2-2-*.rpm
has_block "after an update of the page and the lists" 2
sfpulse -U --replacepkgs
has_block "after installing the package again" 2
rpm -U --nodeps --ignorearch "$NEWER"
has_block "after an update of Pulse" 2
still_recorded "after an update of Pulse"
sfpulse -U --oldpackage
has_block "after going back one version" 2
still_recorded "after going back one version"
rpm -U --nodeps --oldpackage "$OLD"
original "after going back to a version without it" 2
sfpulse -U
has_block "after the update from a version without it" 2
block_in_lists 2 # left by a test build
rpm -U --nodeps --oldpackage "$OLD17"
original_lists "after going back to 1.7" 2
echo "ok: after going back to 1.7"
sfpulse -U
has_block "after the update from 1.7" 2

# from a test build of 1.8.0, whose own clean-up does nothing here: twice, the
# second time after a system update of the lists
for n in 1 2; do
  rpm -U --nodeps --oldpackage "$OLDBT"
  rpm -U --nodeps --oldpackage --replacepkgs "$W"/build/RPMS/noarch/fakelist1-$n-*.rpm "$W"/build/RPMS/noarch/fakelist2-$n-*.rpm
  like_a_test_build $n
  sfpulse -U
  has_block "after the update from a test build, lists $n" $n
  no_bluetooth "after the update from a test build"
  still_recorded "after the update from a test build"
  sfpulse -U --replacepkgs
  has_block "after installing it once more" $n
  rpm -U --nodeps --ignorearch "$NEWER"
  has_block "after the next update" $n
  no_bluetooth "after the next update"
  still_recorded "after the next update"
  sfpulse -U --oldpackage
done
# a system update of the lists alone puts nothing back
rpm -U --nodeps --oldpackage "$W"/build/RPMS/noarch/fakelist1-1-*.rpm "$W"/build/RPMS/noarch/fakelist2-1-*.rpm
has_block "after another update of the lists" 1
rpm -U --nodeps "$W"/build/RPMS/noarch/fakelist1-2-*.rpm "$W"/build/RPMS/noarch/fakelist2-2-*.rpm
# and one whose block is still there is cleaned on removal
block_in_lists 2
rpm -e --nodeps sfpulse
original "after the removal" 2
[ ! -e $DATA ] || { echo "FAILED: after the removal: $DATA is still there"; exit 1; }
sfpulse -i
rpm -e --nodeps sfpulse
original "after another round" 2
rpm -e fakepage fakelist1 fakelist2
