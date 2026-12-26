import QtQuick 2.6
import Sailfish.Silica 1.0

// Pulse's own settings. The switches for the notices are kept by the Pulse
// service, which shows them (ServiceSwitch.qml).
Page {
    id: page

    property var updateChecks    // the ConfigurationValue of the main window

    onStatusChanged: if (status === PageStatus.Activating) { bluetooth.load(); drain.load(); asleep.load() }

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
                description: qsTr("Shows the battery level when a Bluetooth device connects, and a notice when it is down to 20% and 10%.")
            }
            ServiceSwitch {
                id: drain
                name: "DrainWarnings"
                text: qsTr("Drain warnings")
                description: qsTr("A notice when an app is unusually busy or the battery drains unusually fast with the screen off. At most one a day for each app. Pulse learns what is usual on this phone.")
            }
            ServiceSwitch {
                id: asleep
                name: "SleepReminders"
                text: qsTr("Reminders of sleeping apps")
                description: qsTr("Tells you once when an app you stopped in Pulse has been asleep for a day, as it shows no notifications.")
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
