# sftorch - flashlight with brightness, and a power button shortcut

**Made for Jolla phones running Sailfish OS.** Built for the Jolla Phone (2026) with Sailfish OS 5.2. The brightness control is specific to that phone's flash chip; see [Requirements](#requirements).

## What it does for you

- **Double press the power button** to turn the flashlight on, even with the screen off or locked. One more press turns it off. A light switched on in the app or the top menu goes off with a double press (a single press then works the screen as usual).
- **Adjustable brightness**, like on Android: a slider in the top menu (pull down from the top of the screen) and in the Flashlight app, from a soft glow up to the normal full brightness. The top menu slider shows only while the light is on; slide it down to 0% to turn the light off (it comes back at the brightness it had before).
- **Works until the battery is almost empty.** Normally the flashlight refuses to turn on when the battery is low; with sftorch it keeps working down to 3%, then switches itself off to save the last bit of power (not while charging).
- A **Flashlight app** with a big on/off button, the brightness slider and a cover action.

The top menu's own flashlight switch keeps working and stays in sync.

## Install

1. On your Jolla phone, allow apps from outside the Jolla Store: **Settings > Security > Untrusted software** and turn it on.
2. Download the latest **sftorch-...aarch64.rpm** from the [Releases page](https://github.com/Bigisoft/sftorch/releases/latest) on the phone.
3. Tap the downloaded file (in the browser's downloads or the File Manager) and confirm **Install**.

The power button shortcut works right away. The brightness slider is added to the top menu right after the flashlight switch. If you do not see it, add "Flashlight brightness" in Settings > Top menu, and restart the phone once if needed. The **Flashlight** app is in the app grid.

**Updating:** download the newer RPM from the Releases page and tap it; your brightness setting is kept, and if you took the slider out of the top menu it stays out.

## How it works (technical)

- **Power key**: mce's power key actions are configured through `com.nokia.mce.request.set_config` (`/system/osso/dsm/powerkey/actions_double_on` and `_off` set to `dbus2`). mce then emits `com.nokia.mce.signal.power_button_trigger("event2")` on a double press, and sftorch toggles the light. After a power-key switch-on, the single-press actions are temporarily set to `dbus3` so one press turns the light off, and restored afterwards. The original mce values are saved in `/var/lib/sftorch/mce-orig.json` and put back when the service stops.
- **Switching** goes through the stock flashlight provider (`org.sailfish.flashlight.provider` on the session bus, backed by droidmedia and the camera HAL), so the top menu switch stays in sync.
- **Brightness**: the flash chip (AW36515 on i2c, exposed as V4L2 sub-devices with the control "Intensity, Torch Mode") supports 980 to 500780 uA. The kernel driver rewrites the torch current to 150 mA on every switch-on, so sftorch writes the chosen level right after each switch-on, verifies it against the chip registers (regmap debugfs) and rewrites it if needed during the first two seconds. 100% equals the stock 150 mA; lower levels follow a perceptual curve.
- **Low battery**: the MediaTek flashlight driver's protection (`flashlight_pt`: low voltage, low battery, over current, strict) has its strict flag turned off at start (the other three are left as the driver has them) and put back when the service stops; sftorch turns the light off at 3% unless charging, checked every 15 s and at switch-on.
- **UI**: the service exports `org.sftorch` on the session bus (`State()`, `SetBrightness(i)`, `Toggle()`). The top menu slider is a jolla-settings entry (`/usr/share/jolla-settings/entries/sftorch.json`, `FlashlightBrightnessSlider.qml`); while the light is off it folds to zero height and opacity instead of `visible: false` (the menu's grid keeps the same items), it asks the service only while the top menu is open, and it sends values while dragging at most every 120 ms. The app is a Silica QML app.
- **Top menu entry**: the slider is added to the user's `/desktop/lipstick-jolla-home/topmenu_shortcuts` (dconf) by `/usr/lib/oneshot.d/sftorch-topmenu`, which always runs as the user, not as root: the package runs it with `add-oneshot --all-users --now` on first install (right away, or at the next login if no session runs), and with `remove` on uninstall.
- Runs as root; written in Go, one static linux/arm64 binary `/usr/bin/sftorch`, system unit `sftorch.service`.

### Requirements

- Sailfish OS 5.x on aarch64. Untrusted software allowed for the install; Developer mode is not needed.
- The power button shortcut and the app work on any Jolla phone with the stock flashlight provider.
- **Brightness** needs the AW36515 flash chip (Jolla Phone 2026). On other phones the slider has no effect and the light stays at its normal brightness.
- The low-battery change needs the MediaTek `flashlight_pt` interface; elsewhere it is skipped.

### Packaging and building from source

sftorch is an RPM (`rpm/sftorch.spec`) built by GitHub Actions (`.github/workflows/rpm.yml`): a pushed version tag cross-compiles the service (`CGO_ENABLED=0 GOOS=linux GOARCH=arm64`) and runs `rpmbuild --target aarch64` on Ubuntu, then attaches the RPM to the release. The package installs `/usr/bin/sftorch`, `/usr/lib/systemd/system/sftorch.service` (enabled in `%post`, so it can be switched off like any service), the app and the slider under `/usr/share/sftorch`, the desktop file, the jolla-settings entry and the top menu job in `/usr/lib/oneshot.d`, and keeps its state in `/var/lib/sftorch`. Installing it over an older script install stops the old service and removes the old copies in `/usr/local/bin` and `/etc/systemd/system`.

To build locally on Linux, install `rpm` and Go, then follow the steps in the workflow file.

## Update notices

Once a day the phone asks GitHub whether a newer version of this add-on is out. If there is one, you get a notification and a line at the top of the app; tap it to open the download page, then install the new RPM as before. Nothing is downloaded or installed on its own, and the notice goes away once the update is installed. Turn it off with the **Check for updates** switch at the bottom of the app, or in a terminal on the phone with `dconf write /apps/sfupdate/enabled false` (this turns it off for all add-ons from the same author; `dconf reset /apps/sfupdate/enabled` turns it back on).

Technical: the user timer `sftorch-update.timer` (enabled for all users with `systemctl --global enable`, runs 10 minutes after the session starts and then hourly) runs `/usr/libexec/sftorch/sfupdate-check`. Each add-on registers itself in `/usr/share/sfupdate/repos.d/sftorch` and ships its own copy of the script; the first run of a day checks every registered add-on in one go (`https://api.github.com/repos/<repo>/releases/latest`, no account or token, so only public repositories), the others find it done (state and lock in `~/.cache/sfupdate`). A newer version is kept in dconf `/apps/sfupdate/available/<package>` for the apps and announced once per version with a notification whose tap action opens the release page in the browser. On every run, and right after an install, notices for versions now installed are withdrawn.

## Something went wrong?

Commands below go in the **Terminal** app (turn on **Settings > Developer tools** first); `devel-su` asks for the developer password you set there. Removing the add-on (see Uninstall) always puts the phone back the way it was.

- **A single press of the power button no longer turns the screen on or off**: restart the phone, or run `devel-su systemctl restart sftorch`; the service puts the button back when it starts. To put back all power button actions by hand: `devel-su systemctl stop sftorch`, then `devel-su sftorch restore`, then `devel-su systemctl start sftorch`.
- **The light stays on**: tap the light button in the top menu or the app, or run `devel-su systemctl restart sftorch`.

## Uninstall

Long-press **Flashlight** in the app grid and tap the **X**, or in the Terminal: `devel-su pkcon remove sftorch`. This puts the original power button actions back, takes the slider out of the top menu and removes the app and its saved state.

## License

MIT, see [LICENSE](LICENSE). Not affiliated with Jolla.
