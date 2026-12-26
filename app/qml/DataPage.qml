import QtQuick 2.6
import Sailfish.Silica 1.0

// Data per app, today or this month (the helper's data.go). One total per
// app; a tap shows what it is made of.
Page {
    id: page

    property bool month: false
    readonly property var d: app.dataUse
    // biggest first for the period shown, "Sailfish and system" last
    readonly property var rows: {
        if (!d)
            return []
        var key = month ? "month" : "today", out = [], i
        for (i = 0; i < d.apps.length; i++)
            if (app.dataTotal(d.apps[i][key]) > 0)
                out.push(d.apps[i])
        out.sort(function (a, b) {
            if ((a.id === "rest") !== (b.id === "rest"))
                return a.id === "rest" ? 1 : -1
            return app.dataTotal(b[key]) - app.dataTotal(a[key]) || (a.id < b.id ? -1 : 1)
        })
        return out.map(function (a) {
            return { "id": a.id, "name": a.name, "icon": a.icon, "kind": a.kind, "total": app.dataTotal(a[key]) }
        })
    }
    onRowsChanged: app.syncModel(rowModel, rows, "id")
    Component.onCompleted: app.syncModel(rowModel, rows, "id")
    ListModel { id: rowModel }
    // no app's total holds these; small change is not worth a line
    readonly property real leftOut: !d ? 0 : month ? d.leftMonth : d.leftToday

    Timer {
        interval: 10000
        repeat: true
        triggeredOnStart: true
        running: page.status === PageStatus.Active && Qt.application.active
        onTriggered: app.refreshData()
    }

    SilicaListView {
        id: list
        anchors.fill: parent
        model: rowModel

        PullDownMenu {
            MenuItem {
                text: page.month ? qsTr("Show today") : qsTr("Show this month")
                onClicked: page.month = !page.month
            }
        }

        header: PageHeader {
            title: page.month ? qsTr("Data this month") : qsTr("Data today")
            description: !page.d ? "" : app.dataText(app.dataTotal(page.month ? page.d.month : page.d.today))
                         + (page.month && page.d.since.length > 0 ? qsTr(", since %1").arg(app.dayText(page.d.since)) : "")
        }

        delegate: ListItem {
            id: row
            contentHeight: Theme.itemSizeSmall
            readonly property bool mono: model.icon.length === 0 || model.icon.indexOf("icon-m-") === 0
            onClicked: app.openDataApp(model.id)
            Image {
                id: icon
                x: Theme.horizontalPageMargin
                anchors.verticalCenter: parent.verticalCenter
                width: Theme.iconSizeMedium; height: width
                sourceSize { width: width; height: height }
                source: row.mono ? "" : app.iconUrl(model.icon, model.kind)
                asynchronous: true
            }
            HighlightImage {
                anchors.centerIn: icon
                source: row.mono ? app.iconUrl(model.icon, model.kind) : ""
                highlighted: row.highlighted
            }
            Label {
                anchors { left: icon.right; leftMargin: Theme.paddingLarge
                          right: total.left; rightMargin: Theme.paddingMedium
                          verticalCenter: parent.verticalCenter }
                truncationMode: TruncationMode.Fade
                textFormat: Text.PlainText
                text: model.name
                color: row.highlighted ? Theme.highlightColor : Theme.primaryColor
            }
            Label {
                id: total
                anchors { right: parent.right; rightMargin: Theme.horizontalPageMargin; verticalCenter: parent.verticalCenter }
                color: Theme.highlightColor
                text: app.dataText(model.total)
            }
        }

        footer: Label {
            x: Theme.horizontalPageMargin
            width: list.width - 2 * x
            height: visible ? implicitHeight : 0
            visible: text.length > 0
            wrapMode: Text.Wrap
            topPadding: Theme.paddingMedium
            bottomPadding: Theme.paddingLarge
            font.pixelSize: Theme.fontSizeExtraSmall
            color: Theme.secondaryHighlightColor
            text: page.d && page.d.full ? qsTr("Some data is not counted at the moment.")
                : page.leftOut >= 1e6 ? qsTr("Not included: %1 on a connection Pulse does not know, for example a VPN.").arg(app.dataText(page.leftOut)) : ""
        }

        ViewPlaceholder {
            enabled: !!page.d && page.rows.length === 0
            text: page.d && !page.d.available ? qsTr("Not available") : qsTr("Nothing yet")
            hintText: page.d && !page.d.available ? qsTr("This phone does not let Pulse count data")
                                                  : qsTr("Pulse counts while it runs")
        }
        VerticalScrollDecorator {}
    }
}
