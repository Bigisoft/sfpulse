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
                description: qsTr("Tells the level when a device connects, and at 20% and 10%.")
            }
            ServiceSwitch {
                id: leftRight
                name: "LeftRight"
                text: qsTr("Left and right earbud")
                description: stopped ? qsTr("Stopped after problems. Turn it off and on to try again.")
                                     : qsTr("Connects to the earbuds briefly, only when nothing plays.")
            }
            ServiceSwitch {
                id: drain
                name: "DrainWarnings"
                text: qsTr("Drain warnings")
                description: qsTr("When an app or the battery drain is unusual with the screen off.")
            }
            ServiceSwitch {
                id: asleep
                name: "SleepReminders"
                text: qsTr("Reminders of sleeping apps")
                description: qsTr("Once, when an app you stopped has been asleep for a day.")
            }
            TextSwitch {
                automaticCheck: false
                checked: !!page.updateChecks && page.updateChecks.value !== false
                text: qsTr("Check for updates")
                description: qsTr("Asks GitHub once a day, for all add-ons that check this way.")
                onClicked: page.updateChecks.value = !checked
            }
        }
        VerticalScrollDecorator {}
    }
}
