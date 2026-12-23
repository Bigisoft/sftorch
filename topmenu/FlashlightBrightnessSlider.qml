import QtQuick 2.0
import Sailfish.Silica 1.0
import com.jolla.settings 1.0
import Sailfish.Silica.private 1.0
import Nemo.DBus 2.0
import org.nemomobile.lipstick 0.1

// Top menu slider for the flashlight brightness (sftorch service), shown
// only while the light is on. It stays in the menu and only folds to zero
// height (never visible: false on the menu item itself), so the menu's grid
// keeps the same items. Asks the service only while the top menu is open.
// Sliding down to 0 % and lifting the finger turns the light off and keeps
// the brightness it had before, for the next time it is turned on.
SettingsControl {
    id: root

    property bool lit
    property int before: 100 // brightness when the drag started
    readonly property bool menuOpen: Lipstick.compositor.topMenuLayer.active

    contentHeight: lit ? slider.height : 0
    enabled: lit
    opacity: lit ? 1.0 : 0.0
    onMenuOpenChanged: if (menuOpen) refresh()

    function refresh() {
        svc.typedCall("State", [], function (json) {
            var s
            try { s = JSON.parse(json) } catch (e) { return }
            root.lit = s.on === true
            if (!slider.down)
                slider.value = s.brightness
        }, function () { root.lit = false })
    }

    function turnOff() {
        sendTimer.stop()
        var keep = Math.max(1, root.before)
        svc.typedCall("SetBrightness", [{ "type": "i", "value": keep }])
        if (root.lit)
            svc.typedCall("Toggle", [])
        root.lit = false
        slider.value = keep
    }

    DBusInterface {
        id: svc
        service: "org.sftorch"
        path: "/org/sftorch"
        iface: "org.sftorch"
    }

    // Send changes while dragging, at most every 120 ms, so the light
    // follows the finger; at 0 % the light stays at its dimmest until the
    // finger lifts.
    Timer {
        id: sendTimer
        interval: 120
        // typedCall, not call: call() would send the {type, value} object
        // as a dictionary and the service rejects it (InvalidArgs).
        onTriggered: svc.typedCall("SetBrightness", [{ "type": "i", "value": Math.max(1, Math.round(slider.value)) }])
    }
    // the flashlight switch sits in the same menu: follow it while open
    Timer {
        interval: 700
        repeat: true
        running: root.menuOpen
        onTriggered: root.refresh()
    }

    SettingsSlider {
        id: slider

        width: root.width
        // the same value label, size and spacing as Jolla's volume sliders
        height: implicitHeight + valueLabel.height + Theme.paddingSmall
        visible: root.lit
        label: "Flashlight brightness"
        minimumValue: 0
        maximumValue: 100
        stepSize: 1
        value: 100
        // at most every 120 ms while dragging (restarting the timer on every
        // move would hold the value back until the finger stops)
        onValueChanged: if (down && !sendTimer.running) sendTimer.start()
        onDownChanged: {
            if (down) {
                root.before = Math.max(1, Math.round(value))
            } else if (value < 1) {
                root.turnOff()
            } else {
                sendTimer.restart()
            }
        }
        onPressAndHold: {
            slider.cancel()
            root.openMenu()
        }

        SliderValueLabel {
            id: valueLabel
            parent: slider
            slider: slider
            text: Math.round(slider.value) + "%"
            scale: slider.pressed ? Theme.fontSizeLarge / Theme.fontSizeMedium : 1.0
            font.pixelSize: Theme.fontSizeMedium
        }
    }

    Component.onCompleted: refresh()
}
