import QtQuick 2.6
import Sailfish.Silica 1.0
import Sailfish.Silica.private 1.0

TabItem {
    id: root

    property real topMargin
    readonly property var t: app.temps

    flickable: list
    TopKeeper { view: list }

    function levelColor(level) {
        return level === "hot" ? Theme.errorColor
             : level === "warm" ? (Theme.colorScheme === Theme.LightOnDark ? "#e8a33d" : "#a65f00")
             : Theme.highlightColor
    }
    function levelText(level) {
        return level === "hot" ? qsTr("Hot") : level === "warm" ? qsTr("Warm") : qsTr("Normal")
    }

    SilicaListView {
        id: list
        anchors.fill: parent
        model: app.tempsModel

        PullDownMenu {
            MenuItem { text: qsTr("Refresh"); onClicked: app.refreshTemps() }
        }

        header: Column {
            width: list.width
            visible: !!root.t
            height: visible ? implicitHeight : root.topMargin

            Item { width: 1; height: root.topMargin }

            Item {
                width: parent.width
                height: hottestTemp.height + Theme.paddingMedium
                Label {
                    id: hottestTemp
                    x: Theme.horizontalPageMargin
                    text: root.t ? Math.round(root.t.hottest.tempC) + "\u00b0" : ""
                    font.pixelSize: Theme.fontSizeHuge * 1.4
                    color: root.t ? root.levelColor(root.t.hottest.level) : Theme.highlightColor
                }
                Column {
                    anchors { left: hottestTemp.right; leftMargin: Theme.paddingLarge; verticalCenter: hottestTemp.verticalCenter
                              right: parent.right; rightMargin: Theme.horizontalPageMargin }
                    Label {
                        width: parent.width
                        truncationMode: TruncationMode.Fade
                        text: root.t ? root.t.hottest.name : ""
                        color: Theme.highlightColor
                    }
                    Label {
                        width: parent.width
                        wrapMode: Text.Wrap
                        font.pixelSize: Theme.fontSizeExtraSmall
                        color: Theme.secondaryHighlightColor
                        text: !root.t ? "" : root.t.hottest.level === "normal"
                              ? qsTr("Warmest part right now. Everything is in the normal range.")
                              : root.t.hottest.level === "warm"
                                ? qsTr("Closest to its limit right now. Getting warm, which is normal under heavy use or while charging.")
                                : qsTr("This part is hot. The phone slows down on its own to cool off.")
                    }
                }
            }
        }

        section.property: "groupName"
        section.delegate: SectionHeader { text: section }

        delegate: ListItem {
            id: row
            contentHeight: Math.max(Theme.itemSizeMedium, textCol.height + 2 * Theme.paddingMedium)
            onClicked: expanded = !expanded
            property bool expanded: false

            Column {
                id: textCol
                anchors { left: parent.left; leftMargin: Theme.horizontalPageMargin
                          right: tempLabel.left; rightMargin: Theme.paddingMedium
                          verticalCenter: parent.verticalCenter }
                Label {
                    width: parent.width
                    truncationMode: TruncationMode.Fade
                    text: model.name
                    color: row.highlighted ? Theme.highlightColor : Theme.primaryColor
                }
                Item {
                    width: parent.width
                    height: Theme.paddingSmall + Theme.paddingSmall / 2
                    Rectangle {
                        anchors.verticalCenter: parent.verticalCenter
                        width: parent.width; height: Theme.paddingSmall / 2; radius: height / 2
                        color: Theme.rgba(Theme.secondaryColor, 0.2)
                    }
                    Rectangle {
                        anchors.verticalCenter: parent.verticalCenter
                        width: parent.width * Math.min(1, Math.max(0.02, model.tempC / 100))
                        height: Theme.paddingSmall / 2; radius: height / 2
                        color: root.levelColor(model.level)
                        Behavior on width { NumberAnimation { duration: 300; easing.type: Easing.OutCubic } }
                    }
                }
                Label {
                    width: parent.width
                    wrapMode: row.expanded ? Text.Wrap : Text.NoWrap
                    truncationMode: row.expanded ? TruncationMode.None : TruncationMode.Fade
                    font.pixelSize: Theme.fontSizeExtraSmall
                    color: row.highlighted ? Theme.secondaryHighlightColor : Theme.secondaryColor
                    text: model.desc + (row.expanded && model.sensors > 1 ? " " + qsTr("Hottest of %1 sensors.").arg(model.sensors) : "")
                }
            }
            Column {
                id: tempLabel
                anchors { right: parent.right; rightMargin: Theme.horizontalPageMargin; verticalCenter: parent.verticalCenter }
                Label {
                    anchors.right: parent.right
                    text: model.tempC.toFixed(1) + " \u00b0C"
                    color: root.levelColor(model.level)
                    font.pixelSize: Theme.fontSizeMedium
                }
                Label {
                    anchors.right: parent.right
                    text: root.levelText(model.level)
                    font.pixelSize: Theme.fontSizeExtraSmall
                    color: Theme.secondaryColor
                }
            }
        }

        BusyIndicator {
            anchors.centerIn: parent
            size: BusyIndicatorSize.Large
            running: !app.helperChecked
        }
        ViewPlaceholder {
            enabled: app.helperChecked && !app.helperUp
            text: qsTr("Pulse service is not running")
            hintText: qsTr("Pull down to retry")
        }
        ViewPlaceholder {
            enabled: app.helperUp && !!root.t && !root.t.ok
            text: qsTr("No temperature sensors found")
        }
        VerticalScrollDecorator {}
    }
}
