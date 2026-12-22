import QtQuick 2.6
import Sailfish.Silica 1.0

// One ranked row: icon, name, S/A badge, value on the right, animated bar, secondary line.
// Used by Battery (share of drain), Apps (CPU/memory) and Services.
ListItem {
    id: item

    property string title
    property string subtitle
    property string valueText            // e.g. "31%", "612 MB"
    property real fraction               // 0..1 length of the bar
    property string kind                 // android | sailfish | screen | standby | system
    property string icon                 // absolute path, theme icon name, or ""
    property bool locked                 // protected: cannot be stopped
    readonly property bool muted: kind === "screen" || kind === "standby" || kind === "system"

    // icon-m-* theme icons are monochrome and get ambience colouring; everything else is a full colour app icon
    readonly property bool mono: icon.length === 0 || icon.indexOf("icon-m-") === 0
    readonly property string iconUrl: icon.length === 0
            ? "image://theme/" + (kind === "android" ? "icon-m-android" : kind === "sailfish" ? "icon-m-sailfish" : "icon-m-setting")
            : icon.charAt(0) === "/" ? "file://" + icon : "image://theme/" + icon

    contentHeight: body.height + 2 * Theme.paddingMedium

    Image {
        id: appIcon
        x: Theme.horizontalPageMargin
        anchors.verticalCenter: body.verticalCenter
        width: Theme.iconSizeMedium; height: width
        sourceSize { width: width; height: height }
        source: item.mono ? "" : item.iconUrl
        asynchronous: true
        opacity: item.highlighted ? Theme.opacityHigh : 1
    }
    HighlightImage {
        anchors.centerIn: appIcon
        source: item.mono ? item.iconUrl : ""
        highlighted: item.highlighted
        color: item.muted ? Theme.secondaryColor : Theme.primaryColor
    }

    Column {
        id: body
        y: Theme.paddingMedium
        anchors {
            left: appIcon.right; leftMargin: Theme.paddingLarge
            right: parent.right; rightMargin: Theme.horizontalPageMargin
        }
        spacing: Theme.paddingSmall

        Item {
            width: parent.width
            height: nameLabel.height
            Label {
                id: nameLabel
                width: Math.min(implicitWidth, parent.width - valueLabel.width - badge.width - lock.width
                                - 3 * Theme.paddingMedium)
                text: item.title
                textFormat: Text.PlainText
                truncationMode: TruncationMode.Fade
                color: item.highlighted ? Theme.highlightColor : Theme.primaryColor
            }
            Icon {
                id: badge
                anchors { left: nameLabel.right; leftMargin: Theme.paddingSmall; verticalCenter: nameLabel.verticalCenter }
                visible: item.kind === "android" || item.kind === "sailfish"
                width: visible ? Theme.iconSizeExtraSmall : 0; height: Theme.iconSizeExtraSmall
                source: "image://theme/" + (item.kind === "android" ? "icon-s-android" : "icon-s-sailfish")
                color: Theme.secondaryHighlightColor
            }
            Icon {
                id: lock
                anchors { left: badge.right; leftMargin: Theme.paddingSmall; verticalCenter: nameLabel.verticalCenter }
                visible: item.locked
                width: visible ? Theme.iconSizeExtraSmall : 0; height: Theme.iconSizeExtraSmall
                source: "image://theme/icon-s-secure"
                color: Theme.secondaryColor
            }
            Label {
                id: valueLabel
                anchors.right: parent.right
                text: item.valueText
                color: Theme.highlightColor
            }
        }

        Rectangle {
            id: track
            width: parent.width
            height: Theme.paddingSmall
            radius: height / 2
            color: Theme.rgba(Theme.primaryColor, Theme.opacityFaint)
            Rectangle {
                height: parent.height
                radius: height / 2
                width: Math.max(height, track.width * Math.max(0, Math.min(1, item.fraction)))
                color: item.muted ? Theme.secondaryHighlightColor : Theme.highlightColor
                Behavior on width { NumberAnimation { duration: 400; easing.type: Easing.OutCubic } }
            }
        }

        Label {
            width: parent.width
            text: item.subtitle
            textFormat: Text.PlainText
            visible: text.length > 0
            truncationMode: TruncationMode.Fade
            font.pixelSize: Theme.fontSizeExtraSmall
            color: item.highlighted ? Theme.secondaryHighlightColor : Theme.secondaryColor
        }
    }
}
