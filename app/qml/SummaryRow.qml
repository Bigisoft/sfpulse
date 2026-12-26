import QtQuick 2.6
import Sailfish.Silica 1.0

// One line that opens a page: what it is, the figure that matters, an arrow.
BackgroundItem {
    id: root

    property alias label: name.text
    property alias value: figure.text
    property alias whose: owner.text   // before the figure; gives way when there is no room

    width: parent.width
    height: visible ? Theme.itemSizeSmall : 0

    Label {
        id: name
        x: Theme.horizontalPageMargin
        anchors.verticalCenter: parent.verticalCenter
        color: root.highlighted ? Theme.highlightColor : Theme.primaryColor
    }
    Label {
        id: owner
        anchors { right: figure.left; rightMargin: Theme.paddingSmall; verticalCenter: parent.verticalCenter }
        width: Math.max(0, Math.min(implicitWidth, figure.x - name.x - name.width - Theme.paddingLarge - Theme.paddingSmall))
        truncationMode: TruncationMode.Fade
        textFormat: Text.PlainText
        color: Theme.highlightColor
    }
    Label {
        id: figure
        anchors { right: arrow.left; rightMargin: Theme.paddingMedium; verticalCenter: parent.verticalCenter }
        width: Math.min(implicitWidth, arrow.x - name.x - name.width - Theme.paddingLarge - Theme.paddingMedium)
        truncationMode: TruncationMode.Fade
        textFormat: Text.PlainText
        color: Theme.highlightColor
    }
    Icon {
        id: arrow
        anchors { right: parent.right; rightMargin: Theme.horizontalPageMargin; verticalCenter: parent.verticalCenter }
        source: "image://theme/icon-m-right"
    }
}
