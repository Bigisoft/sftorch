# sftorch - flashlight with brightness, and a power button shortcut

**Made for Jolla phones running Sailfish OS.** Built for the Jolla Phone (2026) with Sailfish OS 5.2. The brightness control is specific to that phone's flash chip; see [Requirements](#requirements).

## What it does for you

- **Double press the power button** to turn the flashlight on, even with the screen off or locked. One more press turns it off.
- **Adjustable brightness**, like on Android: a slider in the top menu (pull down from the top of the screen) and in the Flashlight app, from a soft glow up to the normal full brightness.
- **Works until the battery is almost empty.** Normally the flashlight refuses to turn on when the battery is low; with sftorch it keeps working down to 3%, then switches itself off to save the last bit of power (not while charging).
- A **Flashlight app** with a big on/off button, the brightness slider and a cover action.

The top menu's own flashlight switch keeps working and stays in sync.

## Install

You need a Jolla phone with Sailfish OS 5.x and **Developer mode** turned on (Settings > Developer tools) with a root password set. Then, in the Terminal app:

```sh
cd ~/Downloads
curl -LO https://github.com/Bigisoft/sftorch/releases/latest/download/sftorch-aarch64.tar.gz
tar xzf sftorch-aarch64.tar.gz && chmod 700 sftorch
devel-su sh sftorch/install.sh "$PWD/sftorch"
```

`devel-su` asks for your root password. The installer adds the brightness slider to the top menu right after the flashlight switch. If you do not see it, add "Flashlight brightness" in Settings > Top menu, and restart the phone once if needed.

## How it works (technical)

- **Power key**: mce's power key actions are configured through `com.nokia.mce.request.set_config` (`/system/osso/dsm/powerkey/actions_double_on` and `_off` set to `dbus2`). mce then emits `com.nokia.mce.signal.power_button_trigger("event2")` on a double press, and sftorch toggles the light. After a power-key switch-on, the single-press actions are temporarily set to `dbus3` so one press turns the light off, and restored afterwards. The original mce values are saved in `/var/lib/sftorch/mce-orig.json` and put back when the service stops.
- **Switching** goes through the stock flashlight provider (`org.sailfish.flashlight.provider` on the session bus, backed by droidmedia and the camera HAL), so the top menu switch stays in sync.
- **Brightness**: the flash chip (AW36515 on i2c, exposed as V4L2 sub-devices with the control "Intensity, Torch Mode") supports 980 to 500780 uA. The kernel driver rewrites the torch current to 150 mA on every switch-on, so sftorch writes the chosen level right after each switch-on, verifies it against the chip registers (regmap debugfs) and rewrites it if needed during the first two seconds. 100% equals the stock 150 mA; lower levels follow a perceptual curve.
- **Low battery**: the MediaTek flashlight driver's protection (`flashlight_pt`: low voltage, low battery, over current, strict) is relaxed at start; sftorch turns the light off at 3% unless charging, checked every 15 s and at switch-on.
- **UI**: the service exports `org.sftorch` on the session bus (`State()`, `SetBrightness(i)`, `Toggle()`). The top menu slider is a jolla-settings entry (`/usr/share/jolla-settings/entries/sftorch.json`, `FlashlightBrightnessSlider.qml`), the app is a Silica QML app.
- Runs as root; written in Go, one static linux/arm64 binary.

### Requirements

- Sailfish OS 5.x on aarch64. Root (Developer mode).
- The power button shortcut and the app work on any Jolla phone with the stock flashlight provider.
- **Brightness** needs the AW36515 flash chip (Jolla Phone 2026). On other phones the slider has no effect and the light stays at its normal brightness.
- The low-battery change needs the MediaTek `flashlight_pt` interface; elsewhere it is skipped.

### Build from source

```sh
CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build -trimpath -ldflags '-s -w' -o sftorch .
```

Put `sftorch`, `sftorch.service`, `app/qml/sftorch.qml`, `app/sftorch.desktop`, `app/icon.png`, `topmenu/FlashlightBrightnessSlider.qml`, `topmenu/sftorch.json` and `install.sh` in one folder, `chmod 700` it, copy it to the phone and run `install.sh` on it as above.

## Uninstall

As root (`devel-su`):

```sh
systemctl disable --now sftorch        # puts the original power key actions back
rm /usr/local/bin/sftorch /etc/systemd/system/sftorch.service
rm /usr/share/applications/sftorch.desktop /usr/share/jolla-settings/entries/sftorch.json
rm -r /usr/share/sftorch /var/lib/sftorch
systemctl daemon-reload
```

## License

MIT, see [LICENSE](LICENSE). Not affiliated with Jolla.
