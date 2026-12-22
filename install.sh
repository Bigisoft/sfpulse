#!/bin/sh
# Run as root on the phone (devel-su). Argument: private staging directory
# (default /tmp/sfpulse) with sfpulse, sfpulse.service, the QML files
# (sfpulse.qml and the files it uses), sfpulse.desktop and icon.png, owned
# by defaultuser or root and not writable by group or others. Files are
# copied into a root-only directory, checked, and installed from that copy.
set -e
S=${1:-/tmp/sfpulse}
QML="sfpulse.qml BatteryTab.qml BatteryChart.qml UsageDelegate.qml AppsTab.qml NetworkTab.qml ServicesTab.qml StartupTab.qml AppDetailPage.qml EstimateInfoPage.qml CoverPage.qml HeatTab.qml"
owner_ok() { o=$(stat -c %U "$1"); [ "$o" = defaultuser ] || [ "$o" = root ]; }
no_gw() { [ $(( 0$(stat -c %a "$1") & 022 )) -eq 0 ]; }
if [ -L "$S" ] || [ ! -d "$S" ] || ! owner_ok "$S" || ! no_gw "$S"; then
  echo "refusing $S: not a private directory"; exit 1
fi
P=$(mktemp -d /root/sfpulse.XXXXXX)
trap 'rm -rf "$P"' EXIT
for f in sfpulse sfpulse.service sfpulse.desktop icon.png icon-m-thermometer.png $QML; do
  cp -P "$S/$f" "$P/$f"
  if [ -L "$P/$f" ] || [ ! -f "$P/$f" ]; then echo "refusing $S/$f"; exit 1; fi
done
install -m 755 "$P/sfpulse" /usr/local/bin/sfpulse
install -m 644 "$P/sfpulse.service" /etc/systemd/system/sfpulse.service
install -d -m 755 /usr/share/sfpulse/qml
for f in $QML; do install -m 644 "$P/$f" /usr/share/sfpulse/qml/$f; done
install -m 644 "$P/icon.png" /usr/share/sfpulse/icon.png
# tab icon next to the theme's own icons, so it is tinted for light and dark ambiences
for d in /usr/share/themes/sailfish-default/silica/z*/icons-monochrome; do
  [ -d "$d" ] && install -m 644 "$P/icon-m-thermometer.png" "$d/icon-m-sfpulse-thermometer.png"
done
install -m 644 "$P/sfpulse.desktop" /usr/share/applications/sfpulse.desktop
rm -rf "$S"
systemctl daemon-reload
systemctl enable sfpulse
systemctl restart sfpulse
sleep 3
systemctl is-active sfpulse
journalctl -u sfpulse --no-pager -n 6 | cut -c40-220
# Uninstall: systemctl disable --now sfpulse
#   rm -r /usr/local/bin/sfpulse /etc/systemd/system/sfpulse.service \
#     /usr/share/sfpulse /usr/share/applications/sfpulse.desktop /var/lib/sfpulse
#   systemctl daemon-reload
#   (Android apps whose start at boot was turned off in Pulse stay off: turn them
#    back on in Pulse before uninstalling, or see /var/lib/sfpulse/android-boot.json.)
