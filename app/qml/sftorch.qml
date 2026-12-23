import QtQuick 2.0
import Sailfish.Silica 1.0
import Nemo.Configuration 1.0
import Nemo.DBus 2.0

ApplicationWindow {
    id: app
    ConfigurationValue { id: updateChecks; key: "/apps/sfupdate/enabled"; defaultValue: true }

    property bool torchOn: false
    property int brightness: 100
    property int battery: -1
    property int minBattery: 3
    property bool serviceUp: false
    // the brightness slider is being dragged (the slider itself lives in
    // the page component, out of reach of this window's functions)
    property bool sliderDown: false
    property string error: ""

    DBusInterface {
        id: svc
        service: "org.sftorch"
        path: "/org/sftorch"
        iface: "org.sftorch"
    }

    function refresh() {
        svc.typedCall("State", [], function (json) {
            var s
            try { s = JSON.parse(json) } catch (e) { return }
            serviceUp = true
            torchOn = s.on === true
            battery = s.battery
            minBattery = s.min
            if (!sliderDown)
                brightness = s.brightness
        }, function () { serviceUp = false })
    }

    function toggle() {
        svc.typedCall("Toggle", [], function (on) {
            torchOn = on
            error = ""
        }, function (err) {
            error = battery >= 0 && battery <= minBattery
                    ? qsTr("Battery is at %1%. The flashlight stays off until you charge.").arg(battery)
                    : qsTr("Could not switch the flashlight.")
        })
    }

    Timer {
        interval: 1000
        repeat: true
        triggeredOnStart: true
        running: Qt.application.state === Qt.ApplicationActive || app.applicationActive
        onTriggered: refresh()
    }

    // Send brightness changes while dragging, at most every 120 ms.
    Timer {
        id: sendTimer
        interval: 120
        onTriggered: svc.typedCall("SetBrightness", [{ "type": "i", "value": app.brightness }])
    }

    initialPage: Component {
        Page {
            SilicaFlickable {
                anchors.fill: parent
                contentHeight: column.height

                Column {
                    id: column
                    width: parent.width
                    spacing: Theme.paddingLarge

                    PageHeader { title: qsTr("Flashlight") }
                    BackgroundItem {
                        id: updateNotice
                        width: parent.width
                        height: updateLabel.height + 2 * Theme.paddingMedium
                        visible: updateAvail.value !== "" && updateChecks.value !== false
                        onClicked: Qt.openUrlExternally("https://github.com/Bigisoft/sftorch/releases/latest")
                        ConfigurationValue { id: updateAvail; key: "/apps/sfupdate/available/sftorch"; defaultValue: "" }
                        Rectangle { anchors.fill: parent; color: Theme.rgba(Theme.highlightBackgroundColor, 0.25) }
                        Label {
                            id: updateLabel
                            x: Theme.horizontalPageMargin
                            width: parent.width - 2 * x
                            anchors.verticalCenter: parent.verticalCenter
                            wrapMode: Text.Wrap
                            font.pixelSize: Theme.fontSizeSmall
                            color: updateNotice.highlighted ? Theme.highlightColor : Theme.primaryColor
                            text: "Version " + updateAvail.value + " is available. Tap to open the download page."
                        }
                    }

                    Item {
                        width: parent.width
                        height: Theme.itemSizeHuge * 2

                        Rectangle {
                            id: button
                            anchors.centerIn: parent
                            width: Theme.itemSizeHuge * 1.6
                            height: width
                            radius: width / 2
                            color: app.torchOn ? Theme.highlightColor : "transparent"
                            opacity: app.torchOn ? 0.35 + 0.65 * app.brightness / 100 : 1
                            border.width: Theme.paddingSmall / 2
                            border.color: app.torchOn ? Theme.highlightColor : Theme.secondaryColor
                        }
                        Icon {
                            anchors.centerIn: button
                            source: "image://theme/icon-m-flashlight"
                            width: Theme.iconSizeExtraLarge; height: width
                            sourceSize { width: width; height: height }
                            highlighted: mouse.pressed
                        }
                        Label {
                            anchors { top: button.bottom; topMargin: Theme.paddingMedium; horizontalCenter: parent.horizontalCenter }
                            text: app.torchOn ? qsTr("On") : qsTr("Off")
                            color: Theme.highlightColor
                            font.pixelSize: Theme.fontSizeLarge
                        }
                        MouseArea {
                            id: mouse
                            anchors.fill: button
                            enabled: app.serviceUp
                            onClicked: app.toggle()
                        }
                    }

                    Slider {
                        id: slider
                        width: parent.width
                        label: qsTr("Brightness")
                        minimumValue: 1
                        maximumValue: 100
                        stepSize: 1
                        value: app.brightness
                        valueText: Math.round(value) + "%"
                        enabled: app.serviceUp
                        // at most every 120 ms while dragging (restarting the
                        // timer on every move would hold the value back until
                        // the finger stops), and the final value on release
                        onValueChanged: if (down) {
                            app.brightness = Math.round(value)
                            if (!sendTimer.running)
                                sendTimer.start()
                        }
                        onDownChanged: {
                            app.sliderDown = down
                            if (!down) {
                                app.brightness = Math.round(value)
                                sendTimer.restart()
                            }
                        }
                    }

                    Label {
                        x: Theme.horizontalPageMargin
                        width: parent.width - 2 * x
                        wrapMode: Text.Wrap
                        color: Theme.errorColor
                        visible: text.length > 0
                        text: !app.serviceUp ? qsTr("The flashlight service is not running.") : app.error
                    }

                    Label {
                        x: Theme.horizontalPageMargin
                        width: parent.width - 2 * x
                        wrapMode: Text.Wrap
                        color: Theme.secondaryHighlightColor
                        font.pixelSize: Theme.fontSizeSmall
                        text: qsTr("Double-press the power button to switch the flashlight on, with the screen on or off. After that, one press switches it off again. A light switched on here or in the top menu goes off with a double press.\n\nThe brightness also applies to the flashlight switch in the top menu. The flashlight turns off by itself at %1% battery unless the phone is charging.").arg(app.minBattery)
                    }

                    TextSwitch {
                        text: "Check for updates"
                        description: "Once a day, asks GitHub whether a newer version of this app or of the other add-ons from the same author is out, and shows a notification. Applies to all of them."
                        checked: updateChecks.value !== false
                        onClicked: updateChecks.value = checked
                    }
                }
            }
        }
    }

    cover: Component {
        CoverBackground {
            Icon {
                anchors.centerIn: parent
                source: "image://theme/icon-m-flashlight"
                width: Theme.iconSizeLarge; height: width
                sourceSize { width: width; height: height }
                color: app.torchOn ? Theme.highlightColor : Theme.primaryColor
            }
            Label {
                anchors { bottom: parent.bottom; bottomMargin: Theme.paddingLarge * 2; horizontalCenter: parent.horizontalCenter }
                text: app.torchOn ? qsTr("On") + " " + app.brightness + "%" : qsTr("Off")
                color: Theme.highlightColor
            }
            CoverActionList {
                CoverAction {
                    iconSource: "image://theme/icon-cover-" + (app.torchOn ? "cancel" : "play")
                    onTriggered: app.toggle()
                }
            }
        }
    }
}
