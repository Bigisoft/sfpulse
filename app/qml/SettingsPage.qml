import QtQuick 2.6
import Sailfish.Silica 1.0

// Pulse's own settings. The Bluetooth switches are kept by the Pulse service;
// they always show what the service reports.
Page {
    id: page

    property var updateChecks    // the ConfigurationValue of the main window

    function show(box, on) {
        box.known = on !== null
        box.busy = false
        if (on !== null)
            box.checked = on
    }
    function showNotices(on) { show(notices, on) }
    function showLeftRight(on, stopped) {
        show(leftRight, on)
        leftRight.stopped = !!stopped
    }

    onStatusChanged: {
        if (status === PageStatus.Activating) {
            app.bluetoothNotices(showNotices)
            app.leftRight(showLeftRight)
        }
    }

    SilicaFlickable {
        anchors.fill: parent
        contentHeight: column.height + Theme.paddingLarge

        Column {
            id: column
            width: parent.width

            PageHeader { title: qsTr("Settings") }

            TextSwitch {
                id: notices
                property bool known: false
                enabled: known && !busy
                automaticCheck: false
                text: qsTr("Bluetooth battery notices")
                description: qsTr("Shows the battery level when a Bluetooth device connects, and a notice when it is down to 20% and 10%.")
                onClicked: {
                    busy = true
                    app.setBluetoothNotices(!checked, page.showNotices)
                }
            }
            TextSwitch {
                id: leftRight
                property bool known: false
                property bool stopped: false
                enabled: known && !busy
                automaticCheck: false
                text: qsTr("Left and right earbud")
                description: stopped ? qsTr("Stopped after problems. Turn it off and on to try again.")
                                     : qsTr("Connects to the earbuds briefly, only when nothing plays, to read each side.")
                onClicked: {
                    busy = true
                    app.setLeftRight(!checked, page.showLeftRight)
                }
            }
            TextSwitch {
                automaticCheck: false
                checked: !!page.updateChecks && page.updateChecks.value !== false
                text: qsTr("Check for updates")
                description: qsTr("Asks GitHub once a day whether a newer version is out. This switch counts for all add-ons that check this way.")
                onClicked: page.updateChecks.value = !checked
            }
        }
        VerticalScrollDecorator {}
    }
}
