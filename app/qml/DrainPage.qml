import QtQuick 2.6
import Sailfish.Silica 1.0

// The figures behind the Battery tab: how fast the battery goes down, the
// charger, and the battery's health. For the previous period only its own drain.
Page {
    id: root

    readonly property bool prev: app.showPrev
    readonly property var b: prev ? app.prevBattery : app.battery
    readonly property var live: app.battery
    readonly property var c: live ? live.charger : null
    readonly property var h: app.health

    Timer {
        interval: 10000
        repeat: true
        triggeredOnStart: true
        running: root.status === PageStatus.Active && Qt.application.active
        onTriggered: app.refreshBattery()
    }

    SilicaFlickable {
        anchors.fill: parent
        contentHeight: column.height + Theme.paddingLarge

        Column {
            id: column
            width: parent.width

            PageHeader {
                title: qsTr("Drain and health")
                description: root.prev ? qsTr("Drain in the previous period") : ""
            }

            // how fast the battery goes down
            Column {
                width: parent.width
                visible: !!root.b && (root.b.onRate > 0 || root.b.offRate > 0 || root.b.recentMa > 0 || root.b.sleptPct > 0)
                SectionHeader { text: qsTr("Drain") }
                DetailItem {
                    label: qsTr("Screen on")
                    value: root.b ? app.rateText(root.b.onRate) : ""
                    visible: value.length > 0
                }
                DetailItem {
                    label: qsTr("Screen off")
                    value: root.b ? app.rateText(root.b.offRate) : ""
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

            // what the phone tells about the charger; its limit also without one
            Column {
                width: parent.width
                visible: !root.prev && !!root.c && (root.live.charging || root.c.limitPct > 0)
                SectionHeader { text: qsTr("Charging") }
                DetailItem {
                    label: qsTr("Charger")
                    value: root.c && root.live.charging ? app.chargerName(root.c) : ""
                    visible: value.length > 0
                }
                DetailItem {
                    label: qsTr("Power")
                    value: root.c && root.live.charging && root.c.watts > 0 ? qsTr("%1 W").arg(root.c.watts.toFixed(1)) : ""
                    visible: value.length > 0
                }
                DetailItem {
                    label: qsTr("Full in")
                    value: root.c && root.live.charging && root.c.timeToFull > 0 ? app.duration(root.c.timeToFull) : ""
                    visible: value.length > 0
                }
                DetailItem {
                    label: qsTr("Charge limit")
                    value: !root.c || root.c.limitPct <= 0 ? ""
                           : root.c.resumePct > 0 ? qsTr("Stops at %1%, charges again below %2%").arg(root.c.limitPct).arg(root.c.resumePct)
                           : qsTr("Stops at %1%").arg(root.c.limitPct)
                    visible: value.length > 0
                }
            }

            Column {
                width: parent.width
                visible: !!root.h

                SectionHeader { text: qsTr("Battery health") }

                Item {
                    width: parent.width
                    height: healthPct.height + Theme.paddingSmall
                    Label {
                        id: healthPct
                        x: Theme.horizontalPageMargin
                        text: root.h ? Math.round(root.h.capacityPct) + "%" : ""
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
                            text: !root.h ? "" : root.h.learned
                                  ? qsTr("Measured by the battery")
                                  : qsTr("Still the factory figure: the battery learns its real capacity over a few full charges")
                        }
                    }
                }

                DetailItem { label: qsTr("Condition"); value: root.h ? root.h.health : "" }
                DetailItem { label: qsTr("Full charge"); value: root.h ? qsTr("%1 of %2 mAh").arg(root.h.fullMah).arg(root.h.designMah) : "" }
                DetailItem { label: qsTr("Charge cycles"); value: root.h ? String(root.h.cycles) : "" }
                DetailItem { label: qsTr("Temperature"); value: root.h ? root.h.tempC.toFixed(1) + " \u00b0C" : "" }
                DetailItem { label: qsTr("Voltage"); value: root.h ? (root.h.voltageMv / 1000).toFixed(2) + " V" : "" }
                DetailItem { label: qsTr("Type"); value: root.h ? root.h.technology : "" }

                Item { width: 1; height: wearBox.visible ? Theme.paddingLarge : 0 }
                Item {
                    id: wearBox
                    // Shown once the saved days differ from the factory figure
                    // (the helper's changed); until then the text below explains.
                    visible: !!root.h && !!root.h.changed && root.h.history.length >= 2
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
                        readonly property var h: root.h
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
                    text: !root.h ? "" : wearBox.visible
                          ? qsTr("Capacity since %1 (dashed line = original)").arg(root.h.since)
                          : qsTr("Pulse saves the capacity once a day. A wear curve appears here once it differs from the factory figure.")
                }
                Item { width: 1; height: Theme.paddingLarge }
            }
        }
        VerticalScrollDecorator {}
    }
}
