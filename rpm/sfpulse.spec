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
Requires:   nemo-qml-plugin-configuration-qt5
Requires:   python3-base
Requires:   glib2
Requires:   dconf
Requires:   pulseaudio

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
# puts Background use on the system Settings page of an Android app
install -D -m 755 %{_sourcedir}/sfpulse-settings-page.sh %{buildroot}/usr/libexec/%{name}/sfpulse-settings-page
# puts the battery level into the system's lists of Bluetooth devices
install -D -m 755 %{_sourcedir}/sfpulse-bluetooth-page.sh %{buildroot}/usr/libexec/%{name}/sfpulse-bluetooth-page
install -D -m 644 %{_sourcedir}/sfpulse-page-block.sh %{buildroot}/usr/libexec/%{name}/sfpulse-page-block.sh
install -d %{buildroot}/usr/share/sfpulse/qml
install -m 644 %{_sourcedir}/qml/*.qml %{buildroot}/usr/share/sfpulse/qml/
install -m 644 %{_sourcedir}/icon.png %{buildroot}/usr/share/sfpulse/icon.png
install -D -m 644 %{_sourcedir}/sfpulse.desktop %{buildroot}/usr/share/applications/sfpulse.desktop
# opens the app when one of its notices is tapped
install -D -m 644 %{_sourcedir}/org.sfpulse.app.service %{buildroot}/usr/share/dbus-1/services/org.sfpulse.app.service
# tab icon next to the theme's icons, so it is tinted for light and dark ambiences;
# one drawing per display scale, thin lines like the system icons
for z in z1.0 z1.25 z1.5 z1.5-large z1.75 z2.0 z2.5; do
    install -D -m 644 %{_sourcedir}/icon-m-thermometer-$z.png \
        %{buildroot}/usr/share/themes/sailfish-default/silica/$z/icons-monochrome/icon-m-sfpulse-thermometer.png
done
install -d -m 700 %{buildroot}/var/lib/sfpulse
install -D -m 755 %{_sourcedir}/sfupdate-check %{buildroot}/usr/libexec/%{name}/sfupdate-check
install -D -m 644 %{_sourcedir}/%{name}-update.service %{buildroot}/usr/lib/systemd/user/%{name}-update.service
install -D -m 644 %{_sourcedir}/%{name}-update.timer %{buildroot}/usr/lib/systemd/user/%{name}-update.timer
install -D -m 644 %{_sourcedir}/%{name}.repo %{buildroot}/usr/share/sfupdate/repos.d/%{name}

%pre
# first package install over an older script install: stop it and remove
# the copies no package owns (the data in /var/lib/sfpulse is kept)
if [ "$1" -eq 1 ] && [ -e /etc/systemd/system/sfpulse.service ]; then
    systemctl disable --now sfpulse >/dev/null 2>&1 || :
    rm -f /etc/systemd/system/sfpulse.service /usr/local/bin/sfpulse
    systemctl daemon-reload >/dev/null 2>&1 || :
fi

%post
# daily update check: enabled for every user, started in the running session
# (it also takes away an update notice right after the update is installed)
systemctl --global enable %{name}-update.timer >/dev/null 2>&1 || :
if loginctl list-sessions 2>/dev/null | grep -q seat0; then
    systemctl-user daemon-reload >/dev/null 2>&1 || :
    systemctl-user start %{name}-update.timer >/dev/null 2>&1 || :
    systemctl-user start --no-block %{name}-update.service >/dev/null 2>&1 || :
fi
systemctl daemon-reload >/dev/null 2>&1 || :
# enabled through /etc (not a wants link in the package), so it can be
# switched off at boot like any service, also from Pulse's Startup tab
if [ "$1" -eq 1 ]; then
    systemctl enable --now sfpulse >/dev/null 2>&1 || :
fi

# Background use on the Settings page of an Android app: after our own install
# or update, and after every package that brings files under the Settings pages
# (an update of that page puts the original back). A page that does not fit is
# left alone. Nothing is restarted. The same for the battery level in the lists
# of Bluetooth devices, which are Settings pages or the Sailfish.Bluetooth
# component.
%posttrans
/usr/libexec/%{name}/sfpulse-settings-page apply >/dev/null 2>&1 || :
/usr/libexec/%{name}/sfpulse-bluetooth-page apply >/dev/null 2>&1 || :

%transfiletriggerin -- /usr/share/jolla-settings/pages /usr/lib64/qt5/qml/Sailfish/Bluetooth /usr/lib/qt5/qml/Sailfish/Bluetooth
/usr/libexec/%{name}/sfpulse-settings-page apply </dev/null >/dev/null 2>&1 || :
/usr/libexec/%{name}/sfpulse-bluetooth-page apply </dev/null >/dev/null 2>&1 || :

%preun
# taken out on every change of version, not only on removal: a version that
# has the switch puts it back in its posttrans, one that has not (going back
# to 1.6) leaves the original page
if [ -x /usr/libexec/%{name}/sfpulse-settings-page ]; then
    /usr/libexec/%{name}/sfpulse-settings-page restore >/dev/null 2>&1 || :
fi
if [ -x /usr/libexec/%{name}/sfpulse-bluetooth-page ]; then
    /usr/libexec/%{name}/sfpulse-bluetooth-page restore >/dev/null 2>&1 || :
fi
if [ "$1" -eq 0 ]; then
    if loginctl list-sessions 2>/dev/null | grep -q seat0; then
        systemctl-user stop %{name}-update.timer %{name}-update.service >/dev/null 2>&1 || :
    fi
    systemctl --global disable %{name}-update.timer >/dev/null 2>&1 || :
fi
if [ "$1" -eq 0 ]; then
    systemctl disable --now sfpulse >/dev/null 2>&1 || :
    # turn the Android boot receivers Pulse turned off back on; bounded, and
    # when App Support is not running it leaves a hook that does it at the
    # next App Support start (log: journalctl -t sfpulse)
    if [ -x /usr/bin/sfpulse ]; then
        if timeout 1 true >/dev/null 2>&1; then
            timeout 150 /usr/bin/sfpulse restore-boot </dev/null >/dev/null 2>&1 || :
        else
            /usr/bin/sfpulse restore-boot </dev/null >/dev/null 2>&1 || :
        fi
    fi
fi

%postun
systemctl daemon-reload >/dev/null 2>&1 || :
if [ "$1" -ge 1 ]; then
    systemctl try-restart sfpulse >/dev/null 2>&1 || :
else
    rm -rf /var/lib/sfpulse
fi

%files
%dir /usr/libexec/%{name}
/usr/libexec/%{name}/sfupdate-check
/usr/libexec/%{name}/sfpulse-settings-page
/usr/libexec/%{name}/sfpulse-bluetooth-page
/usr/libexec/%{name}/sfpulse-page-block.sh
/usr/lib/systemd/user/%{name}-update.service
/usr/lib/systemd/user/%{name}-update.timer
%dir /usr/share/sfupdate
%dir /usr/share/sfupdate/repos.d
/usr/share/sfupdate/repos.d/%{name}
%defattr(-,root,root,-)
/usr/bin/sfpulse
/usr/lib/systemd/system/sfpulse.service
%dir /etc/appsupport.conf.d/init
%dir /etc/appsupport.conf.d/init/prepare-post-hook.d
/etc/appsupport.conf.d/init/prepare-post-hook.d/50-sfpulse-boot-guard.sh
/usr/share/sfpulse
/usr/share/applications/sfpulse.desktop
/usr/share/dbus-1/services/org.sfpulse.app.service
/usr/share/themes/sailfish-default/silica/*/icons-monochrome/icon-m-sfpulse-thermometer.png
%dir /var/lib/sfpulse
