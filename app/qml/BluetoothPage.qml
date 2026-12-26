import QtQuick 2.6
import Sailfish.Silica 1.0

// Bluetooth devices with a battery level: the connected ones, each part on a
// line of its own, then the ones seen before.
Page {
    id: page

    readonly property var here: app.btDevices.filter(function (d) { return d.connected })
    readonly property var away: app.btDevices.filter(function (d) { return !d.connected })

    // [{ label, value }] of a connected device
    function parts(d) {
        var out = []
        if (d.left >= 0)
            out.push({ label: qsTr("Left"), value: d.left + "%" })
        if (d.right >= 0)
            out.push({ label: qsTr("Right"), value: d.right + "%" })
        if (d.box >= 0)
            out.push({ label: qsTr("Case"), value: d.box + "%" })
        if (out.length === 0)
            out.push({ label: qsTr("Battery"), value: d.text })
        return out
    }
    function noteText(n) {
        return n === "stopped" ? qsTr("Left and right stopped after problems. Turn the switch in Settings off and on to try again.")
             : n === "paused" ? qsTr("Left and right paused for up to a day, as it disconnected soon after the last look.")
             : n === "none" ? qsTr("It gave no answer about left and right.")
             : ""
    }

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
                Column {
                    id: device
                    readonly property var d: modelData
                    width: column.width
                    SectionHeader { text: app.plain(device.d.name) }
                    Repeater {
                        model: page.parts(device.d)
                        DetailItem { label: modelData.label; value: modelData.value }
                    }
                    Label {
                        x: Theme.horizontalPageMargin
                        width: parent.width - 2 * x
                        visible: text.length > 0
                        wrapMode: Text.Wrap
                        font.pixelSize: Theme.fontSizeExtraSmall
                        color: Theme.secondaryHighlightColor
                        text: page.noteText(device.d.note)
                    }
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
