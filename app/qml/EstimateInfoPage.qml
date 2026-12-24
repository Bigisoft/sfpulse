import QtQuick 2.6
import Sailfish.Silica 1.0

Page {
    SilicaFlickable {
        anchors.fill: parent
        contentHeight: col.height + Theme.paddingLarge

        Column {
            id: col
            width: parent.width
            spacing: Theme.paddingLarge

            PageHeader { title: qsTr("About the estimate") }

            Repeater {
                model: [
                    qsTr("The phone does not measure how much power each app uses. Pulse measures the whole drain and splits it."),
                    qsTr("Every minute the Pulse service reads the battery current, whether the screen was on, and how much processor time every app used."),
                    qsTr("Standby is the drain of the idle phone with the screen off, learned from quiet minutes. Screen is the extra drain while the screen is on. What is left is shared between the apps and the system by their processor time."),
                    qsTr("Radio and GPS use that does not show up as processor time is counted for the app only indirectly, so treat the figures as a guide."),
                    qsTr("As on Android, the statistics run from one full charge to the next: they start again when you unplug at 90% or more, or after charging from below 20% to 80% or more. With the charge limit in Settings turned on, reaching the limit counts as a full charge. A shorter top-up keeps them, is shaded in the chart and does not count as time on battery.")
                ]
                Label {
                    x: Theme.horizontalPageMargin
                    width: col.width - 2 * x
                    wrapMode: Text.Wrap
                    text: modelData
                    color: Theme.highlightColor
                    font.pixelSize: Theme.fontSizeSmall
                }
            }
        }
        VerticalScrollDecorator {}
    }
}
