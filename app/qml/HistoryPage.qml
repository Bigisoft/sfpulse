import QtQuick 2.6
import Sailfish.Silica 1.0

// What Pulse records per day and per charge (the helper's history.go). A
// first, plain list; the history builds up from the day Pulse 1.6 was
// installed.
Page {
    id: page

    property var h: null

    function load() {
        app.call("History", [], function (r) { if (r.ok) page.h = r })
    }
    function dayText(d) {
        var p = d.split("-")
        var dt = new Date(Number(p[0]), Number(p[1]) - 1, Number(p[2]))
        return Qt.formatDate(dt, "ddd d MMM")
    }
    function chargeText(c) {
        return qsTr("%1% to %2%").arg(c.fromPct).arg(c.toPct)
    }

    Component.onCompleted: load()

    SilicaFlickable {
        anchors.fill: parent
        contentHeight: col.height + Theme.paddingLarge

        PullDownMenu {
            MenuItem { text: qsTr("Refresh"); onClicked: page.load() }
        }

        Column {
            id: col
            width: parent.width

            PageHeader { title: qsTr("History") }
            Label {
                x: Theme.horizontalPageMargin
                width: parent.width - 2 * x
                wrapMode: Text.Wrap
                font.pixelSize: Theme.fontSizeExtraSmall
                color: Theme.secondaryHighlightColor
                text: qsTr("Pulse keeps one line per day and per charge, so the weeks can be compared later. It starts from the day this version was installed.")
            }

            SectionHeader { text: qsTr("Days") }
            Repeater {
                model: page.h ? page.h.days : []
                DetailItem {
                    label: page.dayText(modelData.day)
                    value: qsTr("%1 mAh, screen %2").arg(modelData.usedMah).arg(app.duration(modelData.screenOn))
                           + (modelData.top.length > 0 ? "\n" + app.plain(modelData.top[0].name) : "")
                           + (modelData.maxTempC > 0 ? "\n" + qsTr("battery up to %1 \u00b0C").arg(Math.round(modelData.maxTempC)) : "")
                }
            }

            SectionHeader { text: qsTr("Charges") }
            Repeater {
                model: page.h ? page.h.charges : []
                DetailItem {
                    label: Qt.formatDateTime(new Date(modelData.start * 1000), "d MMM hh:mm")
                    value: page.chargeText(modelData) + ", " + app.duration(modelData.end - modelData.start)
                           + (modelData.peakW > 0 ? "\n" + qsTr("up to %1 W").arg(modelData.peakW.toFixed(1)) : "")
                }
            }
            Label {
                visible: !!page.h && page.h.charges.length === 0
                x: Theme.horizontalPageMargin
                width: parent.width - 2 * x
                wrapMode: Text.Wrap
                font.pixelSize: Theme.fontSizeExtraSmall
                color: Theme.secondaryColor
                text: qsTr("No charge recorded yet")
            }
        }
        VerticalScrollDecorator {}
    }
}
