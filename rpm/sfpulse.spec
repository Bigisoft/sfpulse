# Packs a prebuilt static aarch64 binary: no stripping, no debuginfo, no
# automatic dependency scan (the binary is static Go).
%global debug_package %{nil}
%global __os_install_post %{nil}
%global _build_id_links none
%define _binary_payload w6.xzdio
AutoReqProv: no

Name:       sfpulse
Version:    %{?ver}%{!?ver:0.0.0}
Release:    1
Summary:    Pulse: battery use, battery health, temperatures, apps and network
License:    MIT
URL:        https://github.com/Bigisoft/sfpulse
Requires:   sailfishsilica-qt5
Requires:   libsailfishapp-launcher
Requires:   systemd

%description
Pulse adds per-app battery use since the last charge, battery health, the
temperature of every part of the phone, running Sailfish and Android apps,
network connections, services and startup switches to Sailfish OS. A root
helper service records battery use in the background; the Silica app shows
it. Made for Jolla phones.

%install
rm -rf %{buildroot}
install -D -m 755 %{_sourcedir}/sfpulse %{buildroot}/usr/bin/sfpulse
install -D -m 644 %{_sourcedir}/sfpulse.service %{buildroot}/usr/lib/systemd/system/sfpulse.service
# run by App Support at each of its starts (user hook directory): keeps the
# Android apps whose start at boot is off from starting
install -D -m 755 %{_sourcedir}/sfpulse-boot-guard.sh \
    %{buildroot}/etc/appsupport.conf.d/init/prepare-post-hook.d/50-sfpulse-boot-guard.sh
install -d %{buildroot}/usr/share/sfpulse/qml
install -m 644 %{_sourcedir}/qml/*.qml %{buildroot}/usr/share/sfpulse/qml/
install -m 644 %{_sourcedir}/icon.png %{buildroot}/usr/share/sfpulse/icon.png
install -D -m 644 %{_sourcedir}/sfpulse.desktop %{buildroot}/usr/share/applications/sfpulse.desktop
# tab icon next to the theme's icons, so it is tinted for light and dark ambiences
for z in z1.0 z1.25 z1.5 z1.5-large z1.75 z2.0 z2.5; do
    install -D -m 644 %{_sourcedir}/icon-m-thermometer.png \
        %{buildroot}/usr/share/themes/sailfish-default/silica/$z/icons-monochrome/icon-m-sfpulse-thermometer.png
done
install -d -m 700 %{buildroot}/var/lib/sfpulse

%pre
# first package install over an older script install: stop it and remove
# the copies no package owns (the data in /var/lib/sfpulse is kept)
if [ "$1" -eq 1 ] && [ -e /etc/systemd/system/sfpulse.service ]; then
    systemctl disable --now sfpulse >/dev/null 2>&1 || :
    rm -f /etc/systemd/system/sfpulse.service /usr/local/bin/sfpulse
    systemctl daemon-reload >/dev/null 2>&1 || :
fi

%post
systemctl daemon-reload >/dev/null 2>&1 || :
# enabled through /etc (not a wants link in the package), so it can be
# switched off at boot like any service, also from Pulse's Startup tab
if [ "$1" -eq 1 ]; then
    systemctl enable --now sfpulse >/dev/null 2>&1 || :
fi

%preun
if [ "$1" -eq 0 ]; then
    systemctl disable --now sfpulse >/dev/null 2>&1 || :
fi

%postun
systemctl daemon-reload >/dev/null 2>&1 || :
if [ "$1" -ge 1 ]; then
    systemctl try-restart sfpulse >/dev/null 2>&1 || :
else
    rm -rf /var/lib/sfpulse
fi

%files
%defattr(-,root,root,-)
/usr/bin/sfpulse
/usr/lib/systemd/system/sfpulse.service
%dir /etc/appsupport.conf.d/init
%dir /etc/appsupport.conf.d/init/prepare-post-hook.d
/etc/appsupport.conf.d/init/prepare-post-hook.d/50-sfpulse-boot-guard.sh
/usr/share/sfpulse
/usr/share/applications/sfpulse.desktop
/usr/share/themes/sailfish-default/silica/*/icons-monochrome/icon-m-sfpulse-thermometer.png
%dir /var/lib/sfpulse
