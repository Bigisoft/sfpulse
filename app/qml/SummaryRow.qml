import QtQuick 2.6
import Sailfish.Silica 1.0

// One line that opens a page: what it is, the figure that matters, an arrow.
BackgroundItem {
    id: root

    property alias label: name.text
    property alias value: figure.text

    width: parent.width
    height: visible ? Theme.itemSizeSmall : 0

    Label {
        id: name
        x: Theme.horizontalPageMargin
        anchors.verticalCenter: parent.verticalCenter
        color: root.highlighted ? Theme.highlightColor : Theme.primaryColor
    }
    Label {
        id: figure
        anchors { left: name.right; leftMargin: Theme.paddingLarge
                  right: arrow.left; rightMargin: Theme.paddingMedium
                  verticalCenter: parent.verticalCenter }
        horizontalAlignment: Text.AlignRight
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
