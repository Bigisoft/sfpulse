import QtQuick 2.6
import Sailfish.Silica 1.0

// What woke the phone, from the helper's wokenBy (wakeups.go): parts of the
// phone with their share, never apps. Unknown ones carry the kernel's names.
Column {
    id: root

    property var rows: []

    width: parent.width
    visible: !!rows && rows.length > 0

    SectionHeader { text: qsTr("Woken by") }
    Repeater {
        model: root.rows ? root.rows : []
        Column {
            width: root.width
            DetailItem {
                label: modelData.name.length > 0 ? modelData.name : qsTr("Other")
                value: modelData.pct < 1 ? "<1%" : Math.round(modelData.pct) + "%"
            }
            Label {
                x: Theme.horizontalPageMargin
                width: parent.width - 2 * x
                visible: modelData.raw.length > 0
                wrapMode: Text.Wrap
                textFormat: Text.PlainText
                font.pixelSize: Theme.fontSizeExtraSmall
                color: Theme.secondaryColor
                text: modelData.raw
            }
        }
    }
    Label {
        x: Theme.horizontalPageMargin
        width: parent.width - 2 * x
        topPadding: Theme.paddingSmall
        bottomPadding: Theme.paddingMedium
        wrapMode: Text.Wrap
        font.pixelSize: Theme.fontSizeExtraSmall
        color: Theme.secondaryHighlightColor
        text: qsTr("Share of the signals that woke the phone or kept it awake. They name the part of the phone, not the app behind it.")
    }
}
