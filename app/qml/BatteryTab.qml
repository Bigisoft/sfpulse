import QtQuick 2.6
import Sailfish.Silica 1.0
import Sailfish.Silica.private 1.0

TabItem {
    id: root

    property real topMargin              // tab bar height; the list scrolls under the bar
    readonly property bool prev: app.showPrev
    readonly property var b: prev ? app.prevBattery : app.battery
    readonly property var live: app.battery   // charger and drain now, also while the previous period is shown
    readonly property bool noSession: !prev && !!b && b.elapsed === 0 && b.consumers.length === 0
    readonly property bool noPrev: prev && !!b && b.since === 0

    function dateText(t) {
        return Qt.formatDateTime(new Date(t * 1000), "d MMM hh:mm")
    }
    // the charger's power and time to full, "" when not charging
    readonly property string chargeText: {
        var c = !prev && live && live.charging ? live.charger : null, out = []
        if (c && c.watts > 0)
            out.push(qsTr("%1 W").arg(c.watts.toFixed(1)))
        if (c && c.timeToFull > 0)
            out.push(qsTr("full in %1").arg(app.duration(c.timeToFull)))
        return out.join(", ")
    }
    // the connected Bluetooth device with the lowest level
    readonly property var weakest: {
        var w = null, d = app.btDevices
        for (var i = 0; i < d.length; i++)
            if (d[i].connected && d[i].low >= 0 && (!w || d[i].low < w.low))
                w = d[i]
        return w
    }
    // everything of the first screen is there: the parts come one by one, and
    // rows must not push the list down under a finger
    readonly property bool settled: !app.helperUp || app.nightKnown && app.btKnown
                                    && (!!app.battery || app.batteryError.length > 0)
    signal replay()

    flickable: list
    TopKeeper { view: list }

    SilicaListView {
        id: list

        property real maxPct: root.b && root.b.consumers.length ? Math.max(1, root.b.consumers[0].pct) : 1

        anchors.fill: parent
        opacity: root.settled ? 1 : 0
        model: app.consumersModel

        PullDownMenu {
            MenuItem { text: qsTr("Settings"); onClicked: app.openSettings() }
            MenuItem { text: qsTr("About the estimate"); onClicked: app.showEstimateInfo() }
            MenuItem { text: qsTr("History"); onClicked: app.openHistory() }
            MenuItem { text: qsTr("Sleeping apps"); onClicked: app.openSleeping() }
            MenuItem {   // while none is connected there is no row for them
                visible: !root.weakest && app.btDevices.length > 0
                text: qsTr("Bluetooth devices")
                onClicked: app.openBluetooth()
            }
            MenuItem {
                text: root.prev ? qsTr("Show the current period") : qsTr("Show the previous period")
                onClicked: { app.showPrev = !app.showPrev; root.replay() }
            }
            MenuItem { text: qsTr("Refresh"); onClicked: { app.refreshBattery(); root.replay() } }
        }

        header: Column {
            width: list.width

            Item { width: 1; height: root.topMargin }

            Column {
                width: parent.width
                visible: !!root.b && !root.noSession && !root.noPrev

                SectionHeader {
                    visible: root.prev
                    text: root.prev && root.b ? qsTr("Previous period, %1 to %2").arg(root.dateText(root.b.since))
                                                .arg(root.dateText(root.b.endTime)) : ""
                }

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
                            text: !root.b ? "" : root.prev ? qsTr("%1 on battery").arg(app.duration(root.b.onBattery))
                                  : root.b.charging ? (root.b.full ? qsTr("Fully charged")
                                                       : root.b.charger.atLimit ? qsTr("Charged to the limit")
                                                       : root.b.status !== "Charging" ? qsTr("Plugged in, not charging")
                                                       : qsTr("Charging"))
                                  : qsTr("%1 on battery").arg(app.duration(root.b.onBattery))
                        }
                        Label {
                            width: parent.width
                            truncationMode: TruncationMode.Fade
                            font.pixelSize: Theme.fontSizeExtraSmall
                            color: Theme.secondaryColor
                            text: !root.b ? ""
                                  : root.prev ? qsTr("from %1% down to %2%").arg(root.b.startPct).arg(root.b.pct)
                                  : root.b.charging ? (root.b.elapsed > 0 ? qsTr("Use since the last full charge, %1 ago")
                                                                           .arg(app.duration(root.b.elapsed)) : "")
                                  : root.b.remainingRecent > 0 ? qsTr("since %1% full charge, about %2 left").arg(root.b.startPct)
                                                                 .arg(app.duration(root.b.remainingRecent))
                                  : root.b.remaining > 0 ? qsTr("since %1% full charge, about %2 left").arg(root.b.startPct)
                                                           .arg(app.duration(root.b.remaining))
                                  : qsTr("since %1% full charge").arg(root.b.startPct)
                        }
                    }
                }

                BatteryChart {
                    id: chart
                    x: Theme.horizontalPageMargin
                    width: parent.width - 2 * x
                    points: root.b ? root.b.curve : []
                    duration: root.b ? Math.max(1, root.b.elapsed) : 1
                    endLabel: root.prev ? qsTr("Next full charge") : qsTr("Now")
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
                            { label: qsTr("Used"), value: root.b ? qsTr("%1 mAh").arg(root.b.usedMah) : "" },
                            root.prev ? { label: qsTr("Time"), value: root.b ? app.duration(root.b.elapsed) : "" }
                            : { label: root.b && (root.b.status === "Charging" || root.b.status === "Full") ? qsTr("Charging at") : qsTr("Drain now"),
                                value: root.b ? qsTr("%1 mA").arg(root.b.currentMa) : "" }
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
            }

            // one line each; the pages behind them have the rest
            Column {
                width: parent.width
                visible: !root.prev || !!root.b   // not before the figures above them

                SummaryRow {
                    visible: !root.prev && !!app.night && !!app.night.last
                    label: qsTr("Last night")
                    value: visible ? app.nightLoss(app.night.last) : ""
                    onClicked: app.openNight()
                }
                SummaryRow {
                    visible: !!root.b || !!app.health
                    label: qsTr("Drain and health")
                    value: root.chargeText.length > 0 ? root.chargeText : root.b ? app.rateText(root.b.offRate) : ""
                    onClicked: app.openDrain()
                }
                SummaryRow {
                    visible: !root.prev && !!root.weakest
                    label: qsTr("Bluetooth")
                    whose: root.weakest ? app.plain(root.weakest.name) : ""
                    value: root.weakest ? root.weakest.low + "%" : ""
                    onClicked: app.openBluetooth()
                }
            }

            SectionHeader {
                text: root.prev ? qsTr("Use in that period (estimate)") : qsTr("Use since the last full charge (estimate)")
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
            subtitle: (model.keepsWaking ? qsTr("Keeps waking") + "  |  " : model.asleep ? qsTr("Asleep") + "  |  " : "")
                      + (model.kind === "standby" ? qsTr("%1 screen off").arg(app.duration(model.bg)) + "  |  "
                       : model.fg > 0 ? qsTr("%1 active").arg(app.duration(model.fg)) + "  |  " : "")
                      + qsTr("%1 mAh").arg(Math.round(model.mah))
            onClicked: if (!root.prev) app.openConsumer(model.id)
            menu: !root.prev && model.stoppable && model.running ? stopMenu : null
            Component {
                id: stopMenu
                ContextMenu {
                    MenuItem {
                        text: qsTr("Stop")
                        onClicked: {
                            var id = model.id
                            app.confirm(qsTr("Stopping %1").arg(model.name), app.stopApp, [id], app.stopNote(id))
                        }
                    }
                }
            }
        }

        // No move or displaced transitions: see AppsTab.qml.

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
            enabled: app.helperUp && root.noPrev
            text: qsTr("No earlier period yet")
            hintText: qsTr("A period ends with the next full charge")
        }
        ViewPlaceholder {
            enabled: app.helperUp && root.noSession
            text: qsTr("No battery data yet")
            hintText: qsTr("Unplug the charger and check back in a few minutes")
        }
        VerticalScrollDecorator {}
    }

    BusyIndicator {
        anchors.centerIn: parent
        size: BusyIndicatorSize.Large
        running: !app.helperChecked || !root.settled
    }
}
