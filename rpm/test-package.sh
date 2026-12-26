#!/bin/sh
# Installs, updates and removes the built package on a throwaway machine (CI
# only, as root) next to a stand-in for the package that owns the Settings
# page, and checks that the page gets the block and is the original again at
# the end. Usage: rpm/test-package.sh <sfpulse rpm> <the same with a higher version>
set -eu
RPM=$1
NEWER=$2
HERE=$(cd "$(dirname "$0")" && pwd)
PAGE=/usr/share/jolla-settings/pages/some-app/page.qml
W=$(mktemp -d)
trap 'rm -rf "$W"' EXIT
[ ! -e /usr/share/jolla-settings ] || { echo "this looks like a phone: not run"; exit 1; }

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
has_block() { grep -q "sfpulse begin" $PAGE || { echo "FAILED: $1: no block in the page"; exit 1; }; echo "ok: $1"; }
original() {
  cmp "$W/page-$2.qml" $PAGE || { echo "FAILED: $1: not the original"; exit 1; }
  rpm -V fakepage || { echo "FAILED: $1: rpm sees a change"; exit 1; }
  echo "ok: $1"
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

page_package 1
page_package 2
old_sfpulse
OLD=$(echo "$W"/build/RPMS/noarch/sfpulse-*.rpm)
rpm -i --nodeps "$W"/build/RPMS/noarch/fakepage-1-*.rpm
original "before" 1
sfpulse -i
has_block "after the install"
rpm -U --nodeps "$W"/build/RPMS/noarch/fakepage-2-*.rpm
has_block "after an update of the page"
sfpulse -U --replacepkgs
has_block "after installing the package again"
rpm -U --nodeps --ignorearch "$NEWER"
has_block "after an update of Pulse"
sfpulse -U --oldpackage
has_block "after going back one version"
rpm -U --nodeps --oldpackage "$OLD"
original "after going back to a version without it" 2
sfpulse -U
has_block "after the update from a version without it"
rpm -e --nodeps sfpulse
original "after the removal" 2
sfpulse -i
rpm -e --nodeps sfpulse
original "after another round" 2
rpm -e fakepage
