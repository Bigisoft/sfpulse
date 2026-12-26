import QtQuick 2.6
import Sailfish.Silica 1.0

// Pulse's own settings. The Bluetooth switch is kept by the Pulse service,
// which shows those notices; it always shows what the service reports.
Page {
    id: page

    property var updateChecks    // the ConfigurationValue of the main window

    function show(on) {
        notices.known = on !== null
        notices.busy = false
        if (on !== null)
            notices.checked = on
    }

    onStatusChanged: if (status === PageStatus.Activating) app.bluetoothNotices(show)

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
                    app.setBluetoothNotices(!checked, page.show)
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
