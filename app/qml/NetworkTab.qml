import QtQuick 2.6
import Sailfish.Silica 1.0
import Sailfish.Silica.private 1.0

TabItem {
    id: root

    property real topMargin

    flickable: list
    TopKeeper { view: list }

    SilicaListView {
        id: list
        anchors.fill: parent
        model: app.netModel

        PullDownMenu {
            MenuItem {
                text: app.hideLocal ? qsTr("Show local connections") : qsTr("Hide local connections")
                onClicked: app.hideLocal = !app.hideLocal
            }
            MenuItem { text: qsTr("Refresh"); onClicked: app.refreshNetwork() }
        }

        header: Column {
            width: list.width
            Item { width: 1; height: root.topMargin }
            SummaryRow {
                visible: !!app.dataUse && app.dataUse.available
                label: qsTr("Data today")
                value: visible ? app.dataText(app.dataTotal(app.dataUse.today)) : ""
                onClicked: app.openData()
            }
            SectionHeader {
                visible: list.count > 0
                text: {
                    var n = 0, k
                    for (k in app.netApps)
                        n++
                    return qsTr("%1 connections, %2 apps").arg(app.netConnCount).arg(n)
                }
            }
        }

        section.property: "appId"
        section.delegate: Item {
            readonly property var meta: app.netApps[section] || { name: section, icon: "", kind: "system", count: 0 }
            readonly property bool mono: !meta.icon || meta.icon.indexOf("icon-m-") === 0
            width: list.width
            height: Theme.itemSizeExtraSmall

            Image {
                id: secIcon
                x: Theme.horizontalPageMargin
                anchors.verticalCenter: parent.verticalCenter
                width: Theme.iconSizeSmall; height: width
                sourceSize { width: width; height: height }
                source: parent.mono ? "" : app.iconUrl(parent.meta.icon, parent.meta.kind)
                asynchronous: true
            }
            HighlightImage {
                anchors.centerIn: secIcon
                width: Theme.iconSizeSmall; height: width
                sourceSize { width: width; height: height }
                source: parent.mono ? app.iconUrl(parent.meta.icon, parent.meta.kind) : ""
                color: Theme.highlightColor
            }
            Label {
                id: secName
                anchors { left: secIcon.right; leftMargin: Theme.paddingMedium; verticalCenter: parent.verticalCenter }
                width: Math.min(implicitWidth, parent.width - x - bubble.width - badge.width - Theme.horizontalPageMargin - 2 * Theme.paddingMedium)
                text: parent.meta.name
                textFormat: Text.PlainText
                color: Theme.highlightColor
                truncationMode: TruncationMode.Fade
            }
            Icon {
                id: badge
                anchors { left: secName.right; leftMargin: Theme.paddingSmall; verticalCenter: parent.verticalCenter }
                visible: parent.meta.kind === "android" || parent.meta.kind === "sailfish"
                width: visible ? Theme.iconSizeExtraSmall : 0; height: Theme.iconSizeExtraSmall
                source: "image://theme/" + (parent.meta.kind === "android" ? "icon-s-android" : "icon-s-sailfish")
                color: Theme.secondaryHighlightColor
            }
            Rectangle {
                id: bubble
                anchors { right: parent.right; rightMargin: Theme.horizontalPageMargin; verticalCenter: parent.verticalCenter }
                height: countLabel.height
                width: Math.max(height, countLabel.width + Theme.paddingMedium * 2)
                radius: height / 2
                color: Theme.highlightBackgroundColor
                Label {
                    id: countLabel
                    anchors.centerIn: parent
                    text: parent.parent.meta.count
                    font.pixelSize: Theme.fontSizeExtraSmall
                    color: Theme.primaryColor
                }
            }
        }

        delegate: ListItem {
            id: row
            contentHeight: Theme.itemSizeSmall
            readonly property bool named: model.host.length > 0

            Column {
                anchors {
                    left: parent.left; leftMargin: Theme.horizontalPageMargin + Theme.iconSizeSmall + Theme.paddingMedium
                    right: parent.right; rightMargin: Theme.horizontalPageMargin
                    verticalCenter: parent.verticalCenter
                }
                Item {
                    width: parent.width
                    height: line1.height
                    Label {
                        id: line1
                        width: parent.width - protoLabel.width - Theme.paddingMedium
                        text: (row.named ? model.host : (model.raddr.indexOf(":") >= 0 ? "[" + model.raddr + "]" : model.raddr))
                              + ":" + model.rport
                        textFormat: Text.PlainText
                        truncationMode: TruncationMode.Fade
                        font.pixelSize: Theme.fontSizeSmall
                        color: row.highlighted ? Theme.highlightColor : Theme.primaryColor
                    }
                    Label {
                        id: protoLabel
                        anchors { right: parent.right; verticalCenter: line1.verticalCenter }
                        text: model.proto.toUpperCase()
                        font.pixelSize: Theme.fontSizeExtraSmall
                        color: Theme.secondaryHighlightColor
                    }
                }
                Label {
                    width: parent.width
                    truncationMode: TruncationMode.Fade
                    font.pixelSize: Theme.fontSizeExtraSmall
                    color: row.highlighted ? Theme.secondaryHighlightColor : Theme.secondaryColor
                    textFormat: Text.PlainText
                    text: {
                        var parts = []
                        if (row.named)
                            parts.push(model.raddr)
                        if (model.state.length)
                            parts.push(model.state.toLowerCase().replace("_", " "))
                        if (!parts.length)
                            parts.push(qsTr("no name"))
                        return parts.join("  |  ")
                    }
                }
            }

            onClicked: openMenu()
            menu: Component {
                ContextMenu {
                    MenuItem {
                        text: qsTr("Copy address")
                        onClicked: Clipboard.text = model.raddr
                    }
                }
            }
        }

        BusyIndicator {
            anchors.centerIn: parent
            size: BusyIndicatorSize.Large
            running: app.helperUp && !app.lastNet
        }
        ViewPlaceholder {
            enabled: app.helperChecked && !app.helperUp
            text: qsTr("Pulse service is not running")
        }
        ViewPlaceholder {
            enabled: app.helperUp && !!app.lastNet && list.count === 0
            text: qsTr("No open connections")
        }
        VerticalScrollDecorator {}
    }
}
