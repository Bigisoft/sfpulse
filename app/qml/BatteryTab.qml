import QtQuick 2.6
import Sailfish.Silica 1.0
import Sailfish.Silica.private 1.0

TabItem {
    id: root

    property real topMargin              // tab bar height; the list scrolls under the bar
    readonly property var b: app.battery
    readonly property bool noSession: !!b && b.elapsed === 0 && b.consumers.length === 0
    signal replay()

    flickable: list

    SilicaListView {
        id: list

        property real maxPct: root.b && root.b.consumers.length ? Math.max(1, root.b.consumers[0].pct) : 1

        anchors.fill: parent
        model: app.consumersModel

        PullDownMenu {
            MenuItem { text: qsTr("About the estimate"); onClicked: app.showEstimateInfo() }
            MenuItem { text: qsTr("Refresh"); onClicked: { app.refreshBattery(); root.replay() } }
        }

        header: Column {
            width: list.width
            visible: !!root.b && !root.noSession
            height: visible ? implicitHeight : root.topMargin

            Item { width: 1; height: root.topMargin }

            Item {
                width: parent.width
                height: bigPct.height + Theme.paddingMedium
                Label {
                    id: bigPct
                    x: Theme.horizontalPageMargin
                    text: root.b ? root.b.pct + "%" : ""
                    font.pixelSize: Theme.fontSizeHuge
                    font.family: Theme.fontFamilyHeading
                    color: Theme.highlightColor
                }
                Column {
                    anchors {
                        left: bigPct.right; leftMargin: Theme.paddingLarge
                        right: parent.right; rightMargin: Theme.horizontalPageMargin
                        verticalCenter: bigPct.verticalCenter
                    }
                    Label {
                        width: parent.width
                        truncationMode: TruncationMode.Fade
                        text: !root.b ? "" : root.b.charging ? (root.b.full ? qsTr("Fully charged") : qsTr("Charging"))
                              : qsTr("%1 on battery").arg(app.duration(root.b.elapsed))
                    }
                    Label {
                        width: parent.width
                        truncationMode: TruncationMode.Fade
                        font.pixelSize: Theme.fontSizeExtraSmall
                        color: Theme.secondaryColor
                        text: !root.b ? ""
                              : root.b.charging ? (root.b.elapsed > 0 ? qsTr("Showing the last discharge") : "")
                              : root.b.remaining > 0 ? qsTr("from %1%, about %2 left").arg(root.b.startPct)
                                                       .arg(app.duration(root.b.remaining))
                              : qsTr("from %1%").arg(root.b.startPct)
                    }
                }
            }

            BatteryChart {
                id: chart
                x: Theme.horizontalPageMargin
                width: parent.width - 2 * x
                points: root.b ? root.b.curve : []
                duration: root.b ? Math.max(1, root.b.elapsed) : 1
                Connections { target: root; onReplay: chart.replay() }
            }

            Item { width: 1; height: Theme.paddingLarge }

            // three stat tiles
            Row {
                x: Theme.horizontalPageMargin
                width: parent.width - 2 * x
                Repeater {
                    model: [
                        { label: qsTr("Screen on"), value: root.b ? app.duration(root.b.screenOn) : "" },
                        { label: qsTr("Used"), value: root.b ? root.b.usedMah + " mAh" : "" },
                        { label: root.b && root.b.charging ? qsTr("Charging at") : qsTr("Drain now"),
                          value: root.b ? root.b.currentMa + " mA" : "" }
                    ]
                    Column {
                        width: parent.width / 3
                        Label {
                            anchors.horizontalCenter: parent.horizontalCenter
                            text: modelData.value
                            font.pixelSize: Theme.fontSizeLarge
                            color: Theme.highlightColor
                        }
                        Label {
                            anchors.horizontalCenter: parent.horizontalCenter
                            text: modelData.label
                            font.pixelSize: Theme.fontSizeExtraSmall
                            color: Theme.secondaryColor
                        }
                    }
                }
            }

            SectionHeader {
                text: qsTr("Use since unplugged (estimate)")
                visible: list.count > 0
            }
        }

        delegate: UsageDelegate {
            id: row
            title: model.name
            kind: model.kind
            icon: model.icon
            fraction: model.pct / list.maxPct
            valueText: (model.pct < 1 ? "<1" : Math.round(model.pct)) + "%"
            subtitle: (model.kind === "standby" ? qsTr("%1 screen off").arg(app.duration(model.bg)) + "  |  "
                       : model.fg > 0 ? qsTr("%1 active").arg(app.duration(model.fg)) + "  |  " : "")
                      + qsTr("%1 mAh").arg(Math.round(model.mah))
            onClicked: app.openConsumer(model.id)
            menu: model.stoppable && model.running ? stopMenu : null
            Component {
                id: stopMenu
                ContextMenu {
                    MenuItem {
                        text: qsTr("Stop")
                        onClicked: {
                            var id = model.id
                            row.remorseAction(qsTr("Stopping %1").arg(model.name), function () { app.stopApp(id) })
                        }
                    }
                }
            }
        }

        // rank changes glide instead of jumping
        move: Transition { NumberAnimation { properties: "y"; duration: 250; easing.type: Easing.InOutQuad } }
        displaced: Transition { NumberAnimation { properties: "y"; duration: 250; easing.type: Easing.InOutQuad } }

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
            enabled: app.helperUp && !root.b && app.batteryError.length > 0
            text: app.batteryError
            hintText: qsTr("Pull down to retry")
        }
        ViewPlaceholder {
            enabled: app.helperUp && root.noSession
            text: qsTr("No battery data yet")
            hintText: qsTr("Unplug the charger and check back in a few minutes")
        }
        VerticalScrollDecorator {}
    }
}
