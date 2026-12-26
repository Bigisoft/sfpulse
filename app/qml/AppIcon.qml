import QtQuick 2.6
import Sailfish.Silica 1.0

// The icon of an app, never an empty space: without one, or when its file is
// gone (a removed app), the sign of its kind.
Item {
    id: root

    property string icon
    property string kind
    property bool highlighted
    property color tint: Theme.primaryColor   // of the one-coloured theme icons
    // icon-m-* theme icons have one colour; everything else is a full colour app icon
    readonly property bool mono: icon.length === 0 || icon.indexOf("icon-m-") === 0

    height: width

    Image {
        id: picture
        anchors.fill: parent
        sourceSize { width: root.width; height: root.height }
        source: root.mono ? "" : app.iconUrl(root.icon, root.kind)
        asynchronous: true
    }
    HighlightImage {
        anchors.fill: parent
        sourceSize { width: root.width; height: root.height }
        source: root.mono ? app.iconUrl(root.icon, root.kind)
              : picture.status === Image.Error ? app.iconUrl("", root.kind) : ""
        highlighted: root.highlighted
        color: root.tint
    }
}
