#!/bin/sh
# Run as root on the phone (devel-su). Argument: private staging directory
# (default /tmp/sftorch) with sftorch, sftorch.service, sftorch.qml,
# sftorch.desktop and icon.png, owned by defaultuser or root and not writable
# by group or others. Files are copied into a root-only directory, checked,
# and installed from that copy.
set -e
S=${1:-/tmp/sftorch}
owner_ok() { o=$(stat -c %U "$1"); [ "$o" = defaultuser ] || [ "$o" = root ]; }
no_gw() { [ $(( 0$(stat -c %a "$1") & 022 )) -eq 0 ]; }
if [ -L "$S" ] || [ ! -d "$S" ] || ! owner_ok "$S" || ! no_gw "$S"; then
  echo "refusing $S: not a private directory"; exit 1
fi
P=$(mktemp -d /root/sftorch.XXXXXX)
trap 'rm -rf "$P"' EXIT
for f in sftorch sftorch.service sftorch.qml sftorch.desktop icon.png FlashlightBrightnessSlider.qml sftorch.json; do
  cp -P "$S/$f" "$P/$f"
  if [ -L "$P/$f" ] || [ ! -f "$P/$f" ]; then echo "refusing $S/$f"; exit 1; fi
done
install -m 755 "$P/sftorch" /usr/local/bin/sftorch
install -m 644 "$P/sftorch.service" /etc/systemd/system/sftorch.service
install -d -m 755 /usr/share/sftorch/qml
install -m 644 "$P/sftorch.qml" /usr/share/sftorch/qml/sftorch.qml
install -m 644 "$P/icon.png" /usr/share/sftorch/icon.png
install -m 644 "$P/sftorch.desktop" /usr/share/applications/sftorch.desktop
install -m 644 "$P/FlashlightBrightnessSlider.qml" /usr/share/sftorch/FlashlightBrightnessSlider.qml
install -m 644 "$P/sftorch.json" /usr/share/jolla-settings/entries/sftorch.json
# add the brightness slider to the top menu, right after the flashlight switch
T=system_settings/look_and_feel/topmenu/flashlight/brightness_slider
A=system_settings/look_and_feel/topmenu/flashlight/enable_switch
uenv="export XDG_RUNTIME_DIR=/run/user/100000 DBUS_SESSION_BUS_ADDRESS=unix:path=/run/user/100000/dbus/user_bus_socket;"
cur=$(su defaultuser -s /bin/sh -c "$uenv dconf read /desktop/lipstick-jolla-home/topmenu_shortcuts" 2>/dev/null)
case "$cur" in
  *"$T"*|"") ;;
  *"'$A'"*) new=$(echo "$cur" | sed "s|'$A'|'$A', '$T'|") ;;
  *) new=$(echo "$cur" | sed "s|]\$|, '$T']|") ;;
esac
[ -n "$new" ] && su defaultuser -s /bin/sh -c "$uenv dconf write /desktop/lipstick-jolla-home/topmenu_shortcuts \"$new\"" && echo "brightness slider added to the top menu"
rm -rf "$S"
systemctl daemon-reload
systemctl enable sftorch
systemctl restart sftorch
sleep 3
systemctl is-active sftorch
journalctl -u sftorch --no-pager -n 8 | cut -c40-220
# Uninstall: systemctl disable --now sftorch  (puts the power key back)
#   rm -r /usr/local/bin/sftorch /etc/systemd/system/sftorch.service \
#     /usr/share/sftorch /usr/share/applications/sftorch.desktop /var/lib/sftorch \
#     /usr/share/jolla-settings/entries/sftorch.json
#   systemctl daemon-reload
