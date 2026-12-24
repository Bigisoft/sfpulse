import QtQuick 2.6
import Sailfish.Silica 1.0

CoverBackground {
    id: cover
    readonly property var b: app.battery

    // The cover is the only thing alive while the app is minimised: one cheap call a minute
    // (the recorder samples once a minute anyway), and nothing once the app is closed.
    Timer {
        interval: 60000
        repeat: true
        triggeredOnStart: true
        running: cover.status === Cover.Active
        onTriggered: app.refreshBattery()
    }

    Column {
        x: Theme.paddingLarge
        y: Theme.paddingLarge
        width: parent.width - 2 * x
        spacing: Theme.paddingSmall

        Label {
            text: cover.b ? cover.b.pct + "%" : ""
            font.pixelSize: Theme.fontSizeHuge
            color: Theme.highlightColor
        }
        Label {
            width: parent.width
            truncationMode: TruncationMode.Fade
            font.pixelSize: Theme.fontSizeExtraSmall
            color: Theme.secondaryColor
            text: !cover.b ? "" : cover.b.charging ? qsTr("Charging %1 mA").arg(cover.b.currentMa)
                  : cover.b.currentMa + " mA  |  " + app.duration(cover.b.onBattery)
        }
        Item { width: 1; height: Theme.paddingMedium }
        Repeater {
            model: cover.b && cover.b.consumers ? cover.b.consumers.slice(0, 3) : []
            Column {
                width: parent.width
                spacing: Theme.paddingSmall / 2
                Item {
                    width: parent.width; height: n.height
                    Label {
                        id: n
                        width: parent.width - v.width - Theme.paddingSmall
                        truncationMode: TruncationMode.Fade
                        font.pixelSize: Theme.fontSizeExtraSmall
                        text: modelData.name
                        textFormat: Text.PlainText
                    }
                    Label {
                        id: v
                        anchors.right: parent.right
                        font.pixelSize: Theme.fontSizeExtraSmall
                        color: Theme.highlightColor
                        text: Math.round(modelData.pct) + "%"
                    }
                }
                Rectangle {
                    width: parent.width; height: Theme.paddingSmall / 2; radius: height / 2
                    color: Theme.rgba(Theme.primaryColor, Theme.opacityFaint)
                    Rectangle {
                        height: parent.height; radius: height / 2
                        width: parent.width * modelData.pct / Math.max(1, cover.b.consumers[0].pct)
                        color: Theme.highlightColor
                    }
                }
            }
        }
    }

    CoverActionList {
        CoverAction { iconSource: "image://theme/icon-cover-refresh"; onTriggered: app.refreshBattery() }
    }
}
