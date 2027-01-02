import QtQuick 2.6
import Sailfish.Silica 1.0
import Sailfish.Silica.private 1.0

TabItem {
    id: root

    property real topMargin
    readonly property bool byMemory: app.appsSort !== "cpu"
    readonly property var info: app.appsInfo

    flickable: list
    TopKeeper { view: list }

    SilicaListView {
        id: list
        anchors.fill: parent
        model: app.appsModel

        PullDownMenu {
            MenuItem {
                text: root.byMemory ? qsTr("Sort by CPU") : qsTr("Sort by memory")
                onClicked: app.appsSort = root.byMemory ? "cpu" : "mem"
            }
            MenuItem {
                text: qsTr("Stop all Android apps")
                onClicked: app.confirm(qsTr("Stopping all Android apps"), app.stopApp, ["a:*"], app.stopNote("a:*"))
            }
        }

        header: Column {
            width: list.width
            Item { width: 1; height: root.topMargin }
            SectionHeader {
                text: qsTr("%1 running").arg(list.count)
                visible: list.count > 0
            }
            Repeater {
                model: root.info ? [
                    { label: qsTr("CPU %1%").arg(Math.round(root.info.cpuPct)), frac: root.info.cpuPct / 100 },
                    { label: qsTr("Memory %1 of %2").arg(app.megabytes(root.info.memUsedKb)).arg(app.megabytes(root.info.memTotalKb)),
                      frac: root.info.memUsedKb / Math.max(1, root.info.memTotalKb) }
                ] : []
                Item {
                    x: Theme.horizontalPageMargin
                    width: list.width - 2 * x
                    height: meterLabel.height + Theme.paddingSmall
                    Label {
                        id: meterLabel
                        width: parent.width * 0.55
                        text: modelData.label
                        truncationMode: TruncationMode.Fade
                        font.pixelSize: Theme.fontSizeExtraSmall
                        color: Theme.secondaryHighlightColor
                    }
                    Rectangle {
                        anchors { left: meterLabel.right; leftMargin: Theme.paddingMedium; right: parent.right
                                  verticalCenter: meterLabel.verticalCenter }
                        height: Theme.paddingSmall
                        radius: height / 2
                        color: Theme.rgba(Theme.primaryColor, Theme.opacityFaint)
                        Rectangle {
                            height: parent.height
                            radius: height / 2
                            width: Math.max(height, parent.width * Math.max(0, Math.min(1, modelData.frac)))
                            color: Theme.secondaryHighlightColor
                            Behavior on width { NumberAnimation { duration: 400; easing.type: Easing.OutCubic } }
                        }
                    }
                }
            }
            Item { width: 1; height: Theme.paddingMedium }
        }

        delegate: UsageDelegate {
            id: row
            title: model.name
            kind: model.kind
            icon: model.icon
            locked: model.locked
            fraction: root.byMemory ? model.memKb / Math.max(1, root.info ? root.info.maxMem : 1)
                                    : model.cpu / Math.max(1, root.info ? root.info.maxCpu : 1)
            valueText: root.byMemory ? app.megabytes(model.memKb) : model.cpu.toFixed(1) + "%"
            subtitle: (root.byMemory ? qsTr("CPU %1%").arg(model.cpu.toFixed(1)) : app.megabytes(model.memKb))
                      + (model.procs > 1 ? "  |  " + qsTr("%1 processes").arg(model.procs) : "")
            // tap opens the menu; Stop runs a 5 s remorse popup at the top: a remorse on the
            // row hides its content and leaves an empty row when the row is not deleted
            onClicked: openMenu()
            menu: Component {
                ContextMenu {
                    MenuItem {
                        text: qsTr("Stop")
                        visible: !model.locked
                        onClicked: app.confirm(qsTr("Stopping %1").arg(model.name), app.stopApp, [model.id], app.stopNote(model.id))
                    }
                    MenuLabel {
                        visible: model.locked
                        text: model.service ? qsTr("Runs as a service, see Services")
                                            : qsTr("System component, cannot be stopped")
                    }
                    MenuItem { text: qsTr("Details"); onClicked: app.openConsumer(model.id) }
                }
            }
        }

        // No move or displaced transitions: Qt 5.6 keeps a moving row's first
        // target when the list changes again before the move ends (a second app
        // stopped while a row's menu closes, the next refresh), and the rows
        // then stay at wrong places with an empty line between them.

        BusyIndicator {
            anchors.centerIn: parent
            size: BusyIndicatorSize.Large
            running: app.helperUp && !root.info
        }
        ViewPlaceholder {
            enabled: app.helperChecked && !app.helperUp
            text: qsTr("Pulse service is not running")
        }
        ViewPlaceholder {
            enabled: app.helperUp && !!root.info && list.count === 0
            text: qsTr("No apps running")
        }
        VerticalScrollDecorator {}
    }
}
