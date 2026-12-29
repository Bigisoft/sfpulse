import QtQuick 2.6
import Sailfish.Silica 1.0

// The report of the last night and the nights before (the helper's night.go).
Page {
    id: page

    readonly property var r: app.night
    readonly property var n: r ? r.last : null
    readonly property var bars: r ? r.nights.slice().reverse() : []   // oldest first
    readonly property real maxRate: {
        var m = 0.5
        for (var i = 0; i < bars.length; i++)
            m = Math.max(m, bars[i].rate)
        return m
    }

    // also when Pulse comes back to the front with this page open
    Timer {
        interval: 60000
        repeat: true
        triggeredOnStart: true
        running: page.status === PageStatus.Active && Qt.application.active
        onTriggered: app.refreshNight()
    }

    SilicaFlickable {
        anchors.fill: parent
        contentHeight: column.height + Theme.paddingLarge

        PullDownMenu {
            MenuItem { text: qsTr("Refresh"); onClicked: app.refreshNight() }
        }

        Column {
            id: column
            width: parent.width

            PageHeader {
                title: qsTr("Last night")
                // a phone left alone for days needs the dates too
                description: !page.n ? "" : page.n.end - page.n.start < 16 * 3600
                             ? app.timeText(page.n.start) + " - " + app.timeText(page.n.end)
                             : app.dateTimeText(page.n.start) + " - " + app.dateTimeText(page.n.end)
            }

            Label {
                x: Theme.horizontalPageMargin
                width: parent.width - 2 * x
                visible: !page.n
                wrapMode: Text.Wrap
                color: Theme.secondaryHighlightColor
                text: qsTr("No report yet. It appears after a night of at least three hours with the screen off.")
            }

            DetailItem {
                visible: !!page.n
                label: qsTr("Battery used")
                value: page.n ? app.nightLoss(page.n) : ""
            }
            DetailItem {
                visible: !!page.n && !page.n.charged && page.n.lost >= 0 && page.r.usual >= 0
                label: qsTr("Usual")
                value: visible ? qsTr("%1% per hour").arg(page.r.usual.toFixed(1)) : ""
            }
            DetailItem {
                visible: !!page.n && page.n.sleptPct >= 0
                label: qsTr("Asleep")
                value: page.n ? qsTr("%1% of the time").arg(Math.round(page.n.sleptPct)) : ""
            }
            DetailItem {
                visible: !!page.n && page.n.sleptPct >= 0
                label: qsTr("Woken")
                value: page.n ? (page.n.woken === 1 ? qsTr("once") : qsTr("%1 times").arg(page.n.woken)) : ""
            }
            DetailItem {
                visible: !!page.n && page.n.blocked > 0
                label: qsTr("Sleep was blocked")
                value: page.n ? (page.n.blocked === 1 ? qsTr("once") : qsTr("%1 times").arg(page.n.blocked)) : ""
            }
            DetailItem {
                visible: !!page.n && (page.r.support || page.n.android)
                label: qsTr("Android support")
                value: page.n && page.n.android ? qsTr("Running") : qsTr("Not running")
            }

            WokenList { rows: page.n ? page.n.wokenBy : [] }

            Column {
                width: parent.width
                visible: !!page.n && page.n.busy.length > 0
                SectionHeader { text: qsTr("Busiest meanwhile") }
                Repeater {
                    model: page.n ? page.n.busy : []
                    DetailItem {
                        label: app.plain(modelData.name)
                        value: modelData.secs < 60 ? qsTr("under a minute") : app.duration(modelData.secs)
                    }
                }
                Label {
                    x: Theme.horizontalPageMargin
                    width: parent.width - 2 * x
                    topPadding: Theme.paddingSmall
                    wrapMode: Text.Wrap
                    font.pixelSize: Theme.fontSizeExtraSmall
                    color: Theme.secondaryHighlightColor
                    text: qsTr("Processor time with the screen off. A busy app is not always what woke the phone.")
                }
            }

            Column {
                width: parent.width
                visible: !!page.n && page.n.loads.length > 0
                SectionHeader { text: qsTr("Most data meanwhile") }
                Repeater {
                    model: page.n ? page.n.loads : []
                    DetailItem {
                        label: app.plain(modelData.name)
                        value: app.dataText(modelData.bytes)
                    }
                }
            }

            SectionHeader { visible: page.bars.length > 1; text: qsTr("Nights, battery used per hour") }
            Row {
                x: Theme.horizontalPageMargin
                width: parent.width - 2 * x
                height: page.bars.length > 1 ? Theme.itemSizeLarge : 0
                visible: page.bars.length > 1
                Repeater {
                    model: page.bars
                    Item {
                        width: parent.width / 14
                        height: parent.height
                        Rectangle {
                            anchors { bottom: parent.bottom; horizontalCenter: parent.horizontalCenter }
                            width: parent.width * 0.6
                            // a night on the charger has no loss to show: only a faint foot
                            height: Math.max(Theme.paddingSmall / 2, parent.height * modelData.rate / page.maxRate)
                            radius: Theme.paddingSmall / 2
                            color: index === page.bars.length - 1 ? Theme.highlightColor : Theme.secondaryHighlightColor
                            opacity: modelData.charged || modelData.lost < 0 ? 0.3 : 1
                        }
                    }
                }
            }
            Label {
                x: Theme.horizontalPageMargin
                width: parent.width - 2 * x
                visible: page.bars.length > 1
                topPadding: Theme.paddingSmall
                wrapMode: Text.Wrap
                font.pixelSize: Theme.fontSizeExtraSmall
                color: Theme.secondaryHighlightColor
                text: qsTr("The full height is %1% per hour, the latest night is on the right. Nights on the charger are faint.").arg(page.maxRate.toFixed(1))
            }
        }
        VerticalScrollDecorator {}
    }
}
