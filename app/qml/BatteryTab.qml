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
    function rateText(r) {
        return r <= 0 ? "" : qsTr("%1% per hour").arg(r < 10 ? r.toFixed(1) : Math.round(r))
    }
    signal replay()

    flickable: list
    TopKeeper { view: list }

    SilicaListView {
        id: list

        property real maxPct: root.b && root.b.consumers.length ? Math.max(1, root.b.consumers[0].pct) : 1

        anchors.fill: parent
        model: app.consumersModel

        PullDownMenu {
            MenuItem { text: qsTr("Settings"); onClicked: app.openSettings() }
            MenuItem { text: qsTr("About the estimate"); onClicked: app.showEstimateInfo() }
            MenuItem { text: qsTr("History"); onClicked: app.openHistory() }
            MenuItem { text: qsTr("Sleeping apps"); onClicked: app.openSleeping() }
            MenuItem {
                text: root.prev ? qsTr("Show the current period") : qsTr("Show the previous period")
                onClicked: { app.showPrev = !app.showPrev; root.replay() }
            }
            MenuItem { text: qsTr("Refresh"); onClicked: { app.refreshBattery(); root.replay() } }
        }

        header: Column {
            width: list.width
            visible: !!root.b && !root.noSession && !root.noPrev
            height: visible ? implicitHeight : root.topMargin

            Item { width: 1; height: root.topMargin }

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

            // while plugged in: what the phone tells about the charger
            Column {
                width: parent.width
                visible: !root.prev && !!root.live && root.live.charging
                readonly property var c: root.live ? root.live.charger : null
                SectionHeader { text: qsTr("Charging") }
                DetailItem {
                    label: qsTr("Charger")
                    value: parent.c ? app.chargerName(parent.c) : ""
                    visible: value.length > 0
                }
                DetailItem {
                    label: qsTr("Power")
                    value: parent.c && parent.c.watts > 0 ? qsTr("%1 W").arg(parent.c.watts.toFixed(1)) : ""
                    visible: value.length > 0
                }
                DetailItem {
                    label: qsTr("Full in")
                    value: parent.c && parent.c.timeToFull > 0 ? app.duration(parent.c.timeToFull) : ""
                    visible: value.length > 0
                }
                DetailItem {
                    label: qsTr("Charge limit")
                    value: !parent.c || parent.c.limitPct <= 0 ? ""
                           : parent.c.resumePct > 0 ? qsTr("Stops at %1%, charges again below %2%").arg(parent.c.limitPct).arg(parent.c.resumePct)
                           : qsTr("Stops at %1%").arg(parent.c.limitPct)
                    visible: value.length > 0
                }
            }

            // how fast the battery goes down
            Column {
                width: parent.width
                visible: !!root.b && (root.b.onRate > 0 || root.b.offRate > 0 || root.b.recentMa > 0 || root.b.sleptPct > 0)
                SectionHeader { text: qsTr("Drain") }
                DetailItem {
                    label: qsTr("Screen on")
                    value: root.b ? root.rateText(root.b.onRate) : ""
                    visible: value.length > 0
                }
                DetailItem {
                    label: qsTr("Screen off")
                    value: root.b ? root.rateText(root.b.offRate) : ""
                    visible: value.length > 0
                }
                DetailItem {
                    label: qsTr("Last hour")
                    value: !root.b || root.prev || root.b.recentMa <= 0 ? ""
                           : root.b.remainingRecent > 0 ? qsTr("%1 mA, about %2 left at this rate").arg(root.b.recentMa).arg(app.duration(root.b.remainingRecent))
                           : qsTr("%1 mA").arg(root.b.recentMa)
                    visible: value.length > 0
                }
                DetailItem {
                    label: qsTr("Asleep with the screen off")
                    value: root.b && root.b.sleptPct > 0 ? Math.round(root.b.sleptPct) + "%" : ""
                    visible: value.length > 0
                }
            }

            // the last night, one line; its page has the rest
            BackgroundItem {
                visible: !root.prev && !!app.night && !!app.night.last
                width: parent.width
                height: visible ? Theme.itemSizeSmall : 0
                onClicked: app.openNight()
                Label {
                    id: nightLabel
                    x: Theme.horizontalPageMargin
                    anchors.verticalCenter: parent.verticalCenter
                    text: qsTr("Last night")
                    color: parent.highlighted ? Theme.highlightColor : Theme.primaryColor
                }
                Label {
                    anchors { left: nightLabel.right; leftMargin: Theme.paddingLarge
                              right: nightArrow.left; rightMargin: Theme.paddingMedium
                              verticalCenter: parent.verticalCenter }
                    horizontalAlignment: Text.AlignRight
                    truncationMode: TruncationMode.Fade
                    color: Theme.highlightColor
                    text: app.night && app.night.last ? app.nightLoss(app.night.last) : ""
                }
                Icon {
                    id: nightArrow
                    anchors { right: parent.right; rightMargin: Theme.horizontalPageMargin; verticalCenter: parent.verticalCenter }
                    source: "image://theme/icon-m-right"
                }
            }

            // connected Bluetooth devices, then the ones last seen
            Column {
                width: parent.width
                visible: !root.prev && app.btDevices.length > 0
                SectionHeader { text: qsTr("Bluetooth devices") }
                Repeater {
                    model: app.btDevices
                    DetailItem {
                        label: modelData.name
                        value: modelData.note === "stopped" ? qsTr("%1, left/right stopped").arg(modelData.text)
                             : modelData.note === "paused" ? qsTr("%1, left/right paused").arg(modelData.text)
                             : modelData.connected ? modelData.text
                                                   : qsTr("%1, %2").arg(modelData.text).arg(app.ago(modelData.ago))
                    }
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
            enabled: app.helperUp && root.noPrev
            text: qsTr("No earlier period yet")
            hintText: qsTr("A period ends with the next full charge")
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

            Item { width: 1; height: wearBox.visible ? Theme.paddingLarge : 0 }
            Item {
                id: wearBox
                // Shown once the saved days differ from the factory figure
                // (the helper's changed); until then the text below explains.
                visible: !!parent.h && !!parent.h.changed && parent.h.history.length >= 2
                x: Theme.horizontalPageMargin
                width: parent.width - 2 * x
                height: visible ? Theme.itemSizeExtraLarge : 0
                Label {
                    id: topLabel
                    text: "100%"
                    font.pixelSize: Theme.fontSizeTiny
                    color: Theme.secondaryColor
                    y: wear.y + wear.pad - height / 2
                }
                Label {
                    text: "70%"
                    font.pixelSize: Theme.fontSizeTiny
                    color: Theme.secondaryColor
                    y: wear.y + wear.height - wear.pad - height / 2
                }
                Canvas {
                    id: wear
                    readonly property var h: wearBox.parent.h
                    readonly property var hist: h ? h.history : []
                    // room for the line's width at the top and bottom
                    readonly property real pad: Math.max(2, Theme.paddingSmall / 2)
                    x: topLabel.width + Theme.paddingSmall
                    width: parent.width - x
                    height: parent.height
                    onHistChanged: requestPaint()
                    onWidthChanged: requestPaint()
                    onPaint: {
                        var ctx = getContext("2d")
                        ctx.reset()
                        var n = hist.length
                        if (n < 2 || !h)
                            return
                        var design = h.designMah || 1
                        var lo = 70, hi = 100
                        function yOf(v) {
                            var p = Math.max(lo, Math.min(hi, v * 100 / design))
                            return pad + (hi - p) / (hi - lo) * (height - 2 * pad)
                        }
                        // the original capacity, dashed so it stays visible
                        // under a curve that touches it (no setLineDash in Qt 5.6)
                        ctx.strokeStyle = Theme.rgba(Theme.secondaryColor, 0.6)
                        ctx.lineWidth = 1
                        var dash = Theme.paddingSmall, y0 = yOf(design)
                        ctx.beginPath()
                        for (var dx = 0; dx < width; dx += 2 * dash) {
                            ctx.moveTo(dx, y0)
                            ctx.lineTo(Math.min(width, dx + dash), y0)
                        }
                        ctx.stroke()
                        ctx.strokeStyle = Theme.highlightColor
                        ctx.lineWidth = pad
                        ctx.beginPath()
                        for (var i = 0; i < n; i++) {
                            var x = i * width / (n - 1), y = yOf(hist[i].fullMah)
                            if (i === 0) ctx.moveTo(x, y); else ctx.lineTo(x, y)
                        }
                        ctx.stroke()
                    }
                }
            }
            Label {
                x: Theme.horizontalPageMargin
                width: parent.width - 2 * x
                wrapMode: Text.Wrap
                font.pixelSize: Theme.fontSizeExtraSmall
                color: Theme.secondaryColor
                text: !parent.h ? "" : wearBox.visible
                      ? qsTr("Capacity since %1 (dashed line = original)").arg(parent.h.since)
                      : qsTr("Pulse saves the capacity once a day. A wear curve appears here once it differs from the factory figure.")
            }
            Item { width: 1; height: Theme.paddingLarge }
        }
        VerticalScrollDecorator {}
    }
}
