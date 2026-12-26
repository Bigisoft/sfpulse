import QtQuick 2.6
import Sailfish.Silica 1.0

// Pulse's own settings. The switches for the notices are kept by the Pulse
// service, which shows them (ServiceSwitch.qml).
Page {
    id: page

    property var updateChecks    // the ConfigurationValue of the main window

    onStatusChanged: if (status === PageStatus.Activating) { bluetooth.load(); leftRight.load(); drain.load(); asleep.load() }

    SilicaFlickable {
        anchors.fill: parent
        contentHeight: column.height + Theme.paddingLarge

        Column {
            id: column
            width: parent.width

            PageHeader { title: qsTr("Settings") }

            ServiceSwitch {
                id: bluetooth
                name: "BluetoothNotices"
                text: qsTr("Bluetooth battery notices")
                description: qsTr("When a device connects, and at 20% and 10%.")
            }
            ServiceSwitch {
                id: leftRight
                name: "LeftRight"
                text: qsTr("Left and right earbud")
                description: stopped ? qsTr("Stopped after problems. Off and on tries again.")
                                     : qsTr("Asks the earbuds briefly while nothing plays.")
            }
            ServiceSwitch {
                id: drain
                name: "DrainWarnings"
                text: qsTr("Drain warnings")
                description: qsTr("When the drain is unusual with the screen off.")
            }
            ServiceSwitch {
                id: asleep
                name: "SleepReminders"
                text: qsTr("Reminders of sleeping apps")
                description: qsTr("Once, when an app was asleep for a day.")
            }
            TextSwitch {
                automaticCheck: false
                checked: !!page.updateChecks && page.updateChecks.value !== false
                text: qsTr("Check for updates")
                description: qsTr("Once a day on GitHub, for all your add-ons.")
                onClicked: page.updateChecks.value = !checked
            }
        }
        VerticalScrollDecorator {}
    }
}
