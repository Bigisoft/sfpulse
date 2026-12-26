import QtQuick 2.6
import Sailfish.Silica 1.0

// Bluetooth devices with a battery level: the connected ones, then the ones
// seen before.
Page {
    id: page

    readonly property var here: app.btDevices.filter(function (d) { return d.connected })
    readonly property var away: app.btDevices.filter(function (d) { return !d.connected })

    Timer {
        interval: 30000
        repeat: true
        triggeredOnStart: true
        running: page.status === PageStatus.Active && Qt.application.active
        onTriggered: app.refreshBattery()
    }

    SilicaFlickable {
        anchors.fill: parent
        contentHeight: column.height + Theme.paddingLarge

        Column {
            id: column
            width: parent.width

            PageHeader { title: qsTr("Bluetooth") }

            Repeater {
                model: page.here
                DetailItem {
                    label: app.plain(modelData.name)
                    value: modelData.text
                }
            }

            SectionHeader { text: qsTr("Seen before"); visible: page.away.length > 0 }
            Repeater {
                model: page.away
                DetailItem {
                    label: app.plain(modelData.name)
                    value: qsTr("%1, %2").arg(modelData.text).arg(app.ago(modelData.ago))
                }
            }
        }
        ViewPlaceholder {
            enabled: app.btDevices.length === 0
            text: qsTr("No battery level known")
        }
        VerticalScrollDecorator {}
    }
}
