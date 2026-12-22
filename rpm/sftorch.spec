# Packs a prebuilt static aarch64 binary: no stripping, no debuginfo, no
# automatic dependency scan (the binary is static Go).
%global debug_package %{nil}
%global __os_install_post %{nil}
%global _build_id_links none
%define _binary_payload w6.xzdio
AutoReqProv: no

Name:       sftorch
Version:    %{?ver}%{!?ver:0.0.0}
Release:    1
Summary:    Flashlight with brightness, and a power button shortcut
License:    MIT
URL:        https://github.com/Bigisoft/sftorch
Requires:   sailfishsilica-qt5
Requires:   libsailfishapp-launcher
Requires:   dconf
Requires:   systemd
Requires:   nemo-qml-plugin-configuration-qt5
Requires:   python3-base
Requires:   glib2
Requires(post): oneshot
Requires(preun): util-linux

%description
sftorch turns the flashlight on and off with a double press of the power
button, adds a brightness slider to the top menu and a Flashlight app, and
keeps the light working down to 3% battery. A root service does the work.
Made for Jolla phones.

%install
rm -rf %{buildroot}
install -D -m 755 %{_sourcedir}/sftorch %{buildroot}/usr/bin/sftorch
install -D -m 644 %{_sourcedir}/sftorch.service %{buildroot}/usr/lib/systemd/system/sftorch.service
install -D -m 644 %{_sourcedir}/sftorch.qml %{buildroot}/usr/share/sftorch/qml/sftorch.qml
install -m 644 %{_sourcedir}/icon.png %{buildroot}/usr/share/sftorch/icon.png
install -m 644 %{_sourcedir}/FlashlightBrightnessSlider.qml %{buildroot}/usr/share/sftorch/FlashlightBrightnessSlider.qml
install -D -m 644 %{_sourcedir}/sftorch.desktop %{buildroot}/usr/share/applications/sftorch.desktop
install -D -m 644 %{_sourcedir}/sftorch.json %{buildroot}/usr/share/jolla-settings/entries/sftorch.json
install -D -m 755 %{_sourcedir}/sftorch-topmenu %{buildroot}/usr/lib/oneshot.d/sftorch-topmenu
install -d -m 700 %{buildroot}/var/lib/sftorch
install -D -m 755 %{_sourcedir}/sfupdate-check %{buildroot}/usr/libexec/%{name}/sfupdate-check
install -D -m 644 %{_sourcedir}/%{name}-update.service %{buildroot}/usr/lib/systemd/user/%{name}-update.service
install -D -m 644 %{_sourcedir}/%{name}-update.timer %{buildroot}/usr/lib/systemd/user/%{name}-update.timer
install -D -m 644 %{_sourcedir}/%{name}.repo %{buildroot}/usr/share/sfupdate/repos.d/%{name}

%pre
# first package install over an older script install: stop it (this puts
# the original power key actions back) and remove the copies no package owns
if [ "$1" -eq 1 ] && [ -e /etc/systemd/system/sftorch.service ]; then
    systemctl disable --now sftorch >/dev/null 2>&1 || :
    rm -f /etc/systemd/system/sftorch.service /usr/local/bin/sftorch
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
# switched off at boot like any service
if [ "$1" -eq 1 ]; then
    systemctl enable --now sftorch >/dev/null 2>&1 || :
    # top menu slider: a per-user dconf setting, so it is written by the
    # user, not by root: now if a session runs, else at the next login.
    # Only on first install; if the user removes the slider later it stays
    # removed across updates.
    add-oneshot --all-users --now sftorch-topmenu >/dev/null 2>&1 || :
fi

%preun
if [ "$1" -eq 0 ]; then
    if loginctl list-sessions 2>/dev/null | grep -q seat0; then
        systemctl-user stop %{name}-update.timer %{name}-update.service >/dev/null 2>&1 || :
    fi
    systemctl --global disable %{name}-update.timer >/dev/null 2>&1 || :
fi
if [ "$1" -eq 0 ]; then
    # puts the original power key actions back
    systemctl disable --now sftorch >/dev/null 2>&1 || :
    # and so does this, for a service that was not running or had crashed.
    # The saved originals go only once no power key action is ours any more:
    # kept, they let a later install put the keys right
    if /usr/bin/sftorch restore >/dev/null 2>&1; then
        rm -f /var/lib/sftorch/*.json /var/lib/sftorch/*.tmp
    fi
    # take the slider out of each user's top menu, as that user, and drop
    # a run of the job that is still waiting for a login
    for u in $(getent group users | cut -d: -f4 | tr ',' ' '); do
        su -l "$u" -c '/usr/lib/oneshot.d/sftorch-topmenu remove' >/dev/null 2>&1 || :
    done
    rm -f /etc/oneshot.d/*/sftorch-topmenu
fi

%postun
systemctl daemon-reload >/dev/null 2>&1 || :
if [ "$1" -ge 1 ]; then
    systemctl try-restart sftorch >/dev/null 2>&1 || :
else
    rmdir /var/lib/sftorch 2>/dev/null || :
fi

%files
%dir /usr/libexec/%{name}
/usr/libexec/%{name}/sfupdate-check
/usr/lib/systemd/user/%{name}-update.service
/usr/lib/systemd/user/%{name}-update.timer
%dir /usr/share/sfupdate
%dir /usr/share/sfupdate/repos.d
/usr/share/sfupdate/repos.d/%{name}
%defattr(-,root,root,-)
/usr/bin/sftorch
/usr/lib/systemd/system/sftorch.service
/usr/share/sftorch
/usr/share/applications/sftorch.desktop
/usr/share/jolla-settings/entries/sftorch.json
/usr/lib/oneshot.d/sftorch-topmenu
%dir /var/lib/sftorch
