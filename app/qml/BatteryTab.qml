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
    TopKeeper { view: list }

    SilicaListView {
        id: list

        property real maxPct: root.b && root.b.consumers.length ? Math.max(1, root.b.consumers[0].pct) : 1

        anchors.fill: parent
        model: app.consumersModel

        PullDownMenu {
            MenuItem {
                text: updateChecks.value !== false ? qsTr("Turn update checks off") : qsTr("Turn update checks on")
                onClicked: updateChecks.value = !(updateChecks.value !== false)
            }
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
            subtitle: (model.asleep ? qsTr("Asleep") + "  |  " : "")
                      + (model.kind === "standby" ? qsTr("%1 screen off").arg(app.duration(model.bg)) + "  |  "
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
                            app.confirm(qsTr("Stopping %1").arg(model.name), app.stopApp, [id], app.stopNote(id))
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
        footer: Column {
            width: list.width
            visible: !!app.health
            readonly property var h: app.health

            SectionHeader { text: qsTr("Battery health") }

            Item {
                width: parent.width
                height: healthPct.height + Theme.paddingSmall
                Label {
                    id: healthPct
                    x: Theme.horizontalPageMargin
                    text: parent.parent.h ? Math.round(parent.parent.h.capacityPct) + "%" : ""
                    font.pixelSize: Theme.fontSizeHuge
                    color: Theme.highlightColor
                }
                Column {
                    anchors { left: healthPct.right; leftMargin: Theme.paddingLarge; verticalCenter: healthPct.verticalCenter
                              right: parent.right; rightMargin: Theme.horizontalPageMargin }
                    Label {
                        width: parent.width
                        wrapMode: Text.Wrap
                        text: qsTr("of the original capacity")
                        color: Theme.highlightColor
                    }
                    Label {
                        width: parent.width
                        wrapMode: Text.Wrap
                        font.pixelSize: Theme.fontSizeExtraSmall
                        color: Theme.secondaryHighlightColor
                        text: !parent.parent.parent.h ? "" : parent.parent.parent.h.learned
                              ? qsTr("Measured by the battery")
                              : qsTr("Still the factory figure: the battery learns its real capacity over a few full charges")
                    }
                }
            }

            DetailItem { label: qsTr("Condition"); value: parent.h ? parent.h.health : "" }
            DetailItem { label: qsTr("Full charge"); value: parent.h ? qsTr("%1 of %2 mAh").arg(parent.h.fullMah).arg(parent.h.designMah) : "" }
            DetailItem { label: qsTr("Charge cycles"); value: parent.h ? String(parent.h.cycles) : "" }
            DetailItem { label: qsTr("Temperature"); value: parent.h ? parent.h.tempC.toFixed(1) + " \u00b0C" : "" }
            DetailItem { label: qsTr("Voltage"); value: parent.h ? (parent.h.voltageMv / 1000).toFixed(2) + " V" : "" }
            DetailItem { label: qsTr("Type"); value: parent.h ? parent.h.technology : "" }

            Canvas {
                id: wear
                readonly property var hist: parent.h ? parent.h.history : []
                visible: hist.length >= 2
                x: Theme.horizontalPageMargin
                width: parent.width - 2 * x
                height: visible ? Theme.itemSizeExtraLarge : 0
                onHistChanged: requestPaint()
                onPaint: {
                    var ctx = getContext("2d")
                    ctx.reset()
                    var n = hist.length
                    if (n < 2)
                        return
                    var design = parent.h.designMah || 1
                    var lo = 70, hi = 100
                    function yOf(v) { var p = Math.max(lo, Math.min(hi, v * 100 / design)); return height - (p - lo) / (hi - lo) * height }
                    ctx.strokeStyle = Theme.rgba(Theme.secondaryColor, 0.3)
                    ctx.lineWidth = 1
                    ctx.beginPath(); ctx.moveTo(0, yOf(design)); ctx.lineTo(width, yOf(design)); ctx.stroke()
                    ctx.strokeStyle = Theme.highlightColor
                    ctx.lineWidth = Math.max(2, Theme.paddingSmall / 2)
                    ctx.beginPath()
                    for (var i = 0; i < n; i++) {
                        var x = i * width / (n - 1), y = yOf(hist[i].fullMah)
                        if (i === 0) ctx.moveTo(x, y); else ctx.lineTo(x, y)
                    }
                    ctx.stroke()
                }
            }
            Label {
                x: Theme.horizontalPageMargin
                width: parent.width - 2 * x
                wrapMode: Text.Wrap
                font.pixelSize: Theme.fontSizeExtraSmall
                color: Theme.secondaryColor
                text: !parent.h ? "" : wear.visible
                      ? qsTr("Capacity since %1 (line at the top = original)").arg(parent.h.since)
                      : qsTr("Pulse saves the capacity once a day, so a wear curve appears here over time.")
            }
            Item { width: 1; height: Theme.paddingLarge }
        }
        VerticalScrollDecorator {}
    }
}
