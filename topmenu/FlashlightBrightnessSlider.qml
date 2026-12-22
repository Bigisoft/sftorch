import QtQuick 2.0
import Sailfish.Silica 1.0
import com.jolla.settings 1.0
import Nemo.DBus 2.0

// Top menu slider for the flashlight brightness (sftorch service).
SettingsControl {
    id: root

    contentHeight: slider.height

    function refresh() {
        svc.typedCall("State", [], function (json) {
            if (!slider.down)
                slider.value = JSON.parse(json).brightness
        })
    }

    DBusInterface {
        id: svc
        service: "org.sftorch"
        path: "/org/sftorch"
        iface: "org.sftorch"
    }

    // Send changes while dragging, at most every 120 ms, so the light
    // follows the finger.
    Timer {
        id: sendTimer
        interval: 120
        // typedCall, not call: call() would send the {type, value} object
        // as a dictionary and the service rejects it (InvalidArgs).
        onTriggered: svc.typedCall("SetBrightness", [{ "type": "i", "value": Math.round(slider.value) }])
    }

    SettingsSlider {
        id: slider

        width: root.width
        label: "Flashlight brightness"
        minimumValue: 1
        maximumValue: 100
        stepSize: 1
        value: 100
        valueText: Math.round(value) + "%"
        onValueChanged: if (down) sendTimer.restart()
        onDownChanged: if (!down) sendTimer.restart()
        onPressAndHold: {
            slider.cancel()
            root.openMenu()
        }
    }

    onVisibleChanged: if (visible) refresh()
    Component.onCompleted: refresh()
}
